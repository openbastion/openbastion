package infrastructure_test

// ADR-0193 §7 against both stores: the alert of a late review is claimed once — whichever replica,
// however many at once — stays "to be written" until it is marked, and, against a real
// PostgreSQL, a row that does not verify is claimed with nothing to write: a forged debt raises no
// alert and never comes back. The PostgreSQL half is skipped without TEST_DATABASE_URL.

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

// endedBreakGlass is a granted break-glass terminated at end, owing its review.
func endedBreakGlass(t *testing.T, store domain.SessionRepository, end time.Time) *domain.Session {
	t.Helper()
	sess := grantedBreakGlass(t, store, end)
	over := *sess
	over.Status, over.TerminatedAt = domain.StatusTerminated, &end
	if ok, err := store.SaveIfStatus(context.Background(), &over, domain.StatusActive); err != nil || !ok {
		t.Fatalf("termination: %v %v", ok, err)
	}
	got, err := store.Get(context.Background(), sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func onlyMine(mine map[string]bool, sessions []*domain.Session) []string {
	var out []string
	for _, s := range sessions {
		if mine[s.ID] {
			out = append(out, s.ID)
		}
	}
	return out
}

func idsIn(mine map[string]bool, ids []string) []string {
	var out []string
	for _, id := range ids {
		if mine[id] {
			out = append(out, id)
		}
	}
	return out
}

func TestReviewOverdueStore_ClaimedOnce_OldestEndFirst_ToBeWrittenUntilMarked(t *testing.T) {
	for name, store := range reviewStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			// The PostgreSQL table is shared: a time of this test's own, far in the future.
			base := time.Now().UTC().Truncate(time.Microsecond).Add(24 * time.Hour * 365 * 60)
			due := base.Add(-72 * time.Hour)
			older := endedBreakGlass(t, store, due.Add(-2*time.Hour))
			old := endedBreakGlass(t, store, due.Add(-time.Hour))
			recent := endedBreakGlass(t, store, due.Add(time.Hour))
			running := grantedBreakGlass(t, store, due.Add(-3*time.Hour)) // past its end, not yet expired
			reviewed := endedBreakGlass(t, store, due.Add(-4*time.Hour))
			at := base
			reviewed.ReviewedBy, reviewed.ReviewedAt, reviewed.ReviewOutcome = "carol", &at, domain.ReviewJustified
			if ok, err := store.SaveReviewIfDue(ctx, reviewed); err != nil || !ok {
				t.Fatalf("review: %v %v", ok, err)
			}
			mine := map[string]bool{older.ID: true, old.ID: true, recent.ID: true, running.ID: true, reviewed.ID: true}

			claimed, err := store.ClaimReviewsOverdue(ctx, due, base, 100000)
			if err != nil {
				t.Fatal(err)
			}
			if got := onlyMine(mine, claimed); len(got) != 2 || got[0] != older.ID || got[1] != old.ID {
				t.Fatalf("claimed %v, want [%s %s]", got, older.ID, old.ID)
			}
			again, err := store.ClaimReviewsOverdue(ctx, due, base, 100000)
			if err != nil || len(onlyMine(mine, again)) != 0 {
				t.Fatalf("claimed twice: %v %v", onlyMine(mine, again), err)
			}

			// To be written once the grace is past, oldest claim first; marked, no longer.
			if ids, err := store.ReviewOverduesToAudit(ctx, base, 100000); err != nil || len(idsIn(mine, ids)) != 0 {
				t.Fatalf("claimed at %v and already left to others: %v %v", base, idsIn(mine, ids), err)
			}
			ids, err := store.ReviewOverduesToAudit(ctx, base.Add(time.Second), 100000)
			if got := idsIn(mine, ids); err != nil || len(got) != 2 || got[0] != older.ID || got[1] != old.ID {
				t.Fatalf("to be written: %v %v", got, err)
			}
			if err := store.MarkReviewOverdueAudited(ctx, older.ID); err != nil {
				t.Fatal(err)
			}
			ids, _ = store.ReviewOverduesToAudit(ctx, base.Add(time.Second), 100000)
			if got := idsIn(mine, ids); len(got) != 1 || got[0] != old.ID {
				t.Fatalf("after marking %s: %v", older.ID, got)
			}

			// The bookkeeping writes nothing under the MAC: the session reads as before.
			if got, err := store.Get(ctx, old.ID); err != nil || !got.ReviewDue() {
				t.Fatalf("the claim touched the session: %+v %v", got, err)
			}
		})
	}
}

func TestReviewOverdueStore_ConcurrentClaims_ExactlyOneWins(t *testing.T) {
	for name, store := range reviewStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			base := time.Now().UTC().Truncate(time.Microsecond).Add(24 * time.Hour * 365 * 70)
			sess := endedBreakGlass(t, store, base.Add(-100*time.Hour))
			var wg sync.WaitGroup
			var mu sync.Mutex
			won := 0
			for i := 0; i < 8; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					claimed, err := store.ClaimReviewsOverdue(ctx, base.Add(-72*time.Hour), base, 100000)
					if err != nil {
						t.Error(err)
						return
					}
					mu.Lock()
					won += len(onlyMine(map[string]bool{sess.ID: true}, claimed))
					mu.Unlock()
				}()
			}
			wg.Wait()
			if won != 1 {
				t.Fatalf("the alert of %s was claimed %d times, want once", sess.ID, won)
			}
		})
	}
}

// A row that does not verify is claimed with nothing to write: it raises no alert, is not left to
// be written, and never comes back at the head of the queue.
func TestReviewOverdueStore_PostgresAForgedRowRaisesNoAlert_AndNeverComesBack(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db, testMetadataKey)
	ctx := context.Background()
	base := time.Now().UTC().Truncate(time.Microsecond).Add(24 * time.Hour * 365 * 80)
	due := base.Add(-72 * time.Hour)

	touched := endedBreakGlass(t, store, due.Add(-time.Hour))
	forgedDebt := endedBreakGlass(t, store, due.Add(-2*time.Hour))
	honest := endedBreakGlass(t, store, due.Add(-3*time.Hour))
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM sessions WHERE id = ANY($1)`, "{"+touched.ID+","+forgedDebt.ID+","+honest.ID+"}")
	})
	// A due row whose reviewer was written in SQL; a row whose debt was dropped and written back
	// with another value of a signed field — both still match the queue's predicate, neither verifies.
	if _, err := db.ExecContext(ctx, `UPDATE sessions SET reviewed_by = 'mallory' WHERE id = $1`, touched.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE sessions SET requested_by = 'someone-else' WHERE id = $1`, forgedDebt.ID); err != nil {
		t.Fatal(err)
	}
	mine := map[string]bool{touched.ID: true, forgedDebt.ID: true, honest.ID: true}
	claimed, err := store.ClaimReviewsOverdue(ctx, due, base, 100000)
	if err != nil {
		t.Fatal(err)
	}
	if got := onlyMine(mine, claimed); len(got) != 1 || got[0] != honest.ID {
		t.Fatalf("claimed %v, want [%s] alone", got, honest.ID)
	}
	ids, err := store.ReviewOverduesToAudit(ctx, base.Add(time.Second), 100000)
	if got := idsIn(mine, ids); err != nil || len(got) != 1 || got[0] != honest.ID {
		t.Fatalf("to be written: %v %v, want [%s]", got, err, honest.ID)
	}
	if again, err := store.ClaimReviewsOverdue(ctx, due, base, 100000); err != nil || len(onlyMine(mine, again)) != 0 {
		t.Fatalf("a forged row comes back: %v %v", onlyMine(mine, again), err)
	}
}

// Claimed one at a time, a forged row at the head of the queue does not stand there for ever:
// the honest row behind it is reached.
func TestReviewOverdueStore_PostgresAForgedRowAtTheHeadDoesNotStarveTheQueue(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db, testMetadataKey)
	ctx := context.Background()
	base := time.Now().UTC().Truncate(time.Microsecond).Add(24 * time.Hour * 365 * 90)
	due := base.Add(-72 * time.Hour)
	forged := endedBreakGlass(t, store, due.Add(-2*time.Hour)) // ends first: the head of what this test adds
	honest := endedBreakGlass(t, store, due.Add(-time.Hour))
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM sessions WHERE id = ANY($1)`, "{"+forged.ID+","+honest.ID+"}")
	})
	if _, err := db.ExecContext(ctx, `UPDATE sessions SET reviewed_by = 'mallory' WHERE id = $1`, forged.ID); err != nil {
		t.Fatal(err)
	}
	// The table is shared: every candidate before ours is claimed on the way, one per call.
	var candidates int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sessions WHERE breakglass_review_owed AND reviewed_at IS NULL
		AND break_glass AND NOT legacy_unverified AND breakglass_review_overdue_at IS NULL`).Scan(&candidates); err != nil {
		t.Fatal(err)
	}
	for i := 0; i <= candidates; i++ {
		claimed, err := store.ClaimReviewsOverdue(ctx, due, base, 1)
		if err != nil {
			t.Fatal(err)
		}
		if got := onlyMine(map[string]bool{forged.ID: true, honest.ID: true}, claimed); len(got) == 1 {
			if got[0] != honest.ID {
				t.Fatalf("the forged row %s was claimed as an alert", got[0])
			}
			return
		}
	}
	t.Fatalf("after %d claims of one row, the honest row behind a forged one is still not reached", candidates+1)
}
