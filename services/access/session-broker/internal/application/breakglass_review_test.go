package application_test

// The review a granted break-glass owes (ADR-0193) at the Session Broker: the grant writes the
// debt, a third person — neither the requester nor the approver, holding the review policy —
// clears it once the session is over, the review is audited before it is recorded and recorded
// once, and the queue shows each reviewer what they may review.

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

const (
	reviewRes = application.BreakGlassReviewResourcePrefix + acct
	reviewer  = "auditor"
	goodNote  = "commands match INC-4521; recorder outage confirmed"
)

func (f *approvalFixture) review(id, by, outcome, note string) (*domain.Session, error) {
	return f.broker.ReviewBreakGlass(context.Background(), id, by, []string{"audit"}, outcome, note)
}

// granted is an approved break-glass whose 20 minutes are over.
func (f *approvalFixture) granted(t *testing.T) *domain.Session {
	t.Helper()
	sess := f.request(t)
	if _, err := f.approve(sess.ID, approver); err != nil {
		t.Fatalf("approve: %v", err)
	}
	return sess
}

func (f *approvalFixture) eventsOf(action string) []int {
	var out []int
	for i, e := range f.audit.events {
		if e.action == action {
			out = append(out, i)
		}
	}
	return out
}

func TestReview_TheGrantWritesTheDebt_NothingElseDoes(t *testing.T) {
	f := newApprovalFixture(30, append(everything, reviewRes)...)

	approved := f.granted(t)
	if got := f.stored(t, approved.ID); !got.ReviewOwed || got.ReviewedAt != nil || !got.ReviewDue() {
		t.Fatalf("an approved break-glass owes no review: %+v", got)
	}

	rejected := f.request(t)
	if _, err := f.reject(rejected.ID, approver); err != nil {
		t.Fatal(err)
	}
	if f.stored(t, rejected.ID).ReviewOwed {
		t.Fatal("a rejected request owes a review: nothing was granted")
	}

	undecided := f.request(t)
	f.clock.advance(16 * time.Minute) // past the decision window
	if _, _, err := f.broker.ExpireDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.stored(t, undecided.ID); got.Status != domain.StatusExpired || got.ReviewOwed {
		t.Fatalf("a request that expired undecided owes a review: %+v", got)
	}

	ordinary, err := f.broker.CreateSession(context.Background(), requester, []string{"sre"}, acct, "ssh", goodReason, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	if f.stored(t, ordinary.ID).ReviewOwed {
		t.Fatal("an ordinary session owes a break-glass review")
	}

	// Granted by one person (approval disabled): the debt all the more, written by the creation.
	f.broker.WithoutBreakGlassApproval()
	alone := f.request(t)
	if got := f.stored(t, alone.ID); got.Status != domain.StatusActive || !got.ReviewOwed {
		t.Fatalf("a break-glass granted without approval owes no review: %+v", got)
	}

	// The debt survives every later write: the expiry sweep, a termination.
	f.clock.advance(time.Hour)
	if _, _, err := f.broker.ExpireDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{approved.ID, alone.ID} {
		if got := f.stored(t, id); got.Status != domain.StatusExpired || !got.ReviewDue() {
			t.Fatalf("the expiry dropped the debt: %+v", got)
		}
	}
}

func TestReview_ByAThirdPerson_OnceItIsOver_AuditedBeforeItIsRecorded_Once(t *testing.T) {
	f := newApprovalFixture(30, append(everything, reviewRes)...)
	sess := f.granted(t)

	// Still running: not reviewed yet — after the caller's authority, which comes first.
	if _, err := f.review(sess.ID, reviewer, domain.ReviewJustified, goodNote); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a review of a running session: %v, want a conflict", err)
	}
	f.clock.advance(21 * time.Minute)

	// Neither the requester nor the approver, whatever policies they hold: each refusal is on
	// the record under the caller's name.
	for _, who := range []string{requester, approver} {
		before := len(f.audit.events)
		if _, err := f.review(sess.ID, who, domain.ReviewJustified, goodNote); !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("%s reviewed their own break-glass: %v", who, err)
		}
		if len(f.audit.events) != before+1 {
			t.Fatalf("the refusal of %s is not on the record", who)
		}
		last := f.audit.events[len(f.audit.events)-1]
		if last.action != application.AuditActionReviewed || last.success || last.actor != who || last.resource != sess.ID {
			t.Fatalf("refusal recorded as %+v", last)
		}
	}
	// Without the review policy: refused, and recorded.
	delete(f.authz.allow, reviewRes)
	if _, err := f.review(sess.ID, reviewer, domain.ReviewJustified, goodNote); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("a review without the policy: %v", err)
	}
	if f.audit.events[len(f.audit.events)-1].actor != reviewer {
		t.Fatal("the refusal of a caller without the policy is not on the record")
	}
	if f.authz.asked[len(f.authz.asked)-1] != reviewRes {
		t.Fatalf("the policy asked was %q, want %q", f.authz.asked[len(f.authz.asked)-1], reviewRes)
	}
	if !f.stored(t, sess.ID).ReviewDue() {
		t.Fatal("a refused review cleared the debt")
	}

	f.authz.allow[reviewRes] = true
	reviewed, err := f.review(sess.ID, reviewer, domain.ReviewUnjustified, goodNote)
	if err != nil {
		t.Fatalf("the review: %v", err)
	}
	got := f.stored(t, sess.ID)
	if got.ReviewDue() || got.ReviewedBy != reviewer || got.ReviewOutcome != domain.ReviewUnjustified ||
		got.ReviewedAt == nil || !got.ReviewedAt.Equal(f.clock.Now()) || !got.ReviewOwed {
		t.Fatalf("stored after the review: %+v", got)
	}
	if reviewed.ReviewedBy != reviewer {
		t.Fatalf("returned: %+v", reviewed)
	}
	ok := 0
	for _, i := range f.eventsOf(application.AuditActionReviewed) {
		e := f.audit.events[i]
		if e.success {
			ok++
			d := f.audit.details[i]
			if e.actor != reviewer || e.resource != sess.ID || d["outcome"] != domain.ReviewUnjustified || d["note"] != goodNote {
				t.Fatalf("the review's event: %+v %v", e, d)
			}
		}
	}
	if ok != 1 {
		t.Fatalf("%d successful review events, want 1", ok)
	}

	// Once: a second review is a conflict, and changes nothing.
	if _, err := f.review(sess.ID, "auditor2", domain.ReviewJustified, goodNote); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a second review: %v, want a conflict", err)
	}
	if again := f.stored(t, sess.ID); again.ReviewedBy != reviewer || again.ReviewOutcome != domain.ReviewUnjustified {
		t.Fatalf("a second review changed the first: %+v", again)
	}
}

func TestReview_WhatOwesNoReviewIsAConflict(t *testing.T) {
	f := newApprovalFixture(30, append(everything, reviewRes)...)
	rejected := f.request(t)
	if _, err := f.reject(rejected.ID, approver); err != nil {
		t.Fatal(err)
	}
	ordinary, err := f.broker.CreateSession(context.Background(), requester, []string{"sre"}, acct, "ssh", goodReason, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	f.clock.advance(time.Hour)
	for _, id := range []string{rejected.ID, ordinary.ID} {
		if _, err := f.review(id, reviewer, domain.ReviewJustified, goodNote); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("a review of %s: %v, want a conflict", id, err)
		}
	}
	if _, err := f.review("session_unknown", reviewer, domain.ReviewJustified, goodNote); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a review of an unknown session: %v", err)
	}
	if f.audit.has(application.AuditActionReviewed, true) {
		t.Fatal("a review was recorded for what owes none")
	}
}

func TestReview_ATerminatedBreakGlassIsReviewed(t *testing.T) {
	f := newApprovalFixture(30, append(everything, reviewRes)...)
	sess := f.granted(t)
	if _, err := f.broker.TerminateSession(context.Background(), sess.ID, requester, []string{"sre"}); err != nil {
		t.Fatalf("terminate: %v", err)
	}
	if got := f.stored(t, sess.ID); got.Status != domain.StatusTerminated || !got.ReviewDue() {
		t.Fatalf("the termination dropped the debt: %+v", got)
	}
	if _, err := f.review(sess.ID, reviewer, domain.ReviewJustified, goodNote); err != nil {
		t.Fatalf("the review of a terminated break-glass: %v", err)
	}
}

func TestReview_AnInvalidReviewIsRefusedBeforeAnything(t *testing.T) {
	f := newApprovalFixture(30, append(everything, reviewRes)...)
	sess := f.granted(t)
	f.clock.advance(time.Hour)
	asked, events := len(f.authz.asked), len(f.audit.events)
	for _, c := range []struct{ outcome, note string }{
		{"", goodNote},
		{"fine", goodNote},
		{"JUSTIFIED", goodNote},
		{domain.ReviewJustified, ""},
		{domain.ReviewJustified, strings.Repeat("x", application.MaxReviewNoteBytes+1)},
		{domain.ReviewJustified, "line one\nline two"},
		{domain.ReviewJustified, "\xff\xfe"},
	} {
		if _, err := f.review(sess.ID, reviewer, c.outcome, c.note); !errors.Is(err, application.ErrInvalidReview) {
			t.Errorf("outcome %q note %q: %v, want ErrInvalidReview", c.outcome, c.note, err)
		}
	}
	if len(f.authz.asked) != asked || len(f.audit.events) != events {
		t.Fatal("an invalid review reached the Authorization Service or the audit")
	}
	// The bound itself is accepted.
	if _, err := f.review(sess.ID, reviewer, domain.ReviewJustified, strings.Repeat("é", application.MaxReviewNoteBytes/2)); err != nil {
		t.Fatalf("a note of exactly %d bytes: %v", application.MaxReviewNoteBytes, err)
	}
	if _, err := f.review(sess.ID, "", domain.ReviewJustified, goodNote); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an anonymous review: %v", err)
	}
}

func TestReview_FailsClosed_AnAuditOrAnAuthorizationThatDoesNotAnswerLeavesTheDebt(t *testing.T) {
	f := newApprovalFixture(30, append(everything, reviewRes)...)
	sess := f.granted(t)
	f.clock.advance(time.Hour)

	f.authz.failOn = reviewRes
	if _, err := f.review(sess.ID, reviewer, domain.ReviewJustified, goodNote); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("authorization down: %v", err)
	}
	f.authz.failOn = ""

	f.audit.failOn = application.AuditActionReviewed
	if _, err := f.review(sess.ID, reviewer, domain.ReviewJustified, goodNote); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("audit down: %v", err)
	}
	if !f.stored(t, sess.ID).ReviewDue() {
		t.Fatal("a review the audit could not record cleared the debt")
	}
	f.audit.stopFailing()
	if _, err := f.review(sess.ID, reviewer, domain.ReviewJustified, goodNote); err != nil {
		t.Fatalf("once the audit answers: %v", err)
	}
}

func TestReview_OfConcurrentReviews_ExactlyOneIsRecorded(t *testing.T) {
	for round := 0; round < 20; round++ {
		f := newApprovalFixture(30, append(everything, reviewRes)...)
		sess := f.granted(t)
		f.clock.advance(time.Hour)
		var wg sync.WaitGroup
		var mu sync.Mutex
		won, conflicts := 0, 0
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				_, err := f.review(sess.ID, reviewer+string(rune('a'+i)), domain.ReviewJustified, goodNote)
				mu.Lock()
				defer mu.Unlock()
				switch {
				case err == nil:
					won++
				case errors.Is(err, domain.ErrConflict):
					conflicts++
				default:
					t.Errorf("review %d: %v", i, err)
				}
			}(i)
		}
		wg.Wait()
		if won != 1 || conflicts != 7 {
			t.Fatalf("round %d: %d recorded, %d conflicts, want 1 and 7", round, won, conflicts)
		}
	}
}

func TestReviewsDue_ShowsEachReviewerWhatTheyMayReview_AndRecordsWhatItServes(t *testing.T) {
	f := newApprovalFixture(30, append(everything, reviewRes)...)
	first := f.granted(t)
	f.clock.advance(time.Minute)
	second := f.granted(t)
	f.clock.advance(time.Minute)
	f.granted(t) // still running when the queue is read
	// Approved at T, T+1 and T+2 for 20 minutes: at T+21m30s the first two are over, the third
	// is not.
	f.clock.advance(19*time.Minute + 30*time.Second)

	ctx := context.Background()
	items, total, truncated, err := f.broker.ListReviewsDue(ctx, reviewer, []string{"audit"}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || truncated || len(items) != 2 || items[0].ID != first.ID || items[1].ID != second.ID {
		t.Fatalf("queue = %d items (%v), total %d, truncated %v; want first then second", len(items), ids(items), total, truncated)
	}
	listed := f.eventsOf(application.AuditActionListed)
	if len(listed) != 2 || f.audit.events[listed[0]].resource != first.ID || f.audit.events[listed[0]].actor != reviewer {
		t.Fatalf("listing events: %v", listed)
	}

	// The requester and the approver see nothing of their own; nobody without the policy sees
	// anything, and nothing is recorded for an empty page.
	for _, who := range []string{requester, approver} {
		items, total, _, err := f.broker.ListReviewsDue(ctx, who, []string{"audit"}, 1, 20)
		if err != nil || total != 0 || len(items) != 0 {
			t.Fatalf("%s sees %v (total %d, err %v)", who, ids(items), total, err)
		}
	}
	delete(f.authz.allow, reviewRes)
	before := len(f.audit.events)
	if items, total, _, err := f.broker.ListReviewsDue(ctx, reviewer, []string{"audit"}, 1, 20); err != nil || total != 0 || len(items) != 0 {
		t.Fatalf("without the policy: %v (total %d, err %v)", ids(items), total, err)
	}
	if len(f.audit.events) != before {
		t.Fatal("an empty page wrote events")
	}

	// A reviewed session leaves the queue.
	f.authz.allow[reviewRes] = true
	if _, err := f.review(first.ID, reviewer, domain.ReviewJustified, goodNote); err != nil {
		t.Fatal(err)
	}
	items, _, _, _ = f.broker.ListReviewsDue(ctx, reviewer, []string{"audit"}, 1, 20)
	if len(items) != 1 || items[0].ID != second.ID {
		t.Fatalf("after a review the queue is %v", ids(items))
	}

	// A page whose events cannot be written is not served.
	f.audit.failOn = application.AuditActionListed
	if _, _, _, err := f.broker.ListReviewsDue(ctx, reviewer, []string{"audit"}, 1, 20); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("a page whose listing could not be recorded: %v", err)
	}
	f.audit.stopFailing()
	f.authz.failOn = reviewRes
	if _, _, _, err := f.broker.ListReviewsDue(ctx, reviewer, []string{"audit"}, 1, 20); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("authorization down: %v", err)
	}
}
