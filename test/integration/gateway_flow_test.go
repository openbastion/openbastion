// This file proves the complete public journey through the API Gateway —
// the single entry point a real CLI or Admin UI would use — across SEVEN
// real, independently running processes: Authentication, Authorization,
// Session Broker, Password Vault, Audit Service, ssh-proxy, and the API
// Gateway itself. Login and CreateSession go through the Gateway's
// identity injection (proven at the unit level in api-gateway's own
// tests); this test additionally proves it holds across a real network
// hop to a real Session Broker, not just against a fake one.
package integration_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/crypto/ssh"
)

func authCreateUser(t *testing.T, baseURL, username, displayName, password string, roles []string) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{
		"username": username, "displayName": displayName, "password": password, "roles": roles,
	})
	resp, err := http.Post(baseURL+"/auth/v1/users", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("create-user: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create-user: status %d", resp.StatusCode)
	}
}

func gatewayLogin(t *testing.T, baseURL, username, password string) (token string, status int) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"username": username, "password": password})
	resp, err := http.Post(baseURL+"/auth/login", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("gateway login: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", resp.StatusCode
	}
	var out struct {
		AccessToken string `json:"accessToken"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode login response: %v", err)
	}
	return out.AccessToken, resp.StatusCode
}

func gatewayCreateSession(t *testing.T, baseURL, token string, claimedRequestedBy string, claimedRoles []string, accountID string) (*brokerSession, int) {
	t.Helper()
	// Deliberately claims a different identity than the token actually
	// belongs to — the Gateway's verified identity must win regardless.
	body, _ := json.Marshal(map[string]any{
		"requestedBy": claimedRequestedBy, "actorRoles": claimedRoles,
		"targetAccountId": accountID, "protocol": "ssh",
		"justification": "gateway integration test", "durationMinutes": 60,
	})
	req, _ := http.NewRequest(http.MethodPost, baseURL+"/sessions", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("gateway create-session: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		return nil, resp.StatusCode
	}
	var sess brokerSession
	if err := json.NewDecoder(resp.Body).Decode(&sess); err != nil {
		t.Fatalf("decode session response: %v", err)
	}
	return &sess, resp.StatusCode
}

func gatewayConnect(t *testing.T, baseURL, token, sessionID string) (proxyEndpoint, ticket string, status int) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, baseURL+"/sessions/"+sessionID+"/connect", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("gateway connect: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", resp.StatusCode
	}
	var out struct {
		ProxyEndpoint string `json:"proxyEndpoint"`
		Ticket        string `json:"ticket"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode connect response: %v", err)
	}
	return out.ProxyEndpoint, out.Ticket, resp.StatusCode
}

func TestGatewayFlow_LoginThroughRealSSHConnection_AcrossSevenRealProcesses(t *testing.T) {
	root := repoRoot(t)

	vaultBin := buildBinary(t, root, "./services/vault/password-vault/cmd/password-vault", "password-vault-4")
	auditBin := buildBinary(t, root, "./services/recording-audit/audit-service/cmd/audit-service", "audit-service-4")
	authzBin := buildBinary(t, root, "./services/access/authorization/cmd/authorization", "authorization-3")
	authnBin := buildBinary(t, root, "./services/access/authentication/cmd/authentication", "authentication")
	brokerBin := buildBinary(t, root, "./services/access/session-broker/cmd/session-broker", "session-broker-3")
	sshProxyBin := buildBinary(t, root, "./services/proxy/ssh-proxy/cmd/ssh-proxy", "ssh-proxy-2")
	gatewayBin := buildBinary(t, root, "./services/access/api-gateway/cmd/api-gateway", "api-gateway")

	vault := startService(t, root, vaultBin, "18201", "SKIP_DEMO_SEED=1", "AUTHORIZATION_URL=http://127.0.0.1:18203")
	audit := startService(t, root, auditBin, "18202")
	authz := startService(t, root, authzBin, "18203")
	authn := startService(t, root, authnBin, "18207", "SKIP_DEMO_SEED=1")
	startServiceWithExtraPort(t, root, sshProxyBin, "18205", "18206",
		"VAULT_URL=http://127.0.0.1:18201",
		"AUDIT_URL=http://127.0.0.1:18202",
		"PROXY_SERVICE_ID=ssh-proxy",
		// This test is about authorization and the relay, not recording, and
		// runs no Command Recorder: opt out of the default (required) policy
		// explicitly — without RECORDER_URL the proxy refuses to start.
		"RECORDING_POLICY=best-effort",
	)
	broker := startService(t, root, brokerBin, "18204", "AUTHENTICATION_URL="+authn.baseURL,
		"AUTHORIZATION_URL=http://127.0.0.1:18203",
		"VAULT_URL=http://127.0.0.1:18201",
		"AUDIT_URL=http://127.0.0.1:18202",
		"SSH_PROXY_URL=http://127.0.0.1:18205",
	)
	gateway := startService(t, root, gatewayBin, "18208",
		"AUTHENTICATION_URL=http://127.0.0.1:18207",
		"SESSION_BROKER_URL="+broker.baseURL,
		"WEB_SSH_TERMINAL_ENABLED=true", "WEB_SSH_TERMINAL_STORE=memory", "OPENBASTION_ENV=test",
	)

	const secretValue = "gateway-it-secret-77"
	targetAddr := startFakeTargetSSHServer(t, secretValue)

	const accountID = "acc_gateway_it"
	authzCreatePolicy(t, authz.baseURL, []string{"platform-admin"}, "vault-admin", "vault:account-admin:*", "allow")
	onboardAccountFull(t, vault.baseURL, accountID, "gateway-test-account", "root", targetAddr, secretValue, []string{"vault-admin"})
	authzCreatePolicy(t, authz.baseURL, []string{"platform-admin"}, "dba", "vault:account:"+accountID, "allow")
	authCreateUser(t, authn.baseURL, "real-operator", "Real Operator", "op-password-123", []string{"dba"})

	// -- login, through the Gateway --
	token, status := gatewayLogin(t, gateway.baseURL, "real-operator", "op-password-123")
	if status != http.StatusOK {
		t.Fatalf("gateway login: status %d", status)
	}
	if token == "" {
		t.Fatal("expected a non-empty access token")
	}

	t.Run("wrong password is rejected by the real Authentication Service through the Gateway", func(t *testing.T) {
		if _, status := gatewayLogin(t, gateway.baseURL, "real-operator", "wrong-password"); status != http.StatusUnauthorized {
			t.Fatalf("expected 401 for a wrong password, got %d", status)
		}
	})

	// -- create session, claiming a false identity — must be overridden --
	sess, status := gatewayCreateSession(t, gateway.baseURL, token, "attacker-controlled-id", []string{"admin"}, accountID)
	if status != http.StatusCreated {
		t.Fatalf("gateway create-session: status %d", status)
	}

	proxyEndpoint, ticket, status := gatewayConnect(t, gateway.baseURL, token, sess.ID)
	if status != http.StatusOK {
		t.Fatalf("gateway connect: status %d", status)
	}
	t.Logf("real ProxyControl.EstablishSession, via Gateway -> Broker, returned proxyEndpoint=%q", proxyEndpoint)

	// -- the operator: a real ssh.Client using the ticket obtained --
	// entirely through the Gateway's public API.
	clientConfig := &ssh.ClientConfig{
		User:            "operator",
		Auth:            []ssh.AuthMethod{ssh.Password(ticket)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         5 * time.Second,
	}
	client, err := ssh.Dial("tcp", "127.0.0.1:18206", clientConfig)
	if err != nil {
		t.Fatalf("client dial to ssh-proxy: %v", err)
	}
	defer client.Close()

	session, err := client.NewSession()
	if err != nil {
		t.Fatalf("client session: %v", err)
	}
	defer session.Close()
	if err := session.RequestPty("xterm", 80, 40, ssh.TerminalModes{}); err != nil {
		t.Fatalf("client pty: %v", err)
	}
	stdin, err := session.StdinPipe()
	if err != nil {
		t.Fatalf("client stdin: %v", err)
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		t.Fatalf("client stdout: %v", err)
	}
	if err := session.Shell(); err != nil {
		t.Fatalf("client shell: %v", err)
	}
	if _, err := fmt.Fprintf(stdin, "hello-via-gateway\n"); err != nil {
		t.Fatalf("write command: %v", err)
	}

	reader := bufio.NewReader(stdout)
	deadline := time.Now().Add(5 * time.Second)
	var line string
	for time.Now().Before(deadline) {
		line, err = reader.ReadString('\n')
		if err == nil && strings.Contains(line, "echo:hello-via-gateway") {
			break
		}
	}
	if !strings.Contains(line, "echo:hello-via-gateway") {
		t.Fatalf("expected the command to reach the real target through the full Gateway -> Authentication/Broker -> Vault -> ssh-proxy stack, got %q (err=%v)", line, err)
	}
	client.Close()

	// Exercise the actual browser contract through the public Gateway. This
	// deliberately creates a second session so the native SSH ticket above
	// remains an independent compatibility check.
	webSession, webStatus := gatewayCreateSession(t, gateway.baseURL, token, "forged-user", []string{"admin"}, accountID)
	if webStatus != http.StatusCreated {
		t.Fatalf("create web-terminal session: status %d", webStatus)
	}
	connectBody := bytes.NewBufferString(`{"transport":"web_terminal"}`)
	connectReq, _ := http.NewRequest(http.MethodPost, gateway.baseURL+"/sessions/"+webSession.ID+"/connect", connectBody)
	connectReq.Header.Set("Authorization", "Bearer "+token)
	connectReq.Header.Set("Content-Type", "application/json")
	connectResp, err := http.DefaultClient.Do(connectReq)
	if err != nil {
		t.Fatalf("web-terminal connect: %v", err)
	}
	if connectResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(connectResp.Body)
		connectResp.Body.Close()
		t.Fatalf("web-terminal connect: status=%d body=%s", connectResp.StatusCode, body)
	}
	var attach struct {
		Protocol string `json:"protocol"`
		Attach   string `json:"attach"`
		AttachID string `json:"attachId"`
	}
	connectPayload, err := io.ReadAll(connectResp.Body)
	if err != nil {
		connectResp.Body.Close()
		t.Fatalf("read web-terminal connect response: %v", err)
	}
	if err := json.Unmarshal(connectPayload, &attach); err != nil {
		connectResp.Body.Close()
		t.Fatalf("decode web-terminal connect: %v", err)
	}
	cookies := connectResp.Cookies()
	connectResp.Body.Close()
	if strings.Contains(string(connectPayload), "proxyControlEndpoint") || strings.Contains(string(connectPayload), "ssh-proxy") || strings.Contains(string(connectPayload), "proxy-secret") {
		t.Fatalf("public connect response leaked private proxy metadata: %s", connectPayload)
	}
	if attach.Protocol != "ssh" || attach.AttachID == "" || len(cookies) != 1 || cookies[0].Name != "ob_session_attach" || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode || cookies[0].Path != "/sessions/"+webSession.ID {
		t.Fatalf("unsafe/incomplete browser attach response: attach=%+v cookies=%+v", attach, cookies)
	}
	if strings.Contains(attach.Attach, "ticket") || strings.Contains(attach.Attach, "proxy") {
		t.Fatalf("attach URL leaks internal data: %q", attach.Attach)
	}

	attachTicketReq, _ := http.NewRequest(http.MethodPost, gateway.baseURL+"/sessions/"+webSession.ID+"/attach-ticket", bytes.NewBufferString(`{"attachId":"`+attach.AttachID+`"}`))
	attachTicketReq.Header.Set("Authorization", "Bearer "+token)
	attachTicketReq.AddCookie(cookies[0])
	attachTicketReq.Header.Set("Content-Type", "application/json")
	attachTicketResp, err := http.DefaultClient.Do(attachTicketReq)
	if err != nil {
		t.Fatalf("issue browser attach ticket: %v", err)
	}
	if attachTicketResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(attachTicketResp.Body)
		attachTicketResp.Body.Close()
		t.Fatalf("issue browser attach ticket: status=%d body=%s", attachTicketResp.StatusCode, body)
	}
	var oneShot struct {
		Ticket   string `json:"ticket"`
		AttachID string `json:"attachId"`
	}
	attachTicketPayload, err := io.ReadAll(attachTicketResp.Body)
	if err != nil {
		attachTicketResp.Body.Close()
		t.Fatalf("read attach ticket response: %v", err)
	}
	if err := json.Unmarshal(attachTicketPayload, &oneShot); err != nil {
		attachTicketResp.Body.Close()
		t.Fatalf("decode attach ticket: %v", err)
	}
	attachTicketResp.Body.Close()
	if strings.Contains(string(attachTicketPayload), "proxyControlEndpoint") || strings.Contains(string(attachTicketPayload), "ssh-proxy") || strings.Contains(string(attachTicketPayload), "proxy-secret") {
		t.Fatalf("browser attach ticket response leaked private proxy metadata: %s", attachTicketPayload)
	}
	if len(oneShot.Ticket) < 43 || oneShot.AttachID != attach.AttachID {
		t.Fatalf("invalid one-shot browser ticket response: %+v", oneShot)
	}

	wsCtx, wsCancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer wsCancel()
	wsHeaders := make(http.Header)
	wsHeaders.Set("Cookie", cookies[0].Name+"="+cookies[0].Value)
	wsHeaders.Set("Origin", gateway.baseURL)
	wsURL := "ws://" + strings.TrimPrefix(gateway.baseURL, "http://") + attach.Attach
	noCookieHeaders := make(http.Header)
	noCookieHeaders.Set("Origin", gateway.baseURL)
	_, noCookieResponse, noCookieErr := websocket.Dial(wsCtx, wsURL, &websocket.DialOptions{HTTPHeader: noCookieHeaders, Subprotocols: []string{"openbastion.terminal.v1"}})
	if noCookieErr == nil || noCookieResponse == nil || noCookieResponse.StatusCode != http.StatusUnauthorized {
		t.Fatalf("WebSocket without attach cookie must be rejected (response=%v err=%v)", noCookieResponse, noCookieErr)
	}
	badOriginHeaders := make(http.Header)
	badOriginHeaders.Set("Cookie", cookies[0].Name+"="+cookies[0].Value)
	badOriginHeaders.Set("Origin", "https://attacker.invalid")
	_, badOriginResponse, badOriginErr := websocket.Dial(wsCtx, wsURL, &websocket.DialOptions{HTTPHeader: badOriginHeaders, Subprotocols: []string{"openbastion.terminal.v1"}})
	if badOriginErr == nil || badOriginResponse == nil || badOriginResponse.StatusCode != http.StatusForbidden {
		t.Fatalf("WebSocket with untrusted Origin must be rejected (response=%v err=%v)", badOriginResponse, badOriginErr)
	}
	webTerminal, wsResponse, err := websocket.Dial(wsCtx, wsURL, &websocket.DialOptions{HTTPHeader: wsHeaders, Subprotocols: []string{"openbastion.terminal.v1"}})
	if err != nil {
		t.Fatalf("public Gateway WebSocket attach (response=%v): %v", wsResponse, err)
	}
	defer webTerminal.Close(websocket.StatusNormalClosure, "integration test complete")
	attachMessage, _ := json.Marshal(map[string]string{"type": "attach", "ticket": oneShot.Ticket})
	if err := webTerminal.Write(wsCtx, websocket.MessageText, attachMessage); err != nil {
		t.Fatalf("send browser attach ticket: %v", err)
	}
	msgType, ack, err := webTerminal.Read(wsCtx)
	if err != nil || msgType != websocket.MessageText || !strings.Contains(string(ack), `"type":"attached"`) || strings.Contains(string(ack), oneShot.Ticket) {
		t.Fatalf("invalid browser attach acknowledgement: type=%v ack=%q err=%v", msgType, ack, err)
	}
	if err := webTerminal.Write(wsCtx, websocket.MessageBinary, []byte("hello-from-browser\n")); err != nil {
		t.Fatalf("write browser terminal input: %v", err)
	}
	gotBrowserEcho := false
	for !gotBrowserEcho {
		msgType, data, err := webTerminal.Read(wsCtx)
		if err != nil {
			t.Fatalf("read browser terminal output: %v", err)
		}
		if msgType == websocket.MessageBinary && strings.Contains(string(data), "echo:hello-from-browser") {
			gotBrowserEcho = true
		}
	}
	if strings.Contains(attachTicketResp.Header.Get("Location"), oneShot.Ticket) {
		t.Fatal("browser ticket leaked into redirect URL")
	}
	// The public Gateway consumes the browser attach ticket atomically. A
	// second WebSocket may complete the HTTP upgrade but must never attach.
	replayConn, replayResponse, replayDialErr := websocket.Dial(wsCtx, wsURL, &websocket.DialOptions{HTTPHeader: wsHeaders, Subprotocols: []string{"openbastion.terminal.v1"}})
	if replayDialErr != nil {
		t.Fatalf("replay handshake unexpectedly failed before ticket validation (response=%v): %v", replayResponse, replayDialErr)
	}
	replayWriteErr := replayConn.Write(wsCtx, websocket.MessageText, attachMessage)
	if replayWriteErr != nil {
		if got := websocket.CloseStatus(replayWriteErr); got != websocket.StatusPolicyViolation {
			_ = replayConn.Close(websocket.StatusNormalClosure, "replay test")
			t.Fatalf("replayed attach ticket was not rejected with policy violation: write=%v close=%d", replayWriteErr, got)
		}
	} else {
		_, replayAck, replayReadErr := replayConn.Read(wsCtx)
		if websocket.CloseStatus(replayReadErr) != websocket.StatusPolicyViolation || strings.Contains(string(replayAck), `"type":"attached"`) {
			_ = replayConn.Close(websocket.StatusNormalClosure, "replay test")
			t.Fatalf("Gateway did not reject replayed browser attach ticket: ack=%q readErr=%v close=%d", replayAck, replayReadErr, websocket.CloseStatus(replayReadErr))
		}
	}
	_ = replayConn.Close(websocket.StatusNormalClosure, "replay test")

	// A normal browser-tab close ends only that attachment, not the privileged
	// session. A fresh connect/attach ticket must be able to open a new pane.
	_ = webTerminal.Close(websocket.StatusNormalClosure, "browser tab closed")
	if state, _ := gatewayGetSession(t, gateway.baseURL, token, webSession.ID)["status"].(string); state != "active" {
		t.Fatalf("closing the browser terminal changed session status to %q", state)
	}
	reconnectReq, _ := http.NewRequest(http.MethodPost, gateway.baseURL+"/sessions/"+webSession.ID+"/connect", bytes.NewBufferString(`{"transport":"web_terminal"}`))
	reconnectReq.Header.Set("Authorization", "Bearer "+token)
	reconnectReq.Header.Set("Content-Type", "application/json")
	reconnectResp, err := http.DefaultClient.Do(reconnectReq)
	if err != nil {
		t.Fatalf("reconnect browser terminal: %v", err)
	}
	if reconnectResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(reconnectResp.Body)
		reconnectResp.Body.Close()
		t.Fatalf("reconnect browser terminal: %d %s", reconnectResp.StatusCode, body)
	}
	var reconnectAttach struct {
		Attach   string `json:"attach"`
		AttachID string `json:"attachId"`
		Protocol string `json:"protocol"`
	}
	if err := json.NewDecoder(reconnectResp.Body).Decode(&reconnectAttach); err != nil {
		reconnectResp.Body.Close()
		t.Fatal(err)
	}
	reconnectCookies := reconnectResp.Cookies()
	reconnectResp.Body.Close()
	if reconnectAttach.Protocol != "ssh" || reconnectAttach.AttachID == attach.AttachID || len(reconnectCookies) != 1 || reconnectCookies[0].Value != cookies[0].Value {
		t.Fatalf("reconnect did not reuse the session cookie with a fresh attach ID: attach=%+v cookies=%+v", reconnectAttach, reconnectCookies)
	}
	reconnectTicketReq, _ := http.NewRequest(http.MethodPost, gateway.baseURL+"/sessions/"+webSession.ID+"/attach-ticket", bytes.NewBufferString(`{"attachId":"`+reconnectAttach.AttachID+`"}`))
	reconnectTicketReq.Header.Set("Authorization", "Bearer "+token)
	reconnectTicketReq.AddCookie(reconnectCookies[0])
	reconnectTicketReq.Header.Set("Content-Type", "application/json")
	reconnectTicketResp, err := http.DefaultClient.Do(reconnectTicketReq)
	if err != nil {
		t.Fatalf("issue reconnect attach ticket: %v", err)
	}
	if reconnectTicketResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(reconnectTicketResp.Body)
		reconnectTicketResp.Body.Close()
		t.Fatalf("issue reconnect attach ticket: %d %s", reconnectTicketResp.StatusCode, body)
	}
	var reconnectTicket struct {
		Ticket string `json:"ticket"`
	}
	if err := json.NewDecoder(reconnectTicketResp.Body).Decode(&reconnectTicket); err != nil {
		reconnectTicketResp.Body.Close()
		t.Fatal(err)
	}
	reconnectTicketResp.Body.Close()
	reconnectHeaders := make(http.Header)
	reconnectHeaders.Set("Cookie", reconnectCookies[0].Name+"="+reconnectCookies[0].Value)
	reconnectHeaders.Set("Origin", gateway.baseURL)
	reconnectedTerminal, reconnectWSResponse, err := websocket.Dial(wsCtx, "ws"+strings.TrimPrefix(gateway.baseURL, "http")+reconnectAttach.Attach, &websocket.DialOptions{HTTPHeader: reconnectHeaders, Subprotocols: []string{"openbastion.terminal.v1"}})
	if err != nil {
		t.Fatalf("reconnect public Gateway WebSocket (response=%v): %v", reconnectWSResponse, err)
	}
	defer reconnectedTerminal.Close(websocket.StatusNormalClosure, "integration test complete")
	reconnectMessage, _ := json.Marshal(map[string]string{"type": "attach", "ticket": reconnectTicket.Ticket})
	if err := reconnectedTerminal.Write(wsCtx, websocket.MessageText, reconnectMessage); err != nil {
		t.Fatalf("send reconnect attach ticket: %v", err)
	}
	msgType, reconnectAck, err := reconnectedTerminal.Read(wsCtx)
	if err != nil || msgType != websocket.MessageText || !strings.Contains(string(reconnectAck), `"type":"attached"`) {
		t.Fatalf("reconnect attach acknowledgement: type=%v ack=%q err=%v", msgType, reconnectAck, err)
	}

	// Terminate the active SSH session through the public Gateway. The Broker
	// revokes the proxy ticket first; after its successful response, Gateway
	// revokes the browser registry and cancels the relay context as well.
	terminateReq, _ := http.NewRequest(http.MethodDelete, gateway.baseURL+"/sessions/"+webSession.ID, nil)
	terminateReq.Header.Set("Authorization", "Bearer "+token)
	terminateResp, err := http.DefaultClient.Do(terminateReq)
	if err != nil {
		t.Fatalf("terminate browser SSH session: %v", err)
	}
	terminateBody, _ := io.ReadAll(terminateResp.Body)
	terminateResp.Body.Close()
	if terminateResp.StatusCode != http.StatusOK {
		t.Fatalf("terminate browser SSH session: status=%d body=%s", terminateResp.StatusCode, terminateBody)
	}
	closeCtx, closeCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer closeCancel()
	if _, _, err := reconnectedTerminal.Read(closeCtx); err == nil {
		t.Fatal("reconnected browser WebSocket remained readable after successful session termination")
	}
	postRevokeReq, _ := http.NewRequest(http.MethodPost, gateway.baseURL+"/sessions/"+webSession.ID+"/attach-ticket", bytes.NewBufferString(`{"attachId":"`+reconnectAttach.AttachID+`"}`))
	postRevokeReq.Header.Set("Authorization", "Bearer "+token)
	postRevokeReq.AddCookie(cookies[0])
	postRevokeReq.Header.Set("Content-Type", "application/json")
	postRevokeResp, err := http.DefaultClient.Do(postRevokeReq)
	if err != nil {
		t.Fatalf("request attach ticket after revocation: %v", err)
	}
	postRevokeResp.Body.Close()
	if postRevokeResp.StatusCode != http.StatusConflict && postRevokeResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked browser cookie/attach was accepted: status=%d", postRevokeResp.StatusCode)
	}

	t.Run("audit chain is intact after the full seven-process flow", func(t *testing.T) {
		resp, err := http.Get(audit.baseURL + "/audit/v1/verify-chain")
		if err != nil {
			t.Fatalf("verify-chain: %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("verify-chain: status %d", resp.StatusCode)
		}
	})

	t.Run("gateway rejects requests with no bearer token", func(t *testing.T) {
		resp, err := http.Post(gateway.baseURL+"/sessions", "application/json", bytes.NewReader([]byte(`{}`)))
		if err != nil {
			t.Fatalf("post without token: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 without a token, got %d", resp.StatusCode)
		}
	})
}
