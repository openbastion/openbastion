package infrastructure_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/infrastructure"
)

type sessionStore interface {
	domain.SessionAccountRepository
	domain.ScopeRepository
	Create(context.Context, *domain.PrivilegedAccount) error
}

var roleNumber atomic.Int64

func newRole() string { return fmt.Sprintf("ob_%016x%016x", time.Now().UnixNano(), roleNumber.Add(1)) }

// ADR-0240 §8, §13, §16: both stores keep the same promises.
func TestSessionAccountStores(t *testing.T) {
	t.Run("memory", func(t *testing.T) { sessionAccountStore(t, infrastructure.NewInMemoryStore(), nil) })
	t.Run("postgres", func(t *testing.T) {
		db := testDB(t)
		sessionAccountStore(t, infrastructure.NewPostgresStore(db), db)
	})
}

func sessionAccountStore(t *testing.T, store sessionStore, db *sql.DB) {
	ctx := context.Background()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	account := uniqueID("acc")
	check(store.Create(ctx, &domain.PrivilegedAccount{ID: account, Name: account, Username: "maker", TargetHost: "db:5432", Protocol: "postgresql", DatabaseName: "sales", RotationPolicy: domain.RotationManual}))
	scope := func(session string) string {
		t.Helper()
		token := uniqueID("scope")
		check(store.Save(ctx, &domain.ScopeGrant{Token: token, SessionID: session, PrivilegedAccountID: account, ProxyServiceID: "database-proxy", ExpiresAt: time.Now().Add(time.Hour),
			OperatorID: "alice", SessionEndsAt: time.Now().Add(time.Hour)}))
		return token
	}
	reserve := func(token, session string, ends time.Time) (string, error) {
		role := newRole()
		return role, store.ReserveSessionAccount(ctx, token, &domain.SessionAccount{Role: role, AccountID: account, SessionID: session, OperatorID: "alice", Profile: "app", EndsAt: ends})
	}
	due := func(role string) bool {
		t.Helper()
		roles, err := store.DueSessionAccounts(ctx, 10000)
		check(err)
		return slices.Contains(roles, role)
	}
	// To the microsecond, which PostgreSQL keeps: it would round the rest, up or down.
	later, past := time.Now().Add(time.Hour).Truncate(time.Microsecond), time.Now().Add(-time.Second)

	one := uniqueID("s")
	token := scope(one)
	role, err := reserve(token, one, later)
	check(err)
	if g, err := store.ConsumeIfValid(ctx, token, "database-proxy"); err != nil || g.OperatorID != "alice" || g.SessionEndsAt.IsZero() {
		t.Errorf("the scope says %+v, %v", g, err)
	}
	if due(role) {
		t.Error("one being created is due for removal")
	}
	if a, err := store.ClaimSessionAccount(ctx, role); a != nil || err != nil {
		t.Errorf("one being created was taken: %+v, %v", a, err)
	}
	if ok, err := store.ActivateSessionAccount(ctx, role); !ok || err != nil {
		t.Fatalf("%v, %v", ok, err)
	}
	if unknown, err := store.UnknownSessionRoles(ctx, []string{role, "ob_other"}); err != nil || !slices.Equal(unknown, []string{"ob_other"}) {
		t.Errorf("unknown %v, %v", unknown, err)
	}

	// The end: what is active goes now, what is being created is refused to whoever creates it.
	creating, err := reserve(scope(one), one, later)
	check(err)
	open := scope(one)
	roles, err := store.EndSession(ctx, one)
	check(err)
	if !slices.Equal(roles, []string{role}) || !due(role) || due(creating) {
		t.Errorf("the end of the session gives %v", roles)
	}
	if ok, err := store.ActivateSessionAccount(ctx, creating); ok || err != nil {
		t.Errorf("activated after the end: %v", err)
	}
	if _, err := reserve(open, one, later); !errors.Is(err, domain.ErrSessionEnded) {
		t.Errorf("reserved after the end: %v", err)
	}
	check(store.RemoveSessionAccountNow(ctx, creating))
	if !due(creating) {
		t.Error("not due once whoever created it gave it back")
	}
	check(store.ForgetSessionAccount(ctx, creating))

	// One of those that ask takes it, once.
	var taken atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a, err := store.ClaimSessionAccount(ctx, role)
			if err != nil {
				t.Error(err)
			}
			if a != nil {
				taken.Add(1)
				if a.State != domain.SessionAccountRemoving || a.Attempts != 1 || a.RemovingSince == nil || a.Profile != "app" || a.SessionID != one || a.AccountID != account || a.AlertedAt != nil {
					t.Errorf("taken %+v", a)
				}
			}
		}()
	}
	wg.Wait()
	if taken.Load() != 1 {
		t.Errorf("taken %d times", taken.Load())
	}
	// What is listed: those that could not be removed first, then by the end of their session, and no
	// account of another creator; the total beside, whatever the limit.
	if stuck, err := store.StuckSessionAccounts(ctx, []string{account}); err != nil || len(stuck) != 0 {
		t.Errorf("stuck before any failure: %v, %v", stuck, err)
	}
	check(store.RemovalFailed(ctx, role, "unreachable", 0, true))
	stranger := uniqueID("acc")
	check(store.Create(ctx, &domain.PrivilegedAccount{ID: stranger, Name: stranger, Username: "other", TargetHost: "db:5432", Protocol: "postgresql", DatabaseName: "sales", RotationPolicy: domain.RotationManual}))
	listed := uniqueID("s")
	soon, err := reserve(scope(listed), listed, later.Add(-time.Minute))
	check(err)
	last, err := reserve(scope(listed), listed, later.Add(time.Minute))
	check(err)
	apart := newRole()
	check(store.ReserveSessionAccount(ctx, scope(listed), &domain.SessionAccount{Role: apart, AccountID: stranger, SessionID: listed, OperatorID: "bob", Profile: "app", EndsAt: later}))
	made, total, err := store.ListSessionAccounts(ctx, account, 100)
	if err != nil || total != 3 || len(made) != 3 || made[0].Role != role || made[1].Role != soon || made[2].Role != last {
		t.Fatalf("listed %v of %d, %v", made, total, err)
	}
	if a := made[0]; a.LastError != "unreachable" || a.Attempts != 1 || a.RemovingSince == nil || a.OperatorID != "alice" || a.SessionID != one || a.State != domain.SessionAccountRemoving {
		t.Errorf("the first says %+v", a)
	}
	if a := made[1]; a.State != domain.SessionAccountCreating || a.RemovingSince != nil || !a.EndsAt.Equal(later.Add(-time.Minute)) {
		t.Errorf("the second says %+v", a)
	}
	if made, total, err := store.ListSessionAccounts(ctx, account, 1); err != nil || total != 3 || len(made) != 1 || made[0].Role != role {
		t.Errorf("one asked for: %v of %d, %v", made, total, err)
	}
	if stuck, err := store.StuckSessionAccounts(ctx, []string{account, stranger}); err != nil || len(stuck) != 1 || stuck[account] != 1 {
		t.Errorf("stuck %v, %v", stuck, err)
	}
	if stuck, err := store.StuckSessionAccounts(ctx, []string{stranger}); err != nil || len(stuck) != 0 {
		t.Errorf("stuck of another: %v, %v", stuck, err)
	}
	for _, r := range []string{soon, last, apart} {
		check(store.ForgetSessionAccount(ctx, r))
	}
	a, err := store.ClaimSessionAccount(ctx, role)
	if err != nil || a == nil || a.Attempts != 2 || a.LastError != "unreachable" || a.AlertedAt == nil {
		t.Fatalf("the second time: %+v, %v", a, err)
	}
	check(store.MarkSessionAccountRemoved(ctx, role, 0))
	check(store.RemoveSessionAccountNow(ctx, role))
	if a, err := store.ClaimSessionAccount(ctx, role); err != nil || a == nil || a.State != domain.SessionAccountRemoved {
		t.Errorf("once removed: %+v, %v", a, err)
	}
	check(store.ForgetSessionAccount(ctx, role))
	if unknown, err := store.UnknownSessionRoles(ctx, []string{role}); err != nil || len(unknown) != 1 {
		t.Errorf("still kept: %v", err)
	}

	// Each connection has its own, up to a bound that holds however many are asked for at once.
	crowd := uniqueID("s")
	answers := make(chan error, domain.MaxAccountsPerSession+10)
	for range cap(answers) {
		token := scope(crowd)
		go func() { _, err := reserve(token, crowd, later); answers <- err }()
	}
	refused := 0
	for range cap(answers) {
		if err := <-answers; errors.Is(err, domain.ErrTooManySessionAccounts) {
			refused++
		} else {
			check(err)
		}
	}
	if refused != 10 {
		t.Errorf("%d of %d refused", refused, cap(answers))
	}

	// Nobody told the end: its time is enough.
	two := uniqueID("s")
	silent, err := reserve(scope(two), two, past)
	check(err)
	if _, err := store.ActivateSessionAccount(ctx, silent); err != nil || !due(silent) {
		t.Errorf("past its end, not due: %v", err)
	}
	for i := range domain.MaxPendingRemovals {
		stuck, err := reserve(scope(two), two, past)
		if err != nil {
			t.Fatalf("with %d removals that failed: %v", i, err)
		}
		_, err = store.ActivateSessionAccount(ctx, stuck)
		check(err)
		_, err = store.ClaimSessionAccount(ctx, stuck)
		check(err)
		check(store.RemovalFailed(ctx, stuck, "refused", time.Hour, false))
	}
	if _, err := reserve(scope(two), two, later); !errors.Is(err, domain.ErrTooManyRemovals) {
		t.Errorf("with %d removals that failed: %v", domain.MaxPendingRemovals, err)
	}
	if n, err := store.CountSessionAccounts(ctx); err != nil || n < domain.MaxPendingRemovals+1 {
		t.Errorf("%d kept, %v", n, err)
	}
	if db == nil {
		return
	}
	// A creation nobody finished is due when its lease ends; and nothing drops the creator of a role.
	three := uniqueID("s")
	if _, err := db.Exec(`UPDATE vault_session_accounts SET last_error = '' WHERE account_id = $1`, account); err != nil {
		t.Fatal(err)
	}
	abandoned, err := reserve(scope(three), three, later)
	check(err)
	var lease float64
	if err := db.QueryRow(`SELECT extract(epoch FROM next_attempt_at - now()) FROM vault_session_accounts WHERE role = $1`, abandoned).Scan(&lease); err != nil || lease < 100 || lease > 121 {
		t.Errorf("a lease of %v s, %v", lease, err)
	}
	if _, err := db.Exec(`DELETE FROM privileged_accounts WHERE id = $1`, account); err == nil || !strings.Contains(err.Error(), "vault_session_accounts") {
		t.Errorf("the creator of a role was deleted: %v", err)
	}
	if _, err := db.Exec(`DELETE FROM vault_session_accounts WHERE account_id = $1`, account); err != nil {
		t.Fatal(err)
	}
}
