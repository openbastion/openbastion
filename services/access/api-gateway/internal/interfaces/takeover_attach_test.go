package interfaces

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/screenstream"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
)

type fakeTakeoverScreenDialer struct{ endpoint, ticket string }

func (d *fakeTakeoverScreenDialer) DialTakeover(_ context.Context, endpoint, ticket string) (*websocket.Conn, error) {
	d.endpoint, d.ticket = endpoint, ticket
	return nil, context.DeadlineExceeded
}

type unavailableTakeoverAttachStore struct {
	infrastructure.ShadowAttachStore
}

func (unavailableTakeoverAttachStore) RegisterContext(context.Context, infrastructure.ShadowAttach) (string, string, error) {
	return "", "", context.DeadlineExceeded
}

func TestGatewayTakeoverAttachTicketExchangesProxyTicketForIsolatedBrowserTicket(t *testing.T) {
	now := time.Now().UTC()
	var caller map[string]any
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/sessions/session-1/takeover-requests/tak_1/start" {
			t.Errorf("broker route %s %s", r.Method, r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&caller); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(brokerTakeoverAttach{ProxyTicket: "proxy-only-secret", ProxyEndpoint: "proxy.internal:8090", RequestID: "tak_1", ExpiresAt: now.Add(20 * time.Second)})
	}))
	defer broker.Close()
	g := NewGatewayServer(nil, nil, nil, "", broker.URL, "", "", "")
	g.httpClient = broker.Client()
	g.screenOrigins = []string{"example.test"}
	store := infrastructure.NewShadowAttachRegistry()
	dialer := &fakeTakeoverScreenDialer{}
	g.WithTakeoverAttach(dialer, store, false)
	w := httptest.NewRecorder()
	g.handleTakeoverAttachTicket(w, httptest.NewRequest(http.MethodPost, "/sessions/session-1/takeover-requests/tak_1/attach", nil), identity{UserID: "verified-admin", Roles: []string{"platform-admin"}}, "session-1", "tak_1")
	if w.Code != http.StatusCreated || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status=%d headers=%v body=%s", w.Code, w.Header(), w.Body.String())
	}
	if caller["callerId"] != "verified-admin" {
		t.Fatalf("caller identity=%v", caller)
	}
	var public takeoverAttachPublicResponse
	if err := json.Unmarshal(w.Body.Bytes(), &public); err != nil {
		t.Fatal(err)
	}
	if public.Ticket == "" || public.Ticket == "proxy-only-secret" || public.Attach != "/sessions/session-1/takeover" || strings.Contains(w.Body.String(), "proxy.internal") || strings.Contains(w.Body.String(), "proxy-only-secret") {
		t.Fatalf("proxy capability leaked: %s", w.Body.String())
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "ob_takeover_attach" || !cookies[0].HttpOnly || cookies[0].Path != public.Attach || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("unsafe takeover cookie: %+v", cookies)
	}
	attach, err := store.ConsumeContext(context.Background(), cookies[0].Value, public.Ticket, "session-1", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if attach.ProxyTicket != "proxy-only-secret" || attach.Endpoint != "proxy.internal:8090" || attach.UserID != "verified-admin" || attach.RequestID != "tak_1" {
		t.Fatalf("server-side capability=%+v", attach)
	}
}

func TestGatewayTakeoverAttachTicketRollsBackWhenRegistryUnavailable(t *testing.T) {
	rollbackCalls := 0
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sessions/session-1/takeover-requests/tak_2/start":
			_ = json.NewEncoder(w).Encode(brokerTakeoverAttach{ProxyTicket: "proxy", ProxyEndpoint: "proxy.internal:8090", RequestID: "tak_2", ExpiresAt: time.Now().Add(20 * time.Second)})
		case "/sessions/session-1/takeover-requests/tak_2/restore":
			rollbackCalls++
			w.WriteHeader(http.StatusOK)
		default:
			t.Errorf("unexpected broker path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer broker.Close()
	g := NewGatewayServer(nil, nil, nil, "", broker.URL, "", "", "")
	g.httpClient = broker.Client()
	g.WithTakeoverAttach(&fakeTakeoverScreenDialer{}, unavailableTakeoverAttachStore{}, false)
	w := httptest.NewRecorder()
	g.handleTakeoverAttachTicket(w, httptest.NewRequest(http.MethodPost, "/sessions/session-1/takeover-requests/tak_2/attach", nil), identity{UserID: "admin", Roles: []string{"platform-admin"}}, "session-1", "tak_2")
	if w.Code != http.StatusServiceUnavailable || rollbackCalls != 1 || w.Header().Get("Set-Cookie") != "" {
		t.Fatalf("status=%d rollback=%d cookie=%q body=%s", w.Code, rollbackCalls, w.Header().Get("Set-Cookie"), w.Body.String())
	}
}

func TestGatewayTakeoverInputAllowsOnlyKeyboardPointerAndReleaseAll(t *testing.T) {
	for name, event := range map[string]screenstream.InputEvent{
		"key":              {Type: screenstream.InputKey, Flags: screenstream.KeyPressed, Keysym: 0x61},
		"pointer":          {Type: screenstream.InputPointer, X: 2, Y: 3},
		"relative pointer": {Type: screenstream.InputPointerRelative, X: 2, Y: 3},
		"release all":      {Type: screenstream.InputReleaseAll},
	} {
		data, err := screenstream.EncodeInput(event)
		if err != nil {
			t.Fatal(err)
		}
		if err := validTakeoverScreenInput(data); err != nil {
			t.Errorf("%s rejected: %v", name, err)
		}
	}
	resize, _ := screenstream.EncodeInput(screenstream.InputEvent{Type: screenstream.InputResize, X: 800, Y: 600})
	if err := validTakeoverScreenInput(resize); err == nil {
		t.Fatal("resize channel accepted")
	}
	if err := validTakeoverScreenInput(make([]byte, screenstream.InputMessageSize+1)); err == nil {
		t.Fatal("clipboard/paste-sized payload accepted")
	}
}
