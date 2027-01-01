package application_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/infrastructure"
)

// fakeDatabase is a target: the roles it has, and their passwords.
type fakeDatabase struct {
	fakeCreators
	mu        sync.Mutex
	roles     map[string]string
	profiles  []string
	target    application.CreatorTarget // where the last one was made
	createErr error                     // answered to a creation
	lost      bool                      // the role is made all the same
	removeErr error                     // answered to a removal, which does nothing
	creating  func()                    // called once the role is made, before it is said
}

func (d *fakeDatabase) CreateAccount(_ context.Context, target application.CreatorTarget, _ []byte, a application.NewSessionAccount) error {
	d.mu.Lock()
	d.target = target
	if d.createErr == nil || d.lost {
		d.roles[a.Role] = string(a.Password)
	}
	d.mu.Unlock()
	if d.creating != nil {
		d.creating()
	}
	return d.createErr
}

func (d *fakeDatabase) RemoveAccount(_ context.Context, target application.CreatorTarget, _ []byte, role string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.profiles = append(d.profiles, target.Profile)
	if d.removeErr != nil {
		return d.removeErr
	}
	delete(d.roles, role)
	return nil
}

func (d *fakeDatabase) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.roles)
}

type sessionsRig struct {
	t     *testing.T
	svc   *application.VaultService
	store *infrastructure.InMemoryStore
	audit *fakeAudit
	db    *fakeDatabase
	id    string
}

func sessionsVault(t *testing.T) *sessionsRig {
	t.Helper()
	svc, store, _, audit := pinnedService(t)
	db := &fakeDatabase{roles: map[string]string{}}
	svc.WithPerSessionAccounts(db, store)
	id := onboardDatabase(t, svc, func(*application.OnboardInput) {})
	if err := svc.SetDatabasePerSession(context.Background(), "ann", adminRoles, id, "app_ro"); err != nil {
		t.Fatal(err)
	}
	return &sessionsRig{t, svc, store, audit, db, id}
}

func (r *sessionsRig) scope(session string) string {
	r.t.Helper()
	token, _, err := r.svc.AuthorizeSessionScope(context.Background(), application.ScopeRequest{SessionID: session, AccountID: r.id, ProxyServiceID: "database-proxy",
		TTL: time.Minute, OperatorID: "alice", SessionEndsAt: time.Now().Add(time.Hour)})
	if err != nil {
		r.t.Fatal(err)
	}
	return token
}

func (r *sessionsRig) fetch(session string) (application.Delivered, error) {
	r.t.Helper()
	return r.svc.FetchCredential(context.Background(), r.scope(session), "database-proxy", "")
}

func (r *sessionsRig) kept() int {
	r.t.Helper()
	n, err := r.svc.PendingSessionAccounts(context.Background())
	if err != nil {
		r.t.Fatal(err)
	}
	return n
}

// actions are the audit events of session accounts: who, what, how it went.
func (r *sessionsRig) actions() (out []string) {
	for _, e := range r.audit.events {
		if f := strings.Split(e, "|"); strings.HasPrefix(f[1], "vault.database_account_") {
			out = append(out, strings.Join([]string{f[0], strings.TrimPrefix(f[1], "vault.database_account_"), f[3]}, " "))
		}
	}
	return out
}

// ADR-0240 §8 to §13: written and audited before it exists, one for each opening, gone with its session.
func TestSessionAccounts_FromTheOpeningToTheEnd(t *testing.T) {
	r := sessionsVault(t)
	ctx := context.Background()
	r.db.creating = func() {
		if r.kept() == 0 || len(r.actions()) == 0 {
			t.Error("made before it was written down and audited")
		}
	}
	first, err := r.fetch("s1")
	if err != nil {
		t.Fatal(err)
	}
	second, err := r.fetch("s1")
	if err != nil {
		t.Fatal(err)
	}
	other, err := r.fetch("s2")
	if err != nil {
		t.Fatal(err)
	}
	if !domain.IsSessionRole(first.TargetUser) || first.TargetUser == second.TargetUser || string(first.Material) == string(other.Material) || len(first.Material) < 32 ||
		first.DatabaseName != "Sales 2026" || first.DatabaseMode == "" || first.TLSCertificateSHA256 != databasePin || first.TargetDomain != "db.internal" {
		t.Fatalf("delivered %+v then %+v", first, second)
	}
	if string(first.Material) != r.db.roles[first.TargetUser] {
		t.Error("the password delivered is not the one of the role")
	}
	waiting := r.scope("s1")
	if err := r.svc.EndDatabaseSession(ctx, "s1"); err != nil {
		t.Fatal(err)
	}
	if _, left := r.db.roles[other.TargetUser]; !left || r.db.count() != 1 || r.kept() != 1 {
		t.Errorf("after the end of s1: %d roles, %d written down", r.db.count(), r.kept())
	}
	if _, err := r.svc.FetchCredential(ctx, waiting, "database-proxy", ""); !errors.Is(err, domain.ErrSessionEnded) || r.db.count() != 1 {
		t.Errorf("a scope of a session that is over: %v", err)
	}
	want := []string{"alice requested true", "alice created true", "alice requested true", "alice created true", "alice requested true", "alice created true", " removed true", " removed true"}
	if got := r.actions(); !slices.Equal(got, want) {
		t.Errorf("audited %q", got)
	}
	last := r.audit.details[len(r.audit.details)-1]
	if last["session"] != "s1" || !domain.IsSessionRole(last["role"]) || len(last) != 2 {
		t.Errorf("the removal says %v", last)
	}
	for _, d := range r.audit.details {
		if strings.Contains(fmt.Sprint(d), string(first.Material)) {
			t.Error("the password is in the audit")
		}
	}
	// A disabled account opens nothing, and what it made goes all the same, to the profile of that day.
	if err := r.svc.SetDatabasePerSession(ctx, "ann", adminRoles, r.id, "app_rw"); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.DisableAccount(ctx, "ann", adminRoles, r.id); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.EndDatabaseSession(ctx, "s2"); err != nil || r.db.count() != 0 || r.kept() != 0 || r.db.profiles[2] != "app_ro" {
		t.Errorf("%v, %d roles, %d written down, profiles %v", err, r.db.count(), r.kept(), r.db.profiles)
	}
}

func TestSessionAccounts_WhatFails(t *testing.T) {
	ctx := context.Background()
	t.Run("no audit, no account", func(t *testing.T) {
		r := sessionsVault(t)
		token := r.scope("s1")
		r.audit.down = true
		if _, err := r.svc.FetchCredential(ctx, token, "database-proxy", ""); !errors.Is(err, application.ErrAuditUnavailable) || r.db.count() != 0 || r.kept() != 0 {
			t.Errorf("%v, %d roles, %d written down", err, r.db.count(), r.kept())
		}
	})
	t.Run("nothing was created", func(t *testing.T) {
		r := sessionsVault(t)
		r.db.createErr = &application.CreatorRefused{Reason: "creator_other_roles", Roles: []string{"ob_x"}}
		if _, err := r.fetch("s1"); !errors.Is(err, application.ErrSessionAccount) || r.kept() != 0 {
			t.Errorf("%v, %d written down", err, r.kept())
		}
		if d := r.audit.details[len(r.audit.details)-1]; d["reason"] != "creator_other_roles" || d["unknown_role"] != "ob_x" {
			t.Errorf("audited %v", d)
		}
		r.db.createErr = fmt.Errorf("%w: dial", application.ErrNotCreated)
		if _, err := r.fetch("s1"); err == nil || r.kept() != 0 {
			t.Errorf("%v, %d written down", err, r.kept())
		}
	})
	t.Run("nobody knows whether it was", func(t *testing.T) {
		r := sessionsVault(t)
		r.db.createErr, r.db.lost = errors.New("connection reset"), true
		if _, err := r.fetch("s1"); !errors.Is(err, application.ErrSessionAccount) || r.db.count() != 1 || r.kept() != 1 {
			t.Fatalf("%v, %d roles, %d written down", err, r.db.count(), r.kept())
		}
		if removed, failed, err := r.svc.RemoveDueSessionAccounts(ctx); removed != 1 || failed != 0 || err != nil || r.db.count() != 0 {
			t.Errorf("%d removed, %d failed, %v", removed, failed, err)
		}
	})
	t.Run("the session ends while its account is made", func(t *testing.T) {
		r := sessionsVault(t)
		r.db.creating = func() {
			r.db.creating = nil
			if err := r.svc.EndDatabaseSession(ctx, "s1"); err != nil {
				t.Error(err)
			}
		}
		if _, err := r.fetch("s1"); !errors.Is(err, domain.ErrSessionEnded) {
			t.Fatalf("delivered to a session that is over: %v", err)
		}
		if _, _, err := r.svc.RemoveDueSessionAccounts(ctx); err != nil || r.db.count() != 0 || r.kept() != 0 {
			t.Errorf("%v, %d roles, %d written down", err, r.db.count(), r.kept())
		}
	})
	t.Run("the proxy left while its account was made", func(t *testing.T) {
		r := sessionsVault(t)
		token := r.scope("s1")
		asked, leave := context.WithCancel(ctx)
		r.db.creating = leave
		if _, err := r.svc.FetchCredential(asked, token, "database-proxy", ""); err == nil {
			t.Fatal("delivered to nobody")
		}
		if _, _, err := r.svc.RemoveDueSessionAccounts(ctx); err != nil || r.db.count() != 0 {
			t.Errorf("%v, %d roles", err, r.db.count())
		}
	})
	t.Run("a removal does not wait for the audit", func(t *testing.T) {
		r := sessionsVault(t)
		if _, err := r.fetch("s1"); err != nil {
			t.Fatal(err)
		}
		r.audit.down = true
		if err := r.svc.EndDatabaseSession(ctx, "s1"); err != nil || r.db.count() != 0 || r.kept() != 1 {
			t.Fatalf("%v, %d roles, %d written down", err, r.db.count(), r.kept())
		}
		r.audit.down = false
		if got := r.actions(); got[len(got)-1] == " removed true" {
			t.Fatal("audited while the audit was down")
		}
	})
}

// ADR-0240 §13 and §16: never said removed when it is not, told after a while, and no more are made.
func TestSessionAccounts_ARemovalThatLasts(t *testing.T) {
	r := sessionsVault(t)
	ctx := context.Background()
	for i := range domain.MaxPendingRemovals {
		if _, err := r.fetch(fmt.Sprint("s", i)); err != nil {
			t.Fatal(err)
		}
	}
	r.db.removeErr = &application.RemovalFailed{Reason: application.RemovalObjectsElsewhere, Err: errors.New("canary-text-of-the-target")}
	end := func(session string) {
		t.Helper()
		if err := r.svc.EndDatabaseSession(ctx, session); err != nil {
			t.Fatalf("the end is written down, whatever the target says: %v", err)
		}
	}
	for i := range domain.MaxPendingRemovals - 1 {
		end(fmt.Sprint("s", i))
	}
	if _, err := r.fetch("one-more"); err != nil {
		t.Fatalf("with %d removals pending: %v", domain.MaxPendingRemovals-1, err)
	}
	if got := r.actions(); slices.ContainsFunc(got, func(a string) bool { return strings.Contains(a, "removed") || strings.Contains(a, "stuck") }) {
		t.Errorf("audited %q", got)
	}
	now := time.Now().Add(application.RemovalAlertAfter + time.Second)
	r.svc.WithClock(func() time.Time { return now })
	end(fmt.Sprint("s", domain.MaxPendingRemovals-1))
	stuck := func() int {
		return len(slices.DeleteFunc(r.actions(), func(a string) bool { return a != " stuck false" }))
	}
	if stuck() != 1 {
		t.Errorf("the administrators were told %d times", stuck())
	}
	if d := r.audit.details[len(r.audit.details)-1]; d["reason"] != "objects_elsewhere" || strings.Contains(fmt.Sprint(d), "canary") {
		t.Errorf("told %v", d)
	}
	r.svc.WithClock(time.Now)
	if _, err := r.fetch("too-many"); !errors.Is(err, domain.ErrTooManyRemovals) || r.db.count() != domain.MaxPendingRemovals+1 {
		t.Errorf("with %d removals pending: %v, %d roles", domain.MaxPendingRemovals, err, r.db.count())
	}
}
