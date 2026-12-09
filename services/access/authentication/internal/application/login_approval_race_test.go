package application_test

// ADR-0179: an approval gives one token even to two polls that overlap. The challenge is deleted
// without condition when the token is issued, so a sequential test cannot tell whether the
// approval itself is taken atomically: these gates hold the first poll inside its take and the
// second just before it deletes the challenge, so both have read a live challenge; only the
// atomic take of the approval keeps the first from issuing a second token.

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
)

// gatedApprovals holds the first take until released.
type gatedApprovals struct {
	*infrastructure.InMemoryStore
	held            atomic.Bool
	inTake, release chan struct{}
}

func (g *gatedApprovals) TakeApprovedLoginApproval(ctx context.Context, hash []byte, now time.Time) (domain.LoginApproval, error) {
	if g.held.CompareAndSwap(false, true) { // the first call only; the others pass
		close(g.inTake)
		<-g.release
	}
	return g.InMemoryStore.TakeApprovedLoginApproval(ctx, hash, now)
}

// gatedChallenges holds the first deletion of a challenge until released.
type gatedChallenges struct {
	*infrastructure.InMemoryStore
	held              atomic.Bool
	inDelete, release chan struct{}
}

func (g *gatedChallenges) DeleteChallenge(ctx context.Context, hash []byte) error {
	if g.held.CompareAndSwap(false, true) {
		close(g.inDelete)
		<-g.release
	}
	return g.InMemoryStore.DeleteChallenge(ctx, hash)
}

func TestLoginApproval_TwoOverlappingPollsOfOneApprovalGetOneToken(t *testing.T) {
	w := mfaService(t)
	approvals := &gatedApprovals{InMemoryStore: w.store, inTake: make(chan struct{}), release: make(chan struct{})}
	w.svc.WithLoginApprovals(approvals, true)
	w.enroll(t)
	sealer, err := infrastructure.NewMFASealer(mfaKey)
	if err != nil {
		t.Fatal(err)
	}
	challenges := &gatedChallenges{InMemoryStore: w.store, inDelete: make(chan struct{}), release: make(chan struct{})}
	w.svc.WithMFA([]string{"platform-admin", "vault-admin"}, challenges, sealer)
	ctx := context.Background()

	challenge := pushChallenge(t, w)
	started, err := w.svc.StartLoginApproval(ctx, challenge, "admin", "192.0.2.10")
	if err != nil {
		t.Fatal(err)
	}
	pending, ok, err := w.svc.PendingLoginApproval(ctx, userIDForTest(t, w))
	if err != nil || !ok {
		t.Fatalf("pending: %v %v", ok, err)
	}
	if err := w.svc.DecideLoginApproval(ctx, userIDForTest(t, w), pending.ID, "approve", started.Number); err != nil {
		t.Fatal(err)
	}

	type result struct {
		out application.LoginApprovalPoll
		err error
	}
	first, second := make(chan result, 1), make(chan result, 1)
	go func() {
		out, err := w.svc.PollLoginApproval(ctx, challenge)
		first <- result{out, err}
	}()
	<-approvals.inTake              // the first poll saw the approval and is inside its take
	*w.now = w.now.Add(time.Second) // the next poll is allowed one second later
	go func() {
		out, err := w.svc.PollLoginApproval(ctx, challenge)
		second <- result{out, err}
	}()
	<-challenges.inDelete // the second took the approval, read the live challenge, and is about to delete it
	close(approvals.release)
	a := <-first
	close(challenges.release)
	b := <-second

	tokens := 0
	for _, r := range []result{a, b} {
		if r.out.Token != "" {
			tokens++
		}
	}
	if tokens != 1 {
		t.Fatalf("one approval gave %d tokens: first %+v %v, second %+v %v", tokens, a.out, a.err, b.out, b.err)
	}
	if a.out.Token != "" || a.err == nil {
		t.Fatalf("the poll that lost the take got %+v %v", a.out, a.err)
	}
}
