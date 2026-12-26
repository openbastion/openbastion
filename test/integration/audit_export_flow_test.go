package integration_test

// The audit chain exported to a SIEM (ADR-0227), from a real Audit Service under mutual TLS and a
// real PostgreSQL. The receiver is a stand-in: an HTTPS server with an authority of its own, that
// asks for a client certificate and fails the way the test says.

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/mtls/pki"
)

const exportSecretPath = "/in/the-secret-of-the-url"

type exportedLine struct {
	raw                    string
	Kind                   string
	Sequence               uint64
	ID, Action, ResourceID string
	Hash, PreviousHash     string
}

// siem keeps what it acknowledges, and what it wrote before its answer was lost.
type siem struct {
	*httptest.Server
	t     *testing.T
	mu    sync.Mutex
	mode  siemMode // nil: store and acknowledge
	lines []exportedLine
	asked int
}

// siemMode says whether the body is still to be stored, and whether it already answered.
type siemMode func(w http.ResponseWriter, body []byte) (store, answered bool)

func newSIEM(t *testing.T, p *testPKI) *siem {
	t.Helper()
	s := &siem{t: t}
	leaf, err := p.ca.Issue("siem", pki.IssueOptions{TTL: time.Hour, IPs: []net.IP{net.IPv4(127, 0, 0, 1)}})
	if err != nil {
		t.Fatal(err)
	}
	cert, err := tls.X509KeyPair(leaf.CertPEM, leaf.KeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	s.Server = httptest.NewUnstartedServer(http.HandlerFunc(s.serve))
	s.Config.ErrorLog = log.New(io.Discard, "", 0)
	s.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: p.roots()}
	s.StartTLS()
	t.Cleanup(s.Close)
	return s
}

func (s *siem) serve(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return // cut by the sender's death: nothing was received whole
	}
	s.mu.Lock()
	s.asked++
	mode := s.mode
	s.mu.Unlock()
	if r.URL.Path != exportSecretPath || r.Header.Get("Content-Type") != "application/x-ndjson" {
		s.t.Errorf("%s %s", r.URL.Path, r.Header.Get("Content-Type"))
	}
	store, answered := true, false
	if mode != nil {
		store, answered = mode(w, body)
	}
	if store {
		s.keep(body)
	}
	if !answered {
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *siem) keep(body []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sc := bufio.NewScanner(bytes.NewReader(body))
	sc.Buffer(nil, 1<<21)
	for sc.Scan() {
		l := exportedLine{raw: sc.Text()}
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			s.t.Errorf("%v: %s", err, sc.Text())
		}
		s.lines = append(s.lines, l)
	}
}

func (s *siem) behave(mode siemMode) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mode, s.asked = mode, 0
}

func (s *siem) requests() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.asked
}

// events is what a SIEM makes of the lines: one per number. A number seen twice must be the same
// line, byte for byte, and none may be missing.
func (s *siem) events(t *testing.T) []exportedLine {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []exportedLine
	for _, l := range s.lines {
		last := uint64(len(out))
		switch {
		case l.Kind != "event":
		case l.Sequence == 0 || l.Sequence > last+1:
			t.Fatalf("number %d came after %d", l.Sequence, last)
		case l.Sequence <= last:
			if old := out[l.Sequence-1]; old.raw != l.raw {
				t.Fatalf("number %d came back different:\n%s\n%s", l.Sequence, old.raw, l.raw)
			}
		case last > 0 && l.PreviousHash != out[last-1].Hash:
			t.Fatalf("number %d does not follow the one before:\n%s\n%s", l.Sequence, out[last-1].raw, l.raw)
		default:
			out = append(out, l)
		}
	}
	return out
}

func (s *siem) has(t *testing.T, resource string) bool {
	t.Helper()
	return slices.ContainsFunc(s.events(t), func(l exportedLine) bool { return l.ResourceID == resource })
}

type exportFlow struct {
	db        *sql.DB
	root, bin string
	p         *testPKI
	env       []string
	siem      *siem
	emitter   *http.Client
}

func resetExport(t *testing.T, db *sql.DB) {
	t.Helper()
	truncateAuditEvents(t, db)
	if _, err := db.Exec(`DO $$ BEGIN IF to_regclass('public.audit_export_cursor') IS NOT NULL THEN DELETE FROM audit_export_cursor; END IF; END $$`); err != nil {
		t.Fatal(err)
	}
}

func newExportFlow(t *testing.T, name string) *exportFlow {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set — skipping PostgreSQL-backed integration test (see /NOTES_SANDBOX.md)")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	resetExport(t, db)
	t.Cleanup(func() { resetExport(t, db) })
	f := &exportFlow{db: db, root: repoRoot(t), p: newTestPKI(t)}
	f.bin = buildBinary(t, f.root, "./services/recording-audit/audit-service/cmd/audit-service", name)
	f.emitter = f.p.clientAs(t, mtls.SessionBroker)
	// The receiver has an authority of its own, that also signed the certificate shown to it.
	outside := newTestPKI(t)
	f.siem = newSIEM(t, outside)
	f.env = append([]string{"DATABASE_URL=" + dsn, "AUDIT_CHAIN_KEY_HEX=" + testKMSKeyHex(t), "AUDIT_ANCHOR_FILE=" + filepath.Join(t.TempDir(), "anchors.jsonl")}, exportEnv(f.siem, outside)...)
	return f
}

func exportEnv(s *siem, outside *testPKI) []string {
	return []string{"AUDIT_EXPORT_URL=" + s.URL + exportSecretPath, "AUDIT_EXPORT_NAME=siem", "AUDIT_EXPORT_CA_FILE=" + pki.CAFile(outside.dir),
		"AUDIT_EXPORT_CERT_FILE=" + pki.CertFile(outside.dir, mtls.AuditService), "AUDIT_EXPORT_KEY_FILE=" + pki.KeyFile(outside.dir, mtls.AuditService)}
}

func (f *exportFlow) start(t *testing.T, more ...string) *mtlsProc {
	t.Helper()
	svc := startMTLSService(t, f.root, f.bin, "19481", f.p, mtls.AuditService, append(slices.Clone(f.env), more...)...)
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("audit-service said:\n%s", svc.out.String())
		}
	})
	return svc
}

func (f *exportFlow) kill(svc *mtlsProc) {
	_ = svc.cmd.Process.Kill()
	_ = svc.cmd.Wait()
}

func (f *exportFlow) emit(t *testing.T, svc *mtlsProc, names ...string) {
	t.Helper()
	for _, name := range names {
		if status, raw := mustCall(t, f.emitter, http.MethodPost, svc.baseURL+"/audit/v1/emit-event",
			map[string]any{"actor_id": "user_a", "action": "session.connect", "resource_type": "session", "resource_id": name, "success": true}); status != http.StatusOK {
			t.Fatalf("emit: %d %s\n%s", status, raw, svc.out.String())
		}
	}
}

// aboutExport lists what the export wrote about itself.
func (f *exportFlow) aboutExport(t *testing.T) string {
	t.Helper()
	var s sql.NullString
	if err := f.db.QueryRow(`SELECT string_agg(substr(action, 14) || COALESCE(' ' || (details->>'reason'), ''), ',' ORDER BY seq) FROM audit_events WHERE resource_type = 'audit_export'`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s.String
}

func answer(status int) siemMode {
	return func(w http.ResponseWriter, _ []byte) (bool, bool) { w.WriteHeader(status); return false, true }
}

func hangUp(w http.ResponseWriter) {
	if c, _, err := w.(http.Hijacker).Hijack(); err == nil {
		_ = c.Close()
	}
}

func TestPostgresFlow_AuditExport_NoReceiverFailureLosesALine(t *testing.T) {
	f := newExportFlow(t, "audit-service-227-outages")
	var logs strings.Builder
	for i, c := range []struct {
		name string
		mode siemMode
		more string // an authority that did not sign the receiver
		want string // in the log
	}{
		{name: "401", mode: answer(401), want: "the receiver answered 401"},
		{name: "500", mode: answer(500), want: "the receiver answered 500"},
		{name: "a redirection", mode: func(w http.ResponseWriter, _ []byte) (bool, bool) {
			w.Header().Set("Location", "http://127.0.0.1:1/")
			w.WriteHeader(http.StatusTemporaryRedirect)
			return false, true
		}, want: "the receiver answered 307"},
		{name: "an answer lost after writing", mode: func(w http.ResponseWriter, body []byte) (bool, bool) {
			f.siem.keep(body)
			hangUp(w)
			return false, true
		}, want: "EOF"},
		{name: "an unknown authority", more: "AUDIT_EXPORT_CA_FILE=" + pki.CAFile(f.p.dir), want: "certificate"},
		{name: "nothing listening", more: "AUDIT_EXPORT_URL=https://127.0.0.1:1" + exportSecretPath, want: "connection refused"},
		// Takes the request and never answers: given up after 30 s, and the heartbeat of the same
		// pass 30 s later. The failure is written at the end of the pass.
		{name: "a frozen receiver", mode: func(http.ResponseWriter, []byte) (bool, bool) { time.Sleep(33 * time.Second); return false, true }, want: "deadline exceeded"},
	} {
		f.siem.behave(c.mode)
		var more []string
		if c.more != "" {
			more = []string{c.more}
		}
		svc := f.start(t, more...)
		last := fmt.Sprintf("session_%d_b", i)
		// The receiver's failure is not the emitter's: the event is accepted meanwhile.
		f.emit(t, svc, fmt.Sprintf("session_%d_a", i), last)
		waitUntil(t, 75*time.Second, c.name+" in the log", func() bool { return strings.Contains(svc.out.String(), c.want) })
		if f.siem.behave(nil); c.more != "" {
			logs.WriteString(svc.out.String())
			f.kill(svc)
			svc = f.start(t)
		}
		waitUntil(t, 20*time.Second, "the events after "+c.name, func() bool { return f.siem.has(t, last) })
		logs.WriteString(svc.out.String())
		f.kill(svc)
	}

	// 413: the batch is cut until it passes.
	f.siem.behave(func(w http.ResponseWriter, body []byte) (bool, bool) {
		if bytes.Count(body, []byte("\n")) > 3 {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return false, true
		}
		return true, false
	})
	svc := f.start(t)
	for i := range 20 {
		f.emit(t, svc, fmt.Sprintf("many_%d", i))
	}
	waitUntil(t, 20*time.Second, "the events in small batches", func() bool { return f.siem.has(t, "many_19") })

	// What someone typed as a login name does not leave.
	if status, raw := mustCall(t, f.p.clientAs(t, mtls.Authentication), http.MethodPost, svc.baseURL+"/audit/v1/emit-event",
		map[string]any{"actor_id": "", "action": "auth.login_refused", "resource_type": "login", "resource_id": "hunter2-typed-as-a-name", "success": false}); status != http.StatusOK {
		t.Fatalf("%d %s", status, raw)
	}
	waitUntil(t, 10*time.Second, "the refused login", func() bool {
		events := f.siem.events(t)
		return events[len(events)-1].Action == "auth.login_refused"
	})
	for _, l := range f.siem.events(t) {
		if strings.Contains(l.raw, "hunter2") {
			t.Errorf("exported: %s", l.raw)
		}
	}

	var inChain int
	if err := f.db.QueryRow(`SELECT count(*) FROM audit_events`).Scan(&inChain); err != nil || inChain != len(f.siem.events(t)) {
		t.Fatalf("%d events in the chain, %d received (%v)", inChain, len(f.siem.events(t)), err)
	}
	logs.WriteString(svc.out.String())
	if strings.Contains(logs.String(), "the-secret-of-the-url") || !strings.Contains(logs.String(), "exported to "+f.siem.URL+" as series siem") {
		t.Fatalf("the log:\n%s", logs.String())
	}
	// Opened, sent to another address for one start, and back.
	if got := f.aboutExport(t); got != "started,started,started" {
		t.Fatalf("the chain says %q", got)
	}

	// Without a configuration: said once.
	f.kill(svc)
	off := []string{"AUDIT_EXPORT_URL=", "AUDIT_EXPORT_NAME=", "AUDIT_EXPORT_CA_FILE=", "AUDIT_EXPORT_CERT_FILE=", "AUDIT_EXPORT_KEY_FILE="}
	for range 2 {
		svc = f.start(t, off...)
		if !strings.Contains(svc.out.String(), "not exported to a SIEM") {
			t.Fatalf("%s", svc.out.String())
		}
		f.kill(svc)
	}
	if got := f.aboutExport(t); got != "started,started,started,stopped" {
		t.Fatalf("the chain says %q", got)
	}

	// Half of a configuration does not start.
	env := append(append(f.p.env(mtls.AuditService), f.env...), "PORT=19482")
	for _, broken := range []string{"AUDIT_EXPORT_NAME=", "AUDIT_EXPORT_KEY_FILE=", "DATABASE_URL="} {
		out := runUntilExit(t, f.root, f.bin, append(slices.Clone(env), broken)...)
		if !strings.Contains(out, "audit-service: export: ") || strings.Contains(out, "the-secret-of-the-url") {
			t.Fatalf("%s: %s", broken, out)
		}
	}
}

// A killed service can leave PostgreSQL still committing the cursor it had just moved. The next one
// waits for it: from the cursor of before, every one of its own moves would be refused.
func TestPostgresFlow_AuditExport_ARestartWaitsForTheCursorBeingWritten(t *testing.T) {
	f := newExportFlow(t, "audit-service-227-cursor")
	type cursor struct {
		sequence, version int64
		id                string
		hash              []byte
	}
	at := func(resource string) (c cursor) {
		waitUntil(t, 10*time.Second, "the cursor on "+resource, func() bool {
			err := f.db.QueryRow(`SELECT c.sequence, c.event_hash_version, c.event_id, c.event_hash
				FROM audit_export_cursor c JOIN audit_events e ON e.id = c.event_id WHERE e.resource_id = $1`, resource).Scan(&c.sequence, &c.version, &c.id, &c.hash)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				t.Fatal(err)
			}
			return err == nil
		})
		return c
	}
	const move = `UPDATE audit_export_cursor SET sequence = $1, event_hash_version = $2, event_id = $3, event_hash = $4`
	svc := f.start(t)
	f.emit(t, svc, "s_1")
	before := at("s_1")
	f.emit(t, svc, "s_2")
	after := at("s_2")
	f.kill(svc)

	if _, err := f.db.Exec(move, before.sequence, before.version, before.id, before.hash); err != nil {
		t.Fatal(err)
	}
	tx, err := f.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(move, after.sequence, after.version, after.id, after.hash); err != nil {
		t.Fatal(err)
	}
	committed := make(chan error, 1)
	time.AfterFunc(2*time.Second, func() { committed <- tx.Commit() })
	svc = f.start(t)
	if err := <-committed; err != nil {
		t.Fatal(err)
	}
	f.emit(t, svc, "s_3")
	at("s_3")
	if strings.Contains(svc.out.String(), "the export stopped") {
		t.Fatalf("%s", svc.out.String())
	}
}

func TestPostgresFlow_AuditExport_AKillAtAnyStepLosesNothing(t *testing.T) {
	f := newExportFlow(t, "audit-service-227-kill")
	type step struct {
		name string
		mode func(kill func()) siemMode
	}
	steps := []step{
		{"before the receiver writes", func(kill func()) siemMode {
			return func(http.ResponseWriter, []byte) (bool, bool) { kill(); return false, true }
		}},
		{"after it wrote, before it answers", func(kill func()) siemMode {
			return func(_ http.ResponseWriter, body []byte) (bool, bool) {
				f.siem.keep(body)
				kill()
				return false, true
			}
		}},
	}
	// Around the cursor's own write: some of these fall before it, some after.
	for _, d := range []time.Duration{0, 200 * time.Microsecond, 500 * time.Microsecond, time.Millisecond, 2 * time.Millisecond, 4 * time.Millisecond, 8 * time.Millisecond} {
		steps = append(steps, step{d.String() + " after it answered", func(kill func()) siemMode {
			return func(w http.ResponseWriter, body []byte) (bool, bool) {
				f.siem.keep(body)
				w.WriteHeader(http.StatusNoContent)
				w.(http.Flusher).Flush()
				time.Sleep(d)
				kill()
				return false, true
			}
		}})
	}
	for i, s := range steps {
		a, b, c := fmt.Sprintf("s_%d_a", i), fmt.Sprintf("s_%d_b", i), fmt.Sprintf("s_%d_c", i)
		f.siem.behave(answer(http.StatusServiceUnavailable))
		svc := f.start(t)
		f.emit(t, svc, a, b)
		dead := make(chan struct{})
		var once sync.Once
		mode := s.mode(func() { once.Do(func() { _ = svc.cmd.Process.Kill(); close(dead) }) })
		f.siem.behave(func(w http.ResponseWriter, body []byte) (bool, bool) {
			if !bytes.Contains(body, []byte(b)) {
				return true, false
			}
			return mode(w, body)
		})
		select {
		case <-dead:
		case <-time.After(20 * time.Second):
			t.Fatalf("%s: never sent\n%s", s.name, svc.out.String())
		}
		_ = svc.cmd.Wait()
		f.siem.behave(nil)
		svc = f.start(t)
		f.emit(t, svc, c)
		waitUntil(t, 20*time.Second, "the events after a kill "+s.name, func() bool { return f.siem.has(t, c) })
		if !f.siem.has(t, a) || !f.siem.has(t, b) {
			t.Fatalf("%s: lost", s.name)
		}
		f.kill(svc)
	}
	again := -len(f.siem.events(t))
	for _, l := range f.siem.lines {
		if l.Kind == "event" {
			again++
		}
	}
	if again == 0 {
		t.Fatal("nothing was ever sent twice: no kill fell between the receiver's write and the cursor's")
	}
	t.Logf("%d kills, %d lines received again, each the same", len(steps), again)
}

func TestPostgresFlow_AuditExport_StopsAtWhatWasRewrittenInTheDatabase(t *testing.T) {
	f := newExportFlow(t, "audit-service-227-tamper")
	for name, tamper := range map[string]string{
		"changed": `UPDATE audit_events SET actor_id = 'someone_else' WHERE resource_id = 's_2'`,
		"removed": `DELETE FROM audit_events WHERE resource_id = 's_2'`,
		// Linked to the event before it, but without the key.
		"inserted": `INSERT INTO audit_events (id, ts, actor_id, action, resource_type, resource_id, details, success, prev_hash, hash, hash_version, emitter, chain_key_id)
			SELECT 'evt_forged', ts, 'someone_else', action, resource_type, 's_4', details, success, hash, sha256(hash), hash_version, emitter, chain_key_id FROM audit_events WHERE resource_id = 's_3'`,
	} {
		resetExport(t, f.db)
		f.siem.mu.Lock()
		f.siem.lines = nil
		f.siem.mu.Unlock()
		f.siem.behave(answer(http.StatusServiceUnavailable))
		svc := f.start(t)
		f.emit(t, svc, "s_0", "s_1", "s_2", "s_3")
		f.kill(svc)
		if _, err := f.db.Exec(tamper); err != nil {
			t.Fatal(err)
		}
		f.siem.behave(nil)
		svc = f.start(t)
		waitUntil(t, 10*time.Second, "the stop, "+name, func() bool { return strings.HasSuffix(f.aboutExport(t), "failing chain_mismatch") })
		last := map[string]string{"changed": "s_1", "removed": "s_1", "inserted": "s_3"}[name]
		if events := f.siem.events(t); events[len(events)-1].ResourceID != last {
			t.Fatalf("%s: the last to leave is %s, want %s", name, events[len(events)-1].raw, last)
		}
		// Written once the stop is in the database, so a moment after it can be read there.
		waitUntil(t, 5*time.Second, "the stop in the log, "+name, func() bool { return strings.Contains(svc.out.String(), "the export stopped") })
		f.emit(t, svc, "s_5") // the emitters are not stopped by it
		f.kill(svc)
	}
}

func TestPostgresFlow_AuditExport_NoMonthLeavesBeforeItIsDelivered(t *testing.T) {
	c := newArchivedChain(t, "audit-service-227-archives")
	resetCursor := func() {
		if _, err := c.db.Exec(`DELETE FROM audit_export_cursor`); err != nil {
			t.Fatal(err)
		}
	}
	resetCursor()
	t.Cleanup(resetCursor)
	outside := newTestPKI(t)
	s := newSIEM(t, outside)
	token := writeToken(t, "the-token-of-the-audit-service", 0o600)
	env := append(append(slices.Clone(c.base), exportEnv(s, outside)...), "AUDIT_EXPORT_START=oldest", "AUDIT_EXPORT_TOKEN_FILE="+token)

	s.behave(answer(http.StatusServiceUnavailable))
	audit := startService(t, c.root, c.bin, "19466", env...)
	waitUntil(t, 10*time.Second, "the refusal to archive", func() bool { return strings.Contains(audit.out.String(), "not yet delivered to the export") })
	waitUntil(t, 10*time.Second, "an attempt", func() bool { return s.requests() > 0 })
	if n := c.old(t); n != 5 {
		t.Fatalf("%d events of 2025 left, want 5", n)
	}
	s.behave(nil)
	waitUntil(t, 20*time.Second, "the delivery", func() bool { return s.has(t, "s_evt_feb_2") })
	stopService(t, audit)
	out := audit.out.String()

	audit = startService(t, c.root, c.bin, "19466", env...)
	waitUntil(t, 10*time.Second, "both months archived", func() bool { return c.old(t) == 0 })
	emitSessions(t, audit, "session_after")
	waitUntil(t, 10*time.Second, "the export to go on", func() bool { return s.has(t, "session_after") })
	if events := s.events(t); events[0].ID != "evt_jan_1" {
		t.Fatalf("the first is %s", events[0].raw)
	}
	if out += audit.out.String(); strings.Contains(out, "the-token-of") || strings.Contains(out, "the-secret-of-the-url") {
		t.Fatalf("a secret in the log:\n%s", out)
	}
	resp, err := http.Get(audit.baseURL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	for _, name := range []string{"pending_events", "lag_seconds", "failing"} {
		if !strings.Contains(string(b), "openbastion_audit_export_"+name+`{service="audit-service"} 0`) {
			t.Errorf("no %s at 0 in the metrics (%d):\n%s", name, resp.StatusCode, b)
		}
	}
}
