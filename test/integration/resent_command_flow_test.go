package integration_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
)

// ADR-0245 (a), on the real Command Recorder and Audit Service, over mutual TLS and PostgreSQL: a
// command sent again while the Audit Service is away is one entry of the recording; and both services
// finish the request they are at when they are told to stop.
func TestPostgresFlow_ACommandSentAgainIsRecordedOnce_AndAStopFinishesWhatWasBegun(t *testing.T) {
	dsn, db := ownDatabase(t, "resent")
	root, p := repoRoot(t), newTestPKI(t)
	auditBin := buildBinary(t, root, "./services/recording-audit/audit-service/cmd/audit-service", "audit-service-245")
	recorderBin := buildBinary(t, root, "./services/recording-audit/command-recorder/cmd/command-recorder", "command-recorder-245")
	auditEnv := []string{"DATABASE_URL=" + dsn, "AUDIT_CHAIN_KEY_HEX=" + testKMSKeyHex(t), "AUDIT_ANCHOR_FILE=" + t.TempDir() + "/anchors.jsonl"}
	startAudit := func() *mtlsProc {
		return startMTLSService(t, root, auditBin, "19975", p, mtls.AuditService, auditEnv...)
	}
	audit := startAudit()
	recorder := startMTLSService(t, root, recorderBin, "19976", p, mtls.CommandRecorder, "DATABASE_URL="+dsn, "KMS_KEY_HEX="+testKMSKeyHex(t),
		"AUTHORIZATION_URL=https://127.0.0.1:19977", "AUDIT_URL="+audit.baseURL)

	proxy := p.clientAs(t, mtls.SSHProxy)
	entries, ready := recorder.baseURL+"/recorder/v1/command-entries", recorder.baseURL+"/readyz"
	session := fmt.Sprintf("sess_again_%d", time.Now().UnixNano())
	batch := func(request, command string) map[string]any {
		return map[string]any{"request_id": request, "entries": []map[string]any{{"session_id": session, "ts": "2026-12-31T10:00:00Z", "command": command}}}
	}
	recorded := func() (entries, confirmed, waiting int) {
		t.Helper()
		if err := db.QueryRow(`SELECT (SELECT count(*) FROM session_command_entries WHERE session_id = $1),
			(SELECT count(*) FROM recording_checkpoint_outbox WHERE session_id = $1 AND status = 'delivered'),
			(SELECT count(*) FROM recording_checkpoint_outbox WHERE session_id = $1 AND status = 'pending')`, session).Scan(&entries, &confirmed, &waiting); err != nil {
			t.Fatal(err)
		}
		return
	}
	// says is what /readyz answers, and whether it announces the request ids.
	says := func() string {
		t.Helper()
		resp, err := proxy.Get(ready)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		return fmt.Sprint(resp.StatusCode, " ", resp.Header.Get("Openbastion-Request-Ids"))
	}
	const first, second = "00000000000000000000000000000001", "00000000000000000000000000000002"

	if got := says(); got != "200 1" {
		t.Fatalf("/readyz: %s", got)
	}
	stopService(t, audit.runningService)
	if got := says(); got != "503 1" {
		t.Errorf("/readyz without the Audit Service: %s", got)
	}
	for range 2 {
		if status, raw := mustCall(t, proxy, http.MethodPost, entries, batch(first, "id")); status != http.StatusServiceUnavailable {
			t.Fatalf("without the Audit Service: %d %s", status, raw)
		}
	}
	if n, confirmed, waiting := recorded(); n != 1 || confirmed != 0 || waiting != 1 {
		t.Fatalf("sent twice without the Audit Service: %d entries, %d confirmed, %d waiting", n, confirmed, waiting)
	}
	audit = startAudit()
	for range 2 { // once to be confirmed, once more as if the answer had been lost
		status, raw := mustCall(t, proxy, http.MethodPost, entries, batch(first, "id"))
		var ack struct {
			Last map[string]int64 `json:"last_sequences"`
		}
		if err := json.Unmarshal([]byte(raw), &ack); status != http.StatusAccepted || err != nil || ack.Last[session] != 1 {
			t.Fatalf("with the Audit Service back: %d %s", status, raw)
		}
	}
	if n, confirmed, waiting := recorded(); n != 1 || confirmed != 1 || waiting != 0 {
		t.Fatalf("sent four times: %d entries, %d confirmed, %d waiting", n, confirmed, waiting)
	}

	// What a hostile or broken proxy would try.
	for name, c := range map[string]struct {
		request, command string
		want             int
	}{"another command under the same id": {first, "rm -rf /", 409}, "an id that is none": {"../1", "id", 400}} {
		if status, raw := mustCall(t, proxy, http.MethodPost, entries, batch(c.request, c.command)); status != c.want || strings.Contains(raw, "rm -rf") {
			t.Errorf("%s: %d %s", name, status, raw)
		}
	}

	command, _ := json.Marshal(batch(second, "pwd"))
	event := `{"actor_id":"u1","action":"session.connected","resource_type":"session","resource_id":"` + session + `","success":true}`
	t.Run("the Command Recorder finishes the command it is recording", func(t *testing.T) {
		stopWhileSending(t, recorder, "19976", proxy, entries, string(command), http.StatusAccepted)
		if n, confirmed, waiting := recorded(); n != 2 || confirmed != 2 || waiting != 0 {
			t.Errorf("%d entries, %d confirmed, %d waiting", n, confirmed, waiting)
		}
	})
	t.Run("the Audit Service finishes the event it is writing", func(t *testing.T) {
		stopWhileSending(t, audit, "19975", proxy, audit.baseURL+"/audit/v1/emit-event", event, http.StatusOK)
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE resource_id = $1 AND action = 'session.connected'`, session).Scan(&n); err != nil || n != 1 {
			t.Errorf("%d events, %v", n, err)
		}
	})
}

// stopWhileSending tells a service to stop halfway through a request, then sends the rest: the answer
// must come, no other request may be taken meanwhile, and the process must end by itself, without error.
func stopWhileSending(t *testing.T, proc *mtlsProc, port string, c *http.Client, url, body string, want int) {
	t.Helper()
	r, w := io.Pipe()
	req, err := http.NewRequest(http.MethodPost, url, r)
	if err != nil {
		t.Fatal(err)
	}
	type answer struct {
		status int
		err    error
	}
	answered := make(chan answer, 1)
	go func() {
		resp, err := c.Do(req)
		if err != nil {
			answered <- answer{err: err}
			return
		}
		_ = resp.Body.Close()
		answered <- answer{status: resp.StatusCode}
	}()
	if _, err := io.WriteString(w, body[:len(body)/2]); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond) // the first half reaches the handler
	if err := proc.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 5*time.Second, "the port to close", func() bool {
		conn, err := net.Dial("tcp", "127.0.0.1:"+port)
		if err == nil {
			_ = conn.Close()
		}
		return err != nil
	})
	if !proc.alive() {
		t.Fatal("the service left in the middle of a request")
	}
	if _, err := io.WriteString(w, body[len(body)/2:]); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	if got := <-answered; got.err != nil || got.status != want {
		t.Errorf("the request in progress: %d, %v", got.status, got.err)
	}
	if err := proc.cmd.Wait(); err != nil || !strings.Contains(proc.out.String(), "stopped, every request finished") {
		t.Errorf("the stop: %v\n%s", err, proc.out.String())
	}
}
