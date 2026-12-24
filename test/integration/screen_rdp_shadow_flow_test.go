package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// ADR-0205 end-to-end: a second identity observes the existing RDP screen read-only.
func TestScreenFlow_RDPShadowObservationIsReadOnlyAndDoesNotOwnTheTarget(t *testing.T) {
	if os.Getenv("RDP_INTEROP") == "" {
		t.Skip("RDP_INTEROP not set: requires the real FreeRDP target")
	}
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set: Video Recorder requires PostgreSQL")
	}
	root := repoRoot(t)
	target := startFreeRDPTarget(t, root)
	metadataKeyPath := t.TempDir() + "/session-metadata.key"
	if err := os.WriteFile(metadataKeyPath, []byte(strings.Repeat("6b", 32)), 0o600); err != nil {
		t.Fatal(err)
	}
	stack := startRDPScreenStack(t, root, dsn, rdpStackTarget{address: target.address, pin: target.pin, certPEM: target.certPEM, user: freeRDPUser, password: freeRDPPassword, serverName: freeRDPName}, []string{"SESSION_BROKER_URL=https://127.0.0.1:18884", "SCREEN_PARTIAL_FRAMES=false", "RDPVNC_TAKEOVER_ENABLED=true"}, []string{"OPENBASTION_ENV=test", "WEB_SHADOW_ATTACH_STORE=memory", "WEB_TAKEOVER_ATTACH_STORE=memory"}, "DATABASE_URL="+dsn, "SESSION_METADATA_HMAC_KEY_FILE="+metadataKeyPath, "SESSION_METADATA_HMAC_KEY_ID=k1", "OPENBASTION_ENV=test", "SESSION_TAKEOVER_ENABLED=true", "OPENBASTION_TEST_HA_REPLICAS=1", "OPENBASTION_TEST_MULTI_PROXY=1")
	if stack.haGatewayURL == "" {
		t.Fatal("HA Gateway replica was not started")
	}
	mtlsCreateUser(t, stack.admin, stack.authnURL, "rdp-shadow-observer", "stepup-password-123", []string{"rdp-ops", "rdp-stepup"})
	observerToken, observerSecret, observerEnrollment := mfaStepUpToken(t, stack.haGatewayURL, stack.authnURL, stack.admin, "rdp-shadow-observer", "stepup-password-123")
	if status := gatewayCreatePolicy(t, stack.haGatewayURL, stack.adminToken, "rdp-shadow-observe", "rdp-ops", "session-observe:account:acc_rdp", "allow", "test"); status != http.StatusCreated {
		t.Fatalf("Shadow observe policy: %d", status)
	}
	status, raw := stack.haAPI.call(stack.adminToken, http.MethodPut, "/vault/accounts/acc_rdp/shadow-policy", map[string]any{"enabled": true, "consentRequired": true, "defaultDurationMinutes": 30})
	if status != http.StatusOK {
		t.Fatalf("enable Shadow policy: %d %s", status, raw)
	}
	status, raw = stack.api.call(stack.stepUpToken, http.MethodPost, "/sessions", map[string]any{"targetAccountId": "acc_rdp", "protocol": "rdp", "justification": "ADR-0205 Shadow integration", "durationMinutes": 10})
	if status != http.StatusCreated {
		t.Fatalf("create RDP session: %d %s", status, raw)
	}
	sessionID := jsonField(t, raw, "id")
	ownerAttach := stack.api.connect(stack.stepUpToken, sessionID)
	owner, err := tryDialScreen(stack.gatewayURL, ownerAttach.path, ownerAttach.cookie)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close(websocket.StatusNormalClosure, "test complete")
	if hello := readScreen(t, owner); hello.kind != 2 || hello.helloSession != sessionID {
		t.Fatalf("owner HELLO: %+v", hello)
	}
	_ = readFrame(t, owner)
	waitUntil(t, 5*time.Second, "the deterministic RDP proxy to accept the session", func() bool {
		for _, output := range stack.proxyOuts {
			if strings.Contains(output.String(), "session "+sessionID+" screen:") {
				return true
			}
		}
		return false
	})
	proxyOwners := 0
	for _, output := range stack.proxyOuts {
		if strings.Contains(output.String(), "session "+sessionID+" screen:") {
			proxyOwners++
		}
	}
	if proxyOwners != 1 {
		t.Fatalf("RDP session was accepted by %d proxies, want exactly one deterministic owner", proxyOwners)
	}

	resp, raw := stack.haAPI.do(observerToken, http.MethodPost, "/sessions/"+sessionID+"/shadow-step-up", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("Shadow step-up: %d %s", resp.StatusCode, raw)
	}
	var stepUp struct {
		Challenge string   `json:"challenge"`
		Factors   []string `json:"factors"`
	}
	if err := json.Unmarshal([]byte(raw), &stepUp); err != nil || stepUp.Challenge == "" {
		t.Fatalf("step-up response: %s (%v)", raw, err)
	}
	proof := map[string]any{"challenge": stepUp.Challenge, "factor": "totp", "totp_code": totpCode(t, observerSecret, time.Unix((observerEnrollment+1)*30+1, 0))}
	status, raw = stack.haAPI.call(observerToken, http.MethodPost, "/sessions/"+sessionID+"/shadow-requests", map[string]any{"justification": "Observe incident without taking control", "ticketReference": "INC-ADR-0205", "durationMinutes": 5, "mfaProof": proof})
	if status != http.StatusCreated {
		t.Fatalf("create Shadow request: %d %s", status, raw)
	}
	shadowID := jsonField(t, raw, "id")
	status, raw = stack.api.call(stack.stepUpToken, http.MethodPost, "/sessions/"+sessionID+"/shadow-requests/"+shadowID+"/decision", map[string]string{"decision": "approve"})
	if status != http.StatusOK {
		t.Fatalf("requester consent: %d %s", status, raw)
	}

	resp, raw = stack.haAPI.do(observerToken, http.MethodPost, "/sessions/"+sessionID+"/shadow-attach-ticket", nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("Shadow app ticket: %d %s", resp.StatusCode, raw)
	}
	if strings.Contains(raw, "proxy_ticket") || strings.Contains(raw, "proxy_endpoint") || strings.Contains(raw, "127.0.0.1:18885") {
		t.Fatalf("Proxy capability leaked: %s", raw)
	}
	var ticket struct {
		Ticket string `json:"ticket"`
	}
	if err := json.Unmarshal([]byte(raw), &ticket); err != nil || ticket.Ticket == "" {
		t.Fatalf("app ticket: %s (%v)", raw, err)
	}
	setCookie := resp.Header.Get("Set-Cookie")
	m := regexp.MustCompile(`ob_shadow_attach=([^;]+)`).FindStringSubmatch(setCookie)
	if m == nil || !strings.Contains(setCookie, "HttpOnly") || !strings.Contains(setCookie, "SameSite=Strict") {
		t.Fatalf("unsafe Shadow cookie: %q", setCookie)
	}

	wsURL := "ws" + strings.TrimPrefix(stack.haGatewayURL, "http") + "/sessions/" + sessionID + "/shadow"
	headers := http.Header{"Cookie": []string{"ob_shadow_attach=" + m[1]}, "Origin": []string{stack.haGatewayURL}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	observer, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: headers, Subprotocols: []string{"openbastion.shadow.v1"}})
	if err != nil {
		t.Fatalf("Shadow websocket: %v", err)
	}
	observer.SetReadLimit(8 << 20)
	first, _ := json.Marshal(map[string]string{"ticket": ticket.Ticket})
	if err := observer.Write(ctx, websocket.MessageText, first); err != nil {
		t.Fatal(err)
	}
	hello := readScreenWithin(t, observer, 10*time.Second)
	if hello.kind != 2 || hello.helloSession != sessionID || hello.helloPasteKey != nil || hello.helloFlags&helloPaste != 0 {
		t.Fatalf("Shadow HELLO contains input capability: %+v", hello)
	}
	// Frames emitted before the Broker's signed session.shadow_started acknowledgement are
	// intentionally discarded. Generate a fresh owner-side keyframe after the observer attaches.
	writeScreen(t, owner, inputPointer(120, 120, 0))
	writeScreen(t, owner, inputScancode(0x1e, true))
	writeScreen(t, owner, inputScancode(0x1e, false))
	if frame := readFrame(t, observer); frame.kind != 1 || len(frame.png) == 0 {
		t.Fatalf("no existing screen frame: %+v", frame)
	}
	// Revoke from Gateway/Broker A while the observer is attached through replica B.
	status, raw = stack.api.call(stack.stepUpToken, http.MethodPost, "/sessions/"+sessionID+"/shadow-requests/"+shadowID+"/end", nil)
	if status != http.StatusOK {
		t.Fatalf("cross-replica requester revocation: %d %s", status, raw)
	}
	closeCtx, closeCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer closeCancel()
	var readErr error
	for readErr == nil {
		_, _, readErr = observer.Read(closeCtx)
	}
	if closeCtx.Err() != nil {
		t.Fatal("replica B kept the Shadow WebSocket open after replica A revoked the observation")
	}
	_ = observer.Close(websocket.StatusNormalClosure, "requester revoked observation")

	// The app ticket and cookie are one-shot across the Gateway boundary.
	replay, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: headers, Subprotocols: []string{"openbastion.shadow.v1"}})
	if err != nil {
		t.Fatalf("replay handshake: %v", err)
	}
	if err := replay.Write(ctx, websocket.MessageText, first); err != nil {
		t.Fatal(err)
	}
	replayEnd := readScreenWithin(t, replay, 2*time.Second)
	if replayEnd.kind != 3 {
		t.Fatalf("replayed ticket did not receive a ticket-invalid END: %+v", replayEnd)
	}
	_, _, replayErr := replay.Read(ctx)
	if websocket.CloseStatus(replayErr) != websocket.StatusPolicyViolation {
		t.Fatalf("replayed ticket was not closed with policy violation: %v", replayErr)
	}
	_ = replay.Close(websocket.StatusNormalClosure, "replay rejected")

	status, raw = stack.api.call(stack.stepUpToken, http.MethodGet, "/sessions/"+sessionID, nil)
	if status != http.StatusOK || !strings.Contains(raw, "active") {
		t.Fatalf("observer changed owner session: %d %s", status, raw)
	}
	writeScreen(t, owner, inputPointer(100, 100, 0))
	writeScreen(t, owner, inputScancode(0x1e, true))
	writeScreen(t, owner, inputScancode(0x1e, false))
	if frame := readFrame(t, owner); frame.kind != 1 {
		t.Fatalf("owner stream did not continue: %+v", frame)
	}
	// The independent Broker replica must read the terminal state committed by replica A.
	// Durable signed-audit outbox delivery/retry is covered by Session Broker PostgreSQL tests.
	waitUntil(t, 10*time.Second, "Proxy close callback to end the Shadow request", func() bool {
		status, current := stack.haAPI.call(observerToken, http.MethodGet, "/sessions/"+sessionID+"/shadow-requests", nil)
		if status != http.StatusOK {
			return false
		}
		var result struct {
			Request struct {
				Status string `json:"status"`
			} `json:"request"`
		}
		if json.Unmarshal([]byte(current), &result) != nil {
			return false
		}
		return result.Request.Status == "ended" || result.Request.Status == "revoked"
	})
}

// ADR-0205 end-to-end: VNC Shadow reuses the active RFB target connection and stays read-only.
func TestScreenFlow_VNCShadowObservationIsReadOnlyAndDoesNotOwnTheTarget(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set: Video Recorder requires PostgreSQL")
	}
	root := repoRoot(t)
	const targetPassword = "VNC-Shadow-Target-42"
	target := newFakeRFBTarget(t, "vnc-shadow-target.test", targetPassword)
	metadataKeyPath := t.TempDir() + "/session-metadata.key"
	if err := os.WriteFile(metadataKeyPath, []byte(strings.Repeat("6b", 32)), 0o600); err != nil {
		t.Fatal(err)
	}
	stack := startRDPScreenStack(t, root, dsn, rdpStackTarget{
		address: target.address, pin: target.pin().fingerprint, certPEM: target.certPEM,
		user: "operator", password: targetPassword, serverName: target.domain,
	}, []string{"SESSION_BROKER_URL=https://127.0.0.1:18884"}, []string{"OPENBASTION_ENV=test", "WEB_SHADOW_ATTACH_STORE=memory"},
		"DATABASE_URL="+dsn, "SESSION_METADATA_HMAC_KEY_FILE="+metadataKeyPath,
		"SESSION_METADATA_HMAC_KEY_ID=k1", "OPENBASTION_ENV=test", "OPENBASTION_TEST_HA_REPLICAS=1", "OPENBASTION_TEST_MULTI_PROXY=1")
	if stack.haGatewayURL == "" {
		t.Fatal("VNC HA Gateway replica was not started")
	}

	status, raw := stack.api.call(stack.adminToken, http.MethodPost, "/vault/accounts", map[string]any{
		"id": "acc_vnc_shadow", "name": "acc_vnc_shadow", "username": "operator", "targetHost": target.address,
		"protocol": "vnc", "rotationPolicy": "manual", "initialSecret": []byte(targetPassword),
	})
	if status != http.StatusCreated {
		t.Fatalf("onboard VNC Shadow account: %d %s", status, raw)
	}
	status, raw = stack.api.call(stack.adminToken, http.MethodPut, "/vault/accounts/acc_vnc_shadow/tls-pin", map[string]any{
		"tlsCertificateSha256": target.pin().fingerprint, "targetDomain": target.domain,
	})
	if status != http.StatusOK {
		t.Fatalf("pin VNC Shadow account: %d %s", status, raw)
	}
	status, raw = stack.api.call(stack.adminToken, http.MethodPut, "/vault/accounts/acc_vnc_shadow/shadow-policy", map[string]any{
		"enabled": true, "consentRequired": true, "defaultDurationMinutes": 30,
	})
	if status != http.StatusOK {
		t.Fatalf("enable VNC Shadow policy: %d %s", status, raw)
	}
	if status := gatewayCreatePolicy(t, stack.gatewayURL, stack.adminToken, "vnc-shadow-observe", "rdp-ops", "session-observe:account:acc_vnc_shadow", "allow", "test"); status != http.StatusCreated {
		t.Fatalf("VNC Shadow observe policy: %d", status)
	}
	mtlsCreateUser(t, stack.admin, stack.authnURL, "vnc-shadow-observer", "stepup-password-123", []string{"rdp-ops", "rdp-stepup"})
	observerToken, observerSecret, observerEnrollment := mfaStepUpToken(t, stack.haGatewayURL, stack.authnURL, stack.admin, "vnc-shadow-observer", "stepup-password-123")

	status, raw = stack.api.call(stack.stepUpToken, http.MethodPost, "/sessions", map[string]any{
		"targetAccountId": "acc_vnc_shadow", "protocol": "vnc", "justification": "ADR-0205 VNC Shadow integration", "durationMinutes": 10,
	})
	if status != http.StatusCreated {
		t.Fatalf("create VNC session: %d %s", status, raw)
	}
	sessionID := jsonField(t, raw, "id")
	ownerAttach := stack.api.connect(stack.stepUpToken, sessionID)
	owner, err := tryDialScreen(stack.gatewayURL, ownerAttach.path, ownerAttach.cookie)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close(websocket.StatusNormalClosure, "test complete")
	if hello := readScreen(t, owner); hello.kind != 2 || hello.helloSession != sessionID {
		t.Fatalf("VNC owner HELLO: %+v", hello)
	}
	if frame := readFrame(t, owner); len(frame.png) == 0 {
		t.Fatalf("VNC owner received no initial frame: %+v", frame)
	}
	// VNC does not emit the RDP-only "session … screen:" selection log. The owner has
	// already received a frame; use the independent RFB target as the ownership oracle.
	waitUntil(t, 5*time.Second, "the deterministic VNC proxy to open the target connection", func() bool {
		return target.connections() == 1
	})
	if got := target.connections(); got != 1 {
		t.Fatalf("VNC session opened %d target connections, want exactly one proxy owner", got)
	}

	resp, raw := stack.haAPI.do(observerToken, http.MethodPost, "/sessions/"+sessionID+"/shadow-step-up", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("VNC Shadow step-up: %d %s", resp.StatusCode, raw)
	}
	var stepUp struct {
		Challenge string `json:"challenge"`
	}
	if err := json.Unmarshal([]byte(raw), &stepUp); err != nil || stepUp.Challenge == "" {
		t.Fatalf("VNC Shadow step-up response: %s (%v)", raw, err)
	}
	proof := map[string]any{
		"challenge": stepUp.Challenge, "factor": "totp",
		"totp_code": totpCode(t, observerSecret, time.Unix((observerEnrollment+1)*30+1, 0)),
	}
	status, raw = stack.haAPI.call(observerToken, http.MethodPost, "/sessions/"+sessionID+"/shadow-requests", map[string]any{
		"justification": "Observe VNC incident without taking control", "ticketReference": "INC-ADR-0205-VNC",
		"durationMinutes": 5, "mfaProof": proof,
	})
	if status != http.StatusCreated {
		t.Fatalf("create VNC Shadow request: %d %s", status, raw)
	}
	shadowID := jsonField(t, raw, "id")
	status, raw = stack.api.call(stack.stepUpToken, http.MethodPost, "/sessions/"+sessionID+"/shadow-requests/"+shadowID+"/decision", map[string]string{"decision": "approve"})
	if status != http.StatusOK {
		t.Fatalf("VNC requester consent: %d %s", status, raw)
	}
	resp, raw = stack.haAPI.do(observerToken, http.MethodPost, "/sessions/"+sessionID+"/shadow-attach-ticket", nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("VNC Shadow app ticket: %d %s", resp.StatusCode, raw)
	}
	var ticket struct {
		Ticket string `json:"ticket"`
	}
	if err := json.Unmarshal([]byte(raw), &ticket); err != nil || ticket.Ticket == "" {
		t.Fatalf("VNC Shadow app ticket response: %s (%v)", raw, err)
	}
	cookie := regexp.MustCompile(`ob_shadow_attach=([^;]+)`).FindStringSubmatch(resp.Header.Get("Set-Cookie"))
	if cookie == nil || !strings.Contains(resp.Header.Get("Set-Cookie"), "HttpOnly") || !strings.Contains(resp.Header.Get("Set-Cookie"), "SameSite=Strict") {
		t.Fatalf("unsafe VNC Shadow cookie: %q", resp.Header.Get("Set-Cookie"))
	}
	wsURL := "ws" + strings.TrimPrefix(stack.haGatewayURL, "http") + "/sessions/" + sessionID + "/shadow"
	headers := http.Header{"Cookie": []string{"ob_shadow_attach=" + cookie[1]}, "Origin": []string{stack.haGatewayURL}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	observer, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: headers, Subprotocols: []string{"openbastion.shadow.v1"}})
	if err != nil {
		t.Fatalf("VNC Shadow websocket: %v", err)
	}
	observer.SetReadLimit(8 << 20)
	first, _ := json.Marshal(map[string]string{"ticket": ticket.Ticket})
	if err := observer.Write(ctx, websocket.MessageText, first); err != nil {
		t.Fatal(err)
	}
	if hello := readScreenWithin(t, observer, 10*time.Second); hello.kind != 2 || hello.helloSession != sessionID || hello.helloPasteKey != nil || hello.helloFlags&helloPaste != 0 {
		t.Fatalf("VNC Shadow HELLO contains input capability: %+v", hello)
	}
	// A newly attached observer deliberately receives no stale pre-consent frame.
	// An owner-side key event makes the active RFB client request a fresh update.
	writeScreen(t, owner, inputKey(0x63, true))
	waitUntil(t, 5*time.Second, "owner VNC input to reach the target", func() bool { return target.sawKey(0x63) })
	target.change()
	if frame := readFrame(t, observer); len(frame.png) == 0 {
		t.Fatalf("VNC Shadow received no recorded frame: %+v", frame)
	}
	if got := target.connections(); got != 1 {
		t.Fatalf("Shadow opened another VNC target connection: got %d, want 1", got)
	}
	if err := observer.Write(ctx, websocket.MessageBinary, inputKey(0x61, true)); err != nil {
		t.Fatal(err)
	}
	_, _, readErr := observer.Read(ctx)
	if websocket.CloseStatus(readErr) != websocket.StatusPolicyViolation {
		t.Fatalf("VNC Shadow input was not rejected: %v", readErr)
	}
	if target.sawKey(0x61) {
		t.Fatal("VNC target received forged observer keyboard input")
	}
	_ = observer.Close(websocket.StatusNormalClosure, "observer input rejected")
	status, raw = stack.api.call(stack.stepUpToken, http.MethodPost, "/sessions/"+sessionID+"/shadow-requests/"+shadowID+"/end", nil)
	if status != http.StatusOK {
		t.Fatalf("cross-replica VNC Shadow revocation: %d %s", status, raw)
	}

	writeScreen(t, owner, inputKey(0x62, true))
	writeScreen(t, owner, inputKey(0x62, false))
	waitUntil(t, 5*time.Second, "owner VNC input to reach the target", func() bool { return target.sawKey(0x62) })
	if target.connections() != 1 {
		t.Fatalf("VNC target connection count changed: got %d, want 1", target.connections())
	}
	status, raw = stack.api.call(stack.stepUpToken, http.MethodGet, "/sessions/"+sessionID, nil)
	if status != http.StatusOK || !strings.Contains(raw, "active") {
		t.Fatalf("observer changed owner VNC session: %d %s", status, raw)
	}
	waitUntil(t, 10*time.Second, "VNC Proxy close callback to end the Shadow request", func() bool {
		status, current := stack.haAPI.call(observerToken, http.MethodGet, "/sessions/"+sessionID+"/shadow-requests", nil)
		if status != http.StatusOK {
			return false
		}
		var result struct {
			Request struct {
				Status string `json:"status"`
			} `json:"request"`
		}
		if json.Unmarshal([]byte(current), &result) != nil {
			return false
		}
		return result.Request.Status == "ended" || result.Request.Status == "revoked"
	})
}
