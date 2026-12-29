package interfaces

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/terminalstream"
)

// kubernetesProxyFake is the Kubernetes Proxy at the other end of the dialer.
type kubernetesProxyFake struct {
	gateway                   *GatewayServer // the one that dials it
	url                       string
	channel, endpoint, ticket string
}

func (d *kubernetesProxyFake) Dial(context.Context, string, string) (*websocket.Conn, error) {
	return nil, errors.New("the SSH proxy was dialled")
}

func (d *kubernetesProxyFake) DialChannel(ctx context.Context, endpoint, ticket, channel string) (*websocket.Conn, error) {
	d.channel, d.endpoint, d.ticket = channel, endpoint, ticket
	conn, _, err := websocket.Dial(ctx, d.url, nil)
	return conn, err
}

// kubernetesTerminal opens the terminal of a Kubernetes session, as a browser does.
func kubernetesTerminal(t *testing.T, proxy func(context.Context, *websocket.Conn)) (*websocket.Conn, *kubernetesProxyFake, string) {
	t.Helper()
	return kubernetesTerminalUntil(t, time.Now().Add(time.Minute), proxy)
}

func kubernetesTerminalUntil(t *testing.T, end time.Time, proxy func(context.Context, *websocket.Conn)) (*websocket.Conn, *kubernetesProxyFake, string) {
	t.Helper()
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"proxyEndpoint": "kubernetes-proxy:8093", "proxyControlEndpoint": "kubernetes-proxy:8093", "ticket": "proxy-secret-never-return", "protocol": "kubernetes", "expiresAt": end})
	}))
	t.Cleanup(broker.Close)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		proxy(r.Context(), conn)
	}))
	t.Cleanup(upstream.Close)
	dialer := &kubernetesProxyFake{url: upstream.URL}
	g := NewGatewayServer(nil, nil, nil, "", "", "", "", "").WithSSHTerminalAttach(dialer, false).WithSSHSFTPEnabled(true)
	dialer.gateway = g
	connected := httptest.NewRecorder()
	g.handleConnectAction(connected, httptest.NewRequest("POST", "/sessions/s/connect", strings.NewReader(`{"transport":"web_terminal"}`)), broker.URL, "s", identity{UserID: "operator"})
	var attach terminalAttachResponse
	if connected.Code != 200 || json.Unmarshal(connected.Body.Bytes(), &attach) != nil || attach.Protocol != "kubernetes" || attach.Channel != "terminal" || attach.Attach != "/sessions/s/terminal" {
		t.Fatalf("connect: %d %s", connected.Code, connected.Body)
	}
	if body := connected.Body.String(); strings.Contains(body, "proxy-secret") || strings.Contains(body, ":8093") {
		t.Fatalf("the browser is told %s", body)
	}
	ask := func(channel string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/sessions/s/attach-ticket", strings.NewReader(`{"attachId":"`+attach.AttachID+`"}`))
		r.AddCookie(connected.Result().Cookies()[0])
		w := httptest.NewRecorder()
		g.handleSSHTerminalAttachTicket(w, r, identity{UserID: "operator"}, "s", channel)
		return w
	}
	if w := ask("sftp"); w.Code != http.StatusConflict {
		t.Fatalf("a file ticket for a shell in a pod: %d", w.Code)
	}
	var ticket terminalAttachTicketResponse
	if w := ask("terminal"); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &ticket) != nil || ticket.Protocol != "kubernetes" || ticket.Channel != "terminal" {
		t.Fatalf("ticket: %d %s", w.Code, w.Body)
	}
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { g.handleSSHTerminalAttach(w, r, "s", "terminal") }))
	t.Cleanup(gateway.Close)
	browser, _, err := websocket.Dial(context.Background(), gateway.URL, &websocket.DialOptions{Subprotocols: []string{terminalstream.BrowserSubprotocol}, HTTPHeader: http.Header{"Cookie": {connected.Result().Cookies()[0].String()}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = browser.CloseNow() })
	if err := browser.Write(context.Background(), websocket.MessageText, []byte(`{"type":"attach","ticket":"`+ticket.Ticket+`"}`)); err != nil {
		t.Fatal(err)
	}
	return browser, dialer, attach.AttachID
}

func browserReads(t *testing.T, conn *websocket.Conn) (string, websocket.CloseError) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, data, err := conn.Read(ctx)
	var closed websocket.CloseError
	if err != nil && !errors.As(err, &closed) {
		t.Fatalf("the browser was cut without a reason: %v", err)
	}
	return string(data), closed
}

const kubernetesReady = `{"type":"ready","protocol":"kubernetes","channel":"terminal"}`

// ADR-0238 §4: the terminal of a shell in a pod is SSH's, through the Kubernetes Proxy and no other, and
// the reason it ended reaches the operator.
func TestKubernetesTerminal_IsRelayedToItsOwnProxy(t *testing.T) {
	browser, dialer, attachID := kubernetesTerminal(t, func(ctx context.Context, conn *websocket.Conn) {
		_ = conn.Write(ctx, websocket.MessageText, []byte(kubernetesReady))
		_, data, _ := conn.Read(ctx)
		_ = conn.Write(ctx, websocket.MessageBinary, append([]byte("echo "), data...))
		_ = conn.Close(websocket.StatusPolicyViolation, "session_revoked")
	})
	if got, _ := browserReads(t, browser); got != `{"type":"attached","protocol":"kubernetes","channel":"terminal","attachId":"`+attachID+`"}` {
		t.Fatalf("attached: %s", got)
	}
	if dialer.channel != "kubernetes" || dialer.endpoint != "kubernetes-proxy:8093" || dialer.ticket != "proxy-secret-never-return" {
		t.Fatalf("dialled %+v", dialer)
	}
	if err := browser.Write(context.Background(), websocket.MessageBinary, []byte("ls\r")); err != nil {
		t.Fatal(err)
	}
	if got, _ := browserReads(t, browser); got != "echo ls\r" {
		t.Fatalf("read %q", got)
	}
	if _, closed := browserReads(t, browser); closed.Code != websocket.StatusPolicyViolation || closed.Reason != "session_revoked" {
		t.Fatalf("closed with %+v", closed)
	}
}

// A session ended through this Gateway is cut by it and by the proxy at once: nothing crosses any more, and
// the operator still reads the proxy's reason, or that the terminal was cut when there is none.
func TestKubernetesTerminal_ACutByTheGatewayStillSaysWhy(t *testing.T) {
	for _, reason := range []string{"session_revoked", ""} {
		cut, late := make(chan struct{}), make(chan string, 1)
		browser, dialer, _ := kubernetesTerminal(t, func(ctx context.Context, conn *websocket.Conn) {
			_ = conn.Write(ctx, websocket.MessageText, []byte(kubernetesReady))
			<-cut
			_ = conn.Write(ctx, websocket.MessageBinary, []byte("written after the cut"))
			go func() {
				_, data, _ := conn.Read(ctx)
				late <- string(data)
			}()
			time.Sleep(300 * time.Millisecond)
			if reason != "" {
				_ = conn.Close(websocket.StatusPolicyViolation, reason)
				return
			}
			<-ctx.Done()
		})
		browserReads(t, browser)
		if !dialer.gateway.revokeWebTerminals(context.Background(), "s") {
			t.Fatal("not revoked")
		}
		if err := browser.Write(context.Background(), websocket.MessageBinary, []byte("typed after the cut")); err != nil {
			t.Fatal(err)
		}
		close(cut)
		want := reason
		if want == "" {
			want = "session_unavailable"
		}
		if got, closed := browserReads(t, browser); got != "" || closed.Reason != want {
			t.Errorf("%q: the browser reads %q, then %+v", reason, got, closed)
		}
		if got := <-late; got != "" {
			t.Errorf("the proxy received %q", got)
		}
	}
}

// A proxy that says nothing at the end of the session does not leave the operator without a reason.
func TestKubernetesTerminal_AnExpiredSessionSaysSo(t *testing.T) {
	browser, _, _ := kubernetesTerminalUntil(t, time.Now().Add(2500*time.Millisecond), func(ctx context.Context, conn *websocket.Conn) {
		_ = conn.Write(ctx, websocket.MessageText, []byte(kubernetesReady))
		<-ctx.Done()
	})
	browserReads(t, browser)
	if got, closed := browserReads(t, browser); got != "" || closed.Reason != "session_expired" {
		t.Errorf("the browser reads %q, then %+v", got, closed)
	}
}

func TestKubernetesTerminal_SaysWhyItDidNotOpen_FromAClosedList(t *testing.T) {
	for reason, want := range map[string]string{
		"node_access":              "node_access",
		"token_too_broad":          "token_too_broad",
		"cluster said: <b>eyJ</b>": "SSH proxy not ready",
	} {
		browser, _, _ := kubernetesTerminal(t, func(_ context.Context, conn *websocket.Conn) {
			_ = conn.Close(websocket.StatusPolicyViolation, reason)
		})
		if _, closed := browserReads(t, browser); closed.Reason != want {
			t.Errorf("%q: the browser is told %q", reason, closed.Reason)
		}
	}
	// The proxy of another protocol is not taken for this one.
	browser, _, _ := kubernetesTerminal(t, func(ctx context.Context, conn *websocket.Conn) {
		_ = conn.Write(ctx, websocket.MessageText, []byte(strings.Replace(kubernetesReady, "kubernetes", "ssh", 1)))
		_, _, _ = conn.Read(ctx)
	})
	if got, closed := browserReads(t, browser); got != "" || closed.Reason != "SSH proxy not ready" {
		t.Errorf("an SSH proxy: %q %+v", got, closed)
	}
}

func TestConnect_AKubernetesSessionHasNoOtherWayIn(t *testing.T) {
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"proxyEndpoint": "kubernetes-proxy:8093", "proxyControlEndpoint": "kubernetes-proxy:8093", "ticket": "proxy-secret", "protocol": "kubernetes", "expiresAt": time.Now().Add(time.Minute),
			"browserSftpPolicy": map[string]bool{"uploadEnabled": true}})
	}))
	defer broker.Close()
	g := NewGatewayServer(nil, nil, nil, "", "", "", "", "").WithSSHTerminalAttach(&kubernetesProxyFake{}, false).WithSSHSFTPEnabled(true).WithWorkbench(&kubernetesProxyFake{})
	for _, body := range []string{`{}`, `{"transport":"native"}`, `{"transport":"web_sftp"}`, `{"transport":"workbench"}`} {
		w := httptest.NewRecorder()
		g.handleConnectAction(w, httptest.NewRequest("POST", "/sessions/s/connect", strings.NewReader(body)), broker.URL, "s", identity{UserID: "operator"})
		if w.Code < 500 || strings.Contains(w.Body.String(), "proxy-secret") {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
}
