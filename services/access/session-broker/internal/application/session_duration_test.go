package application_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// On an account that requires approval, a length outside the bounds is refused before anybody is
// asked to approve it.
func TestCreateSession_AnOutOfBoundsLengthNeverReachesAnApprover(t *testing.T) {
	for _, minutes := range []int{-1, 0, domain.MaxSessionMinutes + 1} {
		f, notifier := newGatedFixture(t, sessionRes, sessionApproveRes)
		_, err := f.broker.CreateSession(context.Background(), requester, []string{"sre"}, acct, "ssh", "patch the database", goodTicket, minutes)
		if !errors.Is(err, domain.ErrInvalidDuration) {
			t.Fatalf("%d minutes: err=%v, want ErrInvalidDuration", minutes, err)
		}
		if pending, err := f.store.HasPendingWorkflowDispatches(context.Background()); err != nil || pending {
			t.Fatalf("%d minutes: a request waits for an approver: pending=%v err=%v", minutes, pending, err)
		}
		if notifier.count() != 0 {
			t.Fatalf("%d minutes: an approver was notified", minutes)
		}
	}
}

// A request stored before the bound existed is not approved past it, but can still be rejected.
func TestApproval_ARequestWaitingWithAnOutOfBoundsLengthIsNotApproved(t *testing.T) {
	f, _ := newGatedFixture(t, sessionRes, sessionApproveRes)
	sess := f.asked(t)
	stored, err := f.store.Get(context.Background(), sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	stored.DurationMinutes = 525600
	if err := f.store.Save(context.Background(), stored); err != nil {
		t.Fatal(err)
	}
	if _, err := f.approve(sess.ID, approver); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("approve: err=%v, want ErrForbidden", err)
	}
	if got, err := f.store.Get(context.Background(), sess.ID); err != nil || got.Status != domain.StatusPendingApproval {
		t.Fatalf("after the refusal: %+v err=%v", got, err)
	}
	rejected, err := f.broker.RejectBreakGlass(context.Background(), sess.ID, approver, []string{"lead"})
	if err != nil || rejected.Status != domain.StatusDenied {
		t.Fatalf("reject: %+v err=%v", rejected, err)
	}
}

// The refusal is a denied session, as any other, and the length asked for is not kept in it.
func TestCreateSession_AnOutOfBoundsLengthIsRecordedAsDenied(t *testing.T) {
	f := newApprovalFixture(30, sessionRes)
	if _, err := f.broker.CreateSession(context.Background(), requester, []string{"sre"}, acct, "ssh", "patch the database", "", 1<<40); !errors.Is(err, domain.ErrInvalidDuration) {
		t.Fatalf("err=%v, want ErrInvalidDuration", err)
	}
	mine, err := f.store.SearchSessions(context.Background(), domain.SessionSearch{To: f.clock.Now().Add(time.Hour)}, 10)
	if err != nil || len(mine) != 1 || mine[0].Status != domain.StatusDenied || mine[0].DurationMinutes != 0 {
		t.Fatalf("recorded: %+v err=%v", mine, err)
	}
}

// Without the right to the account, the answer is the refusal of access: the bound tells nothing more.
func TestCreateSession_AccessIsDecidedBeforeTheLength(t *testing.T) {
	_, err := newDefaultTestBroker(&fakeAuthz{allowed: false, reason: "no policy matches"}, &fakeVaultAuthorizer{}, &fakeAudit{}).
		CreateSession(context.Background(), "user1", []string{"dba"}, "acc1", "ssh", "patch the database", "", 481)
	if err == nil || errors.Is(err, domain.ErrInvalidDuration) {
		t.Fatalf("err=%v, want the refusal of access", err)
	}
}
