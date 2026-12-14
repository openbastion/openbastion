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
	gatewayinfra "github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
)

type unusedSSHTerminalDialer struct{}

func (unusedSSHTerminalDialer) Dial(context.Context, string, string) (*websocket.Conn, error) {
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
	g.handleConnectAction(w, httptest.NewRequest(http.MethodPost, "/sessions/s/connect", strings.NewReader(`{"transport":"web_terminal"}`)), broker.URL, "s", "operator")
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
	if attach.Protocol != "ssh" || len(attach.AttachID) != 64 {
		t.Fatalf("attach=%#v", attach)
	}
	w2 := httptest.NewRecorder()
	g.handleConnectAction(w2, httptest.NewRequest(http.MethodPost, "/sessions/s/connect", strings.NewReader(`{"transport":"web_terminal"}`)), broker.URL, "s", "operator")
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
	g.handleSSHTerminalAttachTicket(tw, ticketReq, identity{UserID: "operator"}, "s")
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
	privateAttach, err := g.sshTerminalSessions.Consume(c.Value, ticket.Ticket, "s", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if privateAttach.Endpoint != "ssh-proxy.internal:8085" || privateAttach.Ticket != "proxy-secret-never-return" {
		t.Fatalf("Gateway retained wrong proxy route: endpoint=%q ticket=%q", privateAttach.Endpoint, privateAttach.Ticket)
	}
}

func TestConnectWebTerminalDisabledFailsBeforeBroker(t *testing.T) {
	called := false
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true; w.WriteHeader(http.StatusOK) }))
	defer broker.Close()
	g := NewGatewayServer(nil, nil, nil, "", "", "", "", "")
	w := httptest.NewRecorder()
	g.handleConnectAction(w, httptest.NewRequest(http.MethodPost, "/sessions/s/connect", strings.NewReader(`{"transport":"web_terminal"}`)), broker.URL, "u")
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
	g.handleConnectAction(w, httptest.NewRequest(http.MethodPost, "/sessions/s/connect", strings.NewReader(`{"transport":"web_terminal"}`)), broker.URL, "s", "operator")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "ssh-proxy") {
		t.Fatalf("internal endpoint leaked in refusal: %s", w.Body.String())
	}
}
