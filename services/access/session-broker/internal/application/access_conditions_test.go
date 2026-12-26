package application_test

// The conditions of access where the Broker asks (ADR-0236 §7 to §11, §14, §18): at the request, at the
// connect, at the approval, and by the sweep.

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/accesscontext"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

var (
	officeFacts = accesscontext.Facts{SourceAddress: netip.MustParseAddr("10.0.0.7"), SecondFactor: true}
	hotelFacts  = accesscontext.Facts{SourceAddress: netip.MustParseAddr("203.0.113.9"), SecondFactor: true}
)

func from(f accesscontext.Facts) context.Context {
	return accesscontext.With(context.Background(), f)
}

// fromOffice is a policy that gives the access from 10.0.0.0/8 only, until until.
func fromOffice(until time.Time) func(accesscontext.Facts) application.AccessDecision {
	return func(f accesscontext.Facts) application.AccessDecision {
		if f.SourceAddress.IsValid() && netip.MustParsePrefix("10.0.0.0/8").Contains(f.SourceAddress) {
			return application.AccessDecision{Allowed: true, Conditional: true, Until: until}
		}
		return application.AccessDecision{Unmet: []string{"network"}, Conditional: true}
	}
}

func outOfHours(accesscontext.Facts) application.AccessDecision {
	return application.AccessDecision{Unmet: []string{"time"}}
}

func (f *reevaluationFixture) under(resource string, rule func(accesscontext.Facts) application.AccessDecision) {
	if f.authz.under == nil {
		f.authz.under = map[string]func(accesscontext.Facts) application.AccessDecision{}
	}
	f.authz.under[resource] = rule
}

func (f *reevaluationFixture) open(ctx context.Context) (*domain.Session, error) {
	return f.broker.CreateSession(ctx, requester, []string{"sre"}, acct, "ssh", "patch the database", "", 60)
}

func refusedBy(t *testing.T, err error, kinds ...string) {
	t.Helper()
	var refused *domain.ConditionsNotMetError
	if !errors.As(err, &refused) || !slices.Equal(refused.Unmet, kinds) || !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("%v, want a refusal by %v", err, kinds)
	}
}

func (f *reevaluationFixture) get(t *testing.T, id string) *domain.Session {
	t.Helper()
	s, err := f.store.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestConditions_TheRequestIsJudgedOnItsFacts(t *testing.T) {
	f := newReevaluationFixture()
	f.under(sessionRes, fromOffice(time.Time{}))

	_, err := f.open(from(hotelFacts))
	refusedBy(t, err, "network")
	if d := f.details(t, "session.create"); d["conditions_unmet"] != "network" || d["source_address"] != "203.0.113.9" || d["second_factor"] != "true" {
		t.Fatalf("the refusal is audited as %v", d)
	}
	_, err = f.open(context.Background()) // nothing is known: nothing is met
	refusedBy(t, err, "network")
	if d := f.audit.details[1]; d["source_address"] != "unknown" || d["second_factor"] != "false" {
		t.Fatalf("a refusal without facts is audited as %v", d)
	}

	s, err := f.open(from(officeFacts))
	if err != nil || s.Status != domain.StatusActive {
		t.Fatalf("from the office: %+v, %v", s, err)
	}
	if got := f.get(t, s.ID).Access; got != (domain.AccessContext{Taken: true, SourceAddress: "10.0.0.7", SecondFactor: true}) {
		t.Fatalf("kept %+v", got)
	}
}

// What is known of a person is written nowhere when no condition counted.
func TestConditions_NothingIsKeptWithoutACondition(t *testing.T) {
	f := newReevaluationFixture()
	s, err := f.open(from(officeFacts))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := f.broker.Connect(from(hotelFacts), s.ID, requester); err != nil {
		t.Fatal(err)
	}
	if got := f.get(t, s.ID).Access; got != (domain.AccessContext{}) {
		t.Fatalf("kept %+v", got)
	}
	for _, d := range f.audit.details {
		if d["source_address"] != "" || d["second_factor"] != "" {
			t.Fatalf("the audit says %v", d)
		}
	}
}

func TestConditions_TheSessionEndsWithTheSchedule(t *testing.T) {
	f := newReevaluationFixture()
	end := f.clock.Now().Add(20 * time.Minute)
	f.under(sessionRes, fromOffice(end))
	s, err := f.open(from(officeFacts))
	if err != nil || !s.ExpiresAt.Equal(end) {
		t.Fatalf("ends at %v (%v), want %v", s.ExpiresAt, err, end)
	}
	// Reconnected under a schedule that ends later, it is not made longer; earlier, it is made shorter.
	f.under(sessionRes, fromOffice(end.Add(10*time.Minute)))
	if _, _, _, err := f.broker.Connect(from(officeFacts), s.ID, requester); err != nil {
		t.Fatal(err)
	}
	if got := f.get(t, s.ID).ExpiresAt; !got.Equal(end) {
		t.Fatalf("a connect moved the end to %v", got)
	}
	f.under(sessionRes, fromOffice(end.Add(-10*time.Minute)))
	if _, _, _, err := f.broker.Connect(from(officeFacts), s.ID, requester); err != nil {
		t.Fatal(err)
	}
	if got := f.get(t, s.ID).ExpiresAt; !got.Equal(end.Add(-10 * time.Minute)) {
		t.Fatalf("the end is %v, want the one of the new schedule", got)
	}
}

func TestConditions_EachConnectIsJudgedOnItsOwnRequest(t *testing.T) {
	f := newReevaluationFixture()
	f.under(sessionRes, fromOffice(time.Time{}))
	s, err := f.open(from(officeFacts))
	if err != nil {
		t.Fatal(err)
	}
	_, ticket, _, err := f.broker.Connect(from(hotelFacts), s.ID, requester)
	refusedBy(t, err, "network")
	if ticket != "" || f.proxy.calls != 0 {
		t.Fatalf("ticket %q, %d calls of the proxy", ticket, f.proxy.calls)
	}
	if got := f.get(t, s.ID); got.Access.SourceAddress != "10.0.0.7" || got.Status != domain.StatusActive {
		t.Fatalf("a refused connect changed the session: %+v", got)
	}
	d := f.details(t, "session.connect")
	if d["cause"] != domain.CauseConditions || d["conditions_unmet"] != "network" || d["source_address"] != "203.0.113.9" {
		t.Fatalf("audited as %v", d)
	}
	other := officeFacts
	other.SourceAddress = netip.MustParseAddr("10.9.9.9")
	if _, _, _, err := f.broker.Connect(from(other), s.ID, requester); err != nil {
		t.Fatal(err)
	}
	if got := f.get(t, s.ID).Access.SourceAddress; got != "10.9.9.9" {
		t.Fatalf("the sweep would judge %s", got)
	}
	// The browser's file transfer is another way to connect.
	_, _, _, _, _, _, err = f.broker.ConnectDetailsWithBrowserSFTP(from(hotelFacts), s.ID, requester, domain.ScreenChoice{})
	refusedBy(t, err, "network")
}

func TestConditions_TheSweepCutsWhatIsNoLongerMet(t *testing.T) {
	for name, tighten := range map[string]func(*reevaluationFixture){
		"another network": func(f *reevaluationFixture) {
			f.under(sessionRes, func(known accesscontext.Facts) application.AccessDecision {
				if known.SourceAddress == netip.MustParseAddr("192.168.1.1") {
					return application.AccessDecision{Allowed: true, Conditional: true}
				}
				return application.AccessDecision{Unmet: []string{"network"}, Conditional: true}
			})
		},
		"hours that ended": func(f *reevaluationFixture) { f.under(sessionRes, outOfHours) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newReevaluationFixture()
			f.under(sessionRes, fromOffice(time.Time{}))
			s, err := f.open(from(officeFacts))
			if err != nil {
				t.Fatal(err)
			}
			f.clock.advance(reevaluationInterval)
			f.sweep(t)
			if f.status(t, s.ID) != domain.StatusActive {
				t.Fatal("a session whose conditions are met was cut: the sweep does not judge what was kept")
			}
			tighten(f)
			f.clock.advance(reevaluationInterval)
			f.sweep(t)
			if f.status(t, s.ID) != domain.StatusTerminated || f.proxy.revokeCalls != 1 {
				t.Fatalf("%s, %d revocations", f.status(t, s.ID), f.proxy.revokeCalls)
			}
			if d := f.details(t, "session.terminate"); d["reason"] != domain.EndAccessRevoked || d["cause"] != domain.CauseConditions {
				t.Fatalf("audited as %v", d)
			}
		})
	}
}

// Two sessions of one person from two places: the answer about one is not the other's.
func TestConditions_TheSweepDoesNotShareAnAnswerBetweenTwoPlaces(t *testing.T) {
	f := newReevaluationFixture()
	f.under(sessionRes, fromOffice(time.Time{}))
	f.save(t, "office", func(s *domain.Session) { s.Access = domain.TakeAccessContext(officeFacts) })
	f.save(t, "hotel", func(s *domain.Session) { s.Access = domain.TakeAccessContext(hotelFacts) })
	f.sweep(t)
	if f.status(t, "office") != domain.StatusActive || f.status(t, "hotel") != domain.StatusTerminated {
		t.Fatalf("office %s, hotel %s", f.status(t, "office"), f.status(t, "hotel"))
	}
}

func TestConditions_ABreakGlassDoesNotWaitForTheOrdinaryHours(t *testing.T) {
	ask := func(f *bgFixture) (*domain.Session, error) {
		return f.broker.CreateBreakGlassSession(from(hotelFacts), "oncall", []string{"sre"}, acct, "ssh", goodReason, 20)
	}
	detail := func(t *testing.T, f *bgFixture, action string) map[string]string {
		t.Helper()
		for i, e := range f.audit.events {
			if e.action == action {
				return f.audit.details[i]
			}
		}
		t.Fatalf("no %s in %+v", action, f.audit.events)
		return nil
	}

	f := newBGFixture(30, breakGlassRes)
	f.authz.under = map[string]func(accesscontext.Facts) application.AccessDecision{sessionRes: outOfHours}
	s, err := ask(f)
	if err != nil || s.Status != domain.StatusActive {
		t.Fatalf("out of hours: %+v, %v", s, err)
	}
	if d := detail(t, f, "session.breakglass_requested"); d["conditions_waived"] != "time" {
		t.Fatalf("what was done without is not said: %v", d)
	}
	if _, _, _, err := f.broker.Connect(from(hotelFacts), s.ID, "oncall"); err != nil {
		t.Fatalf("its connect: %v", err)
	}
	if d := detail(t, f, "session.connect"); d["conditions_waived"] != "time" {
		t.Fatalf("the connect does not say it: %v", d)
	}

	// Its own conditions hold, and the end of its own schedule.
	f = newBGFixture(30, sessionRes)
	f.authz.under = map[string]func(accesscontext.Facts) application.AccessDecision{breakGlassRes: fromOffice(time.Time{})}
	_, err = ask(f)
	refusedBy(t, err, "network")
	if d := detail(t, f, "session.breakglass_requested"); d["conditions_unmet"] != "network" || d["source_address"] != "203.0.113.9" {
		t.Fatalf("audited as %v", d)
	}

	// They are asked again at the connect.
	s, err = f.broker.CreateBreakGlassSession(from(officeFacts), "oncall", []string{"sre"}, acct, "ssh", goodReason, 20)
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, err = f.broker.Connect(from(hotelFacts), s.ID, "oncall")
	refusedBy(t, err, "network")

	// No policy at all: an emergency does not invent one.
	f = newBGFixture(30, breakGlassRes)
	var refused *domain.ConditionsNotMetError
	if _, err = ask(f); err == nil || errors.As(err, &refused) {
		t.Fatalf("without any policy for the ordinary access: %v", err)
	}
}

func TestConditions_ABreakGlassEndsWithItsOwnScheduleOnly(t *testing.T) {
	soon, later := time.Now().Add(5*time.Minute), time.Now().Add(12*time.Minute)
	until := func(end time.Time) func(accesscontext.Facts) application.AccessDecision {
		return func(accesscontext.Facts) application.AccessDecision {
			return application.AccessDecision{Allowed: true, Until: end}
		}
	}
	f := newBGFixture(30)
	f.authz.under = map[string]func(accesscontext.Facts) application.AccessDecision{sessionRes: until(soon), breakGlassRes: until(later)}
	s, err := f.request(goodReason, 20)
	if err != nil || !s.ExpiresAt.Equal(later) {
		t.Fatalf("ends at %v (%v), want %v", s.ExpiresAt, err, later)
	}
	if _, _, _, err := f.broker.Connect(context.Background(), s.ID, "oncall"); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.store.Get(context.Background(), s.ID); !got.ExpiresAt.Equal(later) {
		t.Fatalf("a connect moved the end to %v", got.ExpiresAt)
	}
}

// Approved, an emergency ends with its own schedule, and the approval says what it does without.
func TestConditions_TheApprovalOfABreakGlass(t *testing.T) {
	f := newApprovalFixture(30, approveRes)
	end := f.clock.Now().Add(7 * time.Minute)
	f.authz.under = map[string]func(accesscontext.Facts) application.AccessDecision{sessionRes: outOfHours, breakGlassRes: fromOffice(end)}
	s, err := f.broker.CreateBreakGlassSession(from(officeFacts), requester, []string{"sre"}, acct, "ssh", goodReason, 20)
	if err != nil {
		t.Fatal(err)
	}
	if s, err = f.broker.ApproveBreakGlass(from(hotelFacts), s.ID, approver, []string{"lead"}); err != nil || !s.ExpiresAt.Equal(end) {
		t.Fatalf("approved: %+v, %v", s, err)
	}
	for i, e := range f.audit.events {
		if e.action == "session.breakglass_approved" && f.audit.details[i]["conditions_waived"] == "time" {
			return
		}
	}
	t.Fatalf("the approval does not say what was done without: %+v %v", f.audit.events, f.audit.details)
}

// Once kept, what a session is judged on follows each connect, even one that no condition decided.
func TestConditions_WhatIsKeptFollowsEachConnect(t *testing.T) {
	f := newReevaluationFixture()
	f.save(t, "s", func(s *domain.Session) { s.Access = domain.TakeAccessContext(officeFacts) })
	if _, _, _, err := f.broker.Connect(from(hotelFacts), "s", requester); err != nil {
		t.Fatal(err)
	}
	if got := f.get(t, "s").Access.SourceAddress; got != "203.0.113.9" {
		t.Fatalf("kept %s", got)
	}
}

// The approver is asked elsewhere, at another time: the requester's facts are judged, now.
func TestConditions_AnApprovalJudgesTheRequester(t *testing.T) {
	f, _ := newGatedFixture(t, sessionRes, sessionApproveRes)
	end := f.clock.Now().Add(30 * time.Minute)
	f.authz.under = map[string]func(accesscontext.Facts) application.AccessDecision{sessionRes: fromOffice(end)}
	ask := func() *domain.Session {
		t.Helper()
		s, err := f.broker.CreateSession(from(officeFacts), requester, []string{"sre"}, acct, "ssh", "patch the database", goodTicket, 45)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.broker.DispatchWorkflowOutbox(context.Background()); err != nil {
			t.Fatal(err)
		}
		return s
	}
	first, second := ask(), ask()
	if want := f.clock.Now().Add(application.DefaultBreakGlassApprovalWindow); !first.ExpiresAt.Equal(want) {
		t.Fatalf("the time to decide is %v, want %v: the schedule bounds the session, not the decision", first.ExpiresAt, want)
	}
	s, err := f.broker.ApproveBreakGlass(from(hotelFacts), first.ID, approver, []string{"lead"})
	if err != nil || s.Status != domain.StatusActive || !s.ExpiresAt.Equal(end) {
		t.Fatalf("approved from elsewhere: %+v, %v", s, err)
	}
	f.authz.under[sessionRes] = outOfHours
	_, err = f.broker.ApproveBreakGlass(from(officeFacts), second.ID, approver, []string{"lead"})
	refusedBy(t, err, "time")
	if f.stored(t, second.ID).Status != domain.StatusPendingApproval {
		t.Fatal("a refused approval decided")
	}
}

// ADR-0236 §11: whoever opens for somebody else is not that person. Their conditions wait for them.
func TestConditions_ASessionForAnotherWaitsForItsHolder(t *testing.T) {
	f := newLaunchFixture()
	rule := fromOffice(f.clock.Now().Add(25 * time.Minute))
	f.authz.under = rule
	s, err := f.broker.CreateOnBehalf(from(officeFacts), launch(nil))
	if err != nil {
		t.Fatalf("the holder is not there, and is judged: %v", err)
	}
	if !s.ExpiresAt.Equal(f.clock.Now().Add(45 * time.Minute)) {
		t.Fatalf("a schedule judged on nobody bounds the session: %v", s.ExpiresAt)
	}
	if s.Access.Taken {
		t.Fatalf("the administrator's address was kept as the holder's: %+v", s.Access)
	}
	f.clock.advance(reevaluationInterval)
	if err := f.broker.ReevaluateDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.store.Get(context.Background(), s.ID); got.Status != domain.StatusActive {
		t.Fatalf("cut before its holder came: %s", got.Status)
	}
	_, _, _, err = f.broker.Connect(from(hotelFacts), s.ID, beneficiary)
	refusedBy(t, err, "network")
	if _, _, _, err = f.broker.Connect(from(officeFacts), s.ID, beneficiary); err != nil {
		t.Fatal(err)
	}
	got, _ := f.store.Get(context.Background(), s.ID)
	if got.Access.SourceAddress != "10.0.0.7" || got.ExpiresAt.After(f.clock.Now().Add(25*time.Minute)) {
		t.Fatalf("after their connect: %+v", got)
	}
	// They have come: the sweep judges them from now on.
	f.authz.under = func(accesscontext.Facts) application.AccessDecision {
		return application.AccessDecision{Unmet: []string{"network"}, Conditional: true}
	}
	f.clock.advance(2 * reevaluationInterval)
	if err := f.broker.ReevaluateDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.store.Get(context.Background(), s.ID); got.Status != domain.StatusTerminated {
		t.Fatalf("not judged once its holder came: %s", got.Status)
	}
	// Somebody with no policy at all is refused, conditions or not.
	f.authz.under = nil
	if _, err := f.broker.CreateOnBehalf(context.Background(), launch(func(in *application.OnBehalfInput) { in.OnBehalfOf = "u_noright" })); !errors.Is(err, application.ErrBeneficiaryNotEligible) {
		t.Fatalf("without a policy: %v", err)
	}
}

// A schedule alone is known without its holder: the session ends with it.
func TestConditions_ASessionForAnotherEndsWithTheSchedule(t *testing.T) {
	f := newLaunchFixture()
	end := f.clock.Now().Add(20 * time.Minute)
	f.authz.under = func(accesscontext.Facts) application.AccessDecision {
		return application.AccessDecision{Allowed: true, Until: end}
	}
	if s, err := f.broker.CreateOnBehalf(context.Background(), launch(nil)); err != nil || !s.ExpiresAt.Equal(end) {
		t.Fatalf("%+v, %v", s, err)
	}
}

// What a refusal says: the kinds, and nothing that helps to get around them.
func TestConditions_TheRefusalNamesNoValue(t *testing.T) {
	err := &domain.ConditionsNotMetError{Unmet: []string{"time", "network"}}
	if err.Error() != "access_conditions_not_met: time, network" || strings.Contains(err.Error(), "10.") {
		t.Fatal(err)
	}
}

func TestConditions_AChangeThatClosesTheAccessExplainsTheCut(t *testing.T) {
	for _, kind := range []string{domain.ChangePolicy, domain.ChangeUser} {
		if domain.ExplainedBy(kind+":evt_1", domain.CauseConditions) != "evt_1" {
			t.Errorf("%s explains nothing", kind)
		}
	}
}
