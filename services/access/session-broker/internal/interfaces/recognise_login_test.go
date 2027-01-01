package interfaces_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/interfaces"
)

func TestRecogniseLogin_RefusesWhatIsNotALogin(t *testing.T) {
	svc := application.NewSessionBrokerService(infrastructure.NewInMemoryStore(), allowAuthz{}, okVault{}, quietAudit{}, nil, nil, nil)
	h := interfaces.NewHTTPServer(svc).Routes()
	post := func(method, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, "/internal/v1/recognise-login", strings.NewReader(body)))
		return w
	}
	good := `{"session_id":"session_0123456789abcdef","site":"","addresses":["a"],"account":"root","at":"2027-01-01T00:00:00Z"}`
	if w := post(http.MethodPost, good); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"recognised":false,"reason":"unknown_session"}` {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if w := post(http.MethodGet, ""); w.Code != http.StatusMethodNotAllowed {
		t.Error(w.Code)
	}
	for _, change := range [][2]string{{"session_0123456789abcdef", "session_0"}, {"session_0123456789abcdef", ""}, {`["a"]`, `[]`}, {`["a"]`, `["a"` + strings.Repeat(`,"a"`, 16) + `]`}, {`"root"`, `""`},
		{`,"at":"2027-01-01T00:00:00Z"`, ""}, {`"site":""`, `"site":"","who":"x"`}, {`Z"}`, `Z"} {}`}, {`"root"`, `"` + strings.Repeat("a", 17<<10) + `"`}} {
		if w := post(http.MethodPost, strings.Replace(good, change[0], change[1], 1)); w.Code != http.StatusBadRequest {
			t.Errorf("%q for %q: %d", change[1][:min(len(change[1]), 40)], change[0], w.Code)
		}
	}
}
