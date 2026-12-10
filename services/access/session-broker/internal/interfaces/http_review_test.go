package interfaces_test

// The review of a break-glass over HTTP (ADR-0193): the route, its status codes, the queue, and
// what a client never reads — a dependency's own error.

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

type movableClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *movableClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *movableClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func reviewBody(by, outcome, note string) string {
	b, _ := json.Marshal(map[string]any{"reviewedBy": by, "actorRoles": []string{"audit"}, "outcome": outcome, "note": note})
	return string(b)
}

func TestReviewOverHTTP_TheWholeLifecycle(t *testing.T) {
	audit := &leakyAudit{}
	clock := &movableClock{t: time.Now().UTC()}
	svc := approvalService(allowAuthz{}, audit).WithClock(clock.now)
	id := requestOverHTTP(t, svc)
	if rec := send(svc, http.MethodPost, "/sessions/"+id+"/approve", decisionBody("bob")); rec.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", rec.Code, rec.Body.String())
	}

	// Running: a conflict; then over.
	if rec := send(svc, http.MethodPost, "/sessions/"+id+"/review", reviewBody("carol", "justified", "checked")); rec.Code != http.StatusConflict {
		t.Fatalf("review of a running break-glass: %d %s", rec.Code, rec.Body.String())
	}
	clock.advance(time.Hour)

	queue := send(svc, http.MethodGet, "/sessions?status=breakglass_review&callerId=carol&actorRoles=audit", "")
	if queue.Code != http.StatusOK || !strings.Contains(queue.Body.String(), id) {
		t.Fatalf("queue: %d %s", queue.Code, queue.Body.String())
	}
	if rec := send(svc, http.MethodGet, "/sessions?status=reviewed&callerId=carol", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("an unknown listing: %d", rec.Code)
	}

	for _, c := range []struct {
		body string
		want int
	}{
		{`{`, http.StatusBadRequest},
		{reviewBody("carol", "fine", "checked"), http.StatusBadRequest},
		{reviewBody("carol", "justified", ""), http.StatusBadRequest},
		{reviewBody("alice", "justified", "checked"), http.StatusForbidden}, // the requester
		{reviewBody("bob", "justified", "checked"), http.StatusForbidden},   // the approver
	} {
		if rec := send(svc, http.MethodPost, "/sessions/"+id+"/review", c.body); rec.Code != c.want {
			t.Fatalf("%s: %d, want %d (%s)", c.body, rec.Code, c.want, rec.Body.String())
		}
	}
	if rec := send(svc, http.MethodPost, "/sessions/nope/review", reviewBody("carol", "justified", "checked")); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown session: %d", rec.Code)
	}
	if rec := send(svc, http.MethodGet, "/sessions/"+id+"/review", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET on the review: %d", rec.Code)
	}

	// The audit down: 503, the review not recorded, and nothing of the cause in the answer.
	audit.failing = true
	rec := send(svc, http.MethodPost, "/sessions/"+id+"/review", reviewBody("carol", "justified", "checked"))
	if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "10.9.8.7") {
		t.Fatalf("audit down: %d %s", rec.Code, rec.Body.String())
	}
	audit.failing = false

	rec = send(svc, http.MethodPost, "/sessions/"+id+"/review", reviewBody("carol", "unjustified", "no incident matches"))
	if rec.Code != http.StatusOK {
		t.Fatalf("review: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		BreakGlassReview struct {
			Owed       bool   `json:"owed"`
			ReviewedBy string `json:"reviewedBy"`
			ReviewedAt string `json:"reviewedAt"`
			Outcome    string `json:"outcome"`
		} `json:"breakGlassReview"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	r := out.BreakGlassReview
	if !r.Owed || r.ReviewedBy != "carol" || r.Outcome != "unjustified" || r.ReviewedAt == "" {
		t.Fatalf("the review as answered: %s", rec.Body.String())
	}
	if rec := send(svc, http.MethodPost, "/sessions/"+id+"/review", reviewBody("dave", "justified", "checked")); rec.Code != http.StatusConflict {
		t.Fatalf("a second review: %d", rec.Code)
	}
	if queue := send(svc, http.MethodGet, "/sessions?status=breakglass_review&callerId=carol&actorRoles=audit", ""); strings.Contains(queue.Body.String(), id) {
		t.Fatalf("a reviewed session is still queued: %s", queue.Body.String())
	}
	// Read back: the review is in the session.
	read := send(svc, http.MethodGet, "/sessions/"+id+"?callerId=alice&actorRoles=sre", "")
	if !strings.Contains(read.Body.String(), `"reviewedBy":"carol"`) {
		t.Fatalf("a read does not show the review: %d %s", read.Code, read.Body.String())
	}
}
