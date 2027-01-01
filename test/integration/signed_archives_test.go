package integration_test

// The archives of the audit chain, copied off the host and signed before they leave the database
// (ADR-0230 §4, §5, §8 and §11), on a real Audit Service and a real PostgreSQL. The storage and
// Transit are the stand-ins of signed_points_test.go.

import (
	"bytes"
	"crypto/ed25519"
	"database/sql"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type archivedChain struct {
	db       *sql.DB
	dsn, bin string
	root     string
	keys     string
	base     []string // archiving, without points
	points   []string
	anchors  string
	archives string
	bucket   *lockedBucket
}

// newArchivedChain: three events in January 2025, two in February, kept one month.
func newArchivedChain(t *testing.T, name string) *archivedChain {
	t.Helper()
	c := &archivedChain{dsn: os.Getenv("TEST_DATABASE_URL"), root: repoRoot(t), archives: t.TempDir(), anchors: filepath.Join(t.TempDir(), "anchors.jsonl"), bucket: newLockedBucket(t, 62)}
	if c.dsn == "" {
		t.Skip("TEST_DATABASE_URL not set — skipping PostgreSQL-backed integration test (see /NOTES_SANDBOX.md)")
	}
	db, err := sql.Open("postgres", c.dsn)
	if err != nil {
		t.Fatal(err)
	}
	c.db = db
	t.Cleanup(func() { _ = db.Close() })
	c.bin = buildBinary(t, c.root, "./services/recording-audit/audit-service/cmd/audit-service", name)
	key := testKMSKeyHex(t)
	// The service creates its table.
	stopService(t, startService(t, c.root, c.bin, "19465", "DATABASE_URL="+c.dsn, "AUDIT_CHAIN_KEY_HEX="+key, "AUDIT_ANCHOR_FILE="+filepath.Join(t.TempDir(), "a.jsonl")))
	truncateAuditEvents(t, db)
	t.Cleanup(func() { truncateAuditEvents(t, db) })
	chainKey, err := hex.DecodeString(key)
	if err != nil {
		t.Fatal(err)
	}
	var prev []byte
	for _, e := range []struct {
		id string
		at time.Time
	}{
		{"evt_jan_1", time.Date(2025, 1, 3, 9, 0, 0, 0, time.UTC)}, {"evt_jan_2", time.Date(2025, 1, 4, 9, 0, 0, 0, time.UTC)}, {"evt_jan_3", time.Date(2025, 1, 31, 23, 59, 59, 0, time.UTC)},
		{"evt_feb_1", time.Date(2025, 2, 1, 0, 0, 0, 0, time.UTC)}, {"evt_feb_2", time.Date(2025, 2, 27, 9, 0, 0, 0, time.UTC)},
	} {
		prev = insertAuditV4Event(t, db, chainKey, prev, e.id, e.at, "user_a", "session.connect", "session", "s_"+e.id, "session-broker", nil, true)
	}
	signer := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, ed25519.SeedSize))
	c.keys = writePointKeys(t, signer.Public().(ed25519.PublicKey))
	c.base = []string{"DATABASE_URL=" + c.dsn, "AUDIT_CHAIN_KEY_HEX=" + key, "AUDIT_ANCHOR_FILE=" + c.anchors, "AUDIT_ANCHOR_INTERVAL_SECONDS=1",
		"AUDIT_ARCHIVE_DIR=" + c.archives, "AUDIT_RETENTION_MONTHS=1"}
	c.points = []string{"AUDIT_POINT_KEYS_FILE=" + c.keys, "S3_ENDPOINT=" + c.bucket.URL, "S3_ALLOW_HTTP=true", "S3_BUCKET=audit-points", "S3_ACCESS_KEY=audit",
		"S3_SECRET_KEY=s", "S3_RETENTION_DAYS=62", "TRANSIT_ADDR=" + newSigningTransit(t, signer), "TRANSIT_KEY=audit-points", "TRANSIT_TOKEN_FILE=" + writeToken(t, "t", 0o600)}
	return c
}

func (c *archivedChain) start(t *testing.T, more ...string) *runningService {
	t.Helper()
	return startService(t, c.root, c.bin, "19466", append(append(slices.Clone(c.base), c.points...), more...)...)
}

// old counts the events of 2025 the database holds.
func (c *archivedChain) old(t *testing.T) int {
	t.Helper()
	var n int
	if err := c.db.QueryRow(`SELECT count(*) FROM audit_events WHERE ts < '2025-03-01'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (c *archivedChain) mustVerify(t *testing.T, audit *runningService) {
	t.Helper()
	if code, text := verifyChain(t, audit); code != http.StatusOK {
		t.Fatalf("verify-chain: %d %s\n%s", code, text, audit.out.String())
	}
	out, err := verifyCheckpoints(t, c.bin, c.bucket.copyTo(t), c.keys, c.dsn)
	if err != nil || !strings.Contains(out, "signed: archive audit-2025-01.jsonl, 3 events, evt_jan_1 … evt_jan_3") ||
		!strings.Contains(out, "signed: archive audit-2025-02.jsonl, 2 events") || strings.Contains(out, "ignored:") {
		t.Fatalf("the auditor: %v\n%s", err, out)
	}
	c.bucket.mu.Lock()
	defer c.bucket.mu.Unlock()
	for key, versions := range c.bucket.versions {
		if len(versions) != 1 {
			t.Errorf("%s was written %d times", key, len(versions))
		}
	}
}

func TestPostgresFlow_SignedArchives_NoMonthLeavesBeforeItIsCopiedAndSigned(t *testing.T) {
	c := newArchivedChain(t, "audit-service-230-archives")

	refusal := func(t *testing.T, audit *runningService) {
		t.Helper()
		waitUntil(t, 10*time.Second, "the refusal to archive", func() bool { return strings.Contains(audit.out.String(), "archiving refused") })
		emitSessions(t, audit, "session_during_the_outage")
		if n := c.old(t); n != 5 {
			t.Fatalf("%d events of 2025 left, want 5:\n%s", n, audit.out.String())
		}
		stopService(t, audit)
	}
	c.bucket.stop(true)
	refusal(t, c.start(t))
	c.bucket.stop(false)
	refusal(t, c.start(t, "TRANSIT_ADDR=http://127.0.0.1:1"))
	if n := c.bucket.count(); n != 1 {
		t.Fatalf("%d objects without a signer, want the copy of January alone", n)
	}

	// SIGKILL while the service writes to the storage: before the object is there, and after,
	// with its answer lost.
	for _, kill := range []struct {
		key    string // part of it
		stored bool
		left   int
	}{{".archive.json", false, 5}, {".archive.json", true, 5}, {"archives/v1/audit-2025-02", false, 2}, {"archives/v1/audit-2025-02", true, 2}} {
		reached, dead := make(chan struct{}), make(chan struct{})
		c.bucket.mu.Lock()
		c.bucket.onPut = func(key string, stored bool) bool {
			if !strings.Contains(key, kill.key) || stored != kill.stored {
				return true
			}
			c.bucket.onPut = nil
			close(reached)
			<-dead
			return stored
		}
		c.bucket.mu.Unlock()
		audit := c.start(t)
		select {
		case <-reached:
		case <-time.After(10 * time.Second):
			close(dead)
			t.Fatalf("%+v: never written\n%s", kill, audit.out.String())
		}
		if n := c.old(t); n != kill.left {
			t.Errorf("%+v: %d events of 2025 left, want %d", kill, n, kill.left)
		}
		stopService(t, audit)
		close(dead)
	}

	audit := c.start(t)
	waitUntil(t, 10*time.Second, "both months archived", func() bool { return c.old(t) == 0 })
	stopService(t, audit)
	audit = c.start(t) // a point for the head
	waitUntil(t, 10*time.Second, "a signed checkpoint", func() bool {
		return strings.Contains(audit.out.String(), "a month leaves the database only once") && c.bucket.count() >= 5
	})
	c.mustVerify(t, audit)

	t.Run("a copy altered, then missing", func(t *testing.T) {
		dir := c.bucket.copyTo(t)
		path := filepath.Join(dir, "archives/v1/audit-2025-02.jsonl")
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, bytes.Replace(raw, []byte("user_a"), []byte("user_b"), 1), 0o600); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 2; i++ {
			if out, err := verifyCheckpoints(t, c.bin, dir, c.keys, ""); err == nil || !strings.Contains(out, "no copy of archive audit-2025-02.jsonl") {
				t.Fatalf("%v\n%s", err, out)
			}
			_ = os.Remove(path)
		}
	})

	t.Run("the database and the anchor file emptied together", func(t *testing.T) {
		stopService(t, audit)
		truncateAuditEvents(t, c.db)
		if err := os.Remove(c.anchors); err != nil {
			t.Fatal(err)
		}
		audit := c.start(t)
		if code, text := verifyChain(t, audit); code != http.StatusConflict {
			t.Fatalf("verify-chain on an emptied chain: %d %s", code, text)
		}
		// The control: without the points, a chain with no past verifies.
		stopService(t, audit)
		audit = startService(t, c.root, c.bin, "19466", c.base...)
		if code, text := verifyChain(t, audit); code != http.StatusOK {
			t.Fatalf("this is meant to be invisible locally: %d %s", code, text)
		}
	})
}

func TestPostgresFlow_SignedArchives_EarlierOnesAreSignedAtActivation(t *testing.T) {
	c := newArchivedChain(t, "audit-service-230-activation")
	audit := startService(t, c.root, c.bin, "19466", c.base...)
	waitUntil(t, 10*time.Second, "both months archived, unsigned", func() bool { return c.old(t) == 0 })
	stopService(t, audit)
	if c.bucket.count() != 0 {
		t.Fatal("something was copied without points")
	}
	// The head's point may come before or after: three points and two copies either way.
	audit = c.start(t)
	waitUntil(t, 10*time.Second, "the archives copied and signed", func() bool { return c.bucket.count() == 5 })
	c.mustVerify(t, audit)
}
