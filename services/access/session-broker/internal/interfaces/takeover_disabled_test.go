package interfaces_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/interfaces"
)

func TestTakeoverHTTP_FailsClosedWithoutOperationalService(t *testing.T) {
	h := interfaces.NewHTTPServer(nil).Routes()
	for _, tc := range []struct {
		name   string
		method string
		path   string
	}{
		{name: "step-up", method: http.MethodPost, path: "/sessions/sess/takeover-step-up"},
		{name: "request", method: http.MethodPost, path: "/sessions/sess/takeover-requests"},
		{name: "current", method: http.MethodGet, path: "/sessions/sess/takeover-requests?callerId=admin"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			r := httptest.NewRequest(tc.method, tc.path, nil)
			h.ServeHTTP(w, r)
			if w.Code != http.StatusServiceUnavailable && w.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want fail-closed 503 or 405; body=%q", w.Code, w.Body.String())
			}
		})
	}
}
