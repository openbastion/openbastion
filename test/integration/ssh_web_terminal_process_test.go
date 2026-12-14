package integration_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// This is the process-boundary counterpart to the focused mTLS tests in the
// Gateway dialer and SSH Proxy packages. It starts the compiled SSH Proxy and
// a real SSH target, with only Vault and Audit represented by HTTP test peers;
// no database or Command Recorder is needed for this transport test.
func TestSSHWebTerminal_RealProxyProcessToRealTarget(t *testing.T) {
	root := repoRoot(t)
	proxyBin := buildBinary(t, root, "./services/proxy/ssh-proxy/cmd/ssh-proxy", "ssh-proxy-web-terminal")
	const password, scope = "web-terminal-target-secret", "web-terminal-scope"
	targetAddr := startFakeTargetSSHServer(t, password)

	vault := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/vault/v1/fetch-credential" {
			http.NotFound(w, r)
			return
		}
		var request struct {
			ScopeToken     string `json:"scope_token"`
			CallingProxyID string `json:"calling_proxy_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.ScopeToken != scope || request.CallingProxyID != "ssh-proxy" {
			http.Error(w, "invalid test Vault request", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"credential_type": "password", "credential_material": []byte(password), "target_host": targetAddr, "host_key": targetHostKey, "target_user": "root"})
	}))
	defer vault.Close()
	audit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/audit/v1/emit-event" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"event_id":"ssh-web-terminal-it"}`))
	}))
	defer audit.Close()

	proxy := startServiceWithExtraPort(t, root, proxyBin, "19885", "19886",
		"VAULT_URL="+vault.URL,
		"AUDIT_URL="+audit.URL,
		"PROXY_SERVICE_ID=ssh-proxy",
		"RECORDING_POLICY=best-effort",
	)

	// Simulate the Session Broker's one-use EstablishSession response.
	establish := postJSONBody(t, proxy.baseURL+"/internal/v1/establish-session", map[string]any{
		"session_id": "ssh-web-terminal-it", "target_host": targetAddr, "protocol": "ssh", "target_user": "root",
		"vault_scope_token": scope, "ttl_seconds": 60,
	})
	if establish.StatusCode != http.StatusOK {
		t.Fatalf("establish-session status=%d body=%s", establish.StatusCode, establish.Body)
	}
	var ticketResponse struct {
		ProxyEndpoint string `json:"proxy_endpoint"`
		Ticket        string `json:"connection_ticket"`
	}
	if err := json.Unmarshal([]byte(establish.Body), &ticketResponse); err != nil || ticketResponse.Ticket == "" {
		t.Fatalf("invalid establish-session response: %s (%v)", establish.Body, err)
	}

	if ticketResponse.ProxyEndpoint != "127.0.0.1:19886" {
		t.Fatalf("native SSH endpoint=%q, want TCP listener 127.0.0.1:19886", ticketResponse.ProxyEndpoint)
	}
	controlEndpoint := "127.0.0.1:19885"
	if controlEndpoint == ticketResponse.ProxyEndpoint {
		t.Fatal("test must keep the private HTTP control endpoint distinct from the native SSH endpoint")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	headers := make(http.Header)
	headers.Set("Authorization", "Bearer "+ticketResponse.Ticket)
	wsURL := "ws://" + controlEndpoint + "/internal/v1/terminal"
	terminal, response, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: headers, Subprotocols: []string{"openbastion.ssh-terminal.v1"}})
	if err != nil {
		t.Fatalf("Gateway-shaped WebSocket attach failed (response=%v): %v", response, err)
	}
	defer terminal.Close(websocket.StatusNormalClosure, "integration test complete")

	typ, ready, err := terminal.Read(ctx)
	if err != nil || typ != websocket.MessageText || !strings.Contains(string(ready), `"type":"ready"`) {
		t.Fatalf("SSH Proxy did not wait for target shell readiness: type=%v ready=%q err=%v", typ, ready, err)
	}
	if err := terminal.Write(ctx, websocket.MessageBinary, []byte("whoami\n")); err != nil {
		t.Fatal(err)
	}
	gotOutput := false
	for !gotOutput {
		typ, data, err := terminal.Read(ctx)
		if err != nil {
			t.Fatalf("reading target output: %v", err)
		}
		if typ == websocket.MessageBinary && strings.Contains(string(data), "echo:whoami") {
			gotOutput = true
		}
	}

	// The same proxy ticket is unusable after the successful attach.
	_ = terminal.Close(websocket.StatusNormalClosure, "ticket replay check")
	replayCtx, replayCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer replayCancel()
	_, replayResponse, replayErr := websocket.Dial(replayCtx, wsURL, &websocket.DialOptions{HTTPHeader: headers, Subprotocols: []string{"openbastion.ssh-terminal.v1"}})
	if replayErr == nil {
		t.Fatal("SSH Proxy accepted a second redemption of the same connection ticket")
	}
	if replayResponse == nil || replayResponse.StatusCode != http.StatusUnauthorized {
		t.Fatalf("ticket replay response=%v err=%v", replayResponse, replayErr)
	}
}

type integrationHTTPResult struct {
	StatusCode int
	Body       string
}

func postJSONBody(t *testing.T, url string, body any) integrationHTTPResult {
	t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Post(url, "application/json", strings.NewReader(string(encoded)))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return integrationHTTPResult{StatusCode: resp.StatusCode, Body: string(raw)}
}
