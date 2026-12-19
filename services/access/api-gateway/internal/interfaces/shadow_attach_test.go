package interfaces

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/screenstream"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
)

type fakeShadowScreenDialer struct{ upstreamURL, endpoint, ticket string }

func (d *fakeShadowScreenDialer) DialShadow(ctx context.Context, endpoint, ticket string) (*websocket.Conn, error) {
	d.endpoint, d.ticket = endpoint, ticket
	conn, _, err := websocket.Dial(ctx, d.upstreamURL, &websocket.DialOptions{Subprotocols: []string{"openbastion.shadow.v1"}})
	return conn, err
}
func gatewayShadowPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{R: 1, G: 2, B: 3, A: 255})
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

type unavailableShadowAttachStore struct {
	infrastructure.ShadowAttachStore
}

func (unavailableShadowAttachStore) RegisterContext(context.Context, infrastructure.ShadowAttach) (string, string, error) {
	return "", "", context.DeadlineExceeded
}

func TestGatewayShadowAttachTicketRollsBackBrokerObservationWhenRegistryFails(t *testing.T) {
	var rollbackBody map[string]any
	var rollbackCalls int
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sessions/session-1/shadow-attach-ticket":
			_ = json.NewEncoder(w).Encode(brokerShadowAttachTicket{ProxyTicket: "proxy-only", ProxyEndpoint: "proxy.internal:8090", RequestID: "shd_0123456789abcdef0123456789abcdef", ExpiresAt: time.Now().Add(20 * time.Second)})
		case "/sessions/session-1/shadow-requests/shd_0123456789abcdef0123456789abcdef/end":
			rollbackCalls++
			if err := json.NewDecoder(r.Body).Decode(&rollbackBody); err != nil {
				t.Error(err)
			}
			w.WriteHeader(http.StatusOK)
		default:
			t.Errorf("unexpected Broker route %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer broker.Close()
	g := NewGatewayServer(nil, nil, nil, "", broker.URL, "", "", "")
	g.httpClient = broker.Client()
	g.WithShadowAttach(&fakeShadowScreenDialer{}, unavailableShadowAttachStore{}, false)
	w := httptest.NewRecorder()
	g.handleShadowAttachTicket(w, httptest.NewRequest(http.MethodPost, "/sessions/session-1/shadow-attach-ticket", nil), identity{UserID: "verified-observer", Roles: []string{"auditor"}}, "session-1")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if rollbackCalls != 1 || rollbackBody["callerId"] != "verified-observer" {
		t.Fatalf("rollback calls=%d body=%v", rollbackCalls, rollbackBody)
	}
	roles, ok := rollbackBody["actorRoles"].([]any)
	if !ok || len(roles) != 1 || roles[0] != "auditor" {
		t.Fatalf("rollback roles=%v", rollbackBody["actorRoles"])
	}
	if w.Header().Get("Set-Cookie") != "" {
		t.Fatalf("failed registration issued a browser cookie: %q", w.Header().Get("Set-Cookie"))
	}
}

func TestGatewayShadowAttachTicketExchangesProxyCapabilityForBrowserTicket(t *testing.T) {
	now := time.Now().UTC()
	var received shadowAttachTicketRequest
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/sessions/session-1/shadow-attach-ticket" {
			t.Errorf("broker route %s %s", r.Method, r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(brokerShadowAttachTicket{ProxyTicket: "never-return-this-proxy-secret", ProxyEndpoint: "proxy.internal:8090", RequestID: "shd_0123456789abcdef0123456789abcdef", ExpiresAt: now.Add(30 * time.Second)})
	}))
	defer broker.Close()
	g := NewGatewayServer(nil, nil, nil, "", broker.URL, "", "", "")
	g.httpClient = broker.Client()
	g.screenCookieSecure = false
	g.screenOrigins = []string{"example.test"}
	g.WithShadowAttach(&fakeShadowScreenDialer{}, infrastructure.NewShadowAttachRegistry(), false)
	w := httptest.NewRecorder()
	g.handleShadowAttachTicket(w, httptest.NewRequest(http.MethodPost, "/sessions/session-1/shadow-attach-ticket", nil), identity{UserID: "observer", Roles: []string{"auditor"}}, "session-1")
	if w.Code != http.StatusCreated || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status=%d headers=%v body=%s", w.Code, w.Header(), w.Body.String())
	}
	if received.CallerID != "observer" || len(received.ActorRoles) != 1 || received.ActorRoles[0] != "auditor" {
		t.Fatalf("caller identity not derived from verified JWT: %+v", received)
	}
	var public shadowAttachPublicResponse
	if err := json.Unmarshal(w.Body.Bytes(), &public); err != nil {
		t.Fatal(err)
	}
	if public.Ticket == "" || public.Ticket == "never-return-this-proxy-secret" || strings.Contains(w.Body.String(), "proxy.internal") || strings.Contains(w.Body.String(), "never-return-this-proxy-secret") {
		t.Fatalf("Proxy capability leaked: %s", w.Body.String())
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "ob_shadow_attach" || !cookies[0].HttpOnly || cookies[0].Path != "/sessions/session-1/shadow" || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("unsafe Shadow cookie: %+v", cookies)
	}
	attach, err := g.shadowAttaches.ConsumeContext(context.Background(), cookies[0].Value, public.Ticket, "session-1", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if attach.ProxyTicket != "never-return-this-proxy-secret" || attach.Endpoint != "proxy.internal:8090" || attach.UserID != "observer" {
		t.Fatalf("server-side capability not retained: %+v", attach)
	}
}

func TestGatewayShadowWebSocketRelaysFramesOneWayAndRejectsBrowserInput(t *testing.T) {
	upstreamInput := make(chan error, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"openbastion.shadow.v1"}})
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "upstream done")
		now := time.Now().UTC()
		hello := screenstream.Message{Type: screenstream.TypeHello, SessionID: "session-2", Protocol: screenstream.ProtocolRDP, Timestamp: now, ExpiresAt: now.Add(time.Hour)}
		data, encodeErr := screenstream.Encode(hello)
		if encodeErr != nil {
			upstreamInput <- encodeErr
			return
		}
		if err := conn.Write(r.Context(), websocket.MessageBinary, data); err != nil {
			return
		}
		frame := screenstream.Message{Type: screenstream.TypeFrame, Sequence: 1, Timestamp: now, Width: 1, Height: 1, PNG: gatewayShadowPNG(t)}
		data, encodeErr = screenstream.Encode(frame)
		if encodeErr != nil {
			upstreamInput <- encodeErr
			return
		}
		if err := conn.Write(r.Context(), websocket.MessageBinary, data); err != nil {
			return
		}
		_, _, readErr := conn.Read(r.Context())
		upstreamInput <- readErr
	}))
	defer upstream.Close()
	g := NewGatewayServer(nil, nil, nil, "", "", "", "", "")
	g.screenOrigins = []string{"example.test"}
	dialer := &fakeShadowScreenDialer{upstreamURL: "ws" + strings.TrimPrefix(upstream.URL, "http")}
	g.WithShadowAttach(dialer, infrastructure.NewShadowAttachRegistry(), false)
	cookie, ticket, err := g.shadowAttaches.RegisterContext(context.Background(), infrastructure.ShadowAttach{SessionID: "session-2", UserID: "observer", RequestID: "shd_2", Endpoint: "proxy.internal:8090", ProxyTicket: "proxy-only-secret", ExpiresAt: time.Now().Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { g.handleShadowAttach(w, r, "session-2") }))
	defer gateway.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(gateway.URL, "http"), &websocket.DialOptions{HTTPHeader: http.Header{"Origin": []string{"https://example.test"}, "Cookie": []string{"ob_shadow_attach=" + cookie}}, Subprotocols: []string{"openbastion.shadow.v1"}})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close(websocket.StatusNormalClosure, "test done")
	if err := client.Write(ctx, websocket.MessageText, []byte(`{"ticket":"`+ticket+`"}`)); err != nil {
		t.Fatal(err)
	}
	read := func() screenstream.Message {
		typ, data, err := client.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if typ != websocket.MessageBinary {
			t.Fatalf("message type=%v", typ)
		}
		message, err := screenstream.Decode(data)
		if err != nil {
			t.Fatal(err)
		}
		return message
	}
	hello := read()
	if hello.Type != screenstream.TypeHello {
		t.Fatalf("unsafe Shadow HELLO: %+v", hello)
	}
	frame := read()
	if frame.Type != screenstream.TypeFrame || len(frame.PNG) == 0 {
		t.Fatalf("frame: %+v", frame)
	}
	if dialer.endpoint != "proxy.internal:8090" || dialer.ticket != "proxy-only-secret" {
		t.Fatalf("wrong upstream capability: %+v", dialer)
	}
	if err := client.Write(ctx, websocket.MessageBinary, []byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	_, _, err = client.Read(ctx)
	if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Fatalf("client input not rejected: %v (status %d)", err, websocket.CloseStatus(err))
	}
	select {
	case readErr := <-upstreamInput:
		if readErr == nil {
			t.Fatal("Gateway forwarded browser input to the Proxy")
		}
	case <-ctx.Done():
		t.Fatal("upstream did not close after observer input")
	}
}

func TestGatewayShadowAttachRejectsInvalidBrokerEndpointAndTicketMessage(t *testing.T) {
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(brokerShadowAttachTicket{ProxyTicket: "proxy", ProxyEndpoint: "https://attacker.invalid/path", RequestID: "r", ExpiresAt: time.Now().Add(time.Minute)})
	}))
	defer broker.Close()
	g := NewGatewayServer(nil, nil, nil, "", broker.URL, "", "", "")
	g.httpClient = broker.Client()
	g.WithShadowAttach(&fakeShadowScreenDialer{}, infrastructure.NewShadowAttachRegistry(), false)
	w := httptest.NewRecorder()
	g.handleShadowAttachTicket(w, httptest.NewRequest(http.MethodPost, "/sessions/s/shadow-attach-ticket", nil), identity{UserID: "u"}, "s")
	if w.Code != http.StatusBadGateway {
		t.Fatalf("untrusted proxy endpoint accepted: %d %s", w.Code, w.Body.String())
	}
}

func TestGatewayShadowNotificationAckUsesVerifiedJWTIdentity(t *testing.T) {
	var got map[string]string
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/sessions/session-1/shadow-requests/shd-1/notification-ack" {
			t.Errorf("broker route %s %s", r.Method, r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"changed":true}`))
	}))
	defer broker.Close()
	g := NewGatewayServer(nil, nil, nil, "", broker.URL, "", "", "")
	g.httpClient = broker.Client()
	w := httptest.NewRecorder()
	g.handleSessionItem(w, httptest.NewRequest(http.MethodPost, "/sessions/session-1/shadow-requests/shd-1/notification-ack", strings.NewReader("")), identity{UserID: "verified-requester"})
	if w.Code != http.StatusOK || got["callerId"] != "verified-requester" {
		t.Fatalf("notification ack status=%d body=%s forwarded=%v", w.Code, w.Body.String(), got)
	}
	bad := httptest.NewRecorder()
	g.handleSessionItem(bad, httptest.NewRequest(http.MethodPost, "/sessions/session-1/shadow-requests/shd-1/notification-ack", strings.NewReader(`{"callerId":"forged"}`)), identity{UserID: "verified-requester"})
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("client caller identity accepted: %d %s", bad.Code, bad.Body.String())
	}
}
