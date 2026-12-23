package integration_test

// The signed checkpoints of the audit chain (ADR-0230), on a real Audit Service against a real
// PostgreSQL. The hole, measured before they existed: whoever writes both the database and the
// anchor file cuts the end of one and of the other, without any key, and the chain verified —
// before and after a restart. The storage and Transit are stand-ins here, so that this runs without
// Docker; the real SeaweedFS is in test-video-recorder-worm.sh, the real OpenBao in the second test.

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/md5"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// lockedBucket is an S3 bucket, versioned and locked, of the size the checkpoints need.
type lockedBucket struct {
	*httptest.Server
	mu       sync.Mutex
	versions map[string][][]byte // by key, oldest first; the version is its index, from 1
	down     bool
	onPut    func(key string, stored bool) bool // before, then after, each write; false drops it
}

func newLockedBucket(t *testing.T, days int) *lockedBucket {
	t.Helper()
	b := &lockedBucket{versions: map[string][][]byte{}}
	b.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.down {
			w.WriteHeader(http.StatusForbidden) // not retried by the client, unlike a 503
			return
		}
		q := r.URL.Query()
		_, key, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		switch {
		case q.Has("versioning"):
			_, _ = io.WriteString(w, `<VersioningConfiguration><Status>Enabled</Status></VersioningConfiguration>`)
		case q.Has("object-lock"):
			fmt.Fprintf(w, `<ObjectLockConfiguration><ObjectLockEnabled>Enabled</ObjectLockEnabled><Rule><DefaultRetention><Mode>COMPLIANCE</Mode><Days>%d</Days></DefaultRetention></Rule></ObjectLockConfiguration>`, days)
		case q.Has("location"):
			_, _ = io.WriteString(w, `<LocationConstraint></LocationConstraint>`)
		case q.Has("versions"):
			var keys []string
			for k := range b.versions {
				if strings.HasPrefix(k, q.Get("prefix")) {
					keys = append(keys, k)
				}
			}
			sort.Strings(keys)
			_, _ = io.WriteString(w, `<ListVersionsResult><IsTruncated>false</IsTruncated>`)
			for _, k := range keys {
				for i := len(b.versions[k]); i > 0; i-- {
					fmt.Fprintf(w, `<Version><Key>%s</Key><VersionId>%d</VersionId><LastModified>2026-12-23T15:00:00Z</LastModified><Size>%d</Size></Version>`, k, i, len(b.versions[k][i-1]))
				}
			}
			_, _ = io.WriteString(w, `</ListVersionsResult>`)
		case key == "":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			if strings.HasPrefix(r.Header.Get("X-Amz-Content-Sha256"), "STREAMING-") {
				body = decodeAWSChunked(t, body)
			}
			if b.onPut != nil && !b.onPut(key, false) {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			b.versions[key] = append(b.versions[key], body)
			if b.onPut != nil {
				b.onPut(key, true)
			}
			w.Header().Set("x-amz-version-id", fmt.Sprint(len(b.versions[key])))
			sum := md5.Sum(body)
			w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:])+`"`)
		default:
			var n int
			_, _ = fmt.Sscan(q.Get("versionId"), &n)
			if n < 1 || n > len(b.versions[key]) {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("ETag", `"e"`)
			w.Header().Set("Last-Modified", "Wed, 23 Dec 2026 15:00:00 GMT")
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b.versions[key][n-1]))
		}
	}))
	t.Cleanup(b.Close)
	return b
}

func (b *lockedBucket) stop(down bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.down = down
}

func (b *lockedBucket) count() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.versions)
}

// copyTo is what an auditor takes away.
func (b *lockedBucket) copyTo(t *testing.T) string {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	dir := t.TempDir()
	for key, versions := range b.versions {
		for i, content := range versions {
			path := filepath.Join(dir, key)
			if i > 0 {
				path = fmt.Sprintf("%s.%d", path, i+1)
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, content, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	return dir
}

func newSigningTransit(t *testing.T, key ed25519.PrivateKey) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Input []byte }
		if r.URL.Path != "/v1/transit/sign/audit-points" || json.NewDecoder(r.Body).Decode(&in) != nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		fmt.Fprintf(w, `{"data":{"signature":"vault:v1:%s"}}`, base64.StdEncoding.EncodeToString(ed25519.Sign(key, in.Input)))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func writePointKeys(t *testing.T, keys ...ed25519.PublicKey) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "keys")
	var b strings.Builder
	for i, k := range keys {
		fmt.Fprintf(&b, "%d %s\n", i+1, base64.StdEncoding.EncodeToString(k))
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// verifyCheckpoints runs the offline verifier with no secret in its environment.
func verifyCheckpoints(t *testing.T, bin, dir, keys, dsn string) (string, error) {
	t.Helper()
	cmd := exec.Command(bin, "verify-checkpoints", "--dir", dir, "--keys", keys)
	if dsn != "" {
		cmd.Env = append(cmd.Env, "DATABASE_URL="+dsn)
	}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func verifyChain(t *testing.T, audit *runningService) (int, string) {
	t.Helper()
	resp, err := http.Get(audit.baseURL + "/audit/v1/verify-chain")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func emitSessions(t *testing.T, audit *runningService, names ...string) {
	t.Helper()
	for _, name := range names {
		if err := (&httpAuditEmitter{baseURL: audit.baseURL}).EmitEvent(context.Background(), "session.connect", "session", name, true); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPostgresFlow_SignedCheckpoints_AChainCutWithItsAnchorsIsFound(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set — skipping PostgreSQL-backed integration test (see /NOTES_SANDBOX.md)")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	truncateAuditEvents(t, db)
	t.Cleanup(func() { truncateAuditEvents(t, db) })

	root := repoRoot(t)
	bin := buildBinary(t, root, "./services/recording-audit/audit-service/cmd/audit-service", "audit-service-230")
	anchors := filepath.Join(t.TempDir(), "anchors.jsonl")
	signer := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, ed25519.SeedSize))
	bucket := newLockedBucket(t, 400)
	keys := writePointKeys(t, signer.Public().(ed25519.PublicKey))
	const s3Secret, token = "s3-secret-never-logged", "transit-token-never-logged"
	base := []string{"DATABASE_URL=" + dsn, "AUDIT_CHAIN_KEY_HEX=" + testKMSKeyHex(t), "AUDIT_ANCHOR_FILE=" + anchors, "AUDIT_ANCHOR_INTERVAL_SECONDS=1"}
	points := []string{"AUDIT_POINT_KEYS_FILE=" + keys, "S3_ENDPOINT=" + bucket.URL, "S3_ALLOW_HTTP=true", "S3_BUCKET=audit-points", "S3_ACCESS_KEY=audit",
		"S3_SECRET_KEY=" + s3Secret, "S3_RETENTION_DAYS=400", "TRANSIT_ADDR=" + newSigningTransit(t, signer), "TRANSIT_KEY=audit-points",
		"TRANSIT_TOKEN_FILE=" + writeToken(t, token, 0o600)}

	t.Run("all of the configuration, or a refusal to start", func(t *testing.T) {
		for name, c := range map[string]struct {
			env  []string
			want string
		}{
			"one variable alone": {points[:1], "missing: S3_ACCESS_KEY, S3_BUCKET"},
			"no token":           {points[:len(points)-1], "TRANSIT_TOKEN_FILE"},
			"too often":          {append(points[:len(points):len(points)], "AUDIT_POINT_INTERVAL_SECONDS=59"), "between 60 and 3600"},
			"too rarely":         {append(points[:len(points):len(points)], "AUDIT_POINT_INTERVAL_SECONDS=3601"), "between 60 and 3600"},
			"no retention":       {append(points[:len(points):len(points)], "S3_RETENTION_DAYS=0"), "S3_RETENTION_DAYS"},
			"no public key":      {append(points[:len(points):len(points)], "AUDIT_POINT_KEYS_FILE=/nonexistent"), "AUDIT_POINT_KEYS_FILE"},
			// Points that end before the events they vouch for leave the database.
			"kept less than a month more than the events": {append(points[:len(points):len(points)], "S3_RETENTION_DAYS=402", "AUDIT_ARCHIVE_DIR="+t.TempDir(), "AUDIT_RETENTION_MONTHS=12"),
				"S3_RETENTION_DAYS must be at least 403"},
		} {
			out := runUntilExit(t, root, bin, append(append([]string{"PORT=19463"}, base...), c.env...)...)
			if !strings.Contains(out, c.want) || strings.Contains(out, s3Secret) || strings.Contains(out, token) {
				t.Errorf("%s: want a refusal with %q and no secret, got:\n%s", name, c.want, out)
			}
		}
	})

	signed := append(append([]string{}, base...), points...)
	start := func(env []string) *runningService {
		t.Helper() // the outer test's: a service outlives the subtest that restarts it
		return startService(t, root, bin, "19461", env...)
	}
	anchored := func(t *testing.T) {
		t.Helper()
		var id string
		if err := db.QueryRow(`SELECT id FROM audit_events ORDER BY seq DESC LIMIT 1`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		waitUntil(t, 5*time.Second, "an anchor naming the head", func() bool {
			raw, _ := os.ReadFile(anchors)
			return strings.Contains(string(raw), id)
		})
	}

	// A point is made at start, then every period: a restart stands for the period.
	audit := start(signed)
	emitSessions(t, audit, "session_a", "session_b")
	anchored(t)
	stopService(t, audit)
	early, err := os.ReadFile(anchors)
	if err != nil {
		t.Fatal(err)
	}
	audit = start(signed)
	waitUntil(t, 5*time.Second, "the first signed checkpoint", func() bool { return bucket.count() == 1 })
	emitSessions(t, audit, "session_c", "session_d")
	anchored(t)
	stopService(t, audit)
	audit = start(signed)
	waitUntil(t, 5*time.Second, "the second signed checkpoint", func() bool { return bucket.count() == 2 })
	if code, text := verifyChain(t, audit); code != http.StatusOK {
		t.Fatalf("verify-chain on a whole chain: %d %s", code, text)
	}
	if out := audit.out.String(); strings.Contains(out, s3Secret) || strings.Contains(out, token) {
		t.Fatalf("a secret was logged:\n%s", out)
	}

	t.Run("an auditor verifies the points without a secret, then against the database", func(t *testing.T) {
		out, err := verifyCheckpoints(t, bin, bucket.copyTo(t), keys, "")
		if err != nil || !strings.Contains(out, "signed: checkpoints 1 to 2") || !strings.Contains(out, "NOT compared") {
			t.Fatalf("%v:\n%s", err, out)
		}
		out, err = verifyCheckpoints(t, bin, bucket.copyTo(t), keys, dsn)
		if err != nil || !strings.Contains(out, "the events of the 2 other checkpoints are there") {
			t.Fatalf("%v:\n%s", err, out)
		}
	})

	t.Run("a copy whose first point is missing says so", func(t *testing.T) {
		dir := bucket.copyTo(t)
		if err := os.Remove(filepath.Join(dir, "points/v1/00000000000000000001.json")); err != nil {
			t.Fatal(err)
		}
		if out, err := verifyCheckpoints(t, bin, dir, keys, ""); err != nil || !strings.Contains(out, "WARNING: checkpoints 1 to 1 are not in this copy") {
			t.Fatalf("%v:\n%s", err, out)
		}
	})

	t.Run("the metrics give the age of the last point", func(t *testing.T) {
		resp, err := http.Get(audit.baseURL + "/metrics")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		for _, want := range []string{`openbastion_audit_signed_checkpoint_age_seconds{service="audit-service"} `, `openbastion_audit_signed_checkpoint_ignored_objects{service="audit-service"} 0`, "openbastion_db_connections_open"} {
			if !strings.Contains(string(raw), want) {
				t.Errorf("no %s in the metrics:\n%s", want, raw)
			}
		}
	})

	t.Run("the storage stopped: events are written, the chain is not vouched for, then it is", func(t *testing.T) {
		stopService(t, audit)
		bucket.stop(true)
		audit = start(signed)
		emitSessions(t, audit, "session_e")
		anchored(t)
		if code, text := verifyChain(t, audit); code != http.StatusServiceUnavailable || strings.Contains(text, bucket.URL) {
			t.Fatalf("verify-chain without the points: %d %s, want 503 and no address", code, text)
		}
		bucket.stop(false)
		if code, text := verifyChain(t, audit); code != http.StatusOK {
			t.Fatalf("verify-chain with the storage back: %d %s", code, text)
		}
	})

	t.Run("the database and the anchor file cut together", func(t *testing.T) {
		if _, err := db.Exec(`DELETE FROM audit_events WHERE resource_id NOT IN ('session_a', 'session_b')`); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(anchors, early, 0o600); err != nil {
			t.Fatal(err)
		}
		for _, when := range []string{"before a restart", "after a restart"} {
			if code, text := verifyChain(t, audit); code != http.StatusConflict || !strings.Contains(text, "remote checkpoint 2") {
				t.Fatalf("%s: verify-chain %d %q, want 409 naming the checkpoint", when, code, text)
			}
			stopService(t, audit)
			audit = start(signed)
		}
		waitUntil(t, 5*time.Second, "the refusal to publish", func() bool { return strings.Contains(audit.out.String(), "no signed checkpoint published") })
		if n := bucket.count(); n != 2 {
			t.Fatalf("%d checkpoints: one vouches for the cut chain", n)
		}
		out, err := verifyCheckpoints(t, bin, bucket.copyTo(t), keys, dsn)
		if err == nil || !strings.Contains(out, "is not in the chain") {
			t.Fatalf("the auditor, with the database: %v\n%s", err, out)
		}
		// The control: the same cut, without the signed checkpoints, goes unseen.
		stopService(t, audit)
		audit = start(base)
		if code, text := verifyChain(t, audit); code != http.StatusOK {
			t.Fatalf("this cut is meant to be invisible to the local anchors: %d %s", code, text)
		}
	})
}

// The same service with a real OpenBao: its token signs, and the public keys an administrator
// exports verify the points of both versions after a rotation.
func TestPostgresFlow_SignedCheckpoints_WithARealOpenBao(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set — skipping PostgreSQL-backed integration test (see /NOTES_SANDBOX.md)")
	}
	bao, _ := startOpenBao(t, "unused")
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	truncateAuditEvents(t, db)
	t.Cleanup(func() { truncateAuditEvents(t, db) })
	const key = "audit-points"
	bao.call(http.MethodPost, "/v1/transit/keys/"+key, map[string]string{"type": "ed25519"})
	// The policy of docs/security/key-management.md.
	bao.call(http.MethodPut, "/v1/sys/policies/acl/"+key, map[string]string{"policy": `path "transit/sign/` + key + `" { capabilities = ["update"] }
path "auth/token/lookup-self" { capabilities = ["read"] }
path "auth/token/renew-self" { capabilities = ["update"] }`})
	made := bao.call(http.MethodPost, "/v1/auth/token/create", map[string]any{"policies": []string{key}, "period": "1h", "no_default_policy": true})
	exported := func() string {
		t.Helper()
		versions := bao.call(http.MethodGet, "/v1/transit/keys/"+key, nil)["data"].(map[string]any)["keys"].(map[string]any)
		var out []ed25519.PublicKey
		for i := 1; i <= len(versions); i++ {
			raw, err := base64.StdEncoding.DecodeString(versions[fmt.Sprint(i)].(map[string]any)["public_key"].(string))
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, raw)
		}
		return writePointKeys(t, out...)
	}
	root := repoRoot(t)
	bin := buildBinary(t, root, "./services/recording-audit/audit-service/cmd/audit-service", "audit-service-230-bao")
	bucket := newLockedBucket(t, 400)
	env := []string{"DATABASE_URL=" + dsn, "AUDIT_CHAIN_KEY_HEX=" + testKMSKeyHex(t), "AUDIT_ANCHOR_FILE=" + filepath.Join(t.TempDir(), "anchors.jsonl"),
		"S3_ENDPOINT=" + bucket.URL, "S3_ALLOW_HTTP=true", "S3_BUCKET=audit-points", "S3_ACCESS_KEY=audit", "S3_SECRET_KEY=s", "S3_RETENTION_DAYS=400",
		"TRANSIT_ADDR=" + bao.addr, "TRANSIT_KEY=" + key,
		"TRANSIT_TOKEN_FILE=" + writeToken(t, made["auth"].(map[string]any)["client_token"].(string), 0o600)}
	keys := exported()
	audit := startService(t, root, bin, "19462", append(env, "AUDIT_POINT_KEYS_FILE="+keys)...)
	for n := 1; n <= 2; n++ {
		emitSessions(t, audit, fmt.Sprintf("session_%d", n))
		stopService(t, audit)
		audit = startService(t, root, bin, "19462", append(env, "AUDIT_POINT_KEYS_FILE="+keys)...)
		waitUntil(t, 10*time.Second, fmt.Sprintf("signed checkpoint %d", n), func() bool { return bucket.count() == n })
		if n == 1 {
			bao.call(http.MethodPost, "/v1/transit/keys/"+key+"/rotate", map[string]any{})
			keys = exported()
		}
	}
	if code, text := verifyChain(t, audit); code != http.StatusOK {
		t.Fatalf("verify-chain: %d %s", code, text)
	}
	out, err := verifyCheckpoints(t, bin, bucket.copyTo(t), keys, dsn)
	if err != nil || !strings.Contains(out, "signed: checkpoints 1 to 2") {
		t.Fatalf("points of two versions of the key: %v\n%s", err, out)
	}
	if out, err := verifyCheckpoints(t, bin, bucket.copyTo(t), writePointKeys(t, make(ed25519.PublicKey, ed25519.PublicKeySize)), ""); err == nil {
		t.Fatalf("verified under a key that is not the signer's:\n%s", out)
	}
}
