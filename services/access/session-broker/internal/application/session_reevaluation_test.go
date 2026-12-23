package application_test

// The sweep of open sessions (ADR-0223 §3, §5 to §8).

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

const alertAction = "session.reevaluation_unavailable"

func TestReevaluation_CutsASessionWhoseRightIsGone(t *testing.T) {
	for _, c := range lostRights {
		t.Run(c.name, func(t *testing.T) {
			f := newReevaluationFixture()
			for _, r := range c.allow {
				f.authz.allow[r] = true
			}
			f.save(t, "s", c.session)
			f.sweep(t)
			if f.status(t, "s") != domain.StatusActive || f.proxy.revokeCalls != 0 || len(f.audit.events) != 0 {
				t.Fatalf("a permitted session: %s, %d revocations, %+v", f.status(t, "s"), f.proxy.revokeCalls, f.audit.events)
			}
			c.lose(f)
			var atCut domain.SessionStatus
			f.proxy.onRevoke = func(id string) { atCut = f.status(t, id) }
			f.clock.advance(reevaluationInterval)
			f.sweep(t)
			if f.status(t, "s") != domain.StatusTerminated || atCut != domain.StatusActive {
				t.Fatalf("status %s, and %s when the proxy was told: want it cut before it is written", f.status(t, "s"), atCut)
			}
			if d := f.details(t, "session.terminate"); d["reason"] != "access_revoked" || d["cause"] != c.cause || d["protocol"] == "" {
				t.Fatalf("details %v, want the cause %s", d, c.cause)
			}
			if e := f.audit.events[0]; e.actor != "" || !e.success || e.resource != "s" {
				t.Fatalf("event %+v, want a system action", e)
			}
			if s, _ := f.store.Get(context.Background(), "s"); !s.AfterUseOwed || s.TerminatedAt == nil {
				t.Fatalf("the Vault is not owed the end: %+v", s)
			}
			f.clock.advance(time.Hour)
			f.sweep(t)
			f.details(t, "session.terminate") // still one
		})
	}
}

func TestReevaluation_TheVaultIsToldOfTheCutAtOnce(t *testing.T) {
	f := newReevaluationFixture()
	vault := &fakeRotator{}
	f.broker.WithAfterUseRotation(vault)
	f.save(t, "s", nil)
	delete(f.authz.allow, sessionRes)
	f.sweep(t)
	if got := vault.seen(t, 1); len(got) != 1 || got[0] != acct+"/s" {
		t.Fatalf("the Vault was told %v", got)
	}
}

func TestReevaluation_ASessionIsAskedAboutOnceAnInterval(t *testing.T) {
	f := newReevaluationFixture()
	f.save(t, "s", nil)
	f.sweep(t)
	f.clock.advance(reevaluationInterval / 2)
	f.sweep(t)
	if f.users.asked != 1 {
		t.Fatalf("asked %d times in half an interval, want once", f.users.asked)
	}
	// The next tick would be past the interval: it is due at this one.
	f.clock.advance(reevaluationInterval/2 - 5*time.Second)
	f.sweep(t)
	if f.users.asked != 2 {
		t.Fatalf("asked %d times just before the interval ends, want twice", f.users.asked)
	}
}

func TestReevaluation_ManySessionsOfOneUserShareTheAnswers(t *testing.T) {
	f := newReevaluationFixture()
	for i := range 20 {
		f.save(t, fmt.Sprintf("s%02d", i), nil)
	}
	f.sweep(t)
	if f.users.asked != 1 || len(f.authz.asked) != 1 {
		t.Fatalf("%d and %d questions for 20 sessions of one user on one account, want one each", f.users.asked, len(f.authz.asked))
	}
}

func TestReevaluation_MoreThanABatchIsDoneInOneSweep(t *testing.T) {
	f := newReevaluationFixture()
	delete(f.authz.allow, sessionRes)
	const n = 75
	for i := range n {
		f.save(t, fmt.Sprintf("s%02d", i), nil)
	}
	f.sweep(t)
	if got := f.audit.count("session.terminate"); got != n {
		t.Fatalf("%d sessions cut, want %d", got, n)
	}
}

func TestReevaluation_AnOutage(t *testing.T) {
	down := errors.New("dial tcp 10.0.0.1: refused")
	for dependency, fail := range map[string]func(f *reevaluationFixture, down error){
		"authentication": func(f *reevaluationFixture, e error) { f.users.set(activeSRE, e) },
		"password-vault": func(f *reevaluationFixture, e error) { f.accounts.checkErr = e },
		"authorization": func(f *reevaluationFixture, e error) {
			f.authz.failOn = ""
			if e != nil {
				f.authz.failOn = sessionRes
			}
		},
	} {
		t.Run(dependency, func(t *testing.T) {
			f := newReevaluationFixture()
			f.authz.allow[breakGlassRes] = true
			f.save(t, "ordinary", nil)
			f.save(t, "second", nil)
			f.save(t, "emergency", func(s *domain.Session) { s.BreakGlass = true })
			fail(f, down)
			f.sweep(t)
			if d := f.details(t, alertAction); d["dependency"] != dependency || d["grace_seconds"] != "300" {
				t.Fatalf("one alert for the outage, not one a session: %v", d)
			}
			// It comes back, and the grace starts again from nothing.
			f.clock.advance(4 * time.Minute)
			fail(f, nil)
			f.sweep(t)
			fail(f, down)
			f.clock.advance(reevaluationInterval)
			f.sweep(t)
			if f.audit.count(alertAction) != 2 {
				t.Fatalf("a second outage is a second alert: %+v", f.audit.events)
			}
			f.clock.advance(reevaluationGrace - time.Second)
			f.sweep(t)
			if f.status(t, "ordinary") != domain.StatusActive {
				t.Fatal("cut before the end of the grace")
			}
			f.clock.advance(10 * time.Second)
			f.sweep(t)
			if f.status(t, "ordinary") != domain.StatusTerminated || f.status(t, "second") != domain.StatusTerminated {
				t.Fatal("still open after the grace")
			}
			if f.status(t, "emergency") != domain.StatusActive {
				t.Fatal("a break-glass session was cut by an outage")
			}
			for i, e := range f.audit.events {
				if d := f.audit.details[i]; e.action == "session.terminate" && (d["reason"] != "reevaluation_unavailable" || d["cause"] != dependency) {
					t.Fatalf("details %v", d)
				}
			}
			// A refusal does cut it.
			fail(f, nil)
			delete(f.authz.allow, breakGlassRes)
			f.clock.advance(reevaluationInterval)
			f.sweep(t)
			if f.status(t, "emergency") != domain.StatusTerminated {
				t.Fatal("a break-glass session outlived the refusal of its policy")
			}
		})
	}
}

// A refusal is not hidden by an outage of something else.
func TestReevaluation_ARefusalCutsWhateverElseIsDown(t *testing.T) {
	f := newReevaluationFixture()
	f.save(t, "s", func(s *domain.Session) { s.BreakGlass = true })
	f.accounts.checkErr = errors.New("the Vault is down") // and there is no break-glass policy
	f.sweep(t)
	if f.status(t, "s") != domain.StatusTerminated {
		t.Fatal("the session is open though its policy is gone")
	}
	// The same between two rights: the first has no answer, the second is refused.
	f = newReevaluationFixture()
	f.save(t, "s", func(s *domain.Session) { s.BreakGlass = true })
	f.authz.failOn = sessionRes
	f.sweep(t)
	if f.status(t, "s") != domain.StatusTerminated {
		t.Fatal("the session is open though its break-glass policy is gone")
	}
}

// An account that lost its pin still exists: connect says so, the sweep does not cut for it.
func TestReevaluation_AnUnpinnedAccountIsNotADisabledOne(t *testing.T) {
	f := newReevaluationFixture()
	f.save(t, "s", nil)
	f.accounts.checkErr = domain.ErrAccountNotPinned
	f.sweep(t)
	if f.status(t, "s") != domain.StatusActive || f.audit.count(alertAction) != 0 {
		t.Fatalf("%s, %+v: want it open, and no outage said", f.status(t, "s"), f.audit.events)
	}
}

func TestReevaluation_TheAuditDownDelaysNoCut_AndLosesNoEvent(t *testing.T) {
	f := newReevaluationFixture()
	f.save(t, "s", nil)
	delete(f.authz.allow, sessionRes)
	f.audit.failOn = "session.terminate"
	if err := f.broker.ReevaluateDue(context.Background()); err == nil {
		t.Fatal("an event that could not be written is not said")
	}
	if f.status(t, "s") != domain.StatusTerminated {
		t.Fatal("the audit down kept the session open")
	}
	f.audit.stopFailing()
	f.clock.advance(31 * time.Second)
	f.sweep(t)
	if d := f.details(t, "session.terminate"); d["reason"] != "access_revoked" || d["cause"] != "policy" || d["protocol"] != "ssh" {
		t.Fatalf("details %v", d)
	}
	f.clock.advance(time.Hour)
	f.sweep(t)
	f.details(t, "session.terminate")
}

func TestReevaluation_AnAlertNotWrittenIsOwed(t *testing.T) {
	f := newReevaluationFixture()
	f.save(t, "s", nil)
	f.users.err = errors.New("down")
	f.audit.failOn = alertAction
	_ = f.broker.ReevaluateDue(context.Background())
	f.audit.stopFailing()
	f.clock.advance(31 * time.Second)
	f.sweep(t)
	f.details(t, alertAction)
}

func TestReevaluation_AProxyThatDoesNotConfirmLeavesTheSessionActive_AndItIsTriedAgain(t *testing.T) {
	f := newReevaluationFixture()
	f.save(t, "s", nil)
	delete(f.authz.allow, sessionRes)
	f.proxy.revokeErr = errors.New("one instance does not answer")
	if err := f.broker.ReevaluateDue(context.Background()); err == nil {
		t.Fatal("a session that could not be cut is not said")
	}
	if f.status(t, "s") != domain.StatusActive || f.audit.has("session.terminate", true) {
		t.Fatal("called ended while it may be open")
	}
	f.proxy.revokeErr = nil
	f.clock.advance(10 * time.Second)
	f.sweep(t)
	if f.status(t, "s") != domain.StatusTerminated {
		t.Fatal("not tried again")
	}
}

func TestReevaluation_ASessionEndedMeanwhileKeepsItsOwnEnd(t *testing.T) {
	f := newReevaluationFixture()
	f.save(t, "s", nil)
	delete(f.authz.allow, sessionRes)
	f.proxy.onRevoke = func(id string) {
		f.proxy.onRevoke = nil
		if _, err := f.broker.TerminateSession(context.Background(), id, requester, nil); err != nil {
			t.Error(err)
		}
	}
	f.sweep(t)
	f.details(t, "session.terminate") // the requester's, and no other
	if e := f.audit.events[0]; e.actor != requester {
		t.Fatalf("%+v", e)
	}
}

func TestReevaluation_Metrics(t *testing.T) {
	f := newReevaluationFixture()
	f.save(t, "s", nil)
	f.sweep(t)
	f.users.err = errors.New("down")
	f.clock.advance(reevaluationInterval)
	f.sweep(t)
	var out strings.Builder
	f.broker.WriteReevaluationMetrics(&out)
	for _, want := range []string{
		`openbastion_session_reevaluations_total{outcome="permitted"} 1`,
		`openbastion_session_reevaluations_total{outcome="unanswered"} 1`,
		`openbastion_session_reevaluations_total{outcome="access_revoked"} 0`,
		"openbastion_sessions_in_reevaluation_grace 1", "openbastion_session_reevaluation_lag_seconds 0",
	} {
		if !strings.Contains(out.String(), want+"\n") {
			t.Fatalf("no %q in:\n%s", want, out.String())
		}
	}
}
