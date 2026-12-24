package interfaces

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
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

type realTakeoverDialer struct{ url string }

func (d realTakeoverDialer) DialTakeover(ctx context.Context, _, _ string) (*websocket.Conn, error) {
	conn, _, err := websocket.Dial(ctx, d.url, nil)
	return conn, err
}

// The Gateway filters before the proxy: what it refuses, the proxy never sees, so it is the one to
// say it. The takeover ends either way, audited or not.
func TestGatewayTakeover_AuditsEachForbiddenInputAndRelaysNone(t *testing.T) {
	key, _ := screenstream.EncodeInput(screenstream.InputEvent{Type: screenstream.InputKey, Flags: screenstream.KeyPressed, Keysym: 'a'})
	resize, _ := screenstream.EncodeInput(screenstream.InputEvent{Type: screenstream.InputResize, X: 800, Y: 600})
	for name, test := range map[string]struct {
		typ        websocket.MessageType
		data       []byte
		want       string
		auditFails bool
	}{
		"text":              {websocket.MessageText, key, "not_binary", false},
		"password":          {websocket.MessageBinary, []byte(strings.Repeat("S3cret", 40)), "message_too_large", false},
		"resize":            {websocket.MessageBinary, resize, "forbidden_type", false},
		"truncated":         {websocket.MessageBinary, key[:5], "malformed", false},
		"audit unavailable": {websocket.MessageBinary, resize, "forbidden_type", true},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			events := make(chan string, 4)
			audit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				events <- r.URL.Path + " " + string(body)
				if test.auditFails {
					w.WriteHeader(http.StatusServiceUnavailable)
				}
			}))
			defer audit.Close()
			relayed := make(chan int, 4)
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer conn.CloseNow()
				hello, _ := screenstream.Encode(screenstream.Message{Type: screenstream.TypeHello, SessionID: "session-1", Protocol: screenstream.ProtocolRDP, Timestamp: time.Now().UTC(), ExpiresAt: time.Now().Add(time.Minute).UTC()})
				_ = conn.Write(r.Context(), websocket.MessageBinary, hello)
				for {
					_, data, err := conn.Read(r.Context())
					if err != nil {
						close(relayed)
						return
					}
					relayed <- len(data)
				}
			}))
			defer proxy.Close()

			g := NewGatewayServer(nil, nil, nil, "", "", "", "", "").WithAuditServiceURL(audit.URL)
			g.httpClient = audit.Client()
			store := infrastructure.NewShadowAttachRegistry()
			g.WithTakeoverAttach(realTakeoverDialer{proxy.URL}, store, false)
			cookie, ticket, err := store.RegisterContext(ctx, infrastructure.ShadowAttach{SessionID: "session-1", UserID: "verified-admin", RequestID: "tak_1", Endpoint: "proxy.internal:8090", ProxyTicket: "proxy-only", ExpiresAt: time.Now().Add(20 * time.Second)})
			if err != nil {
				t.Fatal(err)
			}
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { g.handleTakeoverAttach(w, r, "session-1") }))
			defer gateway.Close()
			client, _, err := websocket.Dial(ctx, gateway.URL, &websocket.DialOptions{Subprotocols: []string{"openbastion.screen.v1"}, HTTPHeader: http.Header{"Cookie": {"ob_takeover_attach=" + cookie}}})
			if err != nil {
				t.Fatal(err)
			}
			defer client.CloseNow()
			first, _ := json.Marshal(takeoverAttachFirstMessage{Ticket: ticket})
			if err := client.Write(ctx, websocket.MessageText, first); err != nil {
				t.Fatal(err)
			}
			if _, _, err := client.Read(ctx); err != nil { // the HELLO
				t.Fatal(err)
			}
			if err := client.Write(ctx, test.typ, test.data); err != nil {
				t.Fatal(err)
			}
			if _, _, err := client.Read(ctx); err == nil {
				t.Fatal("the channel stayed open after a refusal")
			}
			if n, open := <-relayed; open {
				t.Fatalf("a refused input of %d bytes reached the proxy", n)
			}
			select {
			case got := <-events:
				path, body, _ := strings.Cut(got, " ")
				var event gatewayAuditEventRequest
				if err := json.Unmarshal([]byte(body), &event); err != nil {
					t.Fatal(err)
				}
				want := gatewayAuditEventRequest{ActorID: "verified-admin", Action: "session.takeover_input_refused", ResourceType: "session", ResourceID: "session-1",
					Details: map[string]string{"protocol": "rdp", "actor_kind": "administrator", "takeover_request_id": "tak_1", "reason": test.want}}
				if path != "/audit/v1/emit-event" || !reflect.DeepEqual(event, want) {
					t.Fatalf("%s %+v\nwant %+v", path, event, want)
				}
			case <-ctx.Done():
				t.Fatal("the refusal was not audited")
			}
		})
	}
}

// Every nested action the Gateway handles must first be a route: a handler no path reaches is a
// takeover nobody can open.
func TestGatewayTakeover_EveryNestedActionIsARoute(t *testing.T) {
	for _, action := range []string{"decision", "restore", "attach", "notification-ack"} {
		path := "takeover-requests/tak_1/" + action
		if id, got, ok := splitSessionPath("/sessions/session-1/" + path); !ok || id != "session-1" || got != path {
			t.Errorf("%s: %q %q %v", action, id, got, ok)
		}
	}
	for _, path := range []string{"takeover-requests/tak_1/start", "takeover-requests/tak_1/x/attach", "takeover-requests/attach"} {
		if _, _, ok := splitSessionPath("/sessions/session-1/" + path); ok {
			t.Errorf("%s is a route", path)
		}
	}
}

// The administrator sees what the proxy sends: a frame and the END name no session, only the HELLO does.
func TestGatewayTakeover_RelaysTheScreenOfItsSessionAlone(t *testing.T) {
	now := time.Now().UTC()
	hello := func(session string) screenstream.Message {
		return screenstream.Message{Type: screenstream.TypeHello, SessionID: session, Protocol: screenstream.ProtocolVNC, Timestamp: now, ExpiresAt: now.Add(time.Minute)}
	}
	frame := screenstream.Message{Type: screenstream.TypeFrame, Sequence: 1, Timestamp: now, Width: 1, Height: 1, PNG: gatewayShadowPNG(t)}
	end := screenstream.Message{Type: screenstream.TypeEnd, Sequence: 2, Timestamp: now, Text: "session_expired", EndCode: screenstream.EndCodeSessionExpired}
	for name, test := range map[string]struct {
		sent []screenstream.Message
		want int
	}{
		"its session":            {[]screenstream.Message{hello("session-1"), frame, end}, 3},
		"another session":        {[]screenstream.Message{hello("session-2"), frame, end}, 0},
		"a second HELLO":         {[]screenstream.Message{hello("session-1"), hello("session-1"), frame}, 1},
		"a frame before a HELLO": {[]screenstream.Message{frame, hello("session-1")}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer conn.CloseNow()
				for _, message := range test.sent {
					data, err := screenstream.Encode(message)
					if err != nil {
						t.Error(err)
						return
					}
					_ = conn.Write(r.Context(), websocket.MessageBinary, data)
				}
				_, _, _ = conn.Read(r.Context())
			}))
			defer proxy.Close()
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				client, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer client.Close(websocket.StatusNormalClosure, "")
				upstream, err := realTakeoverDialer{proxy.URL}.DialTakeover(r.Context(), "", "")
				if err != nil {
					t.Error(err)
					return
				}
				defer upstream.CloseNow()
				_ = relayTakeoverWebSockets(r.Context(), client, upstream, "session-1", func(screenstream.Protocol, string) {})
			}))
			defer gateway.Close()
			client, _, err := websocket.Dial(ctx, gateway.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer client.CloseNow()
			got := 0
			for {
				if _, _, err := client.Read(ctx); err != nil {
					break
				}
				got++
			}
			if got != test.want {
				t.Fatalf("%d message(s) relayed, want %d", got, test.want)
			}
		})
	}
}
