package interfaces_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/interfaces"
)

// ADR-0247: what an emitter reads when it sends an event again.
func TestHTTP_AnEventSentAgain(t *testing.T) {
	store := infrastructure.NewInMemoryStore()
	h := interfaces.NewHTTPServer(application.NewAuditService(store)).Routes()
	send := func(emitter, body string) (int, string) {
		req := httptest.NewRequest(http.MethodPost, "/audit/v1/emit-event", strings.NewReader(body))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req.WithContext(mtls.WithCaller(req.Context(), emitter)))
		return rec.Code, rec.Body.String()
	}
	body := func(request, resource string) string {
		return `{"request_id":"` + request + `","action":"session.connect","resource_type":"session","resource_id":"` + resource + `","details":{"a":"b"},"success":true}`
	}
	const id = "0123456789abcdef0123456789abcdef"
	status, first := send(mtls.SSHProxy, body(id, "s1"))
	if status != http.StatusOK {
		t.Fatalf("%d %s", status, first)
	}
	if status, again := send(mtls.SSHProxy, body(id, "s1")); status != http.StatusOK || again != first {
		t.Errorf("sent again: %d %s, first %s", status, again, first)
	}
	if status, answer := send(mtls.SSHProxy, body(id, "s2-private")); status != http.StatusConflict || strings.Contains(answer, "private") || strings.Contains(answer, id) {
		t.Errorf("another event: %d %s", status, answer)
	}
	if status, other := send(mtls.RDPVNCProxy, body(id, "s1")); status != http.StatusOK || other == first {
		t.Errorf("another emitter: %d %s", status, other)
	}
	if status, answer := send(mtls.SSHProxy, body("zz-private", "s1")); status != http.StatusBadRequest || strings.Contains(answer, "private") {
		t.Errorf("not an id: %d %s", status, answer)
	}
	// Without a name, each one is an event.
	for range 2 {
		if status, answer := send(mtls.SSHProxy, body("", "s1")); status != http.StatusOK {
			t.Errorf("no id: %d %s", status, answer)
		}
	}
	if all, _ := store.All(context.Background()); len(all) != 4 {
		t.Errorf("%d events, want 4", len(all))
	}
}

func TestHTTP_HealthzAnnouncesTheRequestIDs(t *testing.T) {
	rec := httptest.NewRecorder()
	interfaces.NewHTTPServer(application.NewAuditService(infrastructure.NewInMemoryStore())).Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Openbastion-Request-Ids") != "1" {
		t.Errorf("%d %q", rec.Code, rec.Header().Get("Openbastion-Request-Ids"))
	}
}

// ADR-0251: an intruder on a host, or in Host Telemetry, writes nothing that reads like the session of
// somebody.
func TestHTTP_HostTelemetryWritesHostEventsOnly(t *testing.T) {
	store := infrastructure.NewInMemoryStore()
	h := interfaces.NewHTTPServer(application.NewAuditService(store)).Routes()
	for _, c := range []struct {
		emitter, action string
		want            int
	}{
		{mtls.HostTelemetry, "host.agent_silent", http.StatusOK}, {mtls.HostTelemetry, "host.telemetry_read", http.StatusOK},
		{mtls.HostTelemetry, "session.connect", http.StatusForbidden}, {mtls.HostTelemetry, "hosts", http.StatusForbidden}, {mtls.HostTelemetry, "", http.StatusForbidden},
		{mtls.SSHProxy, "session.connect", http.StatusOK},
	} {
		req := httptest.NewRequest(http.MethodPost, "/audit/v1/emit-event", strings.NewReader(`{"action":"`+c.action+`","resource_type":"host","resource_id":"web-1","success":true}`))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req.WithContext(mtls.WithCaller(req.Context(), c.emitter)))
		if rec.Code != c.want {
			t.Errorf("%s, %q: %d, want %d", c.emitter, c.action, rec.Code, c.want)
		}
	}
}
