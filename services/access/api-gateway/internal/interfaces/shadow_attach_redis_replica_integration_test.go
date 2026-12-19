package interfaces

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/screenstream"
	gatewayinfra "github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
)

type redisShadowReplicaDialer struct {
	proxyURL string
	endpoint string
	ticket   string
}

func (d *redisShadowReplicaDialer) DialShadow(ctx context.Context, endpoint, ticket string) (*websocket.Conn, error) {
	if endpoint != d.endpoint || ticket != d.ticket {
		return nil, gatewayinfra.ErrShadowAttachInvalid
	}
	header := make(http.Header)
	header.Set("Authorization", "Bearer "+ticket)
	conn, _, err := websocket.Dial(ctx, d.proxyURL, &websocket.DialOptions{HTTPHeader: header, Subprotocols: []string{"openbastion.shadow.v1"}})
	return conn, err
}

// TestGatewayShadowAttachRedisCrossReplicaWebSocket exercises the browser-facing HTTP and
// WebSocket paths on two independent Gateway instances sharing only the production Redis store.
func TestGatewayShadowAttachRedisCrossReplicaWebSocket(t *testing.T) {
	if os.Getenv("SHADOW_ATTACH_REDIS_ADDR") == "" {
		t.Skip("SHADOW_ATTACH_REDIS_ADDR is not configured")
	}
	cfg, err := gatewayinfra.LoadShadowAttachRedisConfig(os.Getenv)
	if err != nil {
		t.Fatalf("load shared Shadow Redis configuration: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	clientA, err := gatewayinfra.NewShadowAttachRedisClient(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer clientA.Close()
	clientB, err := gatewayinfra.NewShadowAttachRedisClient(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer clientB.Close()
	storeA, err := gatewayinfra.NewShadowAttachRedisStore(clientA, cfg)
	if err != nil {
		t.Fatal(err)
	}
	storeB, err := gatewayinfra.NewShadowAttachRedisStore(clientB, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := storeA.Verify(ctx); err != nil {
		t.Fatalf("Gateway A Redis preflight: %v", err)
	}
	if err := storeB.Verify(ctx); err != nil {
		t.Fatalf("Gateway B Redis preflight: %v", err)
	}

	owner, err := gatewayinfra.NewSSHTerminalOwner("shadow-replica-test")
	if err != nil {
		t.Fatal(err)
	}
	sessionID := "session-shadow-replica-" + strings.ReplaceAll(owner, ":", "-")
	const requestID = "shadow-cross-replica-request"
	const userID = "shadow-cross-replica-observer"
	const proxyEndpoint = "rdp-vnc-proxy.internal:8090"
	const proxyTicket = "private-proxy-capability-cross-replica"
	expires := time.Now().Add(time.Minute)

	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/sessions/"+sessionID+"/shadow-attach-ticket" {
			t.Errorf("unexpected Broker route: %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("Broker request missing no-store: %q", r.Header.Get("Cache-Control"))
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(brokerShadowAttachTicket{ProxyTicket: proxyTicket, ProxyEndpoint: proxyEndpoint, RequestID: requestID, ExpiresAt: expires})
	}))
	defer broker.Close()

	upstreamDone := make(chan error, 1)
	framePNG := gatewayShadowPNG(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+proxyTicket {
			t.Errorf("Gateway did not authenticate to Proxy with the private capability")
		}
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"openbastion.shadow.v1"}})
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "test proxy ended")
		now := time.Now().UTC()
		messages := []screenstream.Message{
			{Type: screenstream.TypeHello, SessionID: sessionID, Protocol: screenstream.ProtocolRDP, Timestamp: now, ExpiresAt: now.Add(time.Minute)},
			{Type: screenstream.TypeFrame, Sequence: 1, Timestamp: now, Width: 1, Height: 1, PNG: framePNG},
		}
		for _, message := range messages {
			data, encodeErr := screenstream.Encode(message)
			if encodeErr != nil {
				upstreamDone <- encodeErr
				return
			}
			if writeErr := conn.Write(r.Context(), websocket.MessageBinary, data); writeErr != nil {
				upstreamDone <- writeErr
				return
			}
		}
		_, _, readErr := conn.Read(r.Context())
		upstreamDone <- readErr
	}))
	defer upstream.Close()

	dialer := &redisShadowReplicaDialer{proxyURL: "ws" + strings.TrimPrefix(upstream.URL, "http"), endpoint: proxyEndpoint, ticket: proxyTicket}
	gatewayA := NewGatewayServer(nil, nil, nil, "", broker.URL, "", "", "").WithShadowAttach(dialer, storeA, false)
	gatewayB := NewGatewayServer(nil, nil, nil, "", "", "", "", "").WithShadowAttach(dialer, storeB, false)
	gatewayA.screenOrigins = []string{"example.test"}
	gatewayB.screenOrigins = []string{"example.test"}

	gatewayAHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/shadow") {
			gatewayA.handleShadowAttach(w, r, sessionID)
			return
		}
		gatewayA.handleShadowAttachTicket(w, r, identity{UserID: userID, Roles: []string{"rdp-ops"}}, sessionID)
	}))
	defer gatewayAHTTP.Close()
	gatewayBHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gatewayB.handleShadowAttach(w, r, sessionID)
	}))
	defer gatewayBHTTP.Close()

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, gatewayAHTTP.URL+"/sessions/"+sessionID+"/shadow-attach-ticket", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("Gateway A ticket status=%d", response.StatusCode)
	}
	cookies := response.Cookies()
	if len(cookies) != 1 || cookies[0].Name != "ob_shadow_attach" || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("Gateway A issued unsafe Shadow cookie: %+v", cookies)
	}
	var public shadowAttachPublicResponse
	if err := json.NewDecoder(response.Body).Decode(&public); err != nil {
		t.Fatal(err)
	}
	if public.Ticket == "" {
		t.Fatal("Gateway A did not return the browser-scoped ticket")
	}

	browserHeaders := make(http.Header)
	browserHeaders.Set("Origin", "https://example.test")
	browserHeaders.Set("Cookie", cookies[0].Name+"="+cookies[0].Value)
	browserURL := "ws" + strings.TrimPrefix(gatewayBHTTP.URL, "http") + "/sessions/" + sessionID + "/shadow"
	browser, _, err := websocket.Dial(ctx, browserURL, &websocket.DialOptions{HTTPHeader: browserHeaders, Subprotocols: []string{"openbastion.shadow.v1"}})
	if err != nil {
		t.Fatalf("attach through Gateway B: %v", err)
	}
	defer browser.Close(websocket.StatusNormalClosure, "test complete")
	first, _ := json.Marshal(shadowAttachFirstMessage{Ticket: public.Ticket})
	if err := browser.Write(ctx, websocket.MessageText, first); err != nil {
		t.Fatal(err)
	}
	for _, want := range []screenstream.MessageType{screenstream.TypeHello, screenstream.TypeFrame} {
		messageType, data, readErr := browser.Read(ctx)
		if readErr != nil || messageType != websocket.MessageBinary {
			t.Fatalf("Gateway B frame read: type=%v err=%v", messageType, readErr)
		}
		got, decodeErr := screenstream.Decode(data)
		if decodeErr != nil || got.Type != want {
			t.Fatalf("Gateway B frame = %+v, decode=%v; want type %v", got, decodeErr, want)
		}
	}
	if err := browser.Write(ctx, websocket.MessageBinary, []byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	_, _, readErr := browser.Read(ctx)
	if websocket.CloseStatus(readErr) != websocket.StatusPolicyViolation {
		t.Fatalf("Gateway B forwarded observer input instead of rejecting it: %v", readErr)
	}
	select {
	case proxyErr := <-upstreamDone:
		if proxyErr == nil {
			t.Fatal("Gateway forwarded browser input to the Proxy")
		}
	case <-ctx.Done():
		t.Fatal("Proxy connection remained open after observer input")
	}

	// A ticket consumed by Gateway B must also be rejected by Gateway A: no replica-local fallback.
	replay, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(gatewayAHTTP.URL, "http")+"/sessions/"+sessionID+"/shadow", &websocket.DialOptions{HTTPHeader: browserHeaders, Subprotocols: []string{"openbastion.shadow.v1"}})
	if err != nil {
		t.Fatalf("replay handshake on Gateway A: %v", err)
	}
	defer replay.Close(websocket.StatusNormalClosure, "replay rejected")
	if err := replay.Write(ctx, websocket.MessageText, first); err != nil {
		t.Fatal(err)
	}
	messageType, data, err := replay.Read(ctx)
	if err != nil || messageType != websocket.MessageBinary {
		t.Fatalf("cross-replica replay response: type=%v err=%v", messageType, err)
	}
	end, err := screenstream.Decode(data)
	if err != nil || end.Type != screenstream.TypeEnd || end.EndCode != screenstream.EndCodeTicketInvalid {
		t.Fatalf("cross-replica replay was not rejected: %+v decode=%v", end, err)
	}
}
