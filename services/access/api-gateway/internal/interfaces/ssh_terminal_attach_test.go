package interfaces

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/sftpstream"
)

type unusedSSHTerminalDialer struct{}

func (unusedSSHTerminalDialer) Dial(context.Context, string, string) (*websocket.Conn, error) {
	return nil, nil
}

type unusedSSHChannelDialer struct {
	channel  string
	endpoint string
	ticket   string
}

func (d *unusedSSHChannelDialer) Dial(context.Context, string, string) (*websocket.Conn, error) {
	return nil, nil
}

func (d *unusedSSHChannelDialer) DialChannel(_ context.Context, endpoint, ticket, channel string) (*websocket.Conn, error) {
	d.endpoint, d.ticket, d.channel = endpoint, ticket, channel
	return nil, nil
}

func TestConnectWebTerminalKeepsBrokerTicketAndIssuesSharedHttpOnlyCookie(t *testing.T) {
	expires := time.Now().Add(4 * time.Minute).UTC()
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["callerId"] != "operator" {
			t.Errorf("caller=%v", body["callerId"])
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"proxyEndpoint": "ssh-proxy:2222", "proxyControlEndpoint": "ssh-proxy.internal:8085", "ticket": "proxy-secret-never-return", "protocol": "ssh", "expiresAt": expires})
	}))
	defer broker.Close()
	g := NewGatewayServer(nil, nil, nil, "", "", "", "", "").WithSSHTerminalAttach(unusedSSHTerminalDialer{}, false)
	w := httptest.NewRecorder()
	g.handleConnectAction(w, httptest.NewRequest(http.MethodPost, "/sessions/s/connect", strings.NewReader(`{"transport":"web_terminal"}`)), broker.URL, "s", identity{UserID: "operator"})
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "proxy-secret") || strings.Contains(w.Body.String(), "ssh-proxy") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("cookies=%#v", cookies)
	}
	c := cookies[0]
	if c.Name != "ob_session_attach" || !c.HttpOnly || c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/sessions/s" {
		t.Fatalf("cookie=%#v", c)
	}
	var attach terminalAttachResponse
	if err := json.Unmarshal(w.Body.Bytes(), &attach); err != nil {
		t.Fatal(err)
	}
	// The User Portal refuses a field it does not know: this is the contract of TerminalAttach (OpenAPI).
	var fields map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &fields); err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(fields)); !slices.Equal(got, []string{"attach", "attachId", "channel", "expiresAt", "protocol"}) || fields["channel"] != "terminal" {
		t.Fatalf("terminal attach fields=%v channel=%v", got, fields["channel"])
	}
	if attach.Protocol != "ssh" || len(attach.AttachID) != 64 {
		t.Fatalf("attach=%#v", attach)
	}
	w2 := httptest.NewRecorder()
	g.handleConnectAction(w2, httptest.NewRequest(http.MethodPost, "/sessions/s/connect", strings.NewReader(`{"transport":"web_terminal"}`)), broker.URL, "s", identity{UserID: "operator"})
	if w2.Code != http.StatusOK {
		t.Fatalf("second connect status=%d body=%s", w2.Code, w2.Body.String())
	}
	if got := w2.Result().Cookies()[0].Value; got != c.Value {
		t.Fatal("session cookie changed between pane connections")
	}
	var second terminalAttachResponse
	if err := json.Unmarshal(w2.Body.Bytes(), &second); err != nil {
		t.Fatal(err)
	}
	if second.AttachID == attach.AttachID {
		t.Fatal("pane attach IDs were reused")
	}
	ticketReq := httptest.NewRequest(http.MethodPost, "/sessions/s/attach-ticket", strings.NewReader(`{"attachId":"`+attach.AttachID+`"}`))
	ticketReq.AddCookie(c)
	tw := httptest.NewRecorder()
	g.handleSSHTerminalAttachTicket(tw, ticketReq, identity{UserID: "operator"}, "s", "terminal")
	if tw.Code != http.StatusOK {
		t.Fatalf("ticket status=%d body=%s", tw.Code, tw.Body.String())
	}
	var ticket terminalAttachTicketResponse
	if err := json.Unmarshal(tw.Body.Bytes(), &ticket); err != nil {
		t.Fatal(err)
	}
	if ticket.Protocol != "ssh" || ticket.Channel != "terminal" || ticket.AttachID != attach.AttachID || ticket.Ticket == "" {
		t.Fatalf("ticket=%#v", ticket)
	}
	privateAttach, err := g.sshTerminalSessions.Consume(context.Background(), c.Value, ticket.Ticket, "s", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if privateAttach.Endpoint != "ssh-proxy.internal:8085" || privateAttach.Ticket != "proxy-secret-never-return" {
		t.Fatalf("Gateway retained wrong proxy route: endpoint=%q ticket=%q", privateAttach.Endpoint, privateAttach.Ticket)
	}
}

func TestConnectWebSFTPUsesChannelBoundTicketAndPrivateProxyRoute(t *testing.T) {
	expires := time.Now().Add(4 * time.Minute).UTC()
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["callerId"] != "operator" || body["transport"] != "web_sftp" {
			t.Errorf("broker request=%v", body)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"proxyEndpoint": "ssh-proxy:2222", "proxyControlEndpoint": "ssh-proxy.internal:8085", "ticket": "private-sftp-proxy-ticket", "protocol": "ssh", "expiresAt": expires, "browserSftpPolicy": map[string]bool{"uploadEnabled": true, "downloadEnabled": false}})
	}))
	defer broker.Close()
	dialer := &unusedSSHChannelDialer{}
	g := NewGatewayServer(nil, nil, nil, "", "", "", "", "").WithSSHTerminalAttach(dialer, false).WithSSHSFTPEnabled(true)
	w := httptest.NewRecorder()
	g.handleConnectAction(w, httptest.NewRequest(http.MethodPost, "/sessions/s/connect", strings.NewReader(`{"transport":"web_sftp"}`)), broker.URL, "s", identity{UserID: "operator"})
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "private-sftp-proxy-ticket") || strings.Contains(w.Body.String(), "ssh-proxy") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "ob_session_attach" || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookies=%#v", cookies)
	}
	var attach terminalAttachResponse
	if err := json.Unmarshal(w.Body.Bytes(), &attach); err != nil {
		t.Fatal(err)
	}
	if attach.Protocol != "ssh" || attach.Channel != "sftp" || attach.Attach != "/sessions/s/sftp" || len(attach.AttachID) != 64 {
		t.Fatalf("attach=%#v", attach)
	}
	ticketRequest := httptest.NewRequest(http.MethodPost, "/sessions/s/sftp/attach-ticket", strings.NewReader(`{"attachId":"`+attach.AttachID+`"}`))
	ticketRequest.AddCookie(cookies[0])
	ticketResponse := httptest.NewRecorder()
	g.handleSSHTerminalAttachTicket(ticketResponse, ticketRequest, identity{UserID: "operator"}, "s", "sftp")
	if ticketResponse.Code != http.StatusOK {
		t.Fatalf("ticket status=%d body=%s", ticketResponse.Code, ticketResponse.Body.String())
	}
	var ticket terminalAttachTicketResponse
	if err := json.Unmarshal(ticketResponse.Body.Bytes(), &ticket); err != nil {
		t.Fatal(err)
	}
	if ticket.Channel != "sftp" || ticket.AttachID != attach.AttachID || ticket.Ticket == "" {
		t.Fatalf("ticket=%#v", ticket)
	}
	privateAttach, err := g.sshTerminalSessions.Consume(context.Background(), cookies[0].Value, ticket.Ticket, "s", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if privateAttach.Channel != "sftp" || privateAttach.Endpoint != "ssh-proxy.internal:8085" || privateAttach.Ticket != "private-sftp-proxy-ticket" {
		t.Fatalf("private SFTP attach=%#v", privateAttach)
	}
}

func TestConnectWebSFTPIsDisabledByDefault(t *testing.T) {
	called := false
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true; w.WriteHeader(http.StatusOK) }))
	defer broker.Close()
	g := NewGatewayServer(nil, nil, nil, "", "", "", "", "").WithSSHTerminalAttach(&unusedSSHChannelDialer{}, false)
	w := httptest.NewRecorder()
	g.handleConnectAction(w, httptest.NewRequest(http.MethodPost, "/sessions/s/connect", strings.NewReader(`{"transport":"web_sftp"}`)), broker.URL, "s", identity{UserID: "u"})
	if w.Code != http.StatusServiceUnavailable || called {
		t.Fatalf("status=%d brokerCalled=%v", w.Code, called)
	}
}

func TestConnectWebTerminalDisabledFailsBeforeBroker(t *testing.T) {
	called := false
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true; w.WriteHeader(http.StatusOK) }))
	defer broker.Close()
	g := NewGatewayServer(nil, nil, nil, "", "", "", "", "")
	w := httptest.NewRecorder()
	g.handleConnectAction(w, httptest.NewRequest(http.MethodPost, "/sessions/s/connect", strings.NewReader(`{"transport":"web_terminal"}`)), broker.URL, "s", identity{UserID: "u"})
	if w.Code != http.StatusServiceUnavailable || called {
		t.Fatalf("status=%d brokerCalled=%v", w.Code, called)
	}
}

func TestDecodeTerminalJSONRejectsDuplicateUnknownAndTrailingFields(t *testing.T) {
	for _, raw := range []string{
		`{"type":"attach","type":"attach","ticket":"` + strings.Repeat("a", 64) + `"}`,
		`{"type":"attach","ticket":"` + strings.Repeat("a", 64) + `","unexpected":true}`,
		`{"type":"attach","ticket":"` + strings.Repeat("a", 64) + `"}{}`,
	} {
		var message terminalAttachMessage
		if err := decodeTerminalJSON([]byte(raw), &message); err == nil {
			t.Fatalf("accepted invalid JSON %s", raw)
		}
	}
	var valid terminalAttachMessage
	if err := decodeTerminalJSON([]byte(`{"type":"attach","ticket":"`+strings.Repeat("a", 64)+`"}`), &valid); err != nil {
		t.Fatal(err)
	}
}

func TestConnectWebTerminalRefusesNativeEndpointWithoutPrivateControlEndpoint(t *testing.T) {
	expires := time.Now().Add(time.Minute)
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"proxyEndpoint": "ssh-proxy.internal:2222", "ticket": "opaque-proxy-ticket", "protocol": "ssh", "expiresAt": expires})
	}))
	defer broker.Close()
	g := NewGatewayServer(nil, nil, nil, "", "", "", "", "").WithSSHTerminalAttach(unusedSSHTerminalDialer{}, false)
	w := httptest.NewRecorder()
	g.handleConnectAction(w, httptest.NewRequest(http.MethodPost, "/sessions/s/connect", strings.NewReader(`{"transport":"web_terminal"}`)), broker.URL, "s", identity{UserID: "operator"})
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "ssh-proxy") {
		t.Fatalf("internal endpoint leaked in refusal: %s", w.Body.String())
	}
}

func TestRelaySSHSFTPWebSocketsPreservesOpaqueBinaryAndRejectsText(t *testing.T) {
	newPair := func() (*websocket.Conn, *websocket.Conn) {
		t.Helper()
		accepted := make(chan *websocket.Conn, 1)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			accepted <- conn
			<-r.Context().Done()
			_ = conn.Close(websocket.StatusNormalClosure, "test complete")
		}))
		t.Cleanup(server.Close)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		client, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = client.Close(websocket.StatusNormalClosure, "test complete") })
		return client, <-accepted
	}
	browser, gatewayClient := newPair()
	proxy, gatewayProxy := newPair()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- relaySSHSFTPWebSockets(ctx, gatewayClient, gatewayProxy) }()
	opaque := []byte{0xff, 0x00, 0x80, 0x01}
	if err := browser.Write(ctx, websocket.MessageBinary, opaque); err != nil {
		t.Fatal(err)
	}
	typ, got, err := proxy.Read(ctx)
	if err != nil || typ != websocket.MessageBinary || !bytes.Equal(got, opaque) {
		t.Fatalf("browser-to-proxy frame type=%v payload=%v err=%v", typ, got, err)
	}
	if err := proxy.Write(ctx, websocket.MessageBinary, opaque); err != nil {
		t.Fatal(err)
	}
	typ, got, err = browser.Read(ctx)
	if err != nil || typ != websocket.MessageBinary || !bytes.Equal(got, opaque) {
		t.Fatalf("proxy-to-browser frame type=%v payload=%v err=%v", typ, got, err)
	}
	if err := browser.Write(ctx, websocket.MessageText, []byte("not an SFTP frame")); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("text frame was accepted on the SFTP channel")
		}
	case <-ctx.Done():
		t.Fatal("SFTP relay did not stop after a text frame")
	}
	_ = browser.Close(websocket.StatusNormalClosure, "done")
	_ = proxy.Close(websocket.StatusNormalClosure, "done")
	if sftpstream.ValidateBinaryFrame(make([]byte, sftpstream.MaxFrameBytes+1)) == nil {
		t.Fatal("oversized SFTP frame passed validation")
	}
}

func TestSplitSessionPathRecognizesSFTPAttachTicketRouteOnly(t *testing.T) {
	sessionID, action, ok := splitSessionPath("/sessions/session-1/sftp/attach-ticket")
	if !ok || sessionID != "session-1" || action != "sftp/attach-ticket" {
		t.Fatalf("parsed SFTP ticket route=(%q,%q,%v)", sessionID, action, ok)
	}
	for _, path := range []string{"/sessions/session-1/sftp/attach-ticket/extra", "/sessions/session-1/terminal/attach-ticket"} {
		if _, _, ok := splitSessionPath(path); ok {
			t.Errorf("unexpected nested session route accepted: %s", path)
		}
	}
}
