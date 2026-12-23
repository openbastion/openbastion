package application_test

// A change of access another service reports (ADR-0223 §4): it says when to ask, never what to answer.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

func (f *reevaluationFixture) report(t *testing.T, kind, subject, id string) {
	t.Helper()
	if err := f.broker.RequestReevaluation(context.Background(), domain.AccessChange{Kind: kind, Subject: subject, EventID: id}); err != nil {
		t.Fatal(err)
	}
}

func TestChange_CutsWithoutWaitingForTheInterval_AndTheEndNamesIt(t *testing.T) {
	kinds := map[string]string{"account_disabled": "account", "user_inactive": "user", "policy": "policy", "capability": "policy"}
	subjects := map[string]string{"account": acct, "user": requester, "policy": "policy_1"}
	for _, c := range lostRights {
		t.Run(c.name, func(t *testing.T) {
			f := newReevaluationFixture()
			for _, r := range c.allow {
				f.authz.allow[r] = true
			}
			f.save(t, "s", c.session)
			f.sweep(t)
			c.lose(f)
			f.sweep(t)
			if f.status(t, "s") != domain.StatusActive {
				t.Fatal("cut before the interval without a change reported: the test proves nothing")
			}
			kind := kinds[c.cause]
			f.report(t, kind, subjects[kind], "chg_1")
			f.sweep(t)
			if f.status(t, "s") != domain.StatusTerminated {
				t.Fatal("still open after the change was reported")
			}
			if d := f.details(t, "session.terminate"); d["cause"] != c.cause || d["cause_event_id"] != "chg_1" {
				t.Fatalf("details %v", d)
			}
		})
	}
}

func TestChange_AFalseOneCutsNothing(t *testing.T) {
	f := newReevaluationFixture()
	f.save(t, "s", nil)
	f.sweep(t)
	asked := f.users.asked
	for _, c := range [][3]string{{"policy", "p", "e1"}, {"user", requester, "e2"}, {"account", acct, "e3"}} {
		f.report(t, c[0], c[1], c[2])
		f.sweep(t)
	}
	if f.status(t, "s") != domain.StatusActive || f.proxy.revokeCalls != 0 || len(f.audit.events) != 0 {
		t.Fatalf("a session still permitted: %s, %d revocations, %+v", f.status(t, "s"), f.proxy.revokeCalls, f.audit.events)
	}
	if got := f.users.asked - asked; got != 3 {
		t.Fatalf("asked %d times for three changes", got)
	}
	f.report(t, "user", requester, "e2") // again
	f.sweep(t)
	if got := f.users.asked - asked; got != 3 {
		t.Fatal("a change repeated was asked about again")
	}
	// A right lost later owes nothing to what was reported before.
	delete(f.authz.allow, sessionRes)
	f.clock.advance(reevaluationInterval)
	f.sweep(t)
	if d := f.details(t, "session.terminate"); d["cause_event_id"] != "" {
		t.Fatalf("the end names a change already answered: %v", d)
	}
	var out strings.Builder
	f.broker.WriteReevaluationMetrics(&out)
	for _, line := range []string{`openbastion_session_reevaluation_requests_total{outcome="recorded"} 3`, `openbastion_session_reevaluation_requests_total{outcome="replayed"} 1`} {
		if !strings.Contains(out.String(), line+"\n") {
			t.Errorf("no %q in %s", line, out.String())
		}
	}
}

// An emitter does not put its event on an end it cannot explain.
func TestChange_ExplainsOnlyWhatItsKindCanTakeAway(t *testing.T) {
	for cause, kinds := range map[string]map[string]bool{
		domain.CauseAccountDisabled: {"account": true},
		domain.CauseUserInactive:    {"user": true},
		domain.CausePolicy:          {"user": true, "policy": true},
		domain.CauseCapability:      {"user": true, "policy": true},
		"authorization":             {}, // the dependency of an outage
	} {
		for _, kind := range []string{"account", "user", "policy", ""} {
			want := ""
			if kinds[kind] {
				want = "chg_1"
			}
			if got := domain.ExplainedBy(kind+":chg_1", cause); got != want {
				t.Errorf("%s by %q: %q, want %q", cause, kind, got, want)
			}
		}
	}
	f := newReevaluationFixture()
	f.save(t, "s", nil)
	f.sweep(t)
	delete(f.authz.allow, sessionRes)
	f.report(t, "account", acct, "chg_1")
	f.sweep(t)
	if d := f.details(t, "session.terminate"); d["cause"] != "policy" || d["cause_event_id"] != "" {
		t.Fatalf("details %v", d)
	}
}

// The audit down at the cut: the event owed still names the change.
func TestChange_IsNamedByTheEventOwed(t *testing.T) {
	f := newReevaluationFixture()
	f.save(t, "s", nil)
	f.sweep(t)
	delete(f.authz.allow, sessionRes)
	f.report(t, "policy", "p", "chg_1")
	f.audit.failOn = "session.terminate"
	_ = f.broker.ReevaluateDue(context.Background())
	if f.status(t, "s") != domain.StatusTerminated {
		t.Fatal("the audit delayed the cut")
	}
	f.audit.failOn = ""
	f.clock.advance(time.Minute)
	f.sweep(t)
	if d := f.details(t, "session.terminate"); d["cause_event_id"] != "chg_1" {
		t.Fatalf("details %v", d)
	}
}

// The replica that is told does not wait for its next tick, and a burst is not a sweep each.
func TestChange_WakesTheSweep(t *testing.T) {
	f := newReevaluationFixture() // a tick is five seconds
	f.save(t, "s", nil)
	f.sweep(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { f.broker.RunReevaluation(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	asked := func() int {
		f.users.mu.Lock()
		defer f.users.mu.Unlock()
		return f.users.asked
	}
	before := asked()
	f.report(t, "policy", "p", "first")
	deadline := time.Now().Add(2 * time.Second)
	for asked() == before {
		if time.Now().After(deadline) {
			t.Fatal("nobody asked in two seconds")
		}
		time.Sleep(5 * time.Millisecond)
	}
	start := time.Now()
	for i := range 40 {
		f.report(t, "policy", "p", "burst"+string(rune('A'+i)))
		time.Sleep(10 * time.Millisecond)
	}
	if n := asked() - before; time.Since(start) < 900*time.Millisecond && n > 2 {
		t.Fatalf("%d sweeps for a burst of less than a second", n)
	}
}

// floodedStore has another change reported before each answer is recorded.
type floodedStore struct {
	*infrastructure.InMemoryStore
	f  *reevaluationFixture
	mu sync.Mutex
	n  int
}

// The questions take time.
func (s *floodedStore) ClaimReevaluations(ctx context.Context, now time.Time, interval, lease time.Duration, limit int) ([]domain.DueReevaluation, error) {
	defer s.f.clock.advance(time.Millisecond)
	return s.InMemoryStore.ClaimReevaluations(ctx, now, interval, lease, limit)
}

func (s *floodedStore) ReevaluationAnswered(ctx context.Context, id, change string, now, next time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.n++
	if s.n > 1000 {
		return errors.New("the sweep does not end")
	}
	s.f.clock.advance(time.Millisecond)
	if _, err := s.InMemoryStore.RequestReevaluation(ctx, s.f.clock.Now(), domain.AccessChange{Kind: "policy", Subject: "p", EventID: fmt.Sprint(s.n)}); err != nil {
		return err
	}
	return s.InMemoryStore.ReevaluationAnswered(ctx, id, change, now, next)
}

// Changes that never stop do not keep a sweep from ending: what follows it, the events an outage of the
// audit left owed, is not theirs to hold back.
func TestChange_AFloodDoesNotKeepASweepFromEnding(t *testing.T) {
	f := newReevaluationFixture()
	for i := range 70 {
		f.save(t, fmt.Sprintf("s_%02d", i), nil)
	}
	store := &floodedStore{InMemoryStore: f.store, f: f}
	f.broker.WithReevaluation(store, reevaluationInterval, time.Minute)
	if err := f.broker.ReevaluateDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if store.n < 70 || store.n > 140 {
		t.Fatalf("%d questions answered in a sweep of 70 sessions", store.n)
	}
}
