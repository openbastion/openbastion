package interfaces_test

// GET /me/activity (ADR-0163, increment 3): the caller's own activity, from the Audit Service, the
// user and the login name taken from the verified token, the answer read strictly.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/api-gateway/internal/application"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/interfaces"
)

const activityBody = `{"from":"2026-11-28T00:00:00Z","to":"2026-12-05T00:00:00Z","as_of":"2026-12-05T09:00:00.5Z","events":[` +
	`{"id":"e2","at":"2026-12-04T17:02:11Z","action":"auth.login_refused","result":"failure","resource_type":"login","resource_id":"alice"},` +
	`{"id":"e1","at":"2026-12-04T16:40:03Z","action":"session.create","result":"success","resource_type":"session","resource_id":"session_1"}],"truncated":false}`

type activityFixture struct {
	auditCalls   int
	auditBody    map[string]any
	auditPath    string
	status       int
	cacheControl string
	body         string
	retryAfter   string
	noAudit      bool
}

func (f *activityFixture) gateway(t *testing.T) http.Handler {
	t.Helper()
	auth := newFakeTokenVerifierServer(t, "good-token", "user-verified", "alice", []string{"dba"})
	t.Cleanup(auth.Close)
	audit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.auditCalls++
		f.auditPath = r.Method + " " + r.URL.String()
		data, _ := io.ReadAll(r.Body)
		f.auditBody = nil
		_ = json.Unmarshal(data, &f.auditBody)
		if f.cacheControl != "" {
			w.Header().Set("Cache-Control", f.cacheControl)
		}
		if f.retryAfter != "" {
			w.Header().Set("Retry-After", f.retryAfter)
		}
		w.WriteHeader(f.status)
		_, _ = w.Write([]byte(f.body))
	}))
	t.Cleanup(audit.Close)
	gw := interfaces.NewGatewayServer(&infrastructure.AuthenticationHTTPClient{BaseURL: auth.URL}, application.NewRateLimiter(100, time.Minute), application.NewRateLimiter(100, time.Minute), auth.URL, "", "", "", "")
	if !f.noAudit {
		gw = gw.WithAuditServiceURL(audit.URL)
	}
	return gw.Routes()
}

func okActivity() *activityFixture {
	return &activityFixture{status: http.StatusOK, cacheControl: "no-store", body: activityBody}
}

func getActivity(gw http.Handler, method, query, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/me/activity"+query, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	gw.ServeHTTP(rec, req)
	return rec
}

const activityPeriod = "?from=2026-11-28T00:00:00Z&to=2026-12-05T01:00:00%2B01:00"

func TestMeActivity_TheUserAndTheLoginNameAreTheTokens_TheAnswerInThePublicSpelling(t *testing.T) {
	f := okActivity()
	rec := getActivity(f.gateway(t), http.MethodGet, activityPeriod, "good-token")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("response %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	if f.auditPath != "POST /audit/v1/me/activity" {
		t.Fatalf("upstream %s", f.auditPath)
	}
	want := map[string]any{"actor_id": "user-verified", "login_name": "alice", "from": "2026-11-28T00:00:00Z", "to": "2026-12-05T00:00:00Z"}
	if len(f.auditBody) != len(want) {
		t.Fatalf("upstream body %#v", f.auditBody)
	}
	for k, v := range want {
		if f.auditBody[k] != v {
			t.Fatalf("upstream %s = %v, want %v (body %#v)", k, f.auditBody[k], v, f.auditBody)
		}
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["asOf"] != "2026-12-05T09:00:00.5Z" || got["truncated"] != false || got["from"] != "2026-11-28T00:00:00Z" {
		t.Fatalf("body %s", rec.Body)
	}
	events, _ := got["events"].([]any)
	if len(events) != 2 {
		t.Fatalf("events %s", rec.Body)
	}
	first, _ := events[0].(map[string]any)
	if len(first) != 6 || first["resourceType"] != "login" || first["resourceId"] != "alice" || first["result"] != "failure" || first["id"] != "e2" {
		t.Fatalf("first event %#v", first)
	}
	if strings.Contains(rec.Body.String(), "resource_type") || strings.Contains(rec.Body.String(), "as_of") {
		t.Fatalf("the Audit Service's spelling leaked: %s", rec.Body)
	}
}

func TestMeActivity_TheClientGivesThePeriod_AndNothingElse(t *testing.T) {
	for name, q := range map[string]string{
		"no period":       "",
		"from only":       "?from=2026-11-28T00:00:00Z",
		"another user":    activityPeriod + "&actor_id=u-bob",
		"another login":   activityPeriod + "&login_name=bob",
		"from twice":      "?from=2026-11-28T00:00:00Z&from=2026-11-29T00:00:00Z&to=2026-12-05T00:00:00Z",
		"not a time":      "?from=yesterday&to=2026-12-05T00:00:00Z",
		"a time too long": "?from=2026-11-28T00:00:00." + strings.Repeat("0", 50) + "Z&to=2026-12-05T00:00:00Z",
	} {
		f := okActivity()
		if rec := getActivity(f.gateway(t), http.MethodGet, q, "good-token"); rec.Code != http.StatusBadRequest || f.auditCalls != 0 {
			t.Fatalf("%s: %d, %d upstream calls", name, rec.Code, f.auditCalls)
		}
	}
	f := okActivity()
	if rec := getActivity(f.gateway(t), http.MethodPost, activityPeriod, "good-token"); rec.Code != http.StatusMethodNotAllowed || f.auditCalls != 0 {
		t.Fatalf("POST: %d", rec.Code)
	}
	if rec := getActivity(f.gateway(t), http.MethodGet, activityPeriod, ""); rec.Code != http.StatusUnauthorized || f.auditCalls != 0 {
		t.Fatalf("without a token: %d", rec.Code)
	}
	if rec := getActivity(f.gateway(t), http.MethodGet, activityPeriod, "forged"); rec.Code != http.StatusUnauthorized || f.auditCalls != 0 {
		t.Fatalf("with another token: %d", rec.Code)
	}
}

func TestMeActivity_TheAuditServicesAnswers_InTheGatewaysWords(t *testing.T) {
	for name, c := range map[string]struct {
		status       int
		cacheControl string
		retryAfter   string
		body         string
		want         int
		wantRetry    string
	}{
		"bad period":      {http.StatusBadRequest, "", "", "the internal words", http.StatusBadRequest, ""},
		"busy":            {http.StatusTooManyRequests, "", "7", "", http.StatusTooManyRequests, "7"},
		"busy, odd retry": {http.StatusTooManyRequests, "", "99999", "", http.StatusTooManyRequests, "5"},
		"unavailable":     {http.StatusServiceUnavailable, "", "", "chain broken at event 12", http.StatusServiceUnavailable, ""},
		"forbidden":       {http.StatusForbidden, "", "", "", http.StatusServiceUnavailable, ""},
		// Another status, even with a body in shape: not an answer.
		"created, in shape": {http.StatusCreated, "no-store", "", activityBody, http.StatusServiceUnavailable, ""},
		"no no-store":       {http.StatusOK, "", "", activityBody, http.StatusServiceUnavailable, ""},
	} {
		f := &activityFixture{status: c.status, cacheControl: c.cacheControl, retryAfter: c.retryAfter, body: c.body}
		rec := getActivity(f.gateway(t), http.MethodGet, activityPeriod, "good-token")
		if rec.Code != c.want || rec.Header().Get("Retry-After") != c.wantRetry || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: %d retry %q %v", name, rec.Code, rec.Header().Get("Retry-After"), rec.Header())
		}
		if strings.Contains(rec.Body.String(), "internal words") || strings.Contains(rec.Body.String(), "event 12") {
			t.Fatalf("%s: the Audit Service's text was relayed: %s", name, rec.Body)
		}
	}
	f := okActivity()
	f.noAudit = true
	if rec := getActivity(f.gateway(t), http.MethodGet, activityPeriod, "good-token"); rec.Code != http.StatusServiceUnavailable || f.auditCalls != 0 {
		t.Fatalf("without an Audit Service: %d", rec.Code)
	}
}

// An answer out of the contract is not relayed, not even in part.
func TestMeActivity_AnAnswerOutOfTheContractIsNotRelayed(t *testing.T) {
	event := func(over string) string {
		return `{"from":"2026-11-28T00:00:00Z","to":"2026-12-05T00:00:00Z","as_of":"2026-12-05T09:00:00Z","events":[` + over + `],"truncated":false}`
	}
	ok := `{"id":"e1","at":"2026-12-04T16:40:03Z","action":"session.create","result":"success","resource_type":"session","resource_id":"s1"}`
	many := strings.TrimSuffix(strings.Repeat(ok+",", 201), ",")
	for name, body := range map[string]string{
		"a detail":      event(`{"id":"e1","at":"2026-12-04T16:40:03Z","action":"session.create","result":"success","resource_type":"session","resource_id":"s1","details":{"ticket":"x"}}`),
		"an actor":      strings.Replace(event(ok), `"truncated":false`, `"truncated":false,"actor_id":"u-bob"`, 1),
		"201 events":    event(many),
		"odd result":    event(strings.Replace(ok, `"success"`, `"maybe"`, 1)),
		"empty action":  event(strings.Replace(ok, `"session.create"`, `""`, 1)),
		"no time":       event(strings.Replace(ok, `"at":"2026-12-04T16:40:03Z",`, ``, 1)),
		"long resource": event(strings.Replace(ok, `"s1"`, `"`+strings.Repeat("s", 257)+`"`, 1)),
		"no truncated":  strings.Replace(event(ok), `,"truncated":false`, ``, 1),
		"no events":     `{"from":"2026-11-28T00:00:00Z","to":"2026-12-05T00:00:00Z","as_of":"2026-12-05T09:00:00Z","truncated":false}`,
		"no as_of":      strings.Replace(event(ok), `"as_of":"2026-12-05T09:00:00Z",`, ``, 1),
		"two documents": event(ok) + event(ok),
		"not JSON":      `<html>`,
		"too large":     event(ok) + strings.Repeat(" ", 512<<10),
	} {
		f := &activityFixture{status: http.StatusOK, cacheControl: "no-store", body: body}
		rec := getActivity(f.gateway(t), http.MethodGet, activityPeriod, "good-token")
		if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "session") {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	// Exactly 200 events, and an empty list: relayed.
	for name, body := range map[string]string{
		"200 events": event(strings.TrimSuffix(strings.Repeat(ok+",", 200), ",")),
		"none":       event(""),
	} {
		f := &activityFixture{status: http.StatusOK, cacheControl: "no-store", body: body}
		if rec := getActivity(f.gateway(t), http.MethodGet, activityPeriod, "good-token"); rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
}
