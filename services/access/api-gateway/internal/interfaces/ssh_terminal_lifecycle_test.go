package interfaces

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	gatewayinfra "github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
)

func activeTerminalForLifecycleTest(t *testing.T, registry *gatewayinfra.SSHTerminalSessionRegistry, relays *gatewayinfra.SSHTerminalRelayRegistry) (<-chan struct{}, context.CancelFunc) {
	t.Helper()
	now := time.Now()
	expires := now.Add(time.Minute)
	cookie, _, err := registry.EnsureSessionCookie(context.Background(), "session-1", "operator", expires)
	if err != nil {
		t.Fatal(err)
	}
	id, err := registry.RegisterConnection(context.Background(), gatewayinfra.SSHTerminalAttach{SessionID: "session-1", UserID: "operator", Endpoint: "proxy:8085", Ticket: "private-proxy-ticket", ExpiresAt: expires})
	if err != nil {
		t.Fatal(err)
	}
	ticket, _, err := registry.IssueAttachTicket(context.Background(), cookie, "session-1", "operator", id, now)
	if err != nil {
		t.Fatal(err)
	}
	attach, err := registry.Consume(context.Background(), cookie, ticket, "session-1", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.ConfirmActive(context.Background(), "session-1", attach.AttachID, attach.Generation, "gateway-test", 30*time.Second); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if !relays.BindActive("session-1", id, 0, cancel) {
		t.Fatal("could not bind active relay")
	}
	return ctx.Done(), cancel
}

func TestSessionDeleteRevokesWebTerminalOnlyAfterBrokerSuccess(t *testing.T) {
	for _, tc := range []struct {
		name          string
		status        int
		wantCancelled bool
	}{
		{name: "broker accepted termination", status: http.StatusNoContent, wantCancelled: true},
		{name: "broker refused termination", status: http.StatusForbidden, wantCancelled: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status) }))
			defer broker.Close()
			registry := gatewayinfra.NewSSHTerminalSessionRegistry()
			relays := gatewayinfra.NewSSHTerminalRelayRegistry()
			done, cancel := activeTerminalForLifecycleTest(t, registry, relays)
			defer cancel()
			g := NewGatewayServer(nil, nil, nil, "", broker.URL, "", "", "")
			g.sshTerminalSessions = registry
			g.sshTerminalRelays = relays
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodDelete, "/sessions/session-1", nil)
			g.handleSessionItem(rec, req, identity{UserID: "operator", Roles: []string{"platform-admin"}})
			if rec.Code != tc.status {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			select {
			case <-done:
				if !tc.wantCancelled {
					t.Fatal("relay cancelled although Broker refused termination")
				}
			default:
				if tc.wantCancelled {
					t.Fatal("relay remained active after successful Broker termination")
				}
			}
		})
	}
}
