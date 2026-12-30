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
	"github.com/openbastion/openbastion/pkg/workbench"
)

// testDatabaseProxy echoes each request as the result of its id, and answers "binary" with bytes.
type testDatabaseProxy struct {
	url    string
	dialed chan string
	got    chan string
	left   chan struct{}
}

func newTestDatabaseProxy(t *testing.T) *testDatabaseProxy {
	p := &testDatabaseProxy{dialed: make(chan string, 16), got: make(chan string, 16), left: make(chan struct{}, 16)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		conn.SetReadLimit(workbench.MaxRequestBytes)
		for {
			_, data, err := conn.Read(context.Background())
			if err != nil {
				p.left <- struct{}{}
				return
			}
			p.got <- string(data)
			var request workbench.Request
			_ = json.Unmarshal(data, &request)
			switch request.Text {
			case "end":
				_ = conn.Write(context.Background(), websocket.MessageText, []byte(`{"type":"end","code":"revoked"}`))
				_ = conn.Close(websocket.StatusNormalClosure, "")
				return
			case "binary":
				_ = conn.Write(context.Background(), websocket.MessageBinary, []byte(`{}`))
			default:
				_ = conn.Write(context.Background(), websocket.MessageText, []byte(`{"type":"result","id":"`+request.ID+`"}`))
			}
		}
	}))
	t.Cleanup(srv.Close)
	p.url = srv.URL
	return p
}

func (p *testDatabaseProxy) Dial(ctx context.Context, endpoint, ticket string) (*websocket.Conn, error) {
	p.dialed <- endpoint + " " + ticket
	conn, _, err := websocket.Dial(ctx, p.url, nil)
	return conn, err
}

type workbenchClient struct {
	t      *testing.T
	g      *GatewayServer
	public string
	cookie *http.Cookie
	broker func(map[string]any) (int, map[string]any)
}

func newWorkbenchClient(t *testing.T, proxy *testDatabaseProxy) *workbenchClient {
	c := &workbenchClient{t: t, broker: func(map[string]any) (int, map[string]any) {
		return http.StatusOK, map[string]any{"proxyEndpoint": "database-proxy:8092", "ticket": "proxy-ticket-never-returned", "protocol": "postgresql", "expiresAt": time.Now().Add(time.Hour)}
	}}
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		status, answer := c.broker(body)
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(answer)
	}))
	t.Cleanup(broker.Close)
	c.g = NewGatewayServer(nil, nil, nil, "", broker.URL, "", "", "").WithScreenAttach(unusedScreenDialer{}, false).WithWorkbench(proxy)
	public := httptest.NewServer(http.HandlerFunc(c.g.handleSessionRoute))
	t.Cleanup(public.Close)
	c.public = public.URL
	return c
}

func (c *workbenchClient) call(method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if c.cookie != nil {
		r.AddCookie(c.cookie)
	}
	w := httptest.NewRecorder()
	c.g.handleSessionItem(w, r, identity{UserID: "alice"})
	return w
}

func (c *workbenchClient) connect() terminalAttachResponse {
	c.t.Helper()
	w := c.call(http.MethodPost, "/sessions/s1/connect", `{"transport":"workbench"}`)
	var out terminalAttachResponse
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &out) != nil {
		c.t.Fatalf("connect: %d %s", w.Code, w.Body)
	}
	if body := w.Body.String(); strings.Contains(body, "never-returned") || strings.Contains(body, ":8092") {
		c.t.Fatalf("the proxy's ticket or address reached the browser: %s", body)
	}
	c.cookie = w.Result().Cookies()[0]
	return out
}

func (c *workbenchClient) ticket(attachID string) string {
	c.t.Helper()
	w := c.call(http.MethodPost, "/sessions/s1/attach-ticket", `{"attachId":"`+attachID+`"}`)
	var out terminalAttachTicketResponse
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Channel != "workbench" || out.Protocol != "postgresql" {
		c.t.Fatalf("attach-ticket: %d %s", w.Code, w.Body)
	}
	return out.Ticket
}

func (c *workbenchClient) open(ticket string) *websocket.Conn {
	c.t.Helper()
	conn, _, err := websocket.Dial(context.Background(), c.public+"/sessions/s1/workbench", &websocket.DialOptions{
		HTTPHeader: http.Header{"Cookie": {c.cookie.Name + "=" + c.cookie.Value}}, Subprotocols: []string{workbench.BrowserSubprotocol}})
	if err != nil {
		c.t.Fatal(err)
	}
	c.t.Cleanup(func() { _ = conn.CloseNow() })
	c.send(conn, `{"type":"attach","ticket":"`+ticket+`"}`)
	return conn
}

func (c *workbenchClient) send(conn *websocket.Conn, message string) {
	c.t.Helper()
	if err := conn.Write(context.Background(), websocket.MessageText, []byte(message)); err != nil {
		c.t.Fatal(err)
	}
}

func (c *workbenchClient) read(conn *websocket.Conn) string {
	c.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, data, err := conn.Read(ctx)
	if err != nil {
		return "closed"
	}
	return string(data)
}

func TestWorkbench_RelaysAndKeepsTheProxyTicket(t *testing.T) {
	proxy := newTestDatabaseProxy(t)
	c := newWorkbenchClient(t, proxy)
	var asked map[string]any
	broker := c.broker
	c.broker = func(body map[string]any) (int, map[string]any) { asked = body; return broker(body) }
	attached := c.connect()
	if asked["callerId"] != "alice" || asked["transport"] != "workbench" || attached.Attach != "/sessions/s1/workbench" || attached.Channel != "workbench" || time.Until(attached.ExpiresAt) > 30*time.Second {
		t.Fatalf("asked %v, answered %+v", asked, attached)
	}
	if !c.cookie.HttpOnly || c.cookie.SameSite != http.SameSiteStrictMode || c.cookie.Path != "/sessions/s1" {
		t.Fatalf("cookie %+v", c.cookie)
	}
	ticket := c.ticket(attached.AttachID)
	conn := c.open(ticket)
	c.send(conn, `{"type":"query","id":"q1","text":"SELECT 1"}`)
	if got := c.read(conn); got != `{"type":"result","id":"q1"}` {
		t.Fatal(got)
	}
	if got := <-proxy.dialed; got != "database-proxy:8092 proxy-ticket-never-returned" {
		t.Fatal(got)
	}
	// The end is the proxy's to say, and the browser hears it.
	c.send(conn, `{"type":"query","id":"q2","text":"end"}`)
	if got := c.read(conn); got != `{"type":"end","code":"revoked"}` {
		t.Fatal(got)
	}
	if got := c.read(c.open(ticket)); got != `{"type":"end","code":"ticket_invalid"}` {
		t.Fatalf("a ticket used twice: %s", got)
	}
	if len(proxy.dialed) != 0 {
		t.Fatal("a refused attach dialled the proxy")
	}
}

func TestWorkbench_AMalformedMessageNeverReachesTheProxy(t *testing.T) {
	for name, message := range map[string]string{
		"an unknown field": `{"type":"query","id":"q","text":"x","mode":"read_write"}`,
		"not JSON":         `DROP`,
		"an unknown type":  `{"type":"ready","id":"q"}`,
	} {
		t.Run(name, func(t *testing.T) {
			proxy := newTestDatabaseProxy(t)
			c := newWorkbenchClient(t, proxy)
			conn := c.open(c.ticket(c.connect().AttachID))
			c.send(conn, message)
			if got := c.read(conn); got != `{"type":"end","code":"malformed_message"}` {
				t.Fatal(got)
			}
			select {
			case <-proxy.left:
				if len(proxy.got) != 0 {
					t.Fatalf("the proxy read %q", <-proxy.got)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the proxy's channel stayed open")
			}
		})
	}
	proxy := newTestDatabaseProxy(t)
	c := newWorkbenchClient(t, proxy)
	conn := c.open(c.ticket(c.connect().AttachID))
	c.send(conn, `{"type":"query","id":"q","text":"binary"}`)
	if got := c.read(conn); got != `{"type":"end","code":"malformed_message"}` {
		t.Fatalf("a proxy that speaks another language: %s", got)
	}
}

func TestWorkbench_FourConnectionsForASessionAndNoMore(t *testing.T) {
	proxy := newTestDatabaseProxy(t)
	c := newWorkbenchClient(t, proxy)
	conns := []*websocket.Conn{}
	for range workbench.MaxConnectionsPerSession {
		conn := c.open(c.ticket(c.connect().AttachID))
		c.send(conn, `{"type":"query","id":"q","text":"x"}`)
		c.read(conn)
		conns = append(conns, conn)
	}
	if w := c.call(http.MethodPost, "/sessions/s1/connect", `{"transport":"workbench"}`); w.Code != http.StatusConflict || strings.Contains(w.Body.String(), "never-returned") {
		t.Fatalf("a fifth: %d %s", w.Code, w.Body)
	}
	_ = conns[0].Close(websocket.StatusNormalClosure, "")
	deadline := time.Now().Add(5 * time.Second)
	for c.call(http.MethodPost, "/sessions/s1/connect", `{"transport":"workbench"}`).Code != http.StatusOK {
		if time.Now().After(deadline) {
			t.Fatal("the place of a closed connection was not given back")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestWorkbench_TheEndOfTheSessionVoidsItsTickets(t *testing.T) {
	proxy := newTestDatabaseProxy(t)
	c := newWorkbenchClient(t, proxy)
	ticket := c.ticket(c.connect().AttachID)
	if w := c.call(http.MethodDelete, "/sessions/s1", ""); w.Code != http.StatusNoContent {
		t.Fatal(w.Code)
	}
	if _, resp, err := websocket.Dial(context.Background(), c.public+"/sessions/s1/workbench", &websocket.DialOptions{
		HTTPHeader: http.Header{"Cookie": {c.cookie.Name + "=" + c.cookie.Value}}, Subprotocols: []string{workbench.BrowserSubprotocol}}); err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("%v, ticket %d bytes", err, len(ticket))
	}
}

func TestConnect_ANativeDatabaseClientIsGivenItsOwnTicketAndNothingInternal(t *testing.T) {
	c := newWorkbenchClient(t, newTestDatabaseProxy(t))
	answer := map[string]any{"protocol": "postgresql", "proxyEndpoint": "bastion.example.org:5433", "proxyControlEndpoint": "internal:8092", "ticket": "native-ticket", "expiresAt": time.Now().Add(time.Minute), "databaseUser": "app", "databaseName": "shop", "other": "unknown"}
	c.broker = func(map[string]any) (int, map[string]any) { return http.StatusOK, answer }
	w := c.call(http.MethodPost, "/sessions/s1/connect", `{"transport":"native"}`)
	var got map[string]any
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got) != 6 || got["ticket"] != "native-ticket" || got["proxyEndpoint"] != "bastion.example.org:5433" || got["databaseUser"] != "app" || got["databaseName"] != "shop" ||
		strings.Contains(w.Body.String(), "internal") || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for _, protocol := range databaseProtocols {
		answer["protocol"] = protocol
		if w := c.call(http.MethodPost, "/sessions/s1/connect", `{"transport":"native"}`); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"protocol":"`+protocol+`"`) {
			t.Errorf("%s: %d %s", protocol, w.Code, w.Body)
		}
	}
	for _, body := range []string{`{}`, `{"transport":"web_terminal"}`} { // it has to be asked for
		if w := c.call(http.MethodPost, "/sessions/s1/connect", body); w.Code == http.StatusOK || strings.Contains(w.Body.String(), "native-ticket") {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	for field, value := range map[string]any{"protocol": "oracle", "databaseUser": "", "databaseName": "", "proxyEndpoint": "", "expiresAt": time.Now().Add(-time.Second)} {
		right := answer[field]
		answer[field] = value
		if w := c.call(http.MethodPost, "/sessions/s1/connect", `{"transport":"native"}`); w.Code == http.StatusOK || strings.Contains(w.Body.String(), "native-ticket") {
			t.Errorf("%s %v: %d %s", field, value, w.Code, w.Body)
		}
		answer[field] = right
	}
}

// A database never opens as if it were SSH: the proxy's ticket would be the browser's.
func TestConnect_ADatabaseTicketIsNeverGivenToANativeClient(t *testing.T) {
	c := newWorkbenchClient(t, newTestDatabaseProxy(t))
	for _, body := range []string{`{}`, `{"transport":"native"}`, `{"transport":"web_terminal"}`} {
		if w := c.call(http.MethodPost, "/sessions/s1/connect", body); w.Code == http.StatusOK || strings.Contains(w.Body.String(), "never-returned") {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	broker := c.broker
	c.broker = func(b map[string]any) (int, map[string]any) {
		status, answer := broker(b)
		answer["protocol"] = "ssh"
		return status, answer
	}
	if w := c.call(http.MethodPost, "/sessions/s1/connect", `{"transport":"workbench"}`); w.Code != http.StatusServiceUnavailable {
		t.Errorf("SSH in the workbench: %d", w.Code)
	}
	c.g.workbenchDialer = nil
	if w := c.call(http.MethodPost, "/sessions/s1/connect", `{"transport":"workbench"}`); w.Code != http.StatusServiceUnavailable {
		t.Errorf("no dialer: %d", w.Code)
	}
}

func TestWorkbench_AnotherOriginOpensNothing(t *testing.T) {
	proxy := newTestDatabaseProxy(t)
	c := newWorkbenchClient(t, proxy)
	c.ticket(c.connect().AttachID)
	_, resp, err := websocket.Dial(context.Background(), c.public+"/sessions/s1/workbench", &websocket.DialOptions{
		HTTPHeader: http.Header{"Cookie": {c.cookie.Name + "=" + c.cookie.Value}, "Origin": {"https://evil.example"}}, Subprotocols: []string{workbench.BrowserSubprotocol}})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden || len(proxy.dialed) != 0 {
		t.Fatalf("%v, %v, %d dial(s)", err, resp, len(proxy.dialed))
	}
}

func TestWorkbench_TheConnectionsOfAPersonAreRateLimited(t *testing.T) {
	proxy := newTestDatabaseProxy(t)
	c := newWorkbenchClient(t, proxy)
	for ok := true; ok; ok, _ = c.g.workbenchAttaches.AllowUpgrade(context.Background(), "alice", time.Now()) {
	}
	if got := c.read(c.open(c.ticket(c.connect().AttachID))); got != `{"type":"end","code":"rate_limited"}` || len(proxy.dialed) != 0 {
		t.Fatalf("%s, %d dial(s)", got, len(proxy.dialed))
	}
}
