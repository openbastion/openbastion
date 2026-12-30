package interfaces

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/screenstream"
	gatewayinfra "github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
)

type unusedScreenDialer struct{}

func (unusedScreenDialer) Dial(context.Context, string, string) (*websocket.Conn, error) {
	return nil, nil
}

// VNC, and RDP since ADR-0088: a screen ticket never reaches the browser.
func TestConnectVNC_HidesProxyTicketBehindOneUseHttpOnlyCookie(t *testing.T) {
	for _, protocol := range []string{"vnc", "rdp"} {
		t.Run(protocol, func(t *testing.T) { testScreenTicketHidden(t, protocol) })
	}
}

func testScreenTicketHidden(t *testing.T, protocol string) {
	expires := time.Now().Add(5 * time.Minute).UTC().Truncate(time.Second)
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method=%s", r.Method)
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["callerId"] != "operator-1" {
			t.Errorf("caller=%q", body["callerId"])
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"proxyEndpoint": "rdp-vnc-proxy:8090", "ticket": "secret-ticket-never-returned", "protocol": protocol, "expiresAt": expires})
	}))
	defer broker.Close()
	g := NewGatewayServer(nil, nil, nil, "", "", "", "", "").WithScreenAttach(unusedScreenDialer{}, false)
	r := httptest.NewRequest(http.MethodPost, "/sessions/session-1/connect", strings.NewReader("{}"))
	w := httptest.NewRecorder()
	g.handleConnectAction(w, r, broker.URL, "session-1", identity{UserID: "operator-1"})
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("cookies=%#v", cookies)
	}
	c := cookies[0]
	if c.Name != "ob_session_attach" || !c.HttpOnly || c.Secure || c.Path != "/sessions/session-1" || c.SameSite != http.SameSiteStrictMode {
		t.Fatalf("unsafe attach cookie: %#v", c)
	}
	if strings.Contains(w.Body.String(), "secret-ticket-never-returned") || strings.Contains(w.Body.String(), "rdp-vnc-proxy:8090") {
		t.Fatalf("ticket/endpoint leaked to browser: %s", w.Body.String())
	}
	var response map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response["protocol"] != protocol || response["attach"] != "/sessions/session-1/screen" {
		t.Fatalf("response=%v", response)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("the attach answer may be cached")
	}
	attachID, _ := response["attachId"].(string)
	if attachID == "" || attachID == c.Value {
		t.Fatalf("attachId=%q", attachID)
	}
	// The cookie alone attaches nothing.
	if _, err := g.screenAttaches.Consume(context.Background(), c.Value, "", "session-1", time.Now()); err == nil {
		t.Fatal("the cookie attached without a ticket")
	}

	// The second step: a ticket for the user the token names, and nobody else.
	ask := func(user, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/sessions/session-1/attach-ticket", strings.NewReader(body))
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		g.handleScreenAttachTicket(w, r, g.screenAttaches, "screen", identity{UserID: user}, "session-1", cookie.Value)
		return w
	}
	good := `{"attachId":"` + attachID + `"}`
	if w := ask("somebody-else", good, c); w.Code != http.StatusConflict {
		t.Fatalf("another user got status %d", w.Code)
	}
	if w := ask("operator-1", `{"attachId":"`+attachID+`","userId":"operator-1"}`, c); w.Code != http.StatusBadRequest {
		t.Fatalf("an unknown field got status %d", w.Code)
	}
	issued := ask("operator-1", good, c)
	var ticket terminalAttachTicketResponse
	if issued.Code != http.StatusOK || json.Unmarshal(issued.Body.Bytes(), &ticket) != nil {
		t.Fatalf("status=%d body=%s", issued.Code, issued.Body.String())
	}
	if ticket.Protocol != protocol || ticket.Channel != "screen" || ticket.AttachID != attachID || len(ticket.Ticket) < 43 || time.Until(ticket.ExpiresAt) > 30*time.Second {
		t.Fatalf("ticket=%#v", ticket)
	}
	if issued.Header().Get("Cache-Control") != "no-store" || strings.Contains(issued.Body.String(), "secret-ticket-never-returned") {
		t.Fatalf("headers=%v body=%s", issued.Header(), issued.Body.String())
	}
	attach, err := g.screenAttaches.Consume(context.Background(), c.Value, ticket.Ticket, "session-1", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if attach.Ticket != "secret-ticket-never-returned" || attach.Endpoint != "rdp-vnc-proxy:8090" {
		t.Fatalf("stored attach=%#v", attach)
	}
	_ = g.screenAttaches.Release(context.Background(), "session-1", attach.AttachID)
	if _, err := g.screenAttaches.Consume(context.Background(), c.Value, ticket.Ticket, "session-1", time.Now()); err == nil {
		t.Fatal("the attach ticket was reusable")
	}
}

func TestConnectVNC_FailsClosedWhenAttachRelayIsNotConfigured(t *testing.T) {
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"proxyEndpoint":"proxy:8090","ticket":"secret","protocol":"vnc","expiresAt":"2099-01-01T00:00:00Z"}`))
	}))
	defer broker.Close()
	g := NewGatewayServer(nil, nil, nil, "", "", "", "", "")
	w := httptest.NewRecorder()
	g.handleConnectAction(w, httptest.NewRequest(http.MethodPost, "/connect", strings.NewReader("{}")), broker.URL, "s", identity{UserID: "u"})
	if w.Code != http.StatusServiceUnavailable || strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func newWebSocketPair(t *testing.T) (*websocket.Conn, *websocket.Conn, func()) {
	t.Helper()
	accepted := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"openbastion.screen.v1"}})
		if err != nil {
			return
		}
		accepted <- conn
	}))
	url := "ws" + strings.TrimPrefix(server.URL, "http")
	client, _, err := websocket.Dial(context.Background(), url, &websocket.DialOptions{Subprotocols: []string{"openbastion.screen.v1"}})
	if err != nil {
		server.Close()
		t.Fatal(err)
	}
	var peer *websocket.Conn
	select {
	case peer = <-accepted:
	case <-time.After(time.Second):
		client.Close(websocket.StatusInternalError, "timeout")
		server.Close()
		t.Fatal("WebSocket peer was not accepted")
	}
	cleanup := func() {
		_ = client.Close(websocket.StatusNormalClosure, "test cleanup")
		_ = peer.Close(websocket.StatusNormalClosure, "test cleanup")
		server.Close()
	}
	return client, peer, cleanup
}

func TestRelayScreenWebSocketsRelaysValidatedBinaryMessagesBothWays(t *testing.T) {
	browserClient, gatewayClient, cleanupBrowser := newWebSocketPair(t)
	defer cleanupBrowser()
	proxyClient, proxyServer, cleanupProxy := newWebSocketPair(t)
	defer cleanupProxy()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- relayScreenWebSockets(ctx, gatewayClient, proxyClient) }()
	input, err := screenstream.EncodeInput(screenstream.InputEvent{Type: screenstream.InputKey, Flags: screenstream.KeyPressed, Keysym: 0x61})
	if err != nil {
		t.Fatal(err)
	}
	if err := browserClient.Write(ctx, websocket.MessageBinary, input); err != nil {
		t.Fatal(err)
	}
	readCtx, readCancel := context.WithTimeout(ctx, time.Second)
	defer readCancel()
	typ, gotInput, err := proxyServer.Read(readCtx)
	if err != nil {
		t.Fatal(err)
	}
	if typ != websocket.MessageBinary || string(gotInput) != string(input) {
		t.Fatalf("relayed input type=%v data=%x, want %x", typ, gotInput, input)
	}
	hello := screenstream.Message{Type: screenstream.TypeHello, Sequence: 0, Timestamp: time.Now().UTC(), Protocol: screenstream.ProtocolVNC, ExpiresAt: time.Now().Add(time.Minute).UTC(), SessionID: "s1"}
	frame, err := screenstream.Encode(hello)
	if err != nil {
		t.Fatal(err)
	}
	if err := proxyServer.Write(ctx, websocket.MessageBinary, frame); err != nil {
		t.Fatal(err)
	}
	typ, gotFrame, err := browserClient.Read(readCtx)
	if err != nil {
		t.Fatal(err)
	}
	if typ != websocket.MessageBinary {
		t.Fatalf("relayed frame type=%v", typ)
	}
	decoded, err := screenstream.Decode(gotFrame)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Type != screenstream.TypeHello || decoded.SessionID != "s1" {
		t.Fatalf("relayed frame=%#v", decoded)
	}
	cancel()
	_ = browserClient.Close(websocket.StatusNormalClosure, "done")
	_ = proxyServer.Close(websocket.StatusNormalClosure, "done")
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("relay did not stop after connection close")
	}
}

type screenBrowser struct {
	t   *testing.T
	g   *GatewayServer
	url string
}

func newScreenBrowser(t *testing.T, g *GatewayServer) screenBrowser {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { g.handleScreenAttach(w, r, "s1") }))
	t.Cleanup(srv.Close)
	return screenBrowser{t, g, "ws" + strings.TrimPrefix(srv.URL, "http")}
}

func (b screenBrowser) ownOrigin() string { return strings.Replace(b.url, "ws://", "http://", 1) }

// grant is what POST /connect then POST /attach-ticket give the owner.
func (b screenBrowser) grant() (cookie, ticket string) {
	b.t.Helper()
	expires := time.Now().Add(time.Minute)
	id, err := b.g.screenAttaches.Register(context.Background(), gatewayinfra.ScreenAttach{SessionID: "s1", UserID: "u1", Protocol: "vnc", Endpoint: "proxy:8090", Ticket: "ticket", ExpiresAt: expires})
	if err != nil {
		b.t.Fatal(err)
	}
	if cookie, _, err = b.g.screenAttaches.EnsureSessionCookie(context.Background(), "s1", "u1", expires); err != nil {
		b.t.Fatal(err)
	}
	if ticket, _, err = b.g.screenAttaches.IssueAttachTicket(context.Background(), cookie, "s1", "u1", id, time.Now()); err != nil {
		b.t.Fatal(err)
	}
	return cookie, ticket
}

func (b screenBrowser) dial(origin, cookie string) (*websocket.Conn, int, error) {
	headers := http.Header{"Origin": {origin}}
	if cookie != "" {
		headers.Set("Cookie", "ob_session_attach="+cookie)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, resp, err := websocket.Dial(ctx, b.url, &websocket.DialOptions{HTTPHeader: headers, Subprotocols: []string{"openbastion.screen.v1"}})
	status := 0
	if resp != nil {
		status = resp.StatusCode
	}
	if conn != nil {
		b.t.Cleanup(func() { _ = conn.CloseNow() })
	}
	return conn, status, err
}

func (b screenBrowser) say(conn *websocket.Conn, typ websocket.MessageType, message string) {
	b.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := conn.Write(ctx, typ, []byte(message)); err != nil {
		b.t.Fatal(err)
	}
}

// closedWith reads until the Gateway closes the stream.
func (b screenBrowser) closedWith(conn *websocket.Conn) websocket.StatusCode {
	b.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	for {
		if _, _, err := conn.Read(ctx); err != nil {
			return websocket.CloseStatus(err)
		}
	}
}

func attachMessage(ticket string) string { return `{"type":"attach","ticket":"` + ticket + `"}` }

// The cookie travels by itself: a page of another site must not be able to open a stream with it,
// and a refused upgrade must leave the ticket to its owner.
func TestScreenAttach_RefusesAnotherOriginWithoutSpendingTheTicket(t *testing.T) {
	dialer := &countingScreenDialer{}
	b := newScreenBrowser(t, NewGatewayServer(nil, nil, nil, "", "", "", "", "").WithScreenAttach(dialer, false))
	cookie, ticket := b.grant()
	if _, status, err := b.dial("https://evil.example", cookie); err == nil || status != http.StatusForbidden {
		t.Fatalf("another origin: status %d, err %v", status, err)
	}
	conn, _, err := b.dial(b.ownOrigin(), cookie)
	if err != nil {
		t.Fatalf("same origin refused: %v", err)
	}
	if dialer.calls() != 0 {
		t.Fatal("the proxy was reached before the ticket")
	}
	b.say(conn, websocket.MessageText, attachMessage(ticket))
	waitForDial(t, dialer, 1)

	// Named, an origin passes; nothing else does.
	dialer2 := &countingScreenDialer{}
	b2 := newScreenBrowser(t, NewGatewayServer(nil, nil, nil, "", "", "", "", "").WithScreenAttach(dialer2, false).WithScreenOrigins([]string{"*.preview.example"}))
	cookie2, ticket2 := b2.grant()
	if _, status, err := b2.dial("https://evil.example", cookie2); err == nil || status != http.StatusForbidden {
		t.Fatalf("an origin not named: status %d, err %v", status, err)
	}
	conn2, _, err := b2.dial("https://3000-abc.preview.example", cookie2)
	if err != nil {
		t.Fatalf("a named origin refused: %v", err)
	}
	b2.say(conn2, websocket.MessageText, attachMessage(ticket2))
	waitForDial(t, dialer2, 1)
}

// ADR-0201: no stream opens on the cookie alone, nor on a first message that is not exactly the
// ticket's; the proxy is never dialled for one, and the ticket stays its owner's.
func TestScreenAttach_NeedsTheCookieThenTheTicketBeforeAnyDial(t *testing.T) {
	dialer := &countingScreenDialer{}
	b := newScreenBrowser(t, NewGatewayServer(nil, nil, nil, "", "", "", "", "").WithScreenAttach(dialer, false))
	cookie, ticket := b.grant()
	for name, value := range map[string]string{"no cookie": "", "an unknown cookie": strings.Repeat("a", 64), "the ticket as a cookie": ticket} {
		if _, status, err := b.dial(b.ownOrigin(), value); err == nil || status != http.StatusUnauthorized {
			t.Errorf("%s: status %d, err %v", name, status, err)
		}
	}
	input, err := screenstream.EncodeInput(screenstream.InputEvent{Type: screenstream.InputKey, Flags: screenstream.KeyPressed, Keysym: 0x61})
	if err != nil {
		t.Fatal(err)
	}
	for name, m := range map[string]struct {
		typ  websocket.MessageType
		text string
	}{
		"an input instead of the ticket": {websocket.MessageBinary, string(input)},
		"the ticket in a binary message": {websocket.MessageBinary, attachMessage(ticket)},
		"an unknown ticket":              {websocket.MessageText, attachMessage(strings.Repeat("b", 64))},
		"the cookie as a ticket":         {websocket.MessageText, attachMessage(cookie)},
		"no type":                        {websocket.MessageText, `{"ticket":"` + ticket + `"}`},
		"another field":                  {websocket.MessageText, `{"type":"attach","ticket":"` + ticket + `","user":"u2"}`},
	} {
		conn, _, err := b.dial(b.ownOrigin(), cookie)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		b.say(conn, m.typ, m.text)
		if code := b.closedWith(conn); code != websocket.StatusPolicyViolation {
			t.Errorf("%s: closed with %v", name, code)
		}
	}
	if dialer.calls() != 0 {
		t.Fatalf("the proxy was dialled %d times without a ticket", dialer.calls())
	}
	// Its owner still attaches, once.
	conn, _, err := b.dial(b.ownOrigin(), cookie)
	if err != nil {
		t.Fatal(err)
	}
	b.say(conn, websocket.MessageText, attachMessage(ticket))
	waitForDial(t, dialer, 1)
	b.closedWith(conn)
	replay, _, err := b.dial(b.ownOrigin(), cookie)
	if err != nil {
		t.Fatal(err)
	}
	b.say(replay, websocket.MessageText, attachMessage(ticket))
	if code := b.closedWith(replay); code != websocket.StatusPolicyViolation || dialer.calls() != 1 {
		t.Fatalf("a replayed ticket: closed with %v, %d dials", code, dialer.calls())
	}
}

// A page that says nothing does not hold a stream open.
func TestScreenAttach_ClosesAStreamThatNeverSaysItsTicket(t *testing.T) {
	t.Parallel()
	b := newScreenBrowser(t, NewGatewayServer(nil, nil, nil, "", "", "", "", "").WithScreenAttach(&countingScreenDialer{}, false))
	cookie, _ := b.grant()
	conn, _, err := b.dial(b.ownOrigin(), cookie)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	b.closedWith(conn)
	if waited := time.Since(start); waited > 7*time.Second {
		t.Fatalf("a silent stream was held %s", waited)
	}
}

// One public route issues the tickets of every browser stream: a screen's does not depend on the web
// terminal being on. Once the Broker has ended the session, its cookie and ticket are void; a
// refusal of the Broker leaves them.
func TestScreenAttachTicket_ByThePublicRouteAndRevokedWithTheSession(t *testing.T) {
	brokerStatus := http.StatusForbidden
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(brokerStatus) }))
	defer broker.Close()
	g := NewGatewayServer(nil, nil, nil, "", broker.URL, "", "", "").WithScreenAttach(&countingScreenDialer{}, false)
	expires := time.Now().Add(time.Minute)
	attachID, err := g.screenAttaches.Register(context.Background(), gatewayinfra.ScreenAttach{SessionID: "s1", UserID: "u1", Protocol: "rdp", Endpoint: "proxy:8090", Ticket: "ticket", ExpiresAt: expires})
	if err != nil {
		t.Fatal(err)
	}
	cookie, _, err := g.screenAttaches.EnsureSessionCookie(context.Background(), "s1", "u1", expires)
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, cookieValue string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(`{"attachId":"`+attachID+`"}`))
		if cookieValue != "" {
			req.AddCookie(&http.Cookie{Name: "ob_session_attach", Value: cookieValue})
		}
		rec := httptest.NewRecorder()
		g.handleSessionItem(rec, req, identity{UserID: "u1"})
		return rec
	}
	for name, value := range map[string]string{"no cookie": "", "an unknown cookie": strings.Repeat("a", 64)} {
		if rec := call(http.MethodPost, "/sessions/s1/attach-ticket", value); rec.Code/100 == 2 {
			t.Fatalf("%s: a ticket was issued: %s", name, rec.Body.String())
		}
	}
	if rec := call(http.MethodGet, "/sessions/s1/attach-ticket", cookie); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET: status %d", rec.Code)
	}
	rec := call(http.MethodPost, "/sessions/s1/attach-ticket", cookie)
	var issued terminalAttachTicketResponse
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &issued) != nil || issued.Channel != "screen" || issued.Protocol != "rdp" {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if rec := call(http.MethodPost, "/sessions/s1/attach-ticket", cookie); rec.Code != http.StatusConflict {
		t.Fatalf("a second ticket for one connection: status %d", rec.Code)
	}
	if rec := call(http.MethodDelete, "/sessions/s1", ""); rec.Code != http.StatusForbidden || !holdsScreen(g, cookie) {
		t.Fatalf("a refused termination (status %d) voided the attach", rec.Code)
	}
	brokerStatus = http.StatusNoContent
	if rec := call(http.MethodDelete, "/sessions/s1", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("termination: status %d", rec.Code)
	}
	if holdsScreen(g, cookie) {
		t.Fatal("the cookie outlived the session")
	}
	if _, err := g.screenAttaches.Consume(context.Background(), cookie, issued.Ticket, "s1", time.Now()); err == nil {
		t.Fatal("the ticket outlived the session")
	}
}

type countingScreenDialer struct {
	mu sync.Mutex
	n  int
}

func (d *countingScreenDialer) Dial(context.Context, string, string) (*websocket.Conn, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.n++
	return nil, errors.New("no proxy in this test")
}

func (d *countingScreenDialer) calls() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.n
}

func waitForDial(t *testing.T, d *countingScreenDialer, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for d.calls() != want {
		if time.Now().After(deadline) {
			t.Fatalf("proxy dialled %d times, want %d", d.calls(), want)
		}
		time.Sleep(time.Millisecond)
	}
}

// What a client sends goes on only if the proxy would read it (ADR-0096 §6): a 16-byte input or a
// clipboard text, each decoded; nothing else.
func TestValidScreenInput(t *testing.T) {
	key, _ := screenstream.EncodeInput(screenstream.InputEvent{Type: screenstream.InputKey, Flags: screenstream.KeyPressed, Keysym: 0x61})
	clip, _ := screenstream.EncodeClipboardInput("pasted é €")
	relative, _ := screenstream.EncodeInput(screenstream.InputEvent{Type: screenstream.InputPointerRelative, X: uint16(0xfffc), Y: 3, Buttons: 1})
	relativeWheel := append([]byte(nil), relative...)
	relativeWheel[15] = 1
	relativeXButton := append([]byte(nil), relative...)
	relativeXButton[14] = 0x08
	malformed := append([]byte(nil), clip...)
	malformed[2] = 1
	short := append([]byte(nil), clip[:len(clip)-1]...)
	// ADR-0133: an encrypted paste goes on by its form; the Gateway cannot open it.
	in := screenstream.PasteInput{Ciphertext: make([]byte, 40)}
	in.ClientKey[0] = 0x04
	paste, err := screenstream.EncodePasteInput(in)
	if err != nil {
		t.Fatal(err)
	}
	pasteShort := append([]byte(nil), paste[:len(paste)-1]...)
	pasteReserved := append([]byte(nil), paste...)
	pasteReserved[2] = 1
	for name, c := range map[string]struct {
		data []byte
		ok   bool
	}{
		"a key":                                  {key, true},
		"relative pointer":                       {relative, true},
		"relative pointer with wheel":            {relativeWheel, false},
		"relative pointer with extended button":  {relativeXButton, false},
		"a clipboard text":                       {clip, true},
		"a clipboard text, malformed":            {malformed, false},
		"a clipboard text, truncated":            {short, false},
		"an encrypted paste":                     {paste, true},
		"an encrypted paste, truncated":          {pasteShort, false},
		"an encrypted paste, reserved bytes set": {pasteReserved, false},
		"17 bytes":                               {append(append([]byte(nil), key...), 0), false},
		"an unknown 16-byte input":               {append([]byte{1, 9}, key[2:]...), false},
	} {
		if err := validScreenInput(c.data); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A clipboard text crosses the relay as it was sent.
func TestRelayScreenWebSocketsRelaysAClipboardText(t *testing.T) {
	browserClient, gatewayClient, cleanupBrowser := newWebSocketPair(t)
	defer cleanupBrowser()
	proxyClient, proxyServer, cleanupProxy := newWebSocketPair(t)
	defer cleanupProxy()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = relayScreenWebSockets(ctx, gatewayClient, proxyClient) }()
	clip, err := screenstream.EncodeClipboardInput("pasted é €")
	if err != nil {
		t.Fatal(err)
	}
	if err := browserClient.Write(ctx, websocket.MessageBinary, clip); err != nil {
		t.Fatal(err)
	}
	readCtx, readCancel := context.WithTimeout(ctx, time.Second)
	defer readCancel()
	if _, got, err := proxyServer.Read(readCtx); err != nil || string(got) != string(clip) {
		t.Fatalf("relayed %x, %v", got, err)
	}
}

func holdsScreen(g *GatewayServer, cookie string) bool {
	held, err := g.screenAttaches.HoldsCookie(context.Background(), cookie, "s1", time.Now())
	return held && err == nil
}
