package application_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/workflow-service/internal/application"
	"github.com/openbastion/openbastion/services/access/workflow-service/internal/domain"
	"github.com/openbastion/openbastion/services/access/workflow-service/internal/infrastructure"
)

// rights grants "user resource action"; err is an Authorization Service that does not answer.
type rights struct {
	granted map[string]bool
	err     error
}

func (r *rights) CheckAccess(_ context.Context, user string, _ []string, resource, action string) (bool, string, error) {
	return r.granted[user+" "+resource+" "+action], "", r.err
}

type reviewAudit struct {
	partiesAudit
	failAt string // the action that is not written
}

func (a *reviewAudit) EmitEvent(ctx context.Context, actor, action, kind, id string, details map[string]string, success bool) error {
	if action == a.failAt {
		return errors.New("no audit")
	}
	return a.partiesAudit.EmitEvent(ctx, actor, action, kind, id, details, success)
}

type reviewFixture struct {
	store   *infrastructure.MemoryStore
	rights  *rights
	audit   *reviewAudit
	users   usersFake
	service *application.ApprovalService
	now     time.Time
}

func newReviews(t *testing.T) *reviewFixture {
	t.Helper()
	f := &reviewFixture{store: infrastructure.NewMemoryStore(), audit: &reviewAudit{}, users: activeUsers("user_holder", "user_launcher", "user_oncall", "user_sessions"), now: time.Now().UTC(),
		rights: &rights{granted: map[string]bool{
			// The two parties hold the right too: it is not what keeps them out.
			"user_holder command-review:account:acct command:review":     true,
			"user_launcher command-review:account:acct command:review":   true,
			"user_oncall command-review:account:acct command:review":     true,
			"user_sessions session-approve:account:acct session:approve": true,
		}}}
	f.service = application.NewApprovalService(f.store, f.store, f.users, f.rights, f.audit).WithClock(func() time.Time { return f.now })
	return f
}

func (f *reviewFixture) input(id string) domain.CreateApprovalInput {
	return domain.CreateApprovalInput{RequestID: id, ResourceType: "command", ResourceID: id, IdempotencyKey: id, RequesterUserID: "user_holder", InitiatorUserID: "user_launcher",
		AccountID: "acct", DecisionExpiresAt: f.now.Add(5 * time.Minute), Command: &domain.CommandReview{SessionID: "sess", Rule: 1, Program: "reboot", FirstSequence: 1, LastSequence: 1}}
}

func (f *reviewFixture) create(t *testing.T, id string) {
	t.Helper()
	if _, err := f.service.CreateApprovalRequest(context.Background(), f.input(id)); err != nil {
		t.Fatal(err)
	}
}

func (f *reviewFixture) decide(id, actor string) error {
	_, err := f.service.DecideApprovalRequest(context.Background(), id, actor, nil, 1, domain.ApprovalApproved, "")
	return err
}

func TestCommandReview_AnyHolderOfTheRightDecidesButTheParties(t *testing.T) {
	f, ctx := newReviews(t), context.Background()
	f.create(t, "rev_1")
	for actor, sees := range map[string]bool{"user_oncall": true, "user_holder": false, "user_launcher": false, "user_sessions": false} {
		page, err := f.service.ListPendingCommandReviews(ctx, actor, nil, 1, 10)
		if err != nil || (len(page.Items) == 1) != sees {
			t.Errorf("%s lists %+v, %v", actor, page, err)
		}
		_, err = f.service.DecidableCommandReview(ctx, "rev_1", actor)
		if sees != (err == nil) || !sees && !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("%s reads it: %v", actor, err)
		}
		if !sees {
			if err := f.decide("rev_1", actor); !errors.Is(err, domain.ErrForbidden) {
				t.Errorf("%s decides: %v", actor, err)
			}
		}
	}
	if page, err := f.service.ListPendingApprovals(ctx, "user_oncall", nil, 1, 10); err != nil || len(page.Items) != 0 {
		t.Errorf("a review among the sessions: %+v %v", page, err)
	}
	if err := f.decide("rev_1", "user_oncall"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.DecidableCommandReview(ctx, "rev_1", "user_oncall"); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("decided, it is still to decide: %v", err)
	}
	if _, err := f.service.DecidableCommandReview(ctx, "rev_1", "user_holder"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("decided, a party learns of it: %v", err)
	}
	if _, err := f.service.ConsumeCommandReview(ctx, "rev_1"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.ConsumeCommandReview(ctx, "rev_1"); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("used twice: %v", err)
	}
	for _, e := range f.audit.events {
		if e.action != "workflow.approvals.listed" && (e.details["session_id"] != "sess" && e.action != "workflow.approval_request_denied" || e.details["on_behalf_of"] != "user_holder") {
			t.Errorf("%+v does not say what it is about", e)
		}
	}
}

func TestCommandReview_WhatIsNotWellAskedIsRefused(t *testing.T) {
	f := newReviews(t)
	for name, change := range map[string]func(*domain.CreateApprovalInput){
		"no command":               func(in *domain.CreateApprovalInput) { in.Command = nil },
		"a session with a command": func(in *domain.CreateApprovalInput) { in.ResourceType = "session" },
		"a ticket":                 func(in *domain.CreateApprovalInput) { in.TicketReference = "CHG-1" },
		"another key":              func(in *domain.CreateApprovalInput) { in.IdempotencyKey = "other" },
		"another resource":         func(in *domain.CreateApprovalInput) { in.ResourceID = "other" },
		"no holder":                func(in *domain.CreateApprovalInput) { in.RequesterUserID = "" },
		"no account":               func(in *domain.CreateApprovalInput) { in.AccountID = "" },
		"one person as both":       func(in *domain.CreateApprovalInput) { in.InitiatorUserID = "user_holder" },
		"no session":               func(in *domain.CreateApprovalInput) { in.Command.SessionID = "" },
		"rule 0":                   func(in *domain.CreateApprovalInput) { in.Command.Rule = 0 },
		"rule 65":                  func(in *domain.CreateApprovalInput) { in.Command.Rule = 65 },
		"no program":               func(in *domain.CreateApprovalInput) { in.Command.Program = "" },
		"a long program":           func(in *domain.CreateApprovalInput) { in.Command.Program = strings.Repeat("a", 201) },
		"a program with a newline": func(in *domain.CreateApprovalInput) { in.Command.Program = "a\nb" },
		"line 0":                   func(in *domain.CreateApprovalInput) { in.Command.FirstSequence = 0 },
		"lines out of order":       func(in *domain.CreateApprovalInput) { in.Command.FirstSequence = 2 },
		"65 lines":                 func(in *domain.CreateApprovalInput) { in.Command.LastSequence = 65 },
		"more than six minutes":    func(in *domain.CreateApprovalInput) { in.DecisionExpiresAt = f.now.Add(6*time.Minute + 1) },
		"no time left":             func(in *domain.CreateApprovalInput) { in.DecisionExpiresAt = f.now },
	} {
		in := f.input("rev")
		change(&in)
		if _, err := f.service.CreateApprovalRequest(context.Background(), in); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	in := f.input("rev")
	in.Command.LastSequence, in.Command.Rule, in.Command.Program = 64, 64, strings.Repeat("a", 200)
	if _, err := f.service.CreateApprovalRequest(context.Background(), in); err != nil {
		t.Errorf("at the bounds: %v", err)
	}
}

func TestCommandReview_ADependencyThatDoesNotAnswerLetsNothingThrough(t *testing.T) {
	ctx := context.Background()
	f := newReviews(t)
	f.audit.failAt = "workflow.approval_request_authorized"
	if _, err := f.service.CreateApprovalRequest(ctx, f.input("rev_0")); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("created without audit: %v", err)
	}
	if _, err := f.store.GetApprovalRequest(ctx, "rev_0"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("stored without audit: %v", err)
	}
	f.audit.failAt = ""
	f.create(t, "rev_1")
	f.audit.failAt = "workflow.approvals.listed"
	if _, err := f.service.ListPendingCommandReviews(ctx, "user_oncall", nil, 1, 10); !errors.Is(err, domain.ErrUnavailable) {
		t.Errorf("listed without audit: %v", err)
	}
	f.audit.failAt = "workflow.approval_decision_authorized"
	if err := f.decide("rev_1", "user_oncall"); !errors.Is(err, domain.ErrUnavailable) {
		t.Errorf("decided without audit: %v", err)
	}
	f.audit.failAt = ""
	f.rights.err = errors.New("no answer")
	if _, err := f.service.ListPendingCommandReviews(ctx, "user_oncall", nil, 1, 10); !errors.Is(err, domain.ErrUnavailable) {
		t.Errorf("listed without Authorization: %v", err)
	}
	if _, err := f.service.DecidableCommandReview(ctx, "rev_1", "user_oncall"); !errors.Is(err, domain.ErrUnavailable) {
		t.Errorf("read without Authorization: %v", err)
	}
	f.rights.err = nil
	if err := f.decide("rev_1", "user_oncall"); err != nil {
		t.Fatal(err)
	}
	f.audit.failAt = "workflow.approval_consume_authorized"
	if _, err := f.service.ConsumeCommandReview(ctx, "rev_1"); !errors.Is(err, domain.ErrUnavailable) {
		t.Errorf("used without audit: %v", err)
	}
	f.audit.failAt = ""
	f.now = f.now.Add(5 * time.Minute)
	if _, err := f.service.ConsumeCommandReview(ctx, "rev_1"); !errors.Is(err, domain.ErrExpired) {
		t.Errorf("used past its deadline: %v", err)
	}
}

func TestCommandReview_PeopleWhoLeftNeitherAskNorDecide(t *testing.T) {
	f, ctx := newReviews(t), context.Background()
	f.create(t, "rev_1")
	gone := func(id string) { u := f.users[id]; u.Active = false; f.users[id] = u }
	gone("user_oncall")
	if _, err := f.service.ListPendingCommandReviews(ctx, "user_oncall", nil, 1, 10); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("lists: %v", err)
	}
	if _, err := f.service.DecidableCommandReview(ctx, "rev_1", "user_oncall"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("reads: %v", err)
	}
	if err := f.decide("rev_1", "user_oncall"); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("decides: %v", err)
	}
	gone("user_holder")
	if _, err := f.service.CreateApprovalRequest(ctx, f.input("rev_2")); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("asks: %v", err)
	}
}

// A review past its end that nobody swept does not keep the next one out.
func TestCommandReview_AnExpiredOneLeavesItsPlace(t *testing.T) {
	f := newReviews(t)
	f.create(t, "rev_1")
	if _, err := f.service.CreateApprovalRequest(context.Background(), f.input("rev_2")); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a second one while the first waits: %v", err)
	}
	f.now = f.now.Add(5 * time.Minute)
	f.create(t, "rev_3")
	if r, err := f.store.GetApprovalRequest(context.Background(), "rev_1"); err != nil || r.Status != domain.ApprovalExpired {
		t.Fatalf("%+v %v", r, err)
	}
}

// What a review is about is part of what makes two requests the same.
func TestCommandReview_TheSameKeyDoesNotCoverAnotherLine(t *testing.T) {
	f := newReviews(t)
	first := f.input("rev_1")
	first.Command.LastSequence = 3
	if _, err := f.service.CreateApprovalRequest(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*domain.CommandReview){
		"session": func(c *domain.CommandReview) { c.SessionID = "other" }, "rule": func(c *domain.CommandReview) { c.Rule = 2 },
		"program": func(c *domain.CommandReview) { c.Program = "halt" }, "last line": func(c *domain.CommandReview) { c.LastSequence = 2 },
		"first line": func(c *domain.CommandReview) { c.FirstSequence = 2 },
	} {
		in := f.input("rev_1")
		in.Command.LastSequence = 3
		change(in.Command)
		if _, err := f.service.CreateApprovalRequest(context.Background(), in); !errors.Is(err, domain.ErrIdempotencyConflict) {
			t.Errorf("another %s under the same key: %v", name, err)
		}
	}
}
