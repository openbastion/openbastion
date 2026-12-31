package integration_test

// ADR-0248 on a real Audit Service under mutual TLS and a real PostgreSQL: a line does not re-read
// the whole chain any more, nor does replay, and an old event altered in the database still stops both.

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
)

func TestPostgresFlow_AnAlteredAuditChainStopsTheRecordingAndSaysSo(t *testing.T) {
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

	var mu sync.Mutex
	var pushed []string
	webhook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var m struct{ Event string }
		_ = json.Unmarshal(body, &m)
		mu.Lock()
		pushed = append(pushed, m.Event)
		mu.Unlock()
	}))
	t.Cleanup(webhook.Close)

	root, p := repoRoot(t), newTestPKI(t)
	bin := buildBinary(t, root, "./services/recording-audit/audit-service/cmd/audit-service", "audit-service-248")
	if out := runUntilExit(t, root, bin, "PORT=20901", "INTERNAL_TLS=disabled", "AUDIT_FULL_CHECK_SECONDS=59"); !strings.Contains(out, "AUDIT_FULL_CHECK_SECONDS") {
		t.Fatalf("a delay out of bounds does not stop the service:\n%s", out)
	}
	start := func() *mtlsProc {
		return startMTLSService(t, root, bin, "20902", p, mtls.AuditService, "DATABASE_URL="+dsn,
			"AUDIT_CHAIN_KEY_HEX="+strings.Repeat("5a", 32), "AUDIT_ANCHOR_FILE="+filepath.Join(filepath.Dir(bin), "anchors.jsonl"),
			"AUDIT_ANCHOR_INTERVAL_SECONDS=1", "ALERT_NOTIFY_URL="+webhook.URL, "ALERT_NOTIFY_SECRET="+alertPushSecret)
	}
	audit := start()
	lines := 0
	record := func() int {
		t.Helper()
		lines++
		status, _ := mustCall(t, p.clientAs(t, mtls.CommandRecorder), http.MethodPost, audit.baseURL+"/audit/v1/recording-checkpoints", map[string]any{
			"version": 1, "recording_kind": "command", "operation_id": fmt.Sprintf("00000000-0000-4000-8000-%012d", lines),
			"session_id": "session_watched", "last_sequence": lines, "head_mac": strings.Repeat("ab", 32)})
		return status
	}
	// replay is the Command Recorder about to serve the recording up to its line n.
	replay := func(n int) int {
		t.Helper()
		status, _ := mustCall(t, p.clientAs(t, mtls.CommandRecorder), http.MethodPost, audit.baseURL+"/audit/v1/recording-checkpoints/verify", map[string]any{
			"recording_kind": "command", "session_id": "session_watched", "last_sequence": n, "head_mac": strings.Repeat("ab", 32)})
		return status
	}
	wait := func(what string, status int) {
		t.Helper()
		waitUntil(t, 20*time.Second, what, func() bool { return record() == status })
	}
	wait("the first lines", http.StatusOK)
	for range 3 {
		if got := record(); got != http.StatusOK {
			t.Fatalf("a line on a sound chain: %d", got)
		}
	}
	if whole, short := replay(lines), replay(lines-1); whole != http.StatusOK || short != http.StatusConflict {
		t.Errorf("replay: %d, and %d for a shortened recording; want 200 and 409", whole, short)
	}
	time.Sleep(1500 * time.Millisecond) // an anchor names the head: the service starts from it

	// An event before the anchor. Only a full check sees it: the first one runs at the start.
	alter := func(success bool) {
		t.Helper()
		if _, err := db.Exec(`UPDATE audit_events SET success = $1 WHERE seq = (SELECT min(seq) FROM audit_events)`, success); err != nil {
			t.Fatal(err)
		}
	}
	alter(false)
	_ = audit.cmd.Process.Kill()
	_ = audit.cmd.Wait()
	audit = start()
	wait("the recording to stop", http.StatusServiceUnavailable)
	if status, _ := mustCall(t, p.clientAs(t, mtls.SessionBroker), http.MethodPost, audit.baseURL+"/audit/v1/emit-event",
		map[string]any{"action": "session.terminate", "resource_type": "session", "resource_id": "session_watched", "success": true}); status != http.StatusOK {
		t.Errorf("an ordinary event: %d, want it written: only the recording stops", status)
	}
	time.Sleep(12 * time.Second) // the check is tried again every 10 s: still one alert
	if got := record(); got != http.StatusServiceUnavailable {
		t.Errorf("a line on an altered chain: %d", got)
	}
	if got := replay(lines); got != http.StatusServiceUnavailable {
		t.Errorf("replay on an altered chain: %d", got)
	}
	mu.Lock()
	if len(pushed) != 1 || pushed[0] != "audit.chain_unverified" {
		t.Errorf("alerts: %v, want audit.chain_unverified once", pushed)
	}
	mu.Unlock()

	alter(true)
	wait("the recording to resume without a restart", http.StatusOK)
	if whole, short := replay(lines), replay(lines-1); whole != http.StatusOK || short != http.StatusConflict {
		t.Errorf("replay once it resumed: %d, and %d for a shortened recording; want 200 and 409", whole, short)
	}
}
