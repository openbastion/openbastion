package application_test

// The alert of a late break-glass review (ADR-0193 §7): once a break-glass is over for longer than
// the review delay and nobody has reviewed it, the Broker's sweep writes
// session.breakglass_review_overdue — a system action, once per session whichever replica claims
// it — and only then tells the approvers' webhook. A late review blocks nothing (§8).

import (
	"context"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

func (f *approvalFixture) raise(t *testing.T) int {
	t.Helper()
	n, err := f.broker.RaiseOverdueReviews(context.Background())
	if err != nil {
		t.Fatalf("RaiseOverdueReviews: %v", err)
	}
	return n
}

// over expires what is past its end, as the sweep does before raising the alerts.
func (f *approvalFixture) over(t *testing.T) {
	t.Helper()
	if _, _, err := f.broker.ExpireDue(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func withNotifier(f *approvalFixture) *recordingNotifier {
	n := &recordingNotifier{}
	f.broker.WithApprovalNotifier(n)
	return n
}

func (n *recordingNotifier) events(event string) []domain.ApprovalNotification {
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []domain.ApprovalNotification
	for _, x := range n.got {
		if x.Event == event {
			out = append(out, x)
		}
	}
	return out
}

func TestReviewOverdue_RaisedOnceTheDelayIsPast_OnTheTrailThenTheWebhook_Once(t *testing.T) {
	f := newApprovalFixture(30, append(everything, reviewRes)...)
	notified := withNotifier(f)
	sess := f.granted(t)
	f.clock.advance(21 * time.Minute)
	f.over(t) // expired now: its end is this instant

	// Just before the delay (72 hours by default): nothing.
	f.clock.advance(application.DefaultBreakGlassReviewDue - time.Second)
	if n := f.raise(t); n != 0 || len(f.eventsOf(application.AuditActionReviewOverdue)) != 0 {
		t.Fatalf("the alert is raised before the delay: %d written", n)
	}
	f.clock.advance(2 * time.Second)
	if n := f.raise(t); n != 1 {
		t.Fatalf("%d alert(s) written once the delay is past, want 1", n)
	}
	at := f.eventsOf(application.AuditActionReviewOverdue)
	if len(at) != 1 {
		t.Fatalf("%d alert event(s), want 1", len(at))
	}
	e, d := f.audit.events[at[0]], f.audit.details[at[0]]
	if e.actor != "" || !e.success || e.resource != sess.ID || f.audit.types[at[0]] != "session" {
		t.Fatalf("the alert is not a system action about the session: %+v (%s)", e, f.audit.types[at[0]])
	}
	if d["requested_by"] != requester || d["approved_by"] != approver || d["due_hours"] != "72" || len(d) != 3 {
		t.Fatalf("the alert says %v", d)
	}
	hooks := notified.events(domain.NotifyBreakGlassReviewOverdue)
	if len(hooks) != 1 || hooks[0].SessionID != sess.ID || hooks[0].AccountID != acct || hooks[0].RequestedBy != requester || hooks[0].DecidedBy != approver {
		t.Fatalf("the webhook is told %+v", hooks)
	}

	// Once: later sweeps, days later, write nothing more and tell nobody again.
	for i := 0; i < 3; i++ {
		f.clock.advance(24 * time.Hour)
		if n := f.raise(t); n != 0 {
			t.Fatalf("the alert is written again: %d", n)
		}
	}
	if len(f.eventsOf(application.AuditActionReviewOverdue)) != 1 || len(notified.events(domain.NotifyBreakGlassReviewOverdue)) != 1 {
		t.Fatal("the alert is raised more than once")
	}

	// It blocks nothing (§8): the review is still possible, and the requester may ask again.
	if _, err := f.review(sess.ID, reviewer, domain.ReviewJustified, goodNote); err != nil {
		t.Fatalf("a late review is refused: %v", err)
	}
	f.request(t)
}

func TestReviewOverdue_NothingIsRaisedForWhatOwesNoReviewOrWasReviewed(t *testing.T) {
	f := newApprovalFixture(30, append(everything, reviewRes)...)
	notified := withNotifier(f)

	reviewed := f.granted(t)
	rejected := f.request(t)
	if _, err := f.reject(rejected.ID, approver); err != nil {
		t.Fatal(err)
	}
	undecided := f.request(t)
	ordinary, err := f.broker.CreateSession(context.Background(), requester, []string{"sre"}, acct, "ssh", goodReason, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	f.clock.advance(21 * time.Minute)
	f.over(t)
	if _, err := f.review(reviewed.ID, reviewer, domain.ReviewUnjustified, goodNote); err != nil {
		t.Fatal(err)
	}
	f.clock.advance(30 * 24 * time.Hour)
	if n := f.raise(t); n != 0 {
		t.Fatalf("%d alert(s) for sessions that owe nothing (%s, %s, %s, %s)", n, reviewed.ID, rejected.ID, undecided.ID, ordinary.ID)
	}
	if len(f.eventsOf(application.AuditActionReviewOverdue)) != 0 || len(notified.events(domain.NotifyBreakGlassReviewOverdue)) != 0 {
		t.Fatalf("an alert is raised for what owes no review: notified %+v", notified.got)
	}
}

func TestReviewOverdue_GrantedWithoutApproval_TheAlertNamesNoApprover(t *testing.T) {
	f := newApprovalFixture(30, append(everything, reviewRes)...)
	notified := withNotifier(f)
	f.broker.WithoutBreakGlassApproval()
	sess := f.request(t)
	if _, err := f.broker.TerminateSession(context.Background(), sess.ID, requester, nil); err != nil {
		t.Fatal(err)
	}
	f.clock.advance(application.DefaultBreakGlassReviewDue + time.Second)
	if n := f.raise(t); n != 1 {
		t.Fatalf("%d alert(s) for a terminated break-glass granted alone, want 1", n)
	}
	d := f.audit.details[f.eventsOf(application.AuditActionReviewOverdue)[0]]
	if _, named := d["approved_by"]; named || d["requested_by"] != requester {
		t.Fatalf("the alert of a break-glass nobody approved says %v", d)
	}
	if hooks := notified.events(domain.NotifyBreakGlassReviewOverdue); len(hooks) != 1 || hooks[0].DecidedBy != "" {
		t.Fatalf("the webhook is told %+v", hooks)
	}
}

func TestReviewOverdue_TheDelayIsConfigured_NotSwitchedOff(t *testing.T) {
	f := newApprovalFixture(30, append(everything, reviewRes)...)
	f.broker.WithBreakGlassReviewDue(time.Hour)
	f.granted(t)
	f.clock.advance(21 * time.Minute)
	f.over(t)
	f.clock.advance(time.Hour + time.Second)
	if n := f.raise(t); n != 1 {
		t.Fatalf("%d alert(s) an hour after the end with a delay of one hour, want 1", n)
	}
	if d := f.audit.details[f.eventsOf(application.AuditActionReviewOverdue)[0]]; d["due_hours"] != "1" {
		t.Fatalf("the alert says a delay of %q hours, want 1", d["due_hours"])
	}

	// Zero or less keeps the default: there is no way to switch the alert off.
	g := newApprovalFixture(30, append(everything, reviewRes)...)
	g.broker.WithBreakGlassReviewDue(0).WithBreakGlassReviewDue(-time.Hour)
	g.granted(t)
	g.clock.advance(21 * time.Minute)
	g.over(t)
	g.clock.advance(time.Hour + time.Second)
	if n := g.raise(t); n != 0 {
		t.Fatalf("a delay of zero switched the default off: %d alert(s) after one hour", n)
	}
	g.clock.advance(application.DefaultBreakGlassReviewDue)
	if n := g.raise(t); n != 1 {
		t.Fatalf("%d alert(s) after the default delay, want 1", n)
	}
}

func TestReviewOverdue_TheAuditDown_NothingIsToldAndTheAlertWaits_ThenWrittenOnce(t *testing.T) {
	f := newApprovalFixture(30, append(everything, reviewRes)...)
	notified := withNotifier(f)
	f.granted(t)
	f.clock.advance(21 * time.Minute)
	f.over(t)
	f.clock.advance(application.DefaultBreakGlassReviewDue + time.Second)

	f.audit.failOn = application.AuditActionReviewOverdue
	if n, err := f.broker.RaiseOverdueReviews(context.Background()); err == nil || n != 0 {
		t.Fatalf("with the audit down: %d written, err %v; want 0 and an error", n, err)
	}
	if len(notified.events(domain.NotifyBreakGlassReviewOverdue)) != 0 {
		t.Fatalf("the webhook is told of an alert that is not on the trail: %+v", notified.got)
	}
	f.audit.stopFailing()
	if n := f.raise(t); n != 1 {
		t.Fatalf("%d alert(s) once the audit is back, want 1", n)
	}
	if n := f.raise(t); n != 0 || len(notified.events(domain.NotifyBreakGlassReviewOverdue)) != 1 {
		t.Fatalf("the alert is written %d more time(s), told %d time(s)", n, len(notified.events(domain.NotifyBreakGlassReviewOverdue)))
	}
}

func TestReviewOverdue_TwoBrokersOnOneStore_OneAlert_AndAClaimLeftBehindIsTakenOver(t *testing.T) {
	f := newApprovalFixture(30, append(everything, reviewRes)...)
	other := application.NewSessionBrokerService(f.store, f.authz, f.vault, f.audit, &fakeAccountLookup{}, f.proxy, everyoneActive{}).
		WithBreakGlass(30).WithClock(f.clock.Now)
	a, b := f.granted(t), f.granted(t)
	f.clock.advance(21 * time.Minute)
	f.over(t)
	f.clock.advance(application.DefaultBreakGlassReviewDue + time.Second)

	// A replica that claimed one alert and stopped before writing it. Both ended at the same
	// instant: which one comes first is a matter of ids.
	claimed, err := f.store.ClaimReviewsOverdue(context.Background(), f.clock.Now().Add(-application.DefaultBreakGlassReviewDue), f.clock.Now(), 1)
	if err != nil || len(claimed) != 1 || (claimed[0].ID != a.ID && claimed[0].ID != b.ID) {
		t.Fatalf("claim: %v %v", claimed, err)
	}
	if claimed[0].ID == b.ID {
		a, b = b, a // a is the one left behind
	}
	n1, err1 := f.broker.RaiseOverdueReviews(context.Background())
	n2, err2 := other.RaiseOverdueReviews(context.Background())
	if err1 != nil || err2 != nil || n1+n2 != 1 {
		t.Fatalf("two Brokers wrote %d and %d alert(s) (%v, %v): want b's alone, once", n1, n2, err1, err2)
	}
	if at := f.eventsOf(application.AuditActionReviewOverdue); len(at) != 1 || f.audit.events[at[0]].resource != b.ID {
		t.Fatal("the alert claimed by another replica is written before it had its chance")
	}
	// Past the grace a replica is given, a's alert is taken over, once.
	f.clock.advance(application.ExpiryAuditGrace + time.Second)
	n1, _ = f.broker.RaiseOverdueReviews(context.Background())
	n2, _ = other.RaiseOverdueReviews(context.Background())
	if n1+n2 != 1 || len(f.eventsOf(application.AuditActionReviewOverdue)) != 2 {
		t.Fatalf("the alert left behind is written %d time(s), want once", n1+n2)
	}
}

func TestReviewOverdue_ReviewedBetweenTheClaimAndTheWrite_NothingIsWritten(t *testing.T) {
	f := newApprovalFixture(30, append(everything, reviewRes)...)
	notified := withNotifier(f)
	sess := f.granted(t)
	f.clock.advance(21 * time.Minute)
	f.over(t)
	f.clock.advance(application.DefaultBreakGlassReviewDue + time.Second)
	if _, err := f.store.ClaimReviewsOverdue(context.Background(), f.clock.Now().Add(-application.DefaultBreakGlassReviewDue), f.clock.Now(), 10); err != nil {
		t.Fatal(err)
	}
	if _, err := f.review(sess.ID, reviewer, domain.ReviewJustified, goodNote); err != nil {
		t.Fatal(err)
	}
	f.clock.advance(application.ExpiryAuditGrace + time.Second)
	if n := f.raise(t); n != 1 {
		// The claim is settled (counted), with nothing written.
		t.Fatalf("%d claim(s) settled, want 1", n)
	}
	if len(f.eventsOf(application.AuditActionReviewOverdue)) != 0 || len(notified.events(domain.NotifyBreakGlassReviewOverdue)) != 0 {
		t.Fatal("a session reviewed since its claim raises the alert anyway")
	}
	if ids, _ := f.store.ReviewOverduesToAudit(context.Background(), f.clock.Now().Add(time.Hour), 10); len(ids) != 0 {
		t.Fatalf("the settled claim is still to be written: %v", ids)
	}
}

// alteredStore is a store in which one session, once claimed, no longer verifies: its row was rolled
// back or altered, and the head the Audit Service holds says so (ADR-0116 §6).
type alteredStore struct {
	*infrastructure.InMemoryStore
	altered string
}

func (s *alteredStore) Get(ctx context.Context, id string) (*domain.Session, error) {
	if id == s.altered {
		return nil, domain.ErrMetadataIntegrity
	}
	return s.InMemoryStore.Get(ctx, id)
}

func TestReviewOverdue_ARowThatNoLongerVerifies_IsSettledWithoutAnAlert_AndTheOthersAreRaised(t *testing.T) {
	f := newApprovalFixture(30, append(everything, reviewRes)...)
	altered, sound := f.granted(t), f.granted(t)
	f.clock.advance(21 * time.Minute)
	f.over(t)
	f.clock.advance(application.DefaultBreakGlassReviewDue + time.Second)
	// Built as main builds it: nothing says where to log.
	broker := application.NewSessionBrokerService(&alteredStore{f.store, altered.ID}, f.authz, f.vault, f.audit, &fakeAccountLookup{}, f.proxy, everyoneActive{}).
		WithBreakGlass(30).WithClock(f.clock.Now)
	if n, err := broker.RaiseOverdueReviews(context.Background()); err != nil || n != 2 {
		t.Fatalf("%d claim(s) settled, err %v; want both", n, err)
	}
	if at := f.eventsOf(application.AuditActionReviewOverdue); len(at) != 1 || f.audit.events[at[0]].resource != sound.ID {
		t.Fatalf("%d alert(s), want one, for the session whose row verifies", len(at))
	}
}
