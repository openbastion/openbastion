package integration_test

// The laboratory of the ADR-0221 restore exercise (video_restore_exercise_test.go): what it starts in
// Docker and removes, the backup and restore gestures, the inventories, and the evidence it keeps.

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/mtls/pki"
	"github.com/openbastion/openbastion/pkg/objectlock"
	recordingv1 "github.com/openbastion/openbastion/proto/recording/v1"
)

// ---------------------------------------------------------------------
// The signed manifest, as an independent backup tool writes it: from the published schema
// (internal/restore/manifest.schema.json), not with the validator's code.
// ---------------------------------------------------------------------

type drManifest struct {
	SchemaVersion  string          `json:"schema_version"`
	ManifestID     string          `json:"manifest_id"`
	CreatedAt      time.Time       `json:"created_at"`
	CreatedBy      string          `json:"created_by"`
	PostgreSQL     drPostgresPoint `json:"postgresql"`
	ObjectStore    drObjectPoint   `json:"object_store"`
	Objects        []drObject      `json:"objects"`
	ExternalProofs []drProof       `json:"external_proofs"`
	KeyVersions    []drKeyVersion  `json:"key_versions"`
	Signature      drSignature     `json:"signature"`
}

type drPostgresPoint struct {
	BackupID      string `json:"backup_id"`
	SystemID      string `json:"system_id"`
	WALStart      string `json:"wal_start"`
	WALEnd        string `json:"wal_end"`
	SchemaVersion string `json:"schema_version"`
}

type drObjectPoint struct {
	Provider         string `json:"provider"`
	Bucket           string `json:"bucket"`
	BackupID         string `json:"backup_id"`
	ReplicationPoint string `json:"replication_point"`
}

type drObject struct {
	ObjectKey        string `json:"object_key"`
	VersionID        string `json:"version_id"`
	SHA256Ciphertext string `json:"sha256_ciphertext"`
	Size             int64  `json:"size"`
}

type drProof struct {
	Kind         string `json:"kind"`
	Reference    string `json:"reference"`
	SessionID    string `json:"session_id,omitempty"`
	LastSequence int64  `json:"last_sequence,omitempty"`
	Digest       string `json:"digest"`
}

type drKeyVersion struct {
	Provider string `json:"provider"`
	KeyID    string `json:"key_id"`
	Version  string `json:"version"`
}

type drSignature struct {
	Algorithm string `json:"algorithm"`
	KeyID     string `json:"key_id"`
	Value     string `json:"value"`
}

func (m *drManifest) sign(t *testing.T, keyID string, key ed25519.PrivateKey) {
	t.Helper()
	sort.Slice(m.Objects, func(i, j int) bool { return m.Objects[i].ObjectKey < m.Objects[j].ObjectKey })
	sort.Slice(m.ExternalProofs, func(i, j int) bool { return m.ExternalProofs[i].Reference < m.ExternalProofs[j].Reference })
	sort.Slice(m.KeyVersions, func(i, j int) bool { return m.KeyVersions[i].Version < m.KeyVersions[j].Version })
	m.Signature = drSignature{}
	m.Signature = drSignature{Algorithm: "Ed25519", KeyID: keyID, Value: hex.EncodeToString(ed25519.Sign(key, drJSON(t, m)))}
}

// drInventory lists what the source holds at the recovery point. The digests are those of the bytes
// read from the object store, compared with PostgreSQL's: two sources, not one copied into the other.
func drInventory(t *testing.T, m *drManifest, db *sql.DB, store *objectlock.Store) {
	t.Helper()
	ctx, cancel := drContext()
	defer cancel()
	each := func(query string, dest []any, add func()) {
		t.Helper()
		rows, err := db.Query(query)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			if err := rows.Scan(dest...); err != nil {
				t.Fatal(err)
			}
			add()
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
	}
	var o drObject
	each(`SELECT object_key, s3_version_id, encode(ciphertext_sha256, 'hex') FROM video_recording_segments`, []any{&o.ObjectKey, &o.VersionID, &o.SHA256Ciphertext}, func() {
		data, err := store.Get(ctx, o.ObjectKey, o.VersionID)
		if err != nil || drSHA256(data) != o.SHA256Ciphertext {
			t.Fatalf("source object %s: %v, or not the digest PostgreSQL holds", o.ObjectKey, err)
		}
		o.Size = int64(len(data))
		m.Objects = append(m.Objects, o)
	})
	proof := drProof{Kind: "video-checkpoint"}
	each(`SELECT DISTINCT ON (session_id) audit_event_id, session_id, last_sequence, encode(head_digest, 'hex')
		FROM video_recording_checkpoint_outbox WHERE status = 'delivered' ORDER BY session_id, last_sequence DESC`,
		[]any{&proof.Reference, &proof.SessionID, &proof.LastSequence, &proof.Digest}, func() { m.ExternalProofs = append(m.ExternalProofs, proof) })
	key := drKeyVersion{Provider: "transit"}
	each(`SELECT DISTINCT key_id, substring(convert_from(wrapped_dek, 'UTF8') from '^vault:v([0-9]+):') FROM video_recordings`,
		[]any{&key.KeyID, &key.Version}, func() { m.KeyVersions = append(m.KeyVersions, key) })
}

// drReport is what the exercise reads of a signed validation report.
type drReport struct {
	ManifestID string `json:"manifest_id"`
	Valid      bool   `json:"valid"`
	Findings   []struct {
		Code string `json:"code"`
	} `json:"findings"`
	OrphanVersions []json.RawMessage `json:"orphan_versions"`
	KeyProofs      []struct {
		SessionID    string `json:"session_id"`
		Version      string `json:"version"`
		AuditEventID string `json:"audit_event_id"`
	} `json:"key_proofs"`
}

// has says whether the report holds a finding of this code.
func (r drReport) has(code string) bool {
	for _, f := range r.Findings {
		if f.Code == code {
			return true
		}
	}
	return false
}

type drAuditEvent struct {
	ID           string            `json:"id"`
	Timestamp    time.Time         `json:"ts"`
	Emitter      string            `json:"emitter"`
	Action       string            `json:"action"`
	ResourceType string            `json:"resource_type"`
	ResourceID   string            `json:"resource_id"`
	Success      bool              `json:"success"`
	Details      map[string]string `json:"details"`
	Hash         string            `json:"chain_hash"`
}

func drAuditEvents(t *testing.T, db *sql.DB) []drAuditEvent {
	t.Helper()
	rows, err := db.Query(`SELECT id, ts, emitter, action, resource_type, resource_id, success, details, encode(hash, 'hex')
		FROM audit_events WHERE action = 'recording.restore.key_decryption_verified' ORDER BY seq`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var events []drAuditEvent
	for rows.Next() {
		var e drAuditEvent
		var details []byte
		if err := rows.Scan(&e.ID, &e.Timestamp, &e.Emitter, &e.Action, &e.ResourceType, &e.ResourceID, &e.Success, &details, &e.Hash); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(details, &e.Details); err != nil {
			t.Fatal(err)
		}
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return events
}

// ---------------------------------------------------------------------
// Docker
// ---------------------------------------------------------------------

// drLab names what the exercise creates in Docker, and removes that and nothing else.
type drLab struct {
	prefix  string
	secrets []string // looked for in the evidence
}

func (l *drLab) name(what string) string { return l.prefix + "-" + what }

func (l *drLab) secret(t *testing.T) string {
	t.Helper()
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	s := hex.EncodeToString(raw)
	l.secrets = append(l.secrets, s)
	return s
}

// docker runs one Docker command. A secret goes in env, never in the arguments.
func (l *drLab) docker(t *testing.T, env []string, stdin io.Reader, args ...string) string {
	t.Helper()
	cmd := exec.Command("docker", args...)
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdin = stdin
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil {
		t.Fatalf("docker %s: %v\n%s", args[0], err, errs.String())
	}
	return strings.TrimSpace(out.String())
}

func (l *drLab) network(t *testing.T, name string) string {
	t.Helper()
	l.docker(t, nil, nil, "network", "create", l.name(name))
	t.Cleanup(func() { _ = exec.Command("docker", "network", "rm", l.name(name)).Run() })
	return l.name(name)
}

func (l *drLab) volume(t *testing.T, name string) string {
	t.Helper()
	l.docker(t, nil, nil, "volume", "create", l.name(name))
	t.Cleanup(func() { _ = exec.Command("docker", "volume", "rm", "-f", l.name(name)).Run() })
	return l.name(name)
}

func (l *drLab) run(t *testing.T, name string, env []string, args ...string) string {
	t.Helper()
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", "-v", l.name(name)).Run() })
	l.docker(t, env, nil, append([]string{"run", "-d", "--name", l.name(name)}, args...)...)
	return l.name(name)
}

func (l *drLab) port(t *testing.T, container, port string) string {
	t.Helper()
	first, _, _ := strings.Cut(l.docker(t, nil, nil, "port", container, port), "\n")
	return first[strings.LastIndexByte(first, ':')+1:]
}

// files makes a volume a directory of uid, readable by it alone, holding files.
func (l *drLab) files(t *testing.T, image, volume string, uid int, files map[string][]byte) {
	t.Helper()
	var archive bytes.Buffer
	w := tar.NewWriter(&archive)
	if err := w.WriteHeader(&tar.Header{Name: "./", Typeflag: tar.TypeDir, Mode: 0o700, Uid: uid, Gid: uid}); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Uid: uid, Gid: uid, Size: int64(len(content))}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	l.extract(t, image, volume, &archive)
}

func (l *drLab) extract(t *testing.T, image, volume string, archive io.Reader) {
	t.Helper()
	l.docker(t, nil, archive, "run", "--rm", "-i", "--user", "0", "--entrypoint", "tar", "-v", volume+":/x", image, "-C", "/x", "-xpf", "-")
}

// archive copies a volume nobody writes any more to file, and returns the copy's digest.
func (l *drLab) archive(t *testing.T, image, volume, file string) string {
	t.Helper()
	out, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	sum := sha256.New()
	cmd := exec.Command("docker", "run", "--rm", "--user", "0", "--entrypoint", "tar", "-v", volume+":/x:ro", image, "-C", "/x", "-cf", "-", ".")
	cmd.Stdout = io.MultiWriter(out, sum)
	if err := cmd.Run(); err != nil {
		t.Fatalf("copying the object store: %v", err)
	}
	return hex.EncodeToString(sum.Sum(nil))
}

// unarchive restores such a copy in a volume, after checking its digest when one is given.
func (l *drLab) unarchive(t *testing.T, image, volume, file, digest string) {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if digest != "" && drSHA256(raw) != digest {
		t.Fatalf("the copy %s is not the one the catalog describes", file)
	}
	l.extract(t, image, volume, bytes.NewReader(raw))
}

// drImages reads the images the deployment runs, so that an update of one is an update of the other.
func drImages(t *testing.T, root string) (postgres, seaweed string) {
	t.Helper()
	find := func(file, pattern string) string {
		raw, err := os.ReadFile(filepath.Join(root, file))
		if err != nil {
			t.Fatal(err)
		}
		m := regexp.MustCompile(pattern).FindSubmatch(raw)
		if m == nil {
			t.Fatalf("%s names no image like %s", file, pattern)
		}
		return string(m[1])
	}
	return find("deploy/docker-compose/postgres/Dockerfile", `(?m)^FROM (postgres:16\S*@sha256:[0-9a-f]{64})`),
		find("deploy/docker-compose/docker-compose.yml", `(?m)^\s*image: (chrislusf/seaweedfs:\S+@sha256:[0-9a-f]{64})`)
}

// ---------------------------------------------------------------------
// Identities
// ---------------------------------------------------------------------

func (p *testPKI) identityFiles(t *testing.T, service string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	for name, path := range map[string]string{"cert.pem": pki.CertFile(p.dir, service), "key.pem": pki.KeyFile(p.dir, service), "ca.pem": pki.CAFile(p.dir)} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		files[name] = raw
	}
	return files
}

func (p *testPKI) runtime(t *testing.T, service string) *mtls.Runtime {
	t.Helper()
	rt, err := mtls.SetupWith(service, mtls.Settings{
		Mode: mtls.Required, CertFile: pki.CertFile(p.dir, service), KeyFile: pki.KeyFile(p.dir, service),
		CAFile: pki.CAFile(p.dir), TrustDomain: mtlsDomain, ReloadInterval: mtls.DefaultReloadInterval,
	})
	if err != nil {
		t.Fatal(err)
	}
	return rt
}

// ---------------------------------------------------------------------
// PostgreSQL
// ---------------------------------------------------------------------

// drPostgres is one PostgreSQL server under TLS.
type drPostgres struct{ container, port, password, caFile string }

func (l *drLab) postgres(t *testing.T, p *testPKI, image, name, network, password string, mounts []string, settings ...string) *drPostgres {
	t.Helper()
	tlsVolume := l.volume(t, name+"-tls")
	l.files(t, image, tlsVolume, 999, p.identityFiles(t, mtls.PostgreSQL))
	args := []string{"--network", network, "-p", "127.0.0.1::5432", "-e", "POSTGRES_PASSWORD", "-v", tlsVolume + ":/tls:ro"}
	for _, m := range mounts {
		args = append(args, "-v", m)
	}
	args = append(args, image, "postgres", "-c", "ssl=on", "-c", "ssl_cert_file=/tls/cert.pem", "-c", "ssl_key_file=/tls/key.pem")
	for _, s := range settings {
		args = append(args, "-c", s)
	}
	pg := &drPostgres{container: l.run(t, name, []string{"POSTGRES_PASSWORD=" + password}, args...), password: password, caFile: pki.CAFile(p.dir)}
	pg.port = l.port(t, pg.container, "5432/tcp")
	return pg
}

func (pg *drPostgres) dsn(user, password, database string) string {
	return fmt.Sprintf("postgres://%s:%s@127.0.0.1:%s/%s?sslmode=verify-full&connect_timeout=3&sslrootcert=%s", user, password, pg.port, database, pg.caFile)
}

// open connects as the superuser, and waits for a server that starts or recovers.
func (pg *drPostgres) open(t *testing.T, database string) *sql.DB {
	t.Helper()
	db, err := sql.Open("postgres", pg.dsn("postgres", pg.password, database))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	deadline := time.Now().Add(60 * time.Second)
	for err = db.Ping(); err != nil; err = db.Ping() {
		if time.Now().After(deadline) {
			logs, _ := exec.Command("docker", "logs", "--tail", "40", pg.container).CombinedOutput()
			t.Fatalf("%s does not answer over TLS: %v\n%s", pg.container, err, logs)
		}
		time.Sleep(200 * time.Millisecond)
	}
	return db
}

func drValue[T any](t *testing.T, db *sql.DB, query string, args ...any) T {
	t.Helper()
	var v T
	if err := db.QueryRow(query, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return v
}

func drExec(t *testing.T, db *sql.DB, statement string) {
	t.Helper()
	if _, err := db.Exec(statement); err != nil {
		t.Fatalf("PostgreSQL: %v", err) // never the statement: it may set a password
	}
}

// backupStart is where the base backup starts, as its own manifest says.
func (pg *drPostgres) backupStart(t *testing.T, l *drLab) string {
	t.Helper()
	var backup struct {
		WALRanges []struct {
			Start string `json:"Start-LSN"`
		} `json:"WAL-Ranges"`
	}
	raw := l.docker(t, nil, nil, "exec", "-u", "postgres", pg.container, "cat", "/repository/base/backup_manifest")
	if err := json.Unmarshal([]byte(raw), &backup); err != nil || len(backup.WALRanges) != 1 {
		t.Fatalf("backup_manifest: %v, %d WAL ranges", err, len(backup.WALRanges))
	}
	return backup.WALRanges[0].Start
}

// archived closes the current WAL segment and waits until the repository has it.
func (pg *drPostgres) archived(t *testing.T, db *sql.DB) {
	t.Helper()
	segment := drValue[string](t, db, `SELECT pg_walfile_name(pg_switch_wal())`)
	waitUntil(t, 30*time.Second, "WAL segment "+segment+" in the repository", func() bool {
		return drValue[bool](t, db, `SELECT COALESCE(last_archived_wal >= $1, false) FROM pg_stat_archiver`, segment)
	})
}

// drTable is the state of one table: every row is in the digest, and the counters say whether a row
// was ever written since the restore, even written and put back.
type drTable struct {
	Rows     int64  `json:"rows"`
	SHA256   string `json:"sha256"`
	Inserted int64  `json:"inserted_since_restore"`
	Updated  int64  `json:"updated_since_restore"`
	Deleted  int64  `json:"deleted_since_restore"`
}

type drPostgresState struct {
	SystemID     string             `json:"system_id"`
	SchemaSHA256 string             `json:"schema_sha256"`
	Tables       map[string]drTable `json:"tables"`
}

func (pg *drPostgres) state(t *testing.T, l *drLab, db *sql.DB) drPostgresState {
	t.Helper()
	// pg_dump writes a random \restrict token: it is not the schema.
	schema := l.docker(t, nil, nil, "exec", "-u", "postgres", pg.container, "pg_dump", "--schema-only", "video_recorder")
	schema = regexp.MustCompile(`(?m)^\\(un)?restrict .*$`).ReplaceAllString(schema, "")
	state := drPostgresState{SchemaSHA256: drSHA256([]byte(schema)), Tables: map[string]drTable{},
		SystemID: drValue[string](t, db, `SELECT system_identifier::text FROM pg_control_system()`)}
	rows, err := db.Query(`SELECT relname, n_tup_ins, n_tup_upd, n_tup_del FROM pg_stat_user_tables WHERE schemaname = 'public'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var table drTable
		if err := rows.Scan(&name, &table.Inserted, &table.Updated, &table.Deleted); err != nil {
			t.Fatal(err)
		}
		state.Tables[name] = table
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for name, table := range state.Tables {
		if err := db.QueryRow(fmt.Sprintf(`SELECT count(*), encode(sha256(convert_to(COALESCE(string_agg(r::text, E'\n' ORDER BY r::text), ''), 'UTF8')), 'hex') FROM %q r`, name)).Scan(&table.Rows, &table.SHA256); err != nil {
			t.Fatal(err)
		}
		state.Tables[name] = table
	}
	return state
}

// statementsOf counts, by first word, the statements PostgreSQL logged for user (log_statement=all).
func (pg *drPostgres) statementsOf(t *testing.T, user string) map[string]int {
	t.Helper()
	logs, err := exec.Command("docker", "logs", pg.container).CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}
	verbs := map[string]int{}
	for _, m := range regexp.MustCompile(`(?m)^`+user+`\|LOG:  (?:statement|execute [^:]*):\s*(\S*)`).FindAllSubmatch(logs, -1) {
		if verb := strings.Trim(strings.ToUpper(string(m[1])), ";"); verb != "" { // ";" is the driver's ping
			verbs[verb]++
		}
	}
	return verbs
}

// ---------------------------------------------------------------------
// The object store
// ---------------------------------------------------------------------

// drSeaweed is one object store: S3 alone on the network, under mutual TLS, as deployed (ADR-0187).
type drSeaweed struct{ container, endpoint string }

type drIdentity struct {
	name, access, secret string
	actions              []string
}

func (l *drLab) identity(t *testing.T, name string, actions ...string) drIdentity {
	t.Helper()
	id := drIdentity{name: name, access: l.secret(t), secret: l.secret(t)}
	for _, a := range actions {
		id.actions = append(id.actions, fmt.Sprintf(a, drBucket))
	}
	return id
}

func (l *drLab) seaweed(t *testing.T, p *testPKI, image, name, network, data string, identities ...drIdentity) *drSeaweed {
	t.Helper()
	var config struct {
		Identities []map[string]any `json:"identities"`
	}
	for _, id := range identities {
		config.Identities = append(config.Identities, map[string]any{"name": id.name, "actions": id.actions,
			"credentials": []map[string]string{{"accessKey": id.access, "secretKey": id.secret}}})
	}
	files := p.identityFiles(t, mtls.SeaweedFS)
	files["s3.json"] = drJSON(t, config)
	conf := l.volume(t, name+"-conf")
	l.files(t, image, conf, 1000, files)
	s := &drSeaweed{container: l.run(t, name, nil, "--user", "1000:1000", "--network", network, "-p", "127.0.0.1::8333", "-v", data+":/data", "-v", conf+":/conf:ro",
		image, "server", "-dir=/data", "-volume.max=1000", "-ip=127.0.0.1", "-ip.bind=127.0.0.1", "-s3", "-s3.ip.bind=0.0.0.0", "-s3.config=/conf/s3.json",
		"-s3.port=0", "-s3.port.https=8333", "-s3.cert.file=/conf/cert.pem", "-s3.key.file=/conf/key.pem", "-s3.cacert.file=/conf/ca.pem", "-s3.tlsVerifyClientCert=true")}
	s.endpoint = "https://127.0.0.1:" + l.port(t, s.container, "8333/tcp")
	return s
}

func (s *drSeaweed) shell(command string) string {
	cmd := exec.Command("docker", "exec", "-i", s.container, "weed", "shell", "-master=127.0.0.1:9333")
	cmd.Stdin = strings.NewReader(command + "\n")
	out, _ := cmd.CombinedOutput()
	return string(out)
}

func (s *drSeaweed) store(t *testing.T, p *testPKI, id drIdentity) *objectlock.Store {
	t.Helper()
	store, err := objectlock.New(objectlock.Config{Endpoint: s.endpoint, Bucket: drBucket, AccessKey: id.access, SecretKey: id.secret,
		CAFile: pki.CAFile(p.dir), TLSService: mtls.SeaweedFS, TrustDomain: mtlsDomain, ClientCredentials: p.runtime(t, mtls.VideoRecorder).Credentials(),
		ValidKey: func(key string) bool { return strings.HasPrefix(key, "recordings/v1/") }, MaxObjectBytes: 64 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RequireDefaultRetention(365); err != nil {
		t.Fatal(err)
	}
	return store
}

// send signs one S3 request (Signature Version 4) as an identity, without the product's client: that
// client has no such method, and what must be refused here is the identity.
func (s *drSeaweed) send(ctx context.Context, t *testing.T, p *testPKI, id drIdentity, method, path, query, body string) error {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, method, s.endpoint+path+"?"+query, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	mac := func(key []byte, message string) []byte {
		h := hmac.New(sha256.New, key)
		h.Write([]byte(message))
		return h.Sum(nil)
	}
	digest := func(v string) string { sum := sha256.Sum256([]byte(v)); return hex.EncodeToString(sum[:]) }
	stamp := time.Now().UTC().Format("20060102T150405Z")
	scope := stamp[:8] + "/us-east-1/s3/aws4_request"
	const signed = "host;x-amz-content-sha256;x-amz-date"
	canonical := strings.Join([]string{method, path, query, "host:" + req.URL.Host, "x-amz-content-sha256:" + digest(body), "x-amz-date:" + stamp, "", signed, digest(body)}, "\n")
	key := mac(mac(mac(mac([]byte("AWS4"+id.secret), stamp[:8]), "us-east-1"), "s3"), "aws4_request")
	req.Header.Set("X-Amz-Content-Sha256", digest(body))
	req.Header.Set("X-Amz-Date", stamp)
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+id.access+"/"+scope+", SignedHeaders="+signed+", Signature="+
		hex.EncodeToString(mac(key, "AWS4-HMAC-SHA256\n"+stamp+"\n"+scope+"\n"+digest(canonical))))
	resp, err := p.clientAs(t, mtls.VideoRecorder).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%s: %s", resp.Status, answer)
	}
	return nil
}

func (s *drSeaweed) setRetention(ctx context.Context, t *testing.T, p *testPKI, id drIdentity) error {
	t.Helper()
	return s.send(ctx, t, p, id, http.MethodPut, "/"+drBucket, "object-lock=",
		`<ObjectLockConfiguration><ObjectLockEnabled>Enabled</ObjectLockEnabled><Rule><DefaultRetention><Mode>COMPLIANCE</Mode><Days>1</Days></DefaultRetention></Rule></ObjectLockConfiguration>`)
}

func (s *drSeaweed) deleteVersion(ctx context.Context, t *testing.T, p *testPKI, id drIdentity, o drObject) error {
	t.Helper()
	return s.send(ctx, t, p, id, http.MethodDelete, "/"+drBucket+"/"+o.ObjectKey, "versionId="+url.QueryEscape(o.VersionID), "")
}

// ready waits for the locked bucket, as the validator will ask for it.
func (s *drSeaweed) ready(t *testing.T, store *objectlock.Store) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err := store.Ready(ctx)
		if err == nil {
			_, err = store.ListVersions(ctx, "recordings/v1/", 1000)
		}
		cancel()
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("object store %s: %v", s.container, err)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// mutations counts the distinct changes the filer logged under the buckets in the last day: an object
// written or removed, or whose lock changed, whoever did it. The log is part of the store: a restored
// one starts with the source's history. The tail groups events by chance of timing: the first of a
// group then holds the others in "events", and they are printed again one by one, so lines cannot be counted.
func (s *drSeaweed) mutations(t *testing.T) int {
	t.Helper()
	// The tail follows the log and never ends by itself: the one in the container is ended by its timeout.
	out, said := readUntilQuiet(3*time.Second, time.Minute, "docker", "exec", s.container, "timeout", "90", "weed", "filer.meta.tail",
		"-filer=127.0.0.1:8888", "-timeAgo=24h", "-pathPrefix=/buckets/")
	if len(out) == 0 {
		t.Logf("the filer's change log of %s printed nothing in a minute; the command said: %q", s.container, said)
	}
	type event struct {
		TsNs      string          `json:"tsNs"`
		Directory string          `json:"directory"`
		Change    json.RawMessage `json:"eventNotification"`
	}
	seen := map[string]bool{}
	add := func(e event) {
		var change bytes.Buffer // without the indentation, which differs in a group
		if err := json.Compact(&change, e.Change); err != nil {
			t.Fatalf("the filer's change log: %v", err)
		}
		seen[e.TsNs+" "+e.Directory+" "+change.String()] = true
	}
	for d := json.NewDecoder(bytes.NewReader(out)); ; {
		var printed struct {
			event
			Events []event `json:"events"`
		}
		if err := d.Decode(&printed); err == io.EOF {
			return len(seen)
		} else if err != nil {
			t.Fatalf("the filer's change log cannot be read whole: %v", err)
		}
		add(printed.event)
		for _, e := range printed.Events {
			add(e)
		}
	}
}

// drObjectState is one version of one object, its bytes read again, with its lock.
type drObjectState struct {
	ObjectKey    string            `json:"object_key"`
	VersionID    string            `json:"version_id"`
	Size         int64             `json:"size"`
	DeleteMarker bool              `json:"delete_marker"`
	SHA256       string            `json:"sha256_ciphertext"`
	Lock         map[string]string `json:"object_lock"`
	EntrySHA256  string            `json:"filer_entry_sha256"`
}

type drStoreState struct {
	Bucket         string          `json:"bucket"`
	MutationEvents int             `json:"filer_mutation_events"`
	Versions       []drObjectState `json:"versions"`
}

func (s *drSeaweed) state(t *testing.T, store *objectlock.Store) drStoreState {
	t.Helper()
	ctx, cancel := drContext()
	defer cancel()
	versions, err := store.ListVersions(ctx, "recordings/v1/", 1000)
	if err != nil {
		t.Fatal(err)
	}
	state := drStoreState{Bucket: drBucket, MutationEvents: s.mutations(t), Versions: []drObjectState{}}
	for _, v := range versions {
		data, err := store.Get(ctx, v.Key, v.VersionID)
		if err != nil {
			t.Fatal(err)
		}
		entry := s.shell(fmt.Sprintf("fs.meta.cat /buckets/%s/%s.versions/v_%s", drBucket, v.Key, v.VersionID))
		var meta json.RawMessage
		var parsed struct {
			Extended map[string][]byte `json:"extended"`
		}
		if start := strings.IndexByte(entry, '{'); start < 0 || json.NewDecoder(strings.NewReader(entry[start:])).Decode(&meta) != nil || json.Unmarshal(meta, &parsed) != nil {
			t.Fatalf("the filer does not describe version %s of %s:\n%s", v.VersionID, v.Key, entry)
		}
		lock := map[string]string{}
		for name, value := range parsed.Extended {
			if strings.Contains(name, "Lock") || strings.Contains(name, "Retention") || strings.Contains(name, "Hold") {
				lock[name] = string(value)
			}
		}
		if lock["Seaweed-X-Amz-Object-Lock-Mode"] != "COMPLIANCE" || lock["Seaweed-X-Amz-Retention-Until-Date"] == "" {
			t.Fatalf("version %s of %s is not locked: %v", v.VersionID, v.Key, lock)
		}
		state.Versions = append(state.Versions, drObjectState{ObjectKey: v.Key, VersionID: v.VersionID, Size: v.Size,
			DeleteMarker: v.IsDeleteMarker, SHA256: drSHA256(data), Lock: lock, EntrySHA256: drSHA256(meta)})
	}
	sort.Slice(state.Versions, func(i, j int) bool { return state.Versions[i].ObjectKey < state.Versions[j].ObjectKey })
	return state
}

// drDamage copies the archive from to to with one byte of object o changed, and says what it did.
func drDamage(t *testing.T, from, to string, store *objectlock.Store, o drObject) string {
	t.Helper()
	ctx, cancel := drContext()
	defer cancel()
	ciphertext, err := store.Get(ctx, o.ObjectKey, o.VersionID)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if n := bytes.Count(raw, ciphertext); n != 1 {
		t.Fatalf("the copy of the object store holds %s %d times, want once", o.ObjectKey, n)
	}
	raw[bytes.Index(raw, ciphertext)+len(ciphertext)/2] ^= 0x01
	if err := os.WriteFile(to, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("one bit of byte %d of %s, in a separate copy of the backup", len(ciphertext)/2, o.ObjectKey)
}

// ---------------------------------------------------------------------
// Transit
// ---------------------------------------------------------------------

// drTransit is a real OpenBao over TLS, in development mode.
type drTransit struct {
	lab          *drLab
	addr, caFile string
	call         func(method, path string, body any) map[string]any // as root
}

func (l *drLab) openBaoTLS(t *testing.T, network string) *drTransit {
	t.Helper()
	root := l.secret(t)
	container := l.run(t, "transit", []string{"BAO_DEV_ROOT_TOKEN_ID=" + root}, "--network", network, "-p", "127.0.0.1::8200", "-e", "BAO_DEV_ROOT_TOKEN_ID",
		openBaoImage, "server", "-dev", "-dev-tls", "-dev-tls-cert-dir=/tmp", "-dev-listen-address=0.0.0.0:8200")
	b := &drTransit{lab: l, addr: "https://127.0.0.1:" + l.port(t, container, "8200/tcp"), caFile: filepath.Join(t.TempDir(), "transit-ca.pem")}
	var client *http.Client
	waitUntil(t, 30*time.Second, "OpenBao to answer over TLS", func() bool {
		ca, err := exec.Command("docker", "exec", container, "sh", "-c", "cat /tmp/*ca.pem").Output()
		if err != nil || os.WriteFile(b.caFile, ca, 0o600) != nil {
			return false
		}
		roots := x509.NewCertPool()
		roots.AppendCertsFromPEM(ca)
		client = &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots}}}
		resp, err := client.Get(b.addr + "/v1/sys/health")
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	})
	b.call = func(method, path string, body any) map[string]any {
		t.Helper()
		req, err := http.NewRequest(method, b.addr+path, bytes.NewReader(drJSON(t, body)))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Vault-Token", root)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 300 {
			t.Fatalf("OpenBao %s %s: %d", method, path, resp.StatusCode)
		}
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return out
	}
	return b
}

// token writes a token of this policy alone to a file.
// keyState is what an administrator reads of the Transit key: its versions, and whether one may go.
func (b *drTransit) keyState() map[string]any {
	data, _ := b.call(http.MethodGet, "/v1/transit/keys/"+drTransitKey, nil)["data"].(map[string]any)
	state := map[string]any{}
	for _, field := range []string{"name", "type", "latest_version", "min_available_version", "min_decryption_version", "deletion_allowed", "keys"} {
		state[field] = data[field]
	}
	return state
}

func (b *drTransit) token(t *testing.T, name, policy string) string {
	t.Helper()
	b.call(http.MethodPut, "/v1/sys/policies/acl/"+name, map[string]string{"policy": policy})
	made := b.call(http.MethodPost, "/v1/auth/token/create", map[string]any{"policies": []string{name}, "ttl": "1h", "no_default_policy": true})
	token := made["auth"].(map[string]any)["client_token"].(string)
	b.lab.secrets = append(b.lab.secrets, token)
	return writeToken(t, token, 0o600)
}

// ---------------------------------------------------------------------
// Recording
// ---------------------------------------------------------------------

// drRecord sends one session to the Video Recorder as the screen proxy does, and returns once its end
// is acknowledged: the segments are in the object store, in PostgreSQL and in the audit chain.
func drRecord(t *testing.T, client recordingv1.VideoRecordingClient, session string, segments int64) {
	t.Helper()
	ctx, cancel := drContext()
	defer cancel()
	stream, err := client.StreamVideoSegments(ctx)
	if err != nil {
		t.Fatal(err)
	}
	exchange := func(message *recordingv1.VideoSegment) *recordingv1.VideoSegmentAck {
		t.Helper()
		if err := stream.Send(message); err != nil {
			t.Fatalf("%s: %v", session, err)
		}
		ack, err := stream.Recv()
		if err != nil {
			t.Fatalf("%s: %v", session, err)
		}
		return ack
	}
	for n := int64(1); n <= segments; n++ {
		picture := image.NewRGBA(image.Rect(0, 0, 64, 48))
		if _, err := rand.Read(picture.Pix); err != nil {
			t.Fatal(err)
		}
		var frame bytes.Buffer
		if err := png.Encode(&frame, picture); err != nil {
			t.Fatal(err)
		}
		exchange(&recordingv1.VideoSegment{SessionId: session, FirstSequence: n, LastSequence: n,
			Frames: []*recordingv1.VideoFrameData{{Ts: timestamppb.Now(), FrameData: frame.Bytes(), Codec: "png"}}})
	}
	if ack := exchange(&recordingv1.VideoSegment{SessionId: session, Terminal: true, TerminalThroughSequence: segments}); !ack.GetComplete() || ack.GetThroughSequence() != segments {
		t.Fatalf("%s: the end of the recording is not acknowledged: %v", session, ack)
	}
	_ = stream.CloseSend()
}

// ---------------------------------------------------------------------
// Evidence
// ---------------------------------------------------------------------

// drEvidence is the directory a reviewer reads. It holds no secret: keep.check reads it whole.
type drEvidence struct {
	t   *testing.T
	dir string
}

// evidence keeps in VIDEO_RESTORE_EVIDENCE_DIR (absolute, absent or empty), or in a directory that
// goes with the test when it is not set.
func (l *drLab) evidence(t *testing.T) *drEvidence {
	t.Helper()
	dir := os.Getenv("VIDEO_RESTORE_EVIDENCE_DIR")
	if dir == "" {
		return &drEvidence{t, t.TempDir()}
	}
	if !filepath.IsAbs(dir) {
		t.Fatal("VIDEO_RESTORE_EVIDENCE_DIR must be an absolute path")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if left, err := os.ReadDir(dir); err != nil || len(left) > 0 {
		t.Fatalf("VIDEO_RESTORE_EVIDENCE_DIR must be empty, evidence is never overwritten: %d entries, %v", len(left), err)
	}
	return &drEvidence{t, dir}
}

func (e *drEvidence) file(name string, content []byte) {
	e.t.Helper()
	if err := os.WriteFile(filepath.Join(e.dir, name), content, 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *drEvidence) json(name string, v any) {
	e.t.Helper()
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		e.t.Fatal(err)
	}
	e.file(name, append(raw, '\n'))
}

func (e *drEvidence) check(t *testing.T, l *drLab) {
	t.Helper()
	entries, err := os.ReadDir(e.dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		raw, err := os.ReadFile(filepath.Join(e.dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range append([]string{"vault:v", "PRIVATE KEY"}, l.secrets...) {
			if bytes.Contains(raw, []byte(secret)) {
				t.Errorf("%s holds a secret or a wrapped key: do not publish it", entry.Name())
			}
		}
	}
}

func drCommit(t *testing.T, root string) (commit string, changed bool) {
	t.Helper()
	git := func(args ...string) string {
		out, err := exec.Command("git", append([]string{"-C", root}, args...)...).Output()
		if err != nil {
			t.Fatalf("git %s: %v", args[0], err)
		}
		return strings.TrimSpace(string(out))
	}
	return git("rev-parse", "HEAD"), git("status", "--porcelain") != ""
}

func drContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 30*time.Second)
}

func drJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func drSHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
