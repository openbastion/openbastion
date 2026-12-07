package infrastructure_test

// ADR-0177: the recovery codes' HMACs — replaced whole, each consumed once even by two logins at
// the same instant, counted, erased — in memory and in PostgreSQL alike.

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
)

func recoveryStores(t *testing.T) map[string]func(*testing.T) domain.RecoveryCodeRepository {
	return map[string]func(*testing.T) domain.RecoveryCodeRepository{
		"memory":   func(*testing.T) domain.RecoveryCodeRepository { return infrastructure.NewInMemoryStore() },
		"postgres": func(t *testing.T) domain.RecoveryCodeRepository { return infrastructure.NewPostgresStore(testDB(t)) },
	}
}

func TestRecoveryCodes_ReplacedWhole_ConsumedOnce_Counted_Erased(t *testing.T) {
	for name, open := range recoveryStores(t) {
		t.Run(name, func(t *testing.T) {
			s, ctx := open(t), context.Background()
			user, other := fmt.Sprintf("user_rc_%d", time.Now().UnixNano()), fmt.Sprintf("user_rc_o_%d", time.Now().UnixNano())
			now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
			if st, err := s.RecoveryCodes(ctx, user); err != nil || st.Remaining != 0 || !st.CreatedAt.IsZero() {
				t.Fatalf("none yet: %+v %v", st, err)
			}
			if err := s.ReplaceRecoveryCodes(ctx, user, [][]byte{[]byte("a"), []byte("b"), []byte("c")}, now); err != nil {
				t.Fatal(err)
			}
			_ = s.ReplaceRecoveryCodes(ctx, other, [][]byte{[]byte("a")}, now)
			if took, err := s.ConsumeRecoveryCode(ctx, user, []byte("a"), now); err != nil || !took {
				t.Fatalf("consume a: %v %v", took, err)
			}
			if took, _ := s.ConsumeRecoveryCode(ctx, user, []byte("a"), now); took {
				t.Fatal("a consumed twice")
			}
			if took, _ := s.ConsumeRecoveryCode(ctx, user, []byte("z"), now); took {
				t.Fatal("an unknown code consumed")
			}
			if st, _ := s.RecoveryCodes(ctx, user); st.Remaining != 2 || !st.CreatedAt.Equal(now) {
				t.Fatalf("after one: %+v", st)
			}
			// Another account's code is its own: untouched.
			if st, _ := s.RecoveryCodes(ctx, other); st.Remaining != 1 {
				t.Fatalf("the other account: %+v", st)
			}
			later := now.Add(time.Hour)
			if err := s.ReplaceRecoveryCodes(ctx, user, [][]byte{[]byte("d")}, later); err != nil {
				t.Fatal(err)
			}
			for _, old := range []string{"a", "b"} {
				if took, _ := s.ConsumeRecoveryCode(ctx, user, []byte(old), later); took {
					t.Fatalf("an old code %s after a replacement", old)
				}
			}
			if st, _ := s.RecoveryCodes(ctx, user); st.Remaining != 1 || !st.CreatedAt.Equal(later) {
				t.Fatalf("after the replacement: %+v", st)
			}
			if err := s.ResetRecoveryCodes(ctx, user); err != nil {
				t.Fatal(err)
			}
			if st, _ := s.RecoveryCodes(ctx, user); st.Remaining != 0 || !st.CreatedAt.IsZero() {
				t.Fatalf("after the reset: %+v", st)
			}
		})
	}
}

// Twelve logins at the same instant with the same code: one takes it (ADR-0177 §5).
func TestRecoveryCodes_TheSameCodeAtTheSameInstantIsTakenOnce(t *testing.T) {
	for name, open := range recoveryStores(t) {
		t.Run(name, func(t *testing.T) {
			s, ctx := open(t), context.Background()
			user := fmt.Sprintf("user_rc_race_%d", time.Now().UnixNano())
			now := time.Now().UTC()
			if err := s.ReplaceRecoveryCodes(ctx, user, [][]byte{[]byte("same")}, now); err != nil {
				t.Fatal(err)
			}
			var wg sync.WaitGroup
			var mu sync.Mutex
			took := 0
			for i := 0; i < 12; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					ok, err := s.ConsumeRecoveryCode(ctx, user, []byte("same"), now)
					if err != nil {
						t.Error(err)
					}
					if ok {
						mu.Lock()
						took++
						mu.Unlock()
					}
				}()
			}
			wg.Wait()
			if took != 1 {
				t.Fatalf("taken %d times", took)
			}
		})
	}
}
