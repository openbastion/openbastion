package interfaces_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/services/access/api-gateway/internal/application"
)

// reviewUpstream is the Session Broker or the Command Recorder: one answer, and what it was asked.
type reviewUpstream struct {
	status int
	body   string
	asked  []string
}

func (u *reviewUpstream) start(t *testing.T) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		u.asked = append(u.asked, strings.TrimSpace(r.Method+" "+r.URL.Path+"?"+r.URL.Query().Encode()+" "+string(body)))
		w.WriteHeader(u.status)
		_, _ = io.WriteString(w, u.body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

const (
	reviewID    = "0123456789abcdef0123456789abcdef"
	brokerOne   = `{"id":"` + reviewID + `","sessionId":"s1","accountId":"acc","requesterId":"bob","rule":2,"program":"reboot","firstSequence":4,"lastSequence":5,"status":"pending","createdAt":"2026-12-25T10:00:00Z","expiresAt":"2026-12-25T10:05:00Z","revision":1}`
	reviewLines = `{"lines":["if true; then","reboot; fi"]}`
)

func newReviewGateway(t *testing.T) (broker, recorder *reviewUpstream, call func(method, path, token, body string) *httptest.ResponseRecorder) {
	t.Helper()
	auth := newFakeTokenVerifierServer(t, "good", "user-verified", "alice", []string{"sre", "dba"})
	t.Cleanup(auth.Close)
	broker, recorder = &reviewUpstream{status: 200, body: brokerOne}, &reviewUpstream{status: 200, body: reviewLines}
	routes := newTestGateway(t, auth.URL, broker.start(t), "", "", recorder.start(t)).Routes()
	return broker, recorder, func(method, path, token, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		routes.ServeHTTP(rec, req)
		return rec
	}
}

func TestCommandReviews_TheCallerIsWhoTheTokenSays(t *testing.T) {
	broker, recorder, call := newReviewGateway(t)
	one := "/command-reviews/" + reviewID

	broker.body = `{"items":[` + brokerOne + `],"page":2,"pageSize":10,"totalItems":11,"truncated":true}`
	rec := call("GET", "/command-reviews?page=2&pageSize=10&callerId=mallory&actorRoles=root", "good", "")
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" || broker.asked[0] != "GET /command-reviews?callerId=user-verified&page=2&pageSize=10" {
		t.Fatalf("list: %d %v, asked %q", rec.Code, rec.Header(), broker.asked)
	}
	if got := rec.Body.String(); strings.Contains(got, "equence") || strings.Contains(got, "lines") || !strings.Contains(got, `"totalItems":11,"truncated":true`) || !strings.Contains(got, `"program":"reboot"`) {
		t.Errorf("list: %s", got)
	}
	broker.body = `{}`
	if got := call("GET", "/command-reviews", "good", "").Body.String(); !strings.Contains(got, `"items":[]`) {
		t.Errorf("an empty list: %s", got)
	}

	broker.body, broker.asked = brokerOne, nil
	rec = call("GET", one+"?callerId=mallory&first=1&last=99&accountId=other", "good", "")
	var shown struct {
		Lines    []string
		Revision int
	}
	if json.Unmarshal(rec.Body.Bytes(), &shown); rec.Code != 200 || strings.Contains(rec.Body.String(), "equence") || len(shown.Lines) != 2 || shown.Lines[1] != "reboot; fi" || shown.Revision != 1 || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("one: %d %s", rec.Code, rec.Body)
	}
	if broker.asked[0] != "GET "+one+"?callerId=user-verified" || len(recorder.asked) != 1 ||
		recorder.asked[0] != "GET /recorder/v1/sessions/s1/reviewed-lines?accountId=acc&actorRoles=sre%2Cdba&callerId=user-verified&first=4&last=5" {
		t.Errorf("asked %q, %q", broker.asked, recorder.asked)
	}

	for _, decision := range []string{"approve", "reject"} {
		broker.asked = nil
		if rec := call("POST", one+"/"+decision, "good", `{"revision":1}`); rec.Code != 200 || strings.Contains(rec.Body.String(), "equence") ||
			broker.asked[0] != "POST "+one+"/"+decision+`? {"decidedBy":"user-verified","revision":1}` {
			t.Errorf("%s: %d %s, asked %q", decision, rec.Code, rec.Body, broker.asked)
		}
	}
}

func TestCommandReviews_WhatIsRefusedHere(t *testing.T) {
	broker, recorder, call := newReviewGateway(t)
	one := "/command-reviews/" + reviewID
	for name, tc := range map[string]struct {
		method, path, token, body string
		want                      int
	}{
		"no token, list":           {"GET", "/command-reviews", "", "", 401},
		"no token, one":            {"GET", one, "", "", 401},
		"no token, decision":       {"POST", one + "/approve", "", `{"revision":1}`, 401},
		"a decision for another":   {"POST", one + "/approve", "good", `{"revision":1,"decidedBy":"bob"}`, 400},
		"no revision":              {"POST", one + "/approve", "good", `{}`, 400},
		"two bodies":               {"POST", one + "/reject", "good", `{"revision":1}{}`, 400},
		"no body":                  {"POST", one + "/reject", "good", ``, 400},
		"not an identifier":        {"GET", "/command-reviews/..%2Fsessions", "good", "", 404},
		"not one, decision":        {"POST", "/command-reviews/xyz/approve", "good", `{"revision":1}`, 404},
		"a decision that is a GET": {"GET", one + "/approve", "good", "", 405},
	} {
		if rec := call(tc.method, tc.path, tc.token, tc.body); rec.Code != tc.want {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	if len(broker.asked)+len(recorder.asked) != 0 {
		t.Errorf("asked %q, %q", broker.asked, recorder.asked)
	}
}

// Nobody is shown a review without all of its lines.
func TestCommandReviews_WithoutTheLinesThereIsNoAnswer(t *testing.T) {
	broker, recorder, call := newReviewGateway(t)
	one := "/command-reviews/" + reviewID
	for name, tc := range map[string]struct {
		brokerStatus   int
		brokerBody     string
		recorderStatus int
		recorderBody   string
		want           int
		lines          bool // whether the recorder is asked
	}{
		"not theirs":           {404, "command review not found", 200, reviewLines, 404, false},
		"broker down":          {503, "secret detail", 200, reviewLines, 503, false},
		"no ranks":             {200, `{"sessionId":"s1","accountId":"acc"}`, 200, reviewLines, 502, false},
		"no account":           {200, `{"sessionId":"s1","firstSequence":4,"lastSequence":5}`, 200, reviewLines, 502, false},
		"not readable":         {200, `<html>`, 200, reviewLines, 502, false},
		"no right to the line": {200, brokerOne, 403, "forbidden", 403, true},
		"recorder down":        {200, brokerOne, 503, "secret detail", 503, true},
		"a line is missing":    {200, brokerOne, 200, `{"lines":["reboot; fi"]}`, 502, true},
		"no line":              {200, brokerOne, 200, `{}`, 502, true},
	} {
		broker.status, broker.body, recorder.status, recorder.body, recorder.asked = tc.brokerStatus, tc.brokerBody, tc.recorderStatus, tc.recorderBody, nil
		rec := call("GET", one, "good", "")
		if rec.Code != tc.want || strings.Contains(rec.Body.String(), "secret detail") || strings.Contains(rec.Body.String(), "reboot") || (len(recorder.asked) == 1) != tc.lines {
			t.Errorf("%s: %d %s, asked %q", name, rec.Code, rec.Body, recorder.asked)
		}
	}
	broker.status, broker.body = 409, "the command review is not in the expected state"
	if rec := call("POST", one+"/approve", "good", `{"revision":1}`); rec.Code != 409 {
		t.Errorf("already decided: %d", rec.Code)
	}
}

// A decision has the budget of the other session actions: a refused one is an audit event too.
func TestCommandReviews_DecisionsAreCharged(t *testing.T) {
	auth := newFakeTokenVerifierServer(t, "good", "user-verified", "alice", nil)
	defer auth.Close()
	broker := &reviewUpstream{status: 200, body: brokerOne}
	routes := newTestGateway(t, auth.URL, broker.start(t)).WithSessionActionLimiter(application.NewSessionActionLimiter(1, 1)).Routes()
	for _, want := range []int{200, 429} {
		req := httptest.NewRequest("POST", "/command-reviews/"+reviewID+"/reject", strings.NewReader(`{"revision":1}`))
		req.Header.Set("Authorization", "Bearer good")
		rec := httptest.NewRecorder()
		if routes.ServeHTTP(rec, req); rec.Code != want {
			t.Errorf("%d, want %d", rec.Code, want)
		}
	}
	if len(broker.asked) != 1 {
		t.Errorf("asked %q", broker.asked)
	}
}
