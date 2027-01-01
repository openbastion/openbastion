package infrastructure

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
	"github.com/openbastion/openbastion/services/recording-audit/host-telemetry/internal/domain"
)

// What is not an answer is not taken for one: the login waits.
func TestBrokerHTTPClient_OnlyAnAnswerIsOne(t *testing.T) {
	status, answer, asked := 200, "", ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		asked = r.Method + " " + r.URL.Path + " " + string(body)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	defer server.Close()
	broker := &BrokerHTTPClient{BaseURL: server.URL}
	claim := domain.Claim{Site: "lyon", Addresses: []string{"a", "b"}, Event: hostevents.Event{Account: "root", Session: "session_1", At: time.Unix(0, 0).UTC()}}
	for _, c := range []struct {
		status     int
		answer     string
		recognised bool
		why        string
		fails      bool
	}{
		{200, `{"recognised":true}`, true, "", false}, {200, `{"recognised":false,"reason":"other_host"}`, false, "other_host", false},
		{200, `{}`, false, "", true}, {200, `{"recognised":false}`, false, "", true}, {200, `{"recognised":true,"reason":"x"}`, false, "", true}, {200, ``, false, "", true},
		{400, `{"recognised":true}`, false, "", true}, {503, ``, false, "", true},
	} {
		status, answer = c.status, c.answer
		recognised, why, err := broker.Recognise(t.Context(), claim)
		if recognised != c.recognised || why != c.why || (err != nil) != c.fails {
			t.Errorf("%d %s: %v %q %v", c.status, c.answer, recognised, why, err)
		}
	}
	if want := `POST /internal/v1/recognise-login {"session_id":"session_1","site":"lyon","addresses":["a","b"],"account":"root","at":"1970-01-01T00:00:00Z"}`; asked != want {
		t.Errorf("%s", asked)
	}
}
