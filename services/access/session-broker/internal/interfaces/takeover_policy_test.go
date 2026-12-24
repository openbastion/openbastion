package interfaces_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/interfaces"
)

type boundedTakeover struct{ interfaces.TakeoverApplication }

func (boundedTakeover) StartStepUp(context.Context, string, []string, string) (application.MFAActionStart, int, error) {
	return application.MFAActionStart{Challenge: "c", ExpiresIn: 120, Factors: []string{"totp"}}, 5, nil
}

func (boundedTakeover) Request(context.Context, application.TakeoverRequestInput) (*domain.TakeoverRequest, error) {
	return nil, domain.ErrTakeoverTooLong
}

// ADR-0206: the step-up says what the account allows, and a longer request is told why it is refused.
func TestTakeoverHTTP_SaysTheAccountMaximum(t *testing.T) {
	h := interfaces.NewHTTPServer(nil).WithTakeoverService(boundedTakeover{}).Routes()
	post := func(path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
		return w
	}
	if w := post("/sessions/sess/takeover-step-up", `{"callerId":"admin","actorRoles":["r"]}`); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"max_duration_minutes":5`) {
		t.Fatalf("step-up: %d %s", w.Code, w.Body.String())
	}
	w := post("/sessions/sess/takeover-requests", `{"callerId":"admin","actorRoles":["r"],"mode":"shared","justification":"helping the holder","ticketReference":"INC-1","durationMinutes":6,"mfaProof":{"challenge":"c","factor":"totp","totp_code":"123456"}}`)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "longer than the account allows") {
		t.Fatalf("request: %d %s", w.Code, w.Body.String())
	}
}
