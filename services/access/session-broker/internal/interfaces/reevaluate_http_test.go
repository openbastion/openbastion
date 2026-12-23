package interfaces_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/interfaces"
)

type spiedRequests struct {
	domain.ReevaluationRepository
	got []domain.AccessChange
	err error
}

func (s *spiedRequests) RequestReevaluation(_ context.Context, _ time.Time, c domain.AccessChange) (bool, error) {
	s.got = append(s.got, c)
	return len(s.got) == 1, s.err
}

func TestReevaluateSessions(t *testing.T) {
	repo := &spiedRequests{}
	svc := application.NewSessionBrokerService(infrastructure.NewInMemoryStore(), allowAuthz{}, okVault{}, quietAudit{}, nil, nil, nil).
		WithReevaluation(repo, time.Minute, time.Minute)
	h := interfaces.NewHTTPServer(svc).Routes()
	post := func(caller, method, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/internal/v1/reevaluate-sessions", strings.NewReader(body))
		if caller != "" {
			req = req.WithContext(mtls.WithCaller(req.Context(), caller))
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	body := func(kind string) string { return `{"kind":"` + kind + `","subject":"x","causeEventId":"chg_1"}` }

	emitters := map[string]string{"policy": mtls.Authorization, "user": mtls.Authentication, "account": mtls.PasswordVault}
	for kind, emitter := range emitters {
		for _, caller := range []string{mtls.Authorization, mtls.Authentication, mtls.PasswordVault, mtls.APIGateway, mtls.SessionBroker} {
			repo.got = nil
			w := post(caller, http.MethodPost, body(kind))
			switch {
			case caller == emitter:
				if w.Code != http.StatusAccepted || w.Body.Len() != 0 || len(repo.got) != 1 || repo.got[0] != (domain.AccessChange{Kind: kind, Subject: "x", EventID: "chg_1"}) {
					t.Errorf("%s from %s: %d %q %+v", kind, caller, w.Code, w.Body, repo.got)
				}
			case w.Code != http.StatusForbidden || len(repo.got) != 0:
				t.Errorf("%s from %s: %d %+v, want 403 and nothing recorded", kind, caller, w.Code, repo.got)
			}
		}
	}

	repo.got = nil
	long := strings.Repeat("a", 129)
	for _, bad := range []string{``, `{}`, `[]`, `{"kind":"group","subject":"x","causeEventId":"e"}`, `{"kind":"policy","subject":"","causeEventId":"e"}`,
		`{"kind":"policy","subject":"x","causeEventId":""}`, `{"kind":"policy","subject":"x","causeEventId":"a:b"}`, `{"kind":"policy","subject":"x","causeEventId":"` + long + `"}`,
		`{"kind":"policy","subject":"x\ny","causeEventId":"e"}`, `{"kind":"policy","subject":"` + long + long + `","causeEventId":"e"}`,
		`{"kind":"policy","subject":"x","causeEventId":"e","decision":"cut"}`, body("policy") + body("policy"), body("policy") + strings.Repeat(" ", 5000)} {
		if w := post(mtls.Authorization, http.MethodPost, bad); w.Code != http.StatusBadRequest {
			t.Errorf("%.80q: %d, want 400", bad, w.Code)
		}
	}
	if w := post(mtls.Authorization, http.MethodGet, ""); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", w.Code)
	}
	if len(repo.got) != 0 {
		t.Fatalf("recorded %+v", repo.got)
	}

	// Repeated: accepted, so that the emitter stops. Not recorded: refused, so that it does not.
	for range 2 {
		if w := post("", http.MethodPost, body("policy")); w.Code != http.StatusAccepted {
			t.Fatalf("%d", w.Code)
		}
	}
	repo.err = errors.New("the database at 10.0.0.1 is down")
	if w := post(mtls.Authorization, http.MethodPost, body("policy")); w.Code != http.StatusServiceUnavailable || strings.Contains(w.Body.String(), "10.0.0.1") {
		t.Fatalf("%d %q", w.Code, w.Body)
	}
}
