package interfaces

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	gatewayinfra "github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
)

type failedSharedTerminalRevocation struct {
	gatewayinfra.SSHTerminalSessionStore
}

type requestCancellationProbeStore struct {
	gatewayinfra.SSHTerminalSessionStore
	cancelRequest context.CancelFunc
}

func (s requestCancellationProbeStore) RevokeSession(ctx context.Context, _ string) (uint64, error) {
	s.cancelRequest()
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	return 1, nil
}

func (failedSharedTerminalRevocation) RevokeSession(context.Context, string) (uint64, error) {
	return 0, errors.New("private Redis transport failure")
}

func TestSessionTerminateDoesNotReportSuccessWhenSharedRevocationFails(t *testing.T) {
	brokerCalled := make(chan struct{}, 1)
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			t.Errorf("unexpected Broker method %s", r.Method)
		}
		brokerCalled <- struct{}{}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer broker.Close()
	gateway := NewGatewayServer(nil, nil, nil, "", broker.URL, "", "", "").WithSSHTerminalSessionStore(failedSharedTerminalRevocation{gatewayinfra.NewSSHTerminalSessionRegistry()})
	cancelled := make(chan struct{})
	gateway.sshTerminalRelays.ObserveSession("session-revoke-failure")
	if !gateway.sshTerminalRelays.BindActive("session-revoke-failure", "attach-1", 0, func() { close(cancelled) }) {
		t.Fatal("could not register local relay")
	}
	request := httptest.NewRequest(http.MethodDelete, "/sessions/session-revoke-failure", nil)
	response := httptest.NewRecorder()
	gateway.handleSessionItem(response, request, identity{UserID: "operator"})
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("termination status=%d body=%s, want 503", response.Code, response.Body.String())
	}
	if strings.Contains(response.Body.String(), "Redis") || strings.Contains(response.Body.String(), "private Redis") {
		t.Fatalf("internal coordination detail leaked: %s", response.Body.String())
	}
	select {
	case <-brokerCalled:
	default:
		t.Fatal("Broker was not asked to terminate the session")
	}
	select {
	case <-cancelled:
	default:
		t.Fatal("local relay was not closed after shared revocation failed")
	}
}

func TestSessionTerminateUsesDetachedContextForSharedRevocation(t *testing.T) {
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer broker.Close()
	requestCtx, cancelRequest := context.WithCancel(context.Background())
	defer cancelRequest()
	store := requestCancellationProbeStore{SSHTerminalSessionStore: gatewayinfra.NewSSHTerminalSessionRegistry(), cancelRequest: cancelRequest}
	gateway := NewGatewayServer(nil, nil, nil, "", broker.URL, "", "", "").WithSSHTerminalSessionStore(store)
	request := httptest.NewRequest(http.MethodDelete, "/sessions/session-detached-revoke", nil).WithContext(requestCtx)
	response := httptest.NewRecorder()
	gateway.handleSessionItem(response, request, identity{UserID: "operator"})
	if response.Code != http.StatusNoContent {
		t.Fatalf("termination status=%d body=%s, want 204", response.Code, response.Body.String())
	}
}
