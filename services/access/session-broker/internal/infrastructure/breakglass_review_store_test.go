package infrastructure_test

// ADR-0193 against both stores: the debt survives every write, a review is recorded once, the
// queue lists what is due and over — and, against a real PostgreSQL, neither the debt nor a review
// can be written in SQL. The PostgreSQL half is skipped without TEST_DATABASE_URL.

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

// grantedBreakGlass stores a break-glass that is active, owes its review, and ended at end.
func grantedBreakGlass(t *testing.T, store domain.SessionRepository, end time.Time) *domain.Session {
	t.Helper()
	ctx := context.Background()
	sess := &domain.Session{
		ID: uniqueID("sess-review"), Status: domain.StatusPendingApproval, Protocol: "ssh", RequestedBy: uniqueID("oncall"),
		PrivilegedAccountID: uniqueID("acc"), Justification: "ADR-0193", BreakGlass: true,
		CreatedAt: end.Add(-time.Hour), ExpiresAt: end.Add(-30 * time.Minute), DurationMinutes: 30,
	}
	if err := store.Save(ctx, sess); err != nil {
		t.Fatal(err)
	}
	decided := *sess
	at := end.Add(-30 * time.Minute)
	decided.Status, decided.DecidedBy, decided.DecidedAt, decided.ExpiresAt, decided.ReviewOwed = domain.StatusActive, "lead", &at, end, true
	if ok, err := store.SaveIfStatus(ctx, &decided, domain.StatusPendingApproval); err != nil || !ok {
		t.Fatalf("approval: %v %v", ok, err)
	}
	got, err := store.Get(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func reviewStores(t *testing.T) map[string]domain.SessionRepository {
	stores := map[string]domain.SessionRepository{"memory": infrastructure.NewInMemoryStore()}
	if db := maybeDB(t); db != nil {
		stores["postgres"] = infrastructure.NewPostgresStore(db, testMetadataKey)
	}
	return stores
}

func TestReviewStore_TheDebtSurvivesEveryWrite_AndAReviewIsRecordedOnce(t *testing.T) {
	for name, store := range reviewStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			end := time.Now().UTC().Truncate(time.Microsecond).Add(-time.Minute)
			sess := grantedBreakGlass(t, store, end)
			if !sess.ReviewDue() {
				t.Fatalf("the grant wrote no debt: %+v", sess)
			}

			// A write from a copy that knows nothing of the debt keeps it.
			stale := *sess
			stale.ReviewOwed = false
			now := time.Now().UTC()
			stale.Status, stale.TerminatedAt = domain.StatusTerminated, &now
			if ok, err := store.SaveIfStatus(ctx, &stale, domain.StatusActive); err != nil || !ok {
				t.Fatalf("termination: %v %v", ok, err)
			}
			if got, _ := store.Get(ctx, sess.ID); !got.ReviewDue() || got.Status != domain.StatusTerminated {
				t.Fatalf("a termination from a stale copy dropped the debt: %+v", got)
			}

			// Of concurrent reviews, one is recorded.
			var wg sync.WaitGroup
			var mu sync.Mutex
			won := 0
			for i := 0; i < 6; i++ {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					r := *sess
					at := time.Now().UTC()
					r.ReviewedBy, r.ReviewedAt, r.ReviewOutcome = string(rune('a'+i))+"-auditor", &at, domain.ReviewJustified
					ok, err := store.SaveReviewIfDue(ctx, &r)
					if err != nil {
						t.Errorf("review %d: %v", i, err)
					}
					if ok {
						mu.Lock()
						won++
						mu.Unlock()
					}
				}(i)
			}
			wg.Wait()
			if won != 1 {
				t.Fatalf("%d reviews recorded, want 1", won)
			}
			got, err := store.Get(ctx, sess.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.ReviewDue() || got.ReviewedBy == "" || got.ReviewOutcome != domain.ReviewJustified || !got.ReviewOwed {
				t.Fatalf("after the review: %+v", got)
			}

			// A later write — even from a copy without the review — does not undo it.
			before := *got
			stale = *sess
			stale.ReviewOwed, stale.ReviewedBy, stale.ReviewedAt = false, "", nil
			if err := store.Save(ctx, &stale); err != nil {
				t.Fatal(err)
			}
			if again, _ := store.Get(ctx, sess.ID); again.ReviewedBy != before.ReviewedBy || again.ReviewDue() {
				t.Fatalf("a Save from a stale copy undid the review: %+v", again)
			}

			// What owes nothing is not reviewed; an unknown id swaps nothing.
			plain := &domain.Session{ID: uniqueID("sess-plain"), Status: domain.StatusActive, Protocol: "ssh", RequestedBy: "u",
				PrivilegedAccountID: "a", CreatedAt: end.Add(-time.Hour), ExpiresAt: end}
			if err := store.Save(ctx, plain); err != nil {
				t.Fatal(err)
			}
			at := time.Now().UTC()
			for _, id := range []string{plain.ID, uniqueID("nobody")} {
				r := domain.Session{ID: id, ReviewedBy: "x", ReviewedAt: &at, ReviewOutcome: domain.ReviewJustified}
				if ok, err := store.SaveReviewIfDue(ctx, &r); ok || err != nil {
					t.Fatalf("a review of %s: %v %v", id, ok, err)
				}
			}
		})
	}
}

func TestReviewStore_TheQueueListsWhatIsDueAndOver_OldestEndFirst(t *testing.T) {
	for name, store := range reviewStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			// The PostgreSQL table is shared with other tests: read the queue at a time of its own,
			// far in the future, and keep only this test's sessions.
			base := time.Now().UTC().Truncate(time.Microsecond).Add(24 * time.Hour * 365 * 50)
			older := grantedBreakGlass(t, store, base.Add(-2*time.Hour))
			newer := grantedBreakGlass(t, store, base.Add(-time.Hour))
			running := grantedBreakGlass(t, store, base.Add(time.Hour))
			reviewed := grantedBreakGlass(t, store, base.Add(-3*time.Hour))
			at := base
			reviewed.ReviewedBy, reviewed.ReviewedAt, reviewed.ReviewOutcome = "carol", &at, domain.ReviewUnjustified
			if ok, err := store.SaveReviewIfDue(ctx, reviewed); err != nil || !ok {
				t.Fatalf("review: %v %v", ok, err)
			}
			mine := map[string]bool{older.ID: true, newer.ID: true, running.ID: true, reviewed.ID: true}
			due, _, err := store.ListReviewsDue(ctx, base, 10000)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, s := range due {
				if mine[s.ID] {
					got = append(got, s.ID)
				}
			}
			if len(got) != 2 || got[0] != older.ID || got[1] != newer.ID {
				t.Fatalf("queue = %v, want [%s %s]", got, older.ID, newer.ID)
			}
			if _, more, err := store.ListReviewsDue(ctx, base, 1); err != nil || !more {
				t.Fatalf("a queue cut at 1 of at least 2: more=%v err=%v", more, err)
			}
		})
	}
}

// In SQL, the debt cannot be dropped nor a review faked: the row no longer verifies, so it is
// neither read, nor reviewed. A row still due whose review fields were touched makes the queue
// refuse to be read rather than silently omit it; a debt dropped in SQL takes the row out of the
// queue's predicate — it is seen at its next read, not in the queue (ADR-0193, consequences).
func TestReviewStore_PostgresTheDebtAndTheReviewAreUnderTheMAC(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db, testMetadataKey)
	ctx := context.Background()
	for _, c := range []struct {
		name, set   string
		queueRefuse bool
	}{
		{"debt dropped", "breakglass_review_owed = false", false},
		{"review faked", "reviewed_at = now(), reviewed_by = 'mallory', review_outcome = 'justified'", false},
		{"reviewer written on a due row", "reviewed_by = 'mallory'", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			sess := grantedBreakGlass(t, store, time.Now().UTC().Add(-time.Minute))
			// Leave the shared table usable by the other tests, whatever happens here.
			t.Cleanup(func() { _, _ = db.ExecContext(ctx, `DELETE FROM sessions WHERE id = $1`, sess.ID) })
			if _, err := db.ExecContext(ctx, `UPDATE sessions SET `+c.set+` WHERE id = $1`, sess.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := store.Get(ctx, sess.ID); !errors.Is(err, domain.ErrMetadataIntegrity) {
				t.Fatalf("Get: %v, want ErrMetadataIntegrity", err)
			}
			at := time.Now().UTC()
			r := *sess
			r.ReviewedBy, r.ReviewedAt, r.ReviewOutcome = "carol", &at, domain.ReviewJustified
			if ok, err := store.SaveReviewIfDue(ctx, &r); ok || !errors.Is(err, domain.ErrMetadataIntegrity) {
				t.Fatalf("SaveReviewIfDue on a forged row: %v %v", ok, err)
			}
			due, _, err := store.ListReviewsDue(ctx, time.Now().UTC(), 10000)
			if c.queueRefuse {
				if !errors.Is(err, domain.ErrMetadataIntegrity) {
					t.Fatalf("the queue with a forged due row: %v, want ErrMetadataIntegrity", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, d := range due {
				if d.ID == sess.ID {
					t.Fatal("a forged row is in the queue")
				}
			}
		})
	}
}

// maybeDB is the test database when there is one, nil otherwise: for tests that run on both stores.
func maybeDB(t *testing.T) *sql.DB {
	t.Helper()
	if os.Getenv("TEST_DATABASE_URL") == "" {
		return nil
	}
	return testDB(t)
}
