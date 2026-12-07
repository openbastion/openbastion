package infrastructure_test

// ADR-0181: the count of an identifier's failures, its window, its lock, and the lock started once
// when replicas reach the threshold together — in memory and in PostgreSQL alike.

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
)

func failureStores(t *testing.T) map[string]func(*testing.T) domain.LoginFailureRepository {
	return map[string]func(*testing.T) domain.LoginFailureRepository{
		"memory":   func(*testing.T) domain.LoginFailureRepository { return infrastructure.NewInMemoryStore() },
		"postgres": func(t *testing.T) domain.LoginFailureRepository { return infrastructure.NewPostgresStore(testDB(t)) },
	}
}

var storePolicy = domain.LockoutPolicy{Threshold: 3, Window: 15 * time.Minute, Duration: 10 * time.Minute}

func TestLoginFailures_TheThresholdLocksOnce_AWindowEnds_AClearForgets(t *testing.T) {
	for name, open := range failureStores(t) {
		t.Run(name, func(t *testing.T) {
			s, ctx := open(t), context.Background()
			mac := []byte(fmt.Sprintf("mac-%d", time.Now().UnixNano()))
			now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
			for i := 0; i < 2; i++ {
				if until, err := s.RecordFailure(ctx, mac, now, storePolicy); err != nil || !until.IsZero() {
					t.Fatalf("failure %d: %v %v", i+1, until, err)
				}
			}
			if until, _ := s.LockedUntil(ctx, mac, now); !until.IsZero() {
				t.Fatalf("locked below the threshold: %v", until)
			}
			until, err := s.RecordFailure(ctx, mac, now.Add(time.Minute), storePolicy)
			if err != nil || !until.Equal(now.Add(11*time.Minute)) {
				t.Fatalf("the third failure: %v %v", until, err)
			}
			if got, _ := s.LockedUntil(ctx, mac, now.Add(5*time.Minute)); !got.Equal(until) {
				t.Fatalf("during the lock: %v", got)
			}
			if got, _ := s.LockedUntil(ctx, mac, until); !got.IsZero() {
				t.Fatalf("at its end: %v", got)
			}
			// After the lock, the count starts again: one failure locks nothing.
			if again, _ := s.RecordFailure(ctx, mac, until.Add(time.Second), storePolicy); !again.IsZero() {
				t.Fatalf("a failure after the lock: %v", again)
			}
			// Two failures, then a window past: the count starts at one.
			other := append(mac, '2')
			_, _ = s.RecordFailure(ctx, other, now, storePolicy)
			_, _ = s.RecordFailure(ctx, other, now, storePolicy)
			if u, _ := s.RecordFailure(ctx, other, now.Add(15*time.Minute), storePolicy); !u.IsZero() {
				t.Fatalf("a past window counted: %v", u)
			}
			if cleared, err := s.ClearFailures(ctx, mac); err != nil || !cleared {
				t.Fatalf("clear: %v %v", cleared, err)
			}
			if cleared, _ := s.ClearFailures(ctx, mac); cleared {
				t.Fatal("cleared twice")
			}
		})
	}
}

func TestLoginFailures_ReplicasAtTheThresholdTogetherStartOneLock(t *testing.T) {
	for name, open := range failureStores(t) {
		t.Run(name, func(t *testing.T) {
			s, ctx := open(t), context.Background()
			mac := []byte(fmt.Sprintf("race-%d", time.Now().UnixNano()))
			now := time.Now().UTC()
			p := domain.LockoutPolicy{Threshold: 3, Window: time.Hour, Duration: time.Hour}
			var wg sync.WaitGroup
			var mu sync.Mutex
			started, failed := 0, 0
			for i := 0; i < 12; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					until, err := s.RecordFailure(ctx, mac, now, p)
					mu.Lock()
					defer mu.Unlock()
					if err != nil {
						failed++
					} else if !until.IsZero() {
						started++
					}
				}()
			}
			wg.Wait()
			// Twelve failures at once: the first three start the lock; the count starts again at
			// zero under it, so the next nine reach the threshold again — but a lock in force is not
			// started twice.
			if failed != 0 || started != 1 {
				t.Fatalf("locks started %d, errors %d", started, failed)
			}
		})
	}
}

func TestLoginFailures_APurgeRemovesThePastWindowsOnly(t *testing.T) {
	for name, open := range failureStores(t) {
		t.Run(name, func(t *testing.T) {
			s, ctx := open(t), context.Background()
			stamp := time.Now().UnixNano()
			old, locked, recent := []byte(fmt.Sprintf("old-%d", stamp)), []byte(fmt.Sprintf("locked-%d", stamp)), []byte(fmt.Sprintf("recent-%d", stamp))
			now := time.Now().UTC().Truncate(time.Second)
			_, _ = s.RecordFailure(ctx, old, now.Add(-time.Hour), storePolicy)
			// Locked 20 minutes ago for an hour: its window is past, its lock is not — it stays.
			long := domain.LockoutPolicy{Threshold: 3, Window: 15 * time.Minute, Duration: time.Hour}
			for i := 0; i < 3; i++ {
				_, _ = s.RecordFailure(ctx, locked, now.Add(-20*time.Minute), long)
			}
			_, _ = s.RecordFailure(ctx, recent, now.Add(-time.Minute), storePolicy)
			if _, err := s.PurgeFailures(ctx, now, storePolicy.Window); err != nil {
				t.Fatal(err)
			}
			if until, _ := s.LockedUntil(ctx, locked, now); until.IsZero() {
				t.Fatal("a lock in force was purged")
			}
			if cleared, _ := s.ClearFailures(ctx, old); cleared {
				t.Fatal("a past window was kept")
			}
			if cleared, _ := s.ClearFailures(ctx, recent); !cleared {
				t.Fatal("a window in progress was purged")
			}
		})
	}
}
