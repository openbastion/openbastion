package interfaces

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
)

// The Broker sends an observer or a takeover to the screen proxy's socket as to its port (ADR-0235);
// the browser is told of neither.
func TestShadowAndTakeoverTickets_TheProxyMayBeOnASocket(t *testing.T) {
	const request = "shd_0123456789abcdef0123456789abcdef"
	for endpoint, want := range map[string]int{
		"unix:///run/openbastion/rdp-vnc-proxy/internal.sock": http.StatusCreated,
		"proxy.internal:8090":                 http.StatusCreated,
		"unix:///run/openbastion/../x.sock":   http.StatusBadGateway,
		"unix://run/openbastion/x.sock":       http.StatusBadGateway,
		"https://proxy.internal:8090":         http.StatusBadGateway,
		"user@proxy.internal:8090":            http.StatusBadGateway,
		"proxy.internal:8090/internal/screen": http.StatusBadGateway,
		"":                                    http.StatusBadGateway,
	} {
		var answer any
		broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(answer)
		}))
		g := NewGatewayServer(nil, nil, nil, "", broker.URL, "", "", "")
		g.httpClient = broker.Client()
		g.screenOrigins = []string{"example.test"}
		g.WithShadowAttach(&fakeShadowScreenDialer{}, infrastructure.NewShadowAttachRegistry(), false)
		g.WithTakeoverAttach(&fakeTakeoverScreenDialer{}, infrastructure.NewShadowAttachRegistry(), false)
		admin, expires := identity{UserID: "admin", Roles: []string{"platform-admin"}}, time.Now().Add(20*time.Second)

		shadow, takeover := httptest.NewRecorder(), httptest.NewRecorder()
		answer = brokerShadowAttachTicket{ProxyTicket: "proxy", ProxyEndpoint: endpoint, RequestID: request, ExpiresAt: expires}
		g.handleShadowAttachTicket(shadow, httptest.NewRequest(http.MethodPost, "/", nil), admin, "session-1")
		answer = brokerTakeoverAttach{ProxyTicket: "proxy", ProxyEndpoint: endpoint, RequestID: "tak_1", ExpiresAt: expires}
		g.handleTakeoverAttachTicket(takeover, httptest.NewRequest(http.MethodPost, "/", nil), admin, "session-1", "tak_1")
		broker.Close()
		for name, w := range map[string]*httptest.ResponseRecorder{"observer": shadow, "takeover": takeover} {
			if w.Code != want {
				t.Errorf("%s, proxy at %q: %d %s, want %d", name, endpoint, w.Code, w.Body, want)
			}
			if endpoint != "" && strings.Contains(w.Body.String(), endpoint) {
				t.Errorf("%s: the browser is told of %s", name, endpoint)
			}
		}
	}
}
