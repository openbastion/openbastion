package interfaces

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The review of a command line over HTTP (ADR-0228 (c)), and what stays as it was for a session.
func TestCommandReviewHTTP(t *testing.T) {
	h := approvalHTTPHandler(t)
	do := func(method, path, body string, status int, want ...string) {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, "/internal/v1/approval-requests"+path, strings.NewReader(body)))
		if w.Code != status {
			t.Fatalf("%s %s: %d %s, want %d", method, path, w.Code, w.Body, status)
		}
		for _, s := range want {
			if forbidden, not := strings.CutPrefix(s, "!"); strings.Contains(w.Body.String(), forbidden) == not {
				t.Errorf("%s %s: %s; about %q", method, path, w.Body, s)
			}
		}
	}
	const about = `"session_id":"sess_1","rule":2,"program":"reboot","first_sequence":3,"last_sequence":4`
	common := `{"context":{},"requester_user_id":"user_a","account_id":"acct_1","decision_expires_at":"2026-11-24T12:05:00Z",`
	do("POST", "", common+`"request_id":"rev_1","resource_type":"command","resource_id":"rev_1","idempotency_key":"rev_1","ticket_reference":"",`+about+`}`, 200, about, `"approver_user_id":""`, `!consumed_at`)
	do("POST", "", common+`"request_id":"sess_9","resource_type":"session","resource_id":"sess_9","idempotency_key":"sess_9","ticket_reference":"CHG-1"}`, 200, `!"rule"`, `!"session_id"`, `!consumed_at`)
	do("POST", "", common+`"request_id":"sess_8","resource_type":"session","resource_id":"sess_8","idempotency_key":"sess_8","ticket_reference":"CHG-1",`+about+`}`, 400)

	do("GET", "?actor_user_id=user_b", "", 200, "sess_9", "!rev_1")
	do("GET", "?actor_user_id=user_b&resource_type=session", "", 200, "sess_9", "!rev_1")
	do("GET", "?actor_user_id=user_b&resource_type=command&page=1&page_size=5", "", 200, "rev_1", "!sess_9")
	do("GET", "?actor_user_id=user_b&resource_type=other", "", 400)
	do("GET", "?actor_user_id=user_b&resource_type=command&resource_type=session", "", 400)

	do("GET", "/rev_1?actor_user_id=user_b", "", 200, about)
	do("GET", "/rev_1?actor_user_id=user_a", "", 404)
	do("GET", "/sess_9?actor_user_id=user_b", "", 404)
	do("GET", "/rev_1?other=1", "", 400)
	do("GET", "/rev_1", "", 200)

	do("POST", "/rev_1/consume", "", 409)
	do("POST", "/rev_1/approve", `{"context":{"actor_user_id":"user_b"},"expected_revision":1,"reason":""}`, 200, `"status":"approved"`)
	do("POST", "/rev_1/consume", "{}", 400)
	do("POST", "/rev_1/consume?again=1", "", 400)
	do("POST", "/rev_1/consume", "", 200, `"consumed_at":"2026-11-24T12:00:00Z"`)
	do("POST", "/rev_1/consume", "", http.StatusConflict)
	do("POST", "/sess_9/consume", "", http.StatusConflict)
}
