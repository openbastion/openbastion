package integration_test

// audit-service verify-export (ADR-0227 §13), the real binary, on the lines a receiver kept from a
// real Audit Service, and a real PostgreSQL read by a role that may read neither the details nor
// anything else.

import (
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
)

func verifyExport(t *testing.T, bin, dsn string, lines []string) (string, error) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "lines.ndjson")
	if err := os.WriteFile(file, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "verify-export", "--file", file)
	cmd.Env = []string{} // no chain key, whatever the test's own environment holds
	if dsn != "" {
		cmd.Env = append(cmd.Env, "DATABASE_URL="+dsn)
	}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestPostgresFlow_VerifyExport_BetraysAPastRewrittenWithTheRealKey(t *testing.T) {
	f := newExportFlow(t, "audit-service-227-verify")
	svc := f.start(t)
	f.emit(t, svc, "s_0", "s_1", "s_2", "s_3")
	waitUntil(t, 10*time.Second, "the events", func() bool { return f.siem.has(t, "s_3") })
	f.kill(svc)
	f.siem.mu.Lock()
	var lines []string
	for _, l := range f.siem.lines {
		lines = append(lines, l.raw)
	}
	f.siem.mu.Unlock()

	// The auditor's role: the columns of the lines, and not the details.
	for _, q := range []string{
		`DO $$ BEGIN IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'it_export_auditor') THEN CREATE ROLE it_export_auditor NOLOGIN; END IF; END $$`,
		`GRANT SELECT (seq, id, ts, actor_id, action, resource_type, resource_id, success, prev_hash, hash, emitter) ON audit_events TO it_export_auditor`,
	} {
		if _, err := f.db.Exec(q); err != nil {
			t.Fatalf("this test needs a database role that may create another: %v", err)
		}
	}
	t.Cleanup(func() {
		for _, q := range []string{`REVOKE ALL ON audit_events FROM it_export_auditor`, `DROP ROLE it_export_auditor`} {
			if _, err := f.db.Exec(q); err != nil {
				t.Error(err)
			}
		}
	})
	u, err := url.Parse(os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("role", "it_export_auditor") // taken when the session starts: CI has no password to log in with
	u.RawQuery = q.Encode()
	auditor := u.String()
	asAuditor, err := sql.Open("postgres", auditor)
	if err != nil {
		t.Fatal(err)
	}
	defer asAuditor.Close()
	if _, err := asAuditor.Exec(`SELECT details FROM audit_events`); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("this role was meant not to read the details: %v", err)
	}

	out, err := verifyExport(t, f.bin, auditor, lines)
	if err != nil || !strings.Contains(out, `linked: export "siem", lines 1 to 5, `) || !strings.Contains(out, "database: 5 lines are what it holds; 0 later event(s)") {
		t.Fatalf("%v\n%s", err, out)
	}
	if out, err = verifyExport(t, f.bin, "", lines); err != nil || !strings.Contains(out, "database: NOT compared") {
		t.Fatalf("%v\n%s", err, out)
	}

	// Whoever holds the host has the key and the anchor file: every event is written again, one of
	// them for someone else, and the chain verifies.
	type row struct {
		id, actor, action, resourceType, resourceID, emitter string
		at                                                   time.Time
		success                                              bool
		details                                              map[string]string
	}
	var events []row
	rows, err := f.db.Query(`SELECT id, ts, COALESCE(actor_id, ''), action, resource_type, resource_id, emitter, success, details FROM audit_events ORDER BY seq`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var r row
		var details []byte
		if err := rows.Scan(&r.id, &r.at, &r.actor, &r.action, &r.resourceType, &r.resourceID, &r.emitter, &r.success, &details); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(details, &r.details); err != nil {
			t.Fatal(err)
		}
		events = append(events, r)
	}
	if err := rows.Err(); err != nil || len(events) != 5 {
		t.Fatalf("%d events, %v", len(events), err)
	}
	var key []byte
	for _, e := range f.env {
		if v, ok := strings.CutPrefix(e, "AUDIT_CHAIN_KEY_HEX="); ok {
			if key, err = hex.DecodeString(v); err != nil {
				t.Fatal(err)
			}
		}
	}
	truncateAuditEvents(t, f.db)
	var prev []byte
	for _, r := range events {
		if r.resourceID == "s_1" {
			r.actor = "someone_else"
		}
		prev = insertAuditV4Event(t, f.db, key, prev, r.id, r.at, r.actor, r.action, r.resourceType, r.resourceID, r.emitter, r.details, r.success)
	}
	svc = f.start(t, "AUDIT_ANCHOR_FILE="+filepath.Join(t.TempDir(), "new-anchors.jsonl"), "AUDIT_EXPORT_URL=", "AUDIT_EXPORT_NAME=", "AUDIT_EXPORT_CA_FILE=", "AUDIT_EXPORT_CERT_FILE=", "AUDIT_EXPORT_KEY_FILE=")
	if status, raw := mustCall(t, f.p.clientAs(t, mtls.AdminCLI), http.MethodGet, svc.baseURL+"/audit/v1/verify-chain", nil); status != http.StatusOK {
		t.Fatalf("this is meant to be invisible here: %d %s", status, raw)
	}
	f.kill(svc)
	out, err = verifyExport(t, f.bin, auditor, lines)
	if err == nil || !strings.Contains(out, "is not what the database holds") || strings.Contains(out, "linked:") {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Logf("%s", out)
}
