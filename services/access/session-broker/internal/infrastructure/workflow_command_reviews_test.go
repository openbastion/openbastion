package infrastructure_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

func TestWorkflowClient_CommandReviews(t *testing.T) {
	const item = `{"request_id":"r","resource_type":"command","resource_id":"r","requester_user_id":"a","initiator_user_id":"i","account_id":"acct","ticket_reference":"","approver_user_id":"","hierarchy_revision":0,"status":"approved","decision_expires_at":"2026-12-25T12:05:00Z","created_at":"2026-12-25T12:00:00Z","revision":2,"consumed_at":"2026-12-25T12:01:00Z","session_id":"s","rule":3,"program":"reboot","first_sequence":7,"last_sequence":8}`
	var asked, body string
	status := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		asked, body = r.Method+" "+r.URL.RequestURI(), string(b)
		w.WriteHeader(status)
		if strings.Contains(asked, "page=") {
			_, _ = io.WriteString(w, `{"items":[`+item+`],"page":2,"page_size":5,"total_items":6,"truncated":true}`)
			return
		}
		_, _ = io.WriteString(w, item)
	}))
	defer server.Close()
	c, ctx := &infrastructure.WorkflowHTTPClient{BaseURL: server.URL}, context.Background()
	command := domain.CommandReview{SessionID: "s", Rule: 3, Program: "reboot", FirstSequence: 7, LastSequence: 8}
	check := func(r *domain.WorkflowApprovalRequest, err error, want string) {
		t.Helper()
		if err != nil || r.Command == nil || *r.Command != command || r.ConsumedAt == nil || r.InitiatorUserID != "i" {
			t.Fatalf("%+v %v", r, err)
		}
		if asked != want {
			t.Errorf("asked %s, want %s", asked, want)
		}
	}
	r, err := c.CreateApprovalRequest(ctx, domain.WorkflowApprovalInput{RequestID: "r", ResourceType: "command", Command: &command})
	check(r, err, "POST /internal/v1/approval-requests")
	if !strings.Contains(body, `"session_id":"s","rule":3,"program":"reboot","first_sequence":7,"last_sequence":8`) {
		t.Errorf("sent %s", body)
	}
	r, err = c.DecidableCommandReview(ctx, "r/1", "b&c")
	check(r, err, "GET /internal/v1/approval-requests/r%2F1?actor_user_id=b%26c")
	r, err = c.ConsumeCommandReview(ctx, "r")
	check(r, err, "POST /internal/v1/approval-requests/r/consume")
	page, err := c.ListPendingCommandReviews(ctx, "b", 2, 5)
	if err != nil || len(page.Items) != 1 || page.TotalItems != 6 || !page.Truncated {
		t.Fatalf("%+v %v", page, err)
	}
	check(&page.Items[0], nil, "GET /internal/v1/approval-requests?actor_user_id=b&page=2&page_size=5&resource_type=command")
	// An ordinary request says nothing of a command: an older Workflow Service refuses what it does not know.
	if _, err := c.CreateApprovalRequest(ctx, domain.WorkflowApprovalInput{RequestID: "r", ResourceType: "session"}); err != nil || strings.Contains(body, "session_id") || strings.Contains(body, "rule") {
		t.Errorf("%v, sent %s", err, body)
	}
	status = http.StatusConflict
	if _, err := c.ConsumeCommandReview(ctx, "r"); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("%v", err)
	}
}
