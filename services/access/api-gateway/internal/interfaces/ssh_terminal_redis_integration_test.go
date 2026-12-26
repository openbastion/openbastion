package interfaces

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/terminalstream"
	gatewayinfra "github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
)

type redisIntegrationTerminalDialer struct {
	proxyURL string
	endpoint string
	ticket   string
	called   chan struct{}
}

func (d *redisIntegrationTerminalDialer) Dial(ctx context.Context, endpoint, ticket string) (*websocket.Conn, error) {
	if endpoint != d.endpoint || ticket != d.ticket {
		return nil, gatewayinfra.ErrSSHTerminalSessionInvalid
	}
	header := make(http.Header)
	header.Set("Authorization", "Bearer "+ticket)
	conn, _, err := websocket.Dial(ctx, d.proxyURL, &websocket.DialOptions{HTTPHeader: header, Subprotocols: []string{terminalstream.ProxySubprotocol}})
	if err == nil {
		select {
		case d.called <- struct{}{}:
		default:
		}
	}
	return conn, err
}

func TestGatewaySSHTerminalRedisCrossReplicaRevocation(t *testing.T) {
	if os.Getenv("SSH_TERMINAL_REDIS_ADDR") == "" {
		t.Skip("SSH_TERMINAL_REDIS_ADDR is not configured")
	}
	cfg, err := gatewayinfra.LoadSSHTerminalRedisConfig(os.Getenv)
	if err != nil {
		t.Fatalf("load shared Redis configuration: %v", err)
	}
	suffix, err := gatewayinfra.NewSSHTerminalOwner("integration-test")
	if err != nil {
		t.Fatal(err)
	}
	sessionID := "session-gateway-cross-replica-" + strings.ReplaceAll(suffix, ":", "-")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	clientA, err := gatewayinfra.NewSSHTerminalRedisClient(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer clientA.Close()
	clientB, err := gatewayinfra.NewSSHTerminalRedisClient(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer clientB.Close()
	storeA, err := gatewayinfra.NewSSHTerminalRedisStore(clientA, cfg)
	if err != nil {
		t.Fatal(err)
	}
	storeB, err := gatewayinfra.NewSSHTerminalRedisStore(clientB, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := storeA.Verify(ctx); err != nil {
		t.Fatal(err)
	}
	if err := storeB.Verify(ctx); err != nil {
		t.Fatal(err)
	}

	const userID = "operator"
	const proxyEndpoint = "ssh-proxy.internal:8085"
	const brokerTicket = "broker-ticket-private-to-gateway-and-proxy"
	expires := time.Now().Add(2 * time.Minute)
	var deleteStatus atomic.Int32
	deleteStatus.Store(http.StatusForbidden)
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			w.WriteHeader(int(deleteStatus.Load()))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"proxyEndpoint": "ssh-proxy:2222", "proxyControlEndpoint": proxyEndpoint, "ticket": brokerTicket, "protocol": "ssh", "expiresAt": expires})
	}))
	defer broker.Close()

	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+brokerTicket {
			t.Errorf("proxy authorization header did not contain the Broker ticket")
		}
		if r.Header.Get("Sec-WebSocket-Protocol") != terminalstream.ProxySubprotocol {
			t.Errorf("unexpected proxy subprotocol %q", r.Header.Get("Sec-WebSocket-Protocol"))
		}
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{terminalstream.ProxySubprotocol}})
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "test proxy ended")
		ready := []byte(`{"type":"ready","protocol":"ssh","channel":"terminal"}`)
		if err := conn.Write(r.Context(), websocket.MessageText, ready); err != nil {
			return
		}
		for {
			if _, _, err := conn.Read(r.Context()); err != nil {
				return
			}
		}
	}))
	defer proxy.Close()

	dialer := &redisIntegrationTerminalDialer{proxyURL: "ws" + strings.TrimPrefix(proxy.URL, "http"), endpoint: proxyEndpoint, ticket: brokerTicket, called: make(chan struct{}, 1)}
	gatewayA := NewGatewayServer(nil, nil, nil, "", broker.URL, "", "", "").WithSSHTerminalSessionStore(storeA).WithSSHTerminalAttach(dialer, false)
	ownerB, err := gatewayinfra.NewSSHTerminalOwner("gateway-b")
	if err != nil {
		t.Fatal(err)
	}
	monitorCtx, stopMonitor := context.WithCancel(ctx)
	gatewayB := NewGatewayServer(nil, nil, nil, "", "", "", "", "").WithSSHTerminalSessionStore(storeB).WithSSHTerminalOwner(ownerB).WithSSHTerminalActiveLease(cfg.ActiveLease).WithSSHTerminalAttach(dialer, false).WithSSHTerminalRedisMonitor(monitorCtx, storeB, ownerB)
	defer gatewayB.WaitSSHTerminalRedisMonitor()
	defer stopMonitor()

	connectResponse := httptest.NewRecorder()
	connectRequest := httptest.NewRequest(http.MethodPost, "/sessions/"+sessionID+"/connect", strings.NewReader(`{"transport":"web_terminal"}`))
	gatewayA.handleConnectAction(connectResponse, connectRequest, broker.URL, sessionID, identity{UserID: userID})
	if connectResponse.Code != http.StatusOK || strings.Contains(connectResponse.Body.String(), brokerTicket) || strings.Contains(connectResponse.Body.String(), proxyEndpoint) {
		t.Fatalf("connect response leaked private proxy data: status=%d body=%s", connectResponse.Code, connectResponse.Body.String())
	}
	cookies := connectResponse.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "ob_session_attach" {
		t.Fatalf("unexpected attach cookies: %#v", cookies)
	}
	var attach terminalAttachResponse
	if err := json.Unmarshal(connectResponse.Body.Bytes(), &attach); err != nil {
		t.Fatal(err)
	}

	ticketResponse := httptest.NewRecorder()
	ticketRequest := httptest.NewRequest(http.MethodPost, "/sessions/"+sessionID+"/attach-ticket", strings.NewReader(`{"attachId":"`+attach.AttachID+`"}`))
	ticketRequest.AddCookie(cookies[0])
	gatewayA.handleSSHTerminalAttachTicket(ticketResponse, ticketRequest, identity{UserID: userID}, sessionID, "terminal")
	if ticketResponse.Code != http.StatusOK || strings.Contains(ticketResponse.Body.String(), brokerTicket) || strings.Contains(ticketResponse.Body.String(), proxyEndpoint) {
		t.Fatalf("attach-ticket response leaked private proxy data: status=%d body=%s", ticketResponse.Code, ticketResponse.Body.String())
	}
	var browserTicket terminalAttachTicketResponse
	if err := json.Unmarshal(ticketResponse.Body.Bytes(), &browserTicket); err != nil {
		t.Fatal(err)
	}

	gatewayHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" {
			t.Errorf("browser WebSocket used query parameters: %s", r.URL.RawQuery)
		}
		if r.Header.Get("Authorization") != "" {
			t.Errorf("browser WebSocket exposed an Authorization header")
		}
		if strings.Contains(r.Header.Get("Cookie"), brokerTicket) {
			t.Errorf("browser cookie exposed Broker ticket")
		}
		gatewayB.handleSSHTerminalAttach(w, r, sessionID, "terminal")
	}))
	defer gatewayHTTP.Close()
	browserURL := "ws" + strings.TrimPrefix(gatewayHTTP.URL, "http")
	browserHeaders := make(http.Header)
	browserHeaders.Set("Cookie", cookies[0].Name+"="+cookies[0].Value)
	browser, _, err := websocket.Dial(ctx, browserURL, &websocket.DialOptions{HTTPHeader: browserHeaders, Subprotocols: []string{terminalstream.BrowserSubprotocol}})
	if err != nil {
		t.Fatalf("browser WebSocket attach: %v", err)
	}
	defer browser.Close(websocket.StatusNormalClosure, "test complete")
	attachMessage, _ := json.Marshal(terminalAttachMessage{Type: "attach", Ticket: browserTicket.Ticket})
	if err := browser.Write(ctx, websocket.MessageText, attachMessage); err != nil {
		t.Fatal(err)
	}
	messageType, ackBytes, err := browser.Read(ctx)
	if err != nil || messageType != websocket.MessageText {
		t.Fatalf("browser attach acknowledgement: type=%v err=%v", messageType, err)
	}
	var ack terminalAttachAck
	if err := json.Unmarshal(ackBytes, &ack); err != nil {
		t.Fatal(err)
	}
	if ack.Type != "attached" || ack.AttachID != attach.AttachID {
		t.Fatalf("unexpected browser acknowledgement: %#v", ack)
	}
	select {
	case <-dialer.called:
	case <-time.After(2 * time.Second):
		t.Fatal("Gateway B did not dial the selected private SSH Proxy endpoint")
	}

	deleteRequest := httptest.NewRequest(http.MethodDelete, "/sessions/"+sessionID, nil)
	deleteResponse := httptest.NewRecorder()
	gatewayA.handleSessionItem(deleteResponse, deleteRequest, identity{UserID: userID})
	if deleteResponse.Code != http.StatusForbidden {
		t.Fatalf("Broker refusal status=%d body=%s", deleteResponse.Code, deleteResponse.Body.String())
	}
	if generation, err := storeA.CurrentGeneration(ctx, sessionID); err != nil || generation != 0 {
		t.Fatalf("Gateway revoked Redis state after Broker refusal: generation=%d err=%v", generation, err)
	}
	if err := storeB.ConfirmActive(ctx, sessionID, attach.AttachID, 0, ownerB, cfg.ActiveLease); err != nil {
		t.Fatalf("Broker refusal closed the remote relay: %v", err)
	}
	deleteStatus.Store(http.StatusNoContent)
	deleteRequest = httptest.NewRequest(http.MethodDelete, "/sessions/"+sessionID, nil)
	deleteResponse = httptest.NewRecorder()
	gatewayA.handleSessionItem(deleteResponse, deleteRequest, identity{UserID: userID})
	if deleteResponse.Code != http.StatusNoContent {
		t.Fatalf("Broker success status=%d body=%s", deleteResponse.Code, deleteResponse.Body.String())
	}
	closeCtx, closeCancel := context.WithTimeout(context.Background(), 7*time.Second)
	defer closeCancel()
	if _, _, err := browser.Read(closeCtx); err == nil {
		t.Fatal("Gateway B kept the browser terminal open after Gateway A revoked the shared session")
	}
	if active := gatewayB.sshTerminalRelays.ActiveRelays(); len(active) != 0 {
		t.Fatalf("remote revocation left %d local relays active", len(active))
	}
	if err := storeB.ConfirmActive(ctx, sessionID, attach.AttachID, 0, ownerB, cfg.ActiveLease); err == nil {
		t.Fatal("Gateway B confirmed an attach after shared revocation")
	}
}
