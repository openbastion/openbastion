package application_test

// The review of a command line (ADR-0228 (c)), seen from the Broker.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

const opener = "helpdesk"

func rid(n int) string { return fmt.Sprintf("%032x", n) }

func reviewRequest(id, session string) application.CommandReviewRequest {
	return application.CommandReviewRequest{ReviewID: id, PolicySHA256: strings.Repeat("ab", 32),
		CommandReview: domain.CommandReview{SessionID: session, Rule: 2, Program: "reboot", FirstSequence: 4, LastSequence: 5}}
}

// newReviewFixture has two active sessions: sess-1, that opener opened for requester, and sess-2.
func newReviewFixture(t *testing.T) *reevaluationFixture {
	f := newReevaluationFixture()
	f.save(t, "sess-1", func(s *domain.Session) { s.RequesterID, s.OnBehalfOf = opener, requester })
	f.save(t, "sess-2", nil)
	return f
}

func (f *reevaluationFixture) ask(t *testing.T, id, session string) {
	t.Helper()
	if _, err := f.broker.RequestCommandReview(context.Background(), reviewRequest(id, session)); err != nil {
		t.Fatal(err)
	}
}

func (f *reevaluationFixture) decided(t *testing.T, id string, approve bool) {
	t.Helper()
	if _, err := f.broker.DecideCommandReview(context.Background(), id, approver, 1, approve); err != nil {
		t.Fatal(err)
	}
}

func (f *reevaluationFixture) claims(t *testing.T, id, session, want string) {
	t.Helper()
	if got, err := f.broker.ClaimCommandReview(context.Background(), id, session); err != nil || got != want {
		t.Errorf("claim: %q %v, want %q", got, err, want)
	}
}

// actions are the events about reviews, in order; a refusal ends with "!".
func reviewEvents(a *journalAudit) (out []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, e := range a.events {
		if name, ok := strings.CutPrefix(e.action, "session.command_review_"); ok {
			if !e.success {
				name += "!"
			}
			out = append(out, name)
		}
	}
	return out
}

func TestCommandReview_FromTheLineToItsUse(t *testing.T) {
	f, ctx := newReviewFixture(t), context.Background()
	expires, err := f.broker.RequestCommandReview(ctx, reviewRequest(rid(1), "sess-1"))
	if err != nil || !expires.Equal(f.clock.Now().Add(5*time.Minute)) {
		t.Fatalf("%v %v", expires, err)
	}
	sent := f.workflow.creates[0]
	if sent.RequesterUserID != requester || sent.InitiatorUserID != opener || sent.AccountID != acct || sent.ResourceType != "command" ||
		sent.IdempotencyKey != rid(1) || sent.ResourceID != rid(1) || sent.TicketReference != "" || *sent.Command != reviewRequest("", "sess-1").CommandReview {
		t.Fatalf("%+v", sent)
	}
	f.claims(t, rid(1), "sess-1", application.ReviewPending)
	if page, err := f.broker.ListCommandReviews(ctx, approver, 1, 10); err != nil || len(page.Items) != 1 {
		t.Fatalf("%+v %v", page, err)
	}
	if r, err := f.broker.CommandReview(ctx, rid(1), approver); err != nil || r.Command.Program != "reboot" {
		t.Fatalf("%+v %v", r, err)
	}
	f.decided(t, rid(1), true)

	// A claim that names another session finds nothing, and uses nothing.
	if _, err := f.broker.ClaimCommandReview(ctx, rid(1), "sess-2"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("another session claimed it: %v", err)
	}
	var wg sync.WaitGroup
	answers := make(chan string, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := f.broker.ClaimCommandReview(ctx, rid(1), "sess-1")
			if err != nil {
				t.Error(err)
			}
			answers <- got
		}()
	}
	wg.Wait()
	close(answers)
	count := map[string]int{}
	for a := range answers {
		count[a]++
	}
	if count[application.ReviewGranted] != 1 || count[application.ReviewExpired] != 7 {
		t.Fatalf("one approval answered %v", count)
	}
	events := reviewEvents(f.audit)
	if !slices.Equal(events[:2], []string{"requested", "approved"}) || strings.Count(strings.Join(events, " "), "granted") != 1 {
		t.Errorf("%v", events)
	}
	for i, d := range f.audit.details {
		if d["review_id"] != rid(1) || d["account_id"] != acct || d["rule"] != "2" || d["program"] != "reboot" || d["protocol"] != "ssh" || f.audit.events[i].resource != "sess-1" {
			t.Errorf("%+v %v", f.audit.events[i], d)
		}
		if f.audit.events[i].action == "session.command_review_granted" && d["approved_by"] != approver {
			t.Errorf("the use does not say who approved: %v", d)
		}
	}
}

func TestCommandReview_ARefusalAndAnEndNeverGrant(t *testing.T) {
	f := newReviewFixture(t)
	f.ask(t, rid(1), "sess-1")
	f.decided(t, rid(1), false)
	f.claims(t, rid(1), "sess-1", application.ReviewRejected)

	f.ask(t, rid(2), "sess-1") // nobody answers
	f.clock.advance(5 * time.Minute)
	f.claims(t, rid(2), "sess-1", application.ReviewExpired)

	f.ask(t, rid(3), "sess-2") // answered, and claimed too late
	f.decided(t, rid(3), true)
	f.clock.advance(5 * time.Minute)
	f.claims(t, rid(3), "sess-2", application.ReviewExpired)
}

func TestCommandReview_TheEndOfTheSessionBoundsIt(t *testing.T) {
	f, ctx := newReviewFixture(t), context.Background()
	f.clock.advance(118 * time.Minute)
	expires, err := f.broker.RequestCommandReview(ctx, reviewRequest(rid(1), "sess-1"))
	if err != nil || !expires.Equal(f.clock.Now().Add(2*time.Minute)) {
		t.Fatalf("%v %v", expires, err)
	}
	f.clock.advance(2*time.Minute + time.Second)
	f.claims(t, rid(1), "sess-1", application.ReviewCancelled)
	if _, err := f.broker.RequestCommandReview(ctx, reviewRequest(rid(2), "sess-2")); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("a session that is over asked for a review: %v", err)
	}
}

// Approved, then the session ends or the right goes: the line does not run.
func TestCommandReview_WhatChangesAfterTheApproval(t *testing.T) {
	for name, change := range map[string]struct {
		do   func(*testing.T, *reevaluationFixture)
		want string // empty: no answer
	}{
		"the session is terminated": {func(t *testing.T, f *reevaluationFixture) {
			f.save(t, "sess-1", func(s *domain.Session) {
				s.RequesterID, s.OnBehalfOf, s.Status = opener, requester, domain.StatusTerminated
			})
		}, application.ReviewCancelled},
		"the policy goes":     {func(_ *testing.T, f *reevaluationFixture) { f.authz.allow = nil }, application.ReviewCancelled},
		"the holder leaves":   {func(_ *testing.T, f *reevaluationFixture) { f.users.set(domain.UserAuthorization{Exists: true}, nil) }, application.ReviewCancelled},
		"nobody knows":        {func(_ *testing.T, f *reevaluationFixture) { f.users.set(activeSRE, errors.New("no answer")) }, ""},
		"Workflow is silent":  {func(_ *testing.T, f *reevaluationFixture) { f.workflow.down = errors.New("no answer") }, ""},
		"the use is not kept": {func(_ *testing.T, f *reevaluationFixture) { f.audit.failOn = "session.command_review_granted" }, ""},
		"Workflow answers about somebody else": {func(_ *testing.T, f *reevaluationFixture) {
			f.workflow.alter = func(r *domain.WorkflowApprovalRequest) { r.RequesterUserID = "other" }
		}, ""},
		"Workflow does not say it was used": {func(_ *testing.T, f *reevaluationFixture) {
			f.workflow.alter = func(r *domain.WorkflowApprovalRequest) { r.ConsumedAt = nil }
		}, ""},
		"a party approved": {func(_ *testing.T, f *reevaluationFixture) {
			f.workflow.alter = func(r *domain.WorkflowApprovalRequest) { r.DecidedBy = opener }
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			f := newReviewFixture(t)
			f.ask(t, rid(1), "sess-1")
			f.decided(t, rid(1), true)
			change.do(t, f)
			got, err := f.broker.ClaimCommandReview(context.Background(), rid(1), "sess-1")
			if got != change.want || change.want == "" && !errors.Is(err, domain.ErrUnavailable) || change.want != "" && err != nil {
				t.Fatalf("%q %v", got, err)
			}
			if slices.Contains(reviewEvents(f.audit), "granted") {
				t.Error("the audit says it was granted")
			}
		})
	}
}

// Without the event of its use, the approval is lost: it does not come back with the audit.
func TestCommandReview_AnApprovalLostStaysLost(t *testing.T) {
	f := newReviewFixture(t)
	f.ask(t, rid(1), "sess-1")
	f.decided(t, rid(1), true)
	f.audit.failOn = "session.command_review_granted"
	if got, err := f.broker.ClaimCommandReview(context.Background(), rid(1), "sess-1"); got != "" || err == nil {
		t.Fatalf("%q %v", got, err)
	}
	f.audit.stopFailing()
	f.claims(t, rid(1), "sess-1", application.ReviewExpired)
}

func TestCommandReview_ThePartiesNeitherSeeNorDecide(t *testing.T) {
	f, ctx := newReviewFixture(t), context.Background()
	f.ask(t, rid(1), "sess-1")
	for _, party := range []string{requester, opener} { // the fake Workflow says yes to both
		if _, err := f.broker.CommandReview(ctx, rid(1), party); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("%s reads it: %v", party, err)
		}
		if _, err := f.broker.DecideCommandReview(ctx, rid(1), party, 1, true); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("%s decides: %v", party, err)
		}
	}
	for _, own := range []func(*domain.WorkflowApprovalRequest){
		func(r *domain.WorkflowApprovalRequest) { r.RequesterUserID = approver },
		func(r *domain.WorkflowApprovalRequest) { r.InitiatorUserID = approver },
	} {
		f.workflow.alter = own
		if _, err := f.broker.ListCommandReviews(ctx, approver, 1, 10); !errors.Is(err, domain.ErrUnavailable) {
			t.Errorf("a list with one's own was served: %v", err)
		}
	}
	f.workflow.alter = nil
	f.claims(t, rid(1), "sess-1", application.ReviewPending)
}

// Two claims that both read "approved": the Workflow Service gives it to one, and the other is told
// it is over.
func TestCommandReview_TheClaimThatLosesTheRace(t *testing.T) {
	f := newReviewFixture(t)
	f.ask(t, rid(1), "sess-1")
	f.decided(t, rid(1), true)
	f.claims(t, rid(1), "sess-1", application.ReviewGranted)
	f.workflow.alter = func(r *domain.WorkflowApprovalRequest) { r.ConsumedAt = nil }
	f.claims(t, rid(1), "sess-1", application.ReviewExpired)
}

func TestCommandReview_TheFirstDecisionStands(t *testing.T) {
	f, ctx := newReviewFixture(t), context.Background()
	f.ask(t, rid(1), "sess-1")
	if _, err := f.broker.DecideCommandReview(ctx, rid(1), approver, 7, true); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("at another revision: %v", err)
	}
	f.decided(t, rid(1), false)
	if _, err := f.broker.DecideCommandReview(ctx, rid(1), "other-lead", 1, true); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a second decision: %v", err)
	}
	if got := reviewEvents(f.audit); !slices.Equal(got, []string{"requested", "rejected"}) {
		t.Errorf("%v", got)
	}
}

func TestCommandReview_ASessionThatIsOverIsNotApproved(t *testing.T) {
	f, ctx := newReviewFixture(t), context.Background()
	f.ask(t, rid(1), "sess-2")
	f.save(t, "sess-2", func(s *domain.Session) { s.Status = domain.StatusTerminated })
	if _, err := f.broker.DecideCommandReview(ctx, rid(1), approver, 1, true); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("approved: %v", err)
	}
	f.decided(t, rid(1), false)
}

func TestCommandReview_Cancelled(t *testing.T) {
	f, ctx := newReviewFixture(t), context.Background()
	f.ask(t, rid(1), "sess-1")
	if err := f.broker.CancelCommandReview(ctx, rid(1), "sess-2", application.ReviewAbandoned); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("from another session: %v", err)
	}
	if err := f.broker.CancelCommandReview(ctx, rid(1), "sess-1", "because"); !errors.Is(err, application.ErrInvalidCommandReview) {
		t.Errorf("another reason: %v", err)
	}
	for range 2 { // the second changes nothing
		if err := f.broker.CancelCommandReview(ctx, rid(1), "sess-1", application.ReviewAbandoned); err != nil {
			t.Fatal(err)
		}
	}
	f.claims(t, rid(1), "sess-1", application.ReviewCancelled)
	if got := reviewEvents(f.audit); !slices.Equal(got, []string{"requested", "cancelled"}) {
		t.Errorf("%v", got)
	}
	f.ask(t, rid(2), "sess-1") // its place is free
}

// ADR-0238 (c): a line of a pod is reviewed as one of a host.
func TestCommandReview_InAPod(t *testing.T) {
	f := newReviewFixture(t)
	f.save(t, "sess-pod", func(s *domain.Session) { s.Protocol = "kubernetes" })
	f.ask(t, rid(1), "sess-pod")
	f.decided(t, rid(1), true)
	f.claims(t, rid(1), "sess-pod", "granted")
}

func TestCommandReview_WhatIsNotAsked(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		change func(*application.CommandReviewRequest, *reevaluationFixture)
		want   error
	}{
		"a short id":         {func(r *application.CommandReviewRequest, _ *reevaluationFixture) { r.ReviewID = "abc" }, application.ErrInvalidCommandReview},
		"an id of a session": {func(r *application.CommandReviewRequest, _ *reevaluationFixture) { r.ReviewID = "sess-1" }, application.ErrInvalidCommandReview},
		"no policy":          {func(r *application.CommandReviewRequest, _ *reevaluationFixture) { r.PolicySHA256 = "" }, application.ErrInvalidCommandReview},
		"no session":         {func(r *application.CommandReviewRequest, _ *reevaluationFixture) { r.SessionID = "" }, application.ErrInvalidCommandReview},
		"an unknown session": {func(r *application.CommandReviewRequest, _ *reevaluationFixture) { r.SessionID = "nope" }, domain.ErrNotFound},
		"a screen session":   {func(r *application.CommandReviewRequest, _ *reevaluationFixture) { r.SessionID = "sess-vnc" }, domain.ErrConflict},
		"no audit": {func(_ *application.CommandReviewRequest, f *reevaluationFixture) {
			f.audit.failOn = "session.command_review_requested"
		}, domain.ErrUnavailable},
		"no Workflow": {func(_ *application.CommandReviewRequest, f *reevaluationFixture) {
			f.workflow.createErr = errors.New("no answer")
		}, domain.ErrUnavailable},
		"Workflow refuses": {func(_ *application.CommandReviewRequest, f *reevaluationFixture) { f.workflow.allow = false }, domain.ErrForbidden},
		"another line waits": {func(r *application.CommandReviewRequest, f *reevaluationFixture) {
			f.workflow.requests["x"] = domain.WorkflowApprovalRequest{Status: domain.WorkflowApprovalPending, Command: &domain.CommandReview{SessionID: "sess-1"}}
		}, domain.ErrConflict},
		"an answer about another line": {func(_ *application.CommandReviewRequest, f *reevaluationFixture) {
			f.workflow.alter = func(r *domain.WorkflowApprovalRequest) { r.Command.LastSequence++ }
		}, domain.ErrUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			f := newReviewFixture(t)
			f.save(t, "sess-vnc", func(s *domain.Session) { s.Protocol = "vnc" })
			in := reviewRequest(rid(1), "sess-1")
			c.change(&in, f)
			if _, err := f.broker.RequestCommandReview(ctx, in); !errors.Is(err, c.want) {
				t.Fatalf("%v, want %v", err, c.want)
			}
			if name == "no audit" && len(f.workflow.creates) != 0 {
				t.Error("asked before it was on the record")
			}
			if events := reviewEvents(f.audit); strings.Contains(name, "Workflow") && !slices.Equal(events, []string{"requested", "requested!"}) {
				t.Errorf("%v", events)
			}
		})
	}
}

type recordedNotices struct{ sent []domain.ApprovalNotification }

func (n *recordedNotices) Notify(_ context.Context, one domain.ApprovalNotification) {
	n.sent = append(n.sent, one)
}

func TestCommandReview_TellsTheChannelOnceItIsOpen(t *testing.T) {
	f, notices := newReviewFixture(t), &recordedNotices{}
	f.broker.WithApprovalNotifier(notices)
	f.ask(t, rid(1), "sess-1")
	if _, err := f.broker.RequestCommandReview(context.Background(), reviewRequest(rid(2), "sess-1")); err == nil {
		t.Fatal("two reviews at once")
	}
	if len(notices.sent) != 1 {
		t.Fatalf("%d notifications", len(notices.sent))
	}
	n := notices.sent[0]
	if n.Event != domain.NotifyCommandReviewRequested || n.SessionID != "sess-1" || n.RequestedBy != requester || n.Program != "reboot" ||
		n.AccountID == "" || !n.ExpiresAt.Equal(f.clock.Now().Add(5*time.Minute)) {
		t.Errorf("it says %+v", n)
	}
}

func TestCommandReview_CancelReasons(t *testing.T) {
	f := newReviewFixture(t)
	for i, reason := range []string{application.ReviewAbandoned, application.ReviewSessionEnded, application.ReviewAnswerLost} {
		f.ask(t, rid(i+1), "sess-1")
		if err := f.broker.CancelCommandReview(context.Background(), rid(i+1), "sess-1", reason); err != nil {
			t.Errorf("%s: %v", reason, err)
		}
		f.claims(t, rid(i+1), "sess-1", application.ReviewCancelled)
	}
}
