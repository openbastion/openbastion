package interfaces_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/interfaces"
)

func TestCommandReviewsOverHTTP(t *testing.T) {
	svc := approvalService(allowAuthz{}, quietAudit{})
	opened := send(svc, http.MethodPost, "/sessions", `{"requestedBy":"alice","actorRoles":["dba"],"targetAccountId":"acc1","protocol":"ssh","justification":"routine","durationMinutes":20}`)
	_, rest, _ := strings.Cut(opened.Body.String(), `"id":"`)
	session, _, _ := strings.Cut(rest, `"`)
	if opened.Code != http.StatusCreated || session == "" {
		t.Fatalf("%d %s", opened.Code, opened.Body)
	}
	id, other := strings.Repeat("0a", 16), strings.Repeat("0b", 16)
	do := func(method, path, body string, status int, says string) {
		t.Helper()
		rec := send(svc, method, path, body)
		if rec.Code != status || !strings.Contains(rec.Body.String(), says) {
			t.Errorf("%s %s: %d %s, want %d %s", method, path, rec.Code, rec.Body, status, says)
		}
	}
	const internal, public = "/internal/v1/command-reviews", "/command-reviews"
	ask := `"session_id":"` + session + `","rule":1,"program":"reboot","policy_sha256":"` + strings.Repeat("ab", 32) + `","first_sequence":1,"last_sequence":1}`
	do("POST", internal, `{"review_id":"`+id+`","line":"reboot now",`+ask, 400, "")
	do("POST", internal, `{"review_id":"short",`+ask, 400, "")
	do("POST", internal, `{"review_id":"`+id+`",`+ask, 202, `{"status":"pending","decision_expires_at":"`)

	do("GET", public+"?callerId=bob&page=1&pageSize=5", "", 200, `"program":"reboot","firstSequence":1,"lastSequence":1,"status":"pending"`)
	do("GET", public+"?callerId=alice", "", 200, `"items":[]`)
	do("GET", public, "", 403, "")
	do("GET", public+"/"+id+"?callerId=bob", "", 200, `"requesterId":"alice"`)
	do("GET", public+"/"+id+"?callerId=alice", "", 404, "")
	do("GET", public+"/"+other+"?callerId=bob", "", 404, "")

	claim := `{"session_id":"` + session + `"}`
	do("POST", internal+"/"+id+"/claim", claim, 200, `{"status":"pending"}`)
	do("POST", internal+"/"+id+"/claim", `{"session_id":"nope"}`, 404, "")
	do("POST", public+"/"+id+"/approve", `{"decidedBy":"alice","revision":1}`, 404, "")
	do("POST", public+"/"+id+"/approve", `{"decidedBy":"bob","revision":1,"command":"id"}`, 400, "")
	do("POST", public+"/"+id+"/approve", `{"decidedBy":"bob","revision":1}`, 200, `"status":"approved"`)
	do("POST", public+"/"+id+"/reject", `{"decidedBy":"bob","revision":1}`, 409, "")
	do("POST", internal+"/"+id+"/claim", claim, 200, `{"status":"granted"}`)
	do("POST", internal+"/"+id+"/claim", claim, 200, `{"status":"expired"}`)

	do("POST", internal, `{"review_id":"`+other+`",`+ask, 202, "")
	do("POST", internal+"/"+other+"/cancel", `{"session_id":"`+session+`","reason_code":"why"}`, 400, "")
	do("POST", internal+"/"+other+"/cancel", `{"session_id":"`+session+`","reason_code":"operator_abandoned"}`, 204, "")
	do("POST", internal+"/"+other+"/claim", claim, 200, `{"status":"cancelled"}`)
}

// ADR-0238 (c): a proxy asks for the review of the sessions it relays, and has no hand on those of another.
func TestCommandReviews_OfItsOwnSessionsOnly(t *testing.T) {
	svc := approvalService(allowAuthz{}, quietAudit{})
	opened := send(svc, http.MethodPost, "/sessions", `{"requestedBy":"alice","actorRoles":["dba"],"targetAccountId":"acc1","protocol":"ssh","justification":"routine","durationMinutes":20}`)
	_, rest, _ := strings.Cut(opened.Body.String(), `"id":"`)
	session, _, _ := strings.Cut(rest, `"`)
	id := strings.Repeat("0a", 16)
	const internal = "/internal/v1/command-reviews"
	as := func(caller, path, body string) int {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, internal+path, strings.NewReader(body))
		interfaces.NewHTTPServer(svc).Routes().ServeHTTP(rec, req.WithContext(mtls.WithCaller(req.Context(), caller)))
		return rec.Code
	}
	ask := `{"review_id":"` + id + `","session_id":"` + session + `","rule":1,"program":"reboot","policy_sha256":"` + strings.Repeat("ab", 32) + `","first_sequence":1,"last_sequence":1}`
	claim, cancel := `{"session_id":"`+session+`"}`, `{"session_id":"`+session+`","reason_code":"operator_abandoned"}`
	if code := as(mtls.KubernetesProxy, "", ask); code != http.StatusNotFound {
		t.Errorf("asked by another proxy: %d", code)
	}
	if code := as(mtls.SSHProxy, "", ask); code != http.StatusAccepted {
		t.Fatalf("asked by its proxy: %d", code)
	}
	for path, body := range map[string]string{"/" + id + "/claim": claim, "/" + id + "/cancel": cancel} {
		if code := as(mtls.KubernetesProxy, path, body); code != http.StatusNotFound {
			t.Errorf("%s by another proxy: %d", path, code)
		}
	}
	if code := as(mtls.SSHProxy, "/"+id+"/claim", claim); code != http.StatusOK {
		t.Errorf("claimed by its proxy: %d", code)
	}
	if code := as(mtls.SSHProxy, "/"+id+"/cancel", cancel); code != http.StatusNoContent {
		t.Errorf("cancelled by its proxy: %d", code)
	}
}
