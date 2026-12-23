package application_test

// Several sessions ended at once (ADR-0224): each by the rules of ADR-0017 and ADR-0018, whatever
// becomes of the others, with the reason and the batch on the record.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

const why = "compte compromis, incident 42"

func (f *terminateFixture) openOn(t *testing.T, account string) string {
	t.Helper()
	f.authz.mu.Lock()
	f.authz.allow["vault:account:"+account] = true
	f.authz.mu.Unlock()
	sess, err := f.broker.CreateSession(context.Background(), requester, []string{"sre"}, account, "ssh", "ordinary maintenance", "", 30)
	if err != nil || sess.Status != domain.StatusActive {
		t.Fatalf("CreateSession: %+v, %v", sess, err)
	}
	return sess.ID
}

func (f *terminateFixture) openMany(t *testing.T, n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = f.open(t).ID
	}
	return ids
}

func outcomes(results []application.TerminationResult) string {
	var out []string
	for _, r := range results {
		out = append(out, string(r.Outcome))
	}
	return strings.Join(out, " ")
}

// terminations are the session.terminate events of one session: actor, success, details.
func (f *terminateFixture) terminations(id string) (out []string) {
	f.audit.mu.Lock()
	defer f.audit.mu.Unlock()
	for i, e := range f.audit.events {
		if e.action == "session.terminate" && e.resource == id {
			d := f.audit.details[i]
			out = append(out, fmt.Sprintf("%s %t %s %s %s", e.actor, e.success, d["protocol"], d["batch_id"], d["reason"]))
		}
	}
	return out
}

func TestTerminateBatch_EachSessionByItsOwnRights_AndTheReasonOnTheRecord(t *testing.T) {
	f := newTerminateFixture(terminateRes)
	mine, other, over := f.open(t).ID, f.openOn(t, "acc_other"), f.open(t).ID
	if _, err := f.end(over, requester); err != nil {
		t.Fatal(err)
	}
	batch, results, err := f.broker.TerminateSessions(context.Background(), []string{other, mine, "session_nope", over}, "responder", []string{"oncall"}, "  "+why+"\t")
	if err != nil || outcomes(results) != "forbidden terminated not_found not_active" {
		t.Fatalf("%v %v", outcomes(results), err)
	}
	if results[0].SessionID != other || results[1].SessionID != mine || results[3].SessionID != over {
		t.Fatalf("the results are not in the order asked: %+v", results)
	}
	if f.statusOf(t, mine) != domain.StatusTerminated || f.statusOf(t, other) != domain.StatusActive {
		t.Fatal("the wrong session was ended")
	}
	if !strings.HasPrefix(batch, "batch_") || len(batch) < 20 {
		t.Fatalf("batch id %q", batch)
	}
	for id, want := range map[string]string{
		mine:  "responder true ssh " + batch + " " + why,
		other: "responder false ssh " + batch + " " + why,
		over:  requester + " true ssh  ", // the earlier end, alone: a 409 writes nothing, a single end no reason
	} {
		if got := f.terminations(id); len(got) != 1 || got[0] != want {
			t.Errorf("events of %s: %q, want %q alone", id, got, want)
		}
	}
	if len(f.proxy.revokedSessions) != 2 { // `over`, then `mine`
		t.Fatalf("the proxy was told of %v", f.proxy.revokedSessions)
	}
	again, _, _ := f.broker.TerminateSessions(context.Background(), []string{mine}, "responder", nil, why)
	if again == batch {
		t.Fatal("two batches share an identifier")
	}
}

func TestTerminateBatch_OneOutOfBoundsIsRefusedWhole(t *testing.T) {
	f := newTerminateFixture(terminateRes)
	id := f.open(t).ID
	many := func(n int) []string {
		ids := []string{id}
		for i := 1; i < n; i++ {
			ids = append(ids, fmt.Sprintf("s%d", i))
		}
		return ids
	}
	for name, tc := range map[string]struct {
		ids    []string
		reason string
	}{
		"no session":            {nil, why},
		"51 sessions":           {many(51), why},
		"a session twice":       {[]string{id, "s1", id}, why},
		"an empty identifier":   {[]string{id, ""}, why},
		"an identifier too big": {[]string{id, strings.Repeat("s", 129)}, why},
		"no reason":             {[]string{id}, ""},
		"nine characters":       {[]string{id}, "  éééééééé!  "},
		"257 bytes":             {[]string{id}, strings.Repeat("x", 257)},
		"a line break":          {[]string{id}, "incident\nadmin ok"},
		"not UTF-8":             {[]string{id}, "incident 42 \xff"},
	} {
		if _, res, err := f.broker.TerminateSessions(context.Background(), tc.ids, requester, nil, tc.reason); !errors.Is(err, application.ErrInvalidTerminateBatch) || res != nil {
			t.Errorf("%s: %v %v", name, res, err)
		}
	}
	if _, _, err := f.broker.TerminateSessions(context.Background(), []string{id}, "", nil, why); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("no caller: %v", err)
	}
	if f.statusOf(t, id) != domain.StatusActive || len(f.proxy.revokedSessions) != 0 {
		t.Fatal("a refused batch ended a session")
	}
	for _, reason := range []string{"dix lettre", strings.Repeat("x", 256)} {
		if _, res, err := f.broker.TerminateSessions(context.Background(), append(many(50)[1:], strings.Repeat("s", 128)), requester, nil, reason); err != nil || len(res) != 50 {
			t.Errorf("at the bounds: %d results, %v", len(res), err)
		}
	}
}

func TestTerminateBatch_AProxyThatCannotBeToldLeavesTheSessionActive_AndTheSameBatchFinishesIt(t *testing.T) {
	f := newTerminateFixture()
	ids := f.openMany(t, 3)
	f.proxy.revokeErr = errors.New("instance 2 is down")
	_, results, err := f.broker.TerminateSessions(context.Background(), ids, requester, nil, why)
	if err != nil || outcomes(results) != "unavailable unavailable unavailable" || results[0].Err == nil {
		t.Fatalf("%s %v", outcomes(results), err)
	}
	for _, id := range ids {
		if got := f.terminations(id); f.statusOf(t, id) != domain.StatusActive || len(got) != 1 || !strings.HasPrefix(got[0], requester+" false") || !strings.HasSuffix(got[0], why) {
			t.Fatalf("%s: %s, %q", id, f.statusOf(t, id), got)
		}
	}
	f.proxy.revokeErr = nil
	if _, results, _ = f.broker.TerminateSessions(context.Background(), ids, requester, nil, why); outcomes(results) != "terminated terminated terminated" {
		t.Fatal(outcomes(results))
	}
}

func TestTerminateBatch_AuthorizationDownIsUnavailable_NotForbidden(t *testing.T) {
	f := newTerminateFixture()
	id := f.open(t).ID
	f.authz.failOn = terminateRes
	if _, results, _ := f.broker.TerminateSessions(context.Background(), []string{id}, "responder", nil, why); outcomes(results) != "unavailable" {
		t.Fatal(outcomes(results))
	}
}

func TestTerminateBatch_TheAuditDownDoesNotKeepAccessOpen(t *testing.T) {
	f := newTerminateFixture()
	ids := f.openMany(t, 2)
	f.audit.failOn = "session.terminate"
	if _, results, _ := f.broker.TerminateSessions(context.Background(), ids, requester, nil, why); outcomes(results) != "terminated terminated" {
		t.Fatal(outcomes(results))
	}
}

// Two people end the same sessions at once: one end, and one success on the record, for each.
func TestTerminateBatch_TwoAtOnce_OneEndPerSession(t *testing.T) {
	f := newTerminateFixture(terminateRes)
	ids := f.openMany(t, 50)
	var wg sync.WaitGroup
	got := make([][]application.TerminationResult, 2)
	for i, caller := range []string{"ann", "ben"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, got[i], _ = f.broker.TerminateSessions(context.Background(), ids, caller, []string{"oncall"}, why)
		}()
	}
	wg.Wait()
	for i, id := range ids {
		a, b := got[0][i].Outcome, got[1][i].Outcome
		if !(a == "terminated" && b == "not_active" || a == "not_active" && b == "terminated") {
			t.Fatalf("%s: %s and %s", id, a, b)
		}
		if n := len(f.terminations(id)); n != 1 {
			t.Fatalf("%s: %d events, want 1", id, n)
		}
	}
}

// The person closes the page: the batch goes on.
func TestTerminateBatch_GoesOnWhenTheCallerIsGone(t *testing.T) {
	f := newTerminateFixture()
	ids := f.openMany(t, 20)
	ctx, cancel := context.WithCancel(context.Background())
	slow := &waitingProxy{fakeProxyClient: f.proxy, wait: 5 * time.Millisecond, before: cancel}
	f.withProxy(slow)
	_, results, err := f.broker.TerminateSessions(ctx, ids, requester, nil, why)
	if err != nil || strings.Count(outcomes(results), "terminated") != 20 {
		t.Fatalf("%s %v", outcomes(results), err)
	}
	if most := slow.most.Load(); most < 2 || most > 8 {
		t.Fatalf("%d revocations at once, want more than one and at most 8", most)
	}
}

func TestTerminateBatch_ItsTimeIsBounded(t *testing.T) {
	f := newTerminateFixture()
	ids := f.openMany(t, 20)
	f.withProxy(&waitingProxy{fakeProxyClient: f.proxy, wait: time.Minute})
	f.broker.WithTerminateBatchTiming(80*time.Millisecond, 10*time.Second, 100*time.Millisecond)
	start := time.Now()
	_, results, _ := f.broker.TerminateSessions(context.Background(), ids, requester, nil, why)
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("a silent proxy held the batch for %s", took)
	}
	if strings.Count(outcomes(results), "unavailable") != 20 {
		t.Fatal(outcomes(results))
	}
	begun := 0
	for _, id := range ids {
		begun += len(f.terminations(id)) // the failure is written although the wait is over
	}
	if begun != 8 {
		t.Fatalf("%d sessions begun, want the 8 of the first round: the time to begin was over", begun)
	}

	// Without a bound of the revocation alone, the one of the session holds.
	f.broker.WithTerminateBatchTiming(80*time.Millisecond, 100*time.Millisecond, time.Minute)
	start = time.Now()
	f.broker.TerminateSessions(context.Background(), ids[:1], requester, nil, why)
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("a session held the batch for %s", took)
	}
}

// waitingProxy takes `wait` to confirm, or gives up with its context.
type waitingProxy struct {
	*fakeProxyClient
	wait      time.Duration
	before    func()
	now, most atomic.Int32
}

func (p *waitingProxy) RevokeSession(ctx context.Context, protocol, id string, remaining time.Duration) error {
	n := p.now.Add(1)
	defer p.now.Add(-1)
	for m := p.most.Load(); n > m && !p.most.CompareAndSwap(m, n); m = p.most.Load() {
	}
	if p.before != nil {
		p.before()
	}
	select {
	case <-time.After(p.wait):
		return p.fakeProxyClient.RevokeSession(ctx, protocol, id, remaining)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (f *terminateFixture) withProxy(p *waitingProxy) {
	f.broker = application.NewSessionBrokerService(f.store, f.authz, &fakeVaultAuthorizer{}, f.audit, &fakeAccountLookup{}, p, everyoneActive{}).
		WithClock(f.clock.Now)
}
