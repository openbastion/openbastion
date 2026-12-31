package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
)

// ADR-0247 (a), on two real Audit Services over mutual TLS and PostgreSQL: an event whose answer was
// lost is sent again, to the process that took it, to the one that follows it, or to both at once, and
// is one event of a chain that still verifies.
func TestPostgresFlow_AnAuditEventSentAgainIsWrittenOnce(t *testing.T) {
	dsn, db := ownDatabase(t, "resent_event")
	root, p := repoRoot(t), newTestPKI(t)
	bin := buildBinary(t, root, "./services/recording-audit/audit-service/cmd/audit-service", "audit-service-247")
	key, dir := testKMSKeyHex(t), t.TempDir()
	start := func(port string) *mtlsProc {
		return startMTLSService(t, root, bin, port, p, mtls.AuditService, "DATABASE_URL="+dsn, "AUDIT_CHAIN_KEY_HEX="+key, "AUDIT_ANCHOR_FILE="+dir+"/anchors-"+port)
	}
	first, second := start("19981"), start("19982")
	proxy, other := p.clientAs(t, mtls.SSHProxy), p.clientAs(t, mtls.DatabaseProxy)

	resp, err := proxy.Get(first.baseURL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Openbastion-Request-Ids") != "1" {
		t.Fatalf("/healthz: %d %q", resp.StatusCode, resp.Header.Get("Openbastion-Request-Ids"))
	}
	event := func(request int, session string) map[string]any {
		return map[string]any{"request_id": fmt.Sprintf("%032x", request), "actor_id": "u_1", "action": "session.sftp_transfer_started",
			"resource_type": "session", "resource_id": session, "details": map[string]string{"transfer_id": "t"}, "success": true}
	}
	send := func(client *http.Client, to *mtlsProc, body map[string]any, want int) string {
		t.Helper()
		status, raw := mustCall(t, client, http.MethodPost, to.baseURL+"/audit/v1/emit-event", body)
		if status != want {
			t.Errorf("%d %s, want %d", status, raw, want)
		}
		var answer struct {
			EventID string `json:"event_id"`
		}
		_ = json.Unmarshal([]byte(raw), &answer)
		return answer.EventID
	}
	written := func(session string) (n int) {
		t.Helper()
		if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE resource_id = $1`, session).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return
	}

	id := send(proxy, first, event(1, "s_one"), http.StatusOK)
	if again := send(proxy, second, event(1, "s_one"), http.StatusOK); id == "" || again != id {
		t.Errorf("on the other process: %q, first %q", again, id)
	}
	stopService(t, first.runningService)
	first = start("19981")
	if again := send(proxy, first, event(1, "s_one"), http.StatusOK); again != id || written("s_one") != 1 {
		t.Errorf("after a restart: %q, first %q, %d events", again, id, written("s_one"))
	}
	send(proxy, first, event(1, "s_forged"), http.StatusConflict)
	if theirs := send(other, first, event(1, "s_one"), http.StatusOK); theirs == id || written("s_forged") != 0 || written("s_one") != 2 {
		t.Errorf("another emitter was given %q, the proxy's is %q", theirs, id)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			raw, _ := json.Marshal(event(2, "s_many"))
			resp, err := postCtx(ctx, proxy, []*mtlsProc{first, second}[i%2].baseURL+"/audit/v1/emit-event", raw)
			if err != nil || resp != http.StatusOK {
				t.Errorf("at once: %d %v", resp, err)
			}
		}()
	}
	wg.Wait()
	if n := written("s_many"); n != 1 {
		t.Errorf("sixteen at once: %d events", n)
	}
	for _, service := range []*mtlsProc{first, second} {
		if status, raw := mustCall(t, p.clientAs(t, mtls.AdminCLI), http.MethodGet, service.baseURL+"/audit/v1/verify-chain", nil); status != http.StatusOK {
			t.Errorf("verify-chain: %d %s", status, raw)
		}
	}
}

func postCtx(ctx context.Context, client *http.Client, url string, body []byte) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	return resp.StatusCode, resp.Body.Close()
}
