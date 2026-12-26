package application_test

// ADR-0229: a disabled account gets no token at any door nor at any step, a token it had is refused at
// the next request, and what an administrator does to an account is in the audit — before it when it
// gives an access, owed when it takes one away.

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/refusalbudget"
	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
)

const leaving = "left the company"

// administered is w with the administration on and a detailed audit.
func administered(w *mfaWorld) (*mfaWorld, *detailedAudit) {
	a := &detailedAudit{}
	w.svc.WithAudit(a, refusalbudget.New(100, 100)).WithUserAdministration(w.store)
	return w, a
}

func (a *detailedAudit) find(action string) (out []detailedEvent) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, e := range a.detailed {
		if e.action == action {
			out = append(out, e)
		}
	}
	return out
}

// refusedAsDisabled: nothing was issued since, and the last refusal says why.
func refusedAsDisabled(t *testing.T, a *detailedAudit, action string) {
	t.Helper()
	all := a.find(action)
	if len(all) == 0 || all[len(all)-1].details["reason"] != "account_disabled" {
		t.Errorf("the audit does not say why the login was refused: %+v", all)
	}
	for _, e := range a.detailed {
		if strings.HasPrefix(e.action, "auth.login") && e.action != "auth.login_refused" {
			t.Errorf("a login written for a disabled account: %+v", e)
		}
	}
}

func (w *mfaWorld) disable(t *testing.T, username string) {
	t.Helper()
	if err := w.svc.DisableUser(context.Background(), "admin-cli", username, leaving); err != nil {
		t.Fatalf("disable %s: %v", username, err)
	}
}

func TestDisabled_ALocalPasswordIsAnsweredAndCountedAsAWrongOne(t *testing.T) {
	for _, name := range []string{"dba", "root"} { // without and with a second factor to give
		w, a := administered(mfaService(t))
		w.svc.WithLockout(w.store, []byte("test lockout key"), testLockout)
		w.disable(t, name)
		for i := 0; i < testLockout.Threshold; i++ {
			if token, _, err := w.svc.Login(context.Background(), name, name+"-pass"); token != "" || !errors.Is(err, application.ErrInvalidCredentials) {
				t.Fatalf("%s: %q %v, want the answer to a wrong password", name, token, err)
			}
		}
		refusedAsDisabled(t, a, "auth.login_refused")
		if _, _, err := w.svc.Login(context.Background(), name, name+"-pass"); !isLocked(err) {
			t.Fatalf("%s: %v — a refusal not counted tells a right password from a wrong one", name, err)
		}
	}
}

func TestDisabled_ADirectoryAccountIsRefusedWhateverItsDirectorySays(t *testing.T) {
	svc, d, store, _ := ldapService(t)
	ctx := context.Background()
	a := &detailedAudit{}
	svc.WithAudit(a, nil).WithUserAdministration(store)
	if _, _, err := svc.LoginLDAP(ctx, "", "alice", d.password); err != nil {
		t.Fatal(err)
	}
	if err := svc.DisableUser(ctx, "admin-cli", "ldap:"+d.id.ID, leaving); err != nil {
		t.Fatal(err)
	}
	a.detailed = nil
	d.id.Groups = append(d.id.Groups, adminsDN)
	if token, _, err := svc.LoginLDAP(ctx, "", "alice", d.password); token != "" || !errors.Is(err, application.ErrDirectoryRejected) {
		t.Fatalf("%q %v", token, err)
	}
	refusedAsDisabled(t, a, "auth.login_refused")
	if u, _ := store.GetByUsername(ctx, "ldap:"+d.id.ID); u.DisabledAt == nil || slices.Contains(u.Roles, "platform-admin") {
		t.Fatalf("the refused login changed the account: %+v", u)
	}
}

func TestDisabled_AFederatedAccountIsRefusedWhateverItsProviderSays(t *testing.T) {
	svc, p, store, _, _ := oidcService(t)
	ctx := context.Background()
	a := &detailedAudit{}
	svc.WithAudit(a, nil).WithUserAdministration(store)
	p.next = application.OIDCIdentity{Subject: "sub-1", Name: "Alice", Groups: []string{"dbas"}}
	if _, _, err := svc.FinishOIDC(ctx, "code", start(t, svc)); err != nil {
		t.Fatal(err)
	}
	if err := svc.DisableUser(ctx, "admin-cli", "oidc:sub-1", leaving); err != nil {
		t.Fatal(err)
	}
	a.detailed = nil
	if token, _, err := svc.FinishOIDC(ctx, "code", start(t, svc)); token != "" || !errors.Is(err, application.ErrOIDCRejected) {
		t.Fatalf("%q %v", token, err)
	}
	refusedAsDisabled(t, a, "auth.login_refused")
	if e := a.find("auth.login_refused"); e[0].resourceID != "oidc:sub-1" {
		t.Fatalf("the refusal does not name the account: %+v", e[0])
	}
}

func TestDisabled_APasskeyIsRefused(t *testing.T) {
	w, f, _ := passkeyWorld(t)
	enrollKind(t, w, domain.SourceLocal, "root", "root-pass", "pk-root", application.KindPasskey)
	w, a := administered(w)
	id := userID(t, w, "root")
	w.disable(t, "root")
	if token, err := signIn(t, w, f, "pk-root", id); token != "" || !errors.Is(err, application.ErrPasskeyRejected) {
		t.Fatalf("%q %v", token, err)
	}
	refusedAsDisabled(t, a, "auth.login_refused")
}

func TestDisabled_ATrustedDeviceOpensNothing_NorPassesTheLock(t *testing.T) {
	w, cookie, _ := lockedTrusted(t)
	_, a := administered(w.mfaWorld)
	ctx := context.Background()
	// Its devices go with the disabling. They are put back here, as if it had been disabled by hand.
	id := userID(t, w.mfaWorld, "root")
	devices, err := w.store.ListTrustedDevices(ctx, id, *w.now)
	if err != nil || len(devices) != 1 {
		t.Fatalf("%d devices, %v", len(devices), err)
	}
	w.disable(t, "root")
	if left, err := w.store.ListTrustedDevices(ctx, id, *w.now); err != nil || len(left) != 0 {
		t.Fatalf("a disabled account keeps %d trusted devices, %v", len(left), err)
	}
	devices[0].TokenHash = trustedHash(t, cookie)
	if err := w.store.CreateTrustedDevice(ctx, devices[0], 10); err != nil {
		t.Fatal(err)
	}
	if _, known, err := w.store.TrustedDeviceOwner(ctx, devices[0].TokenHash, *w.now); err != nil || !known {
		t.Fatalf("the device put back is not known: %v", err)
	}
	if token, _, err := w.svc.LoginWithTrustedDevice(ctx, "root", "root-pass", cookie); token != "" || !isLocked(err) {
		t.Fatalf("through the lock: %q %v", token, err)
	}
	*w.now = w.now.Add(testLockout.Duration + time.Minute)
	if token, _, err := w.svc.LoginWithTrustedDevice(ctx, "root", "root-pass", cookie); token != "" || !errors.Is(err, application.ErrInvalidCredentials) {
		t.Fatalf("once unlocked: %q %v", token, err)
	}
	refusedAsDisabled(t, a, "auth.login_refused")
}

// Between the password and the second factor. The challenge goes with the disabling; one that was
// being saved at that instant is put back here, and opens nothing either.
func TestDisabled_BetweenThePasswordAndTheSecondFactor_NoStepEndsTheLogin(t *testing.T) {
	ctx := context.Background()
	steps := map[string]func(t *testing.T, back bool) (string, error, *detailedAudit){}
	var left func() error
	disable := func(t *testing.T, w *mfaWorld, challenge string, back bool) *detailedAudit {
		t.Helper()
		left = func() error { _, err := w.store.GetChallenge(ctx, hashOf(challenge)); return err }
		_, a := administered(w)
		c, err := w.store.GetChallenge(ctx, hashOf(challenge))
		if err != nil {
			t.Fatal(err)
		}
		w.disable(t, "root")
		if _, err := w.store.GetChallenge(ctx, hashOf(challenge)); !errors.Is(err, domain.ErrChallengeNotFound) {
			t.Fatalf("the challenge of a disabled account is still there: %v", err)
		}
		if back {
			if err := w.store.SaveChallenge(ctx, c); err != nil {
				t.Fatal(err)
			}
		}
		return a
	}
	steps["code"] = func(t *testing.T, back bool) (string, error, *detailedAudit) {
		w := mfaService(t)
		secret := w.enroll(t)
		*w.now = w.now.Add(30 * time.Second)
		c := w.challenge(t, "root", "root-pass", domain.MFAVerify)
		a := disable(t, w, c, back)
		token, _, err := w.svc.VerifyMFA(ctx, c, code(t, secret, *w.now))
		return token, err, a
	}
	steps["recovery code"] = func(t *testing.T, back bool) (string, error, *detailedAudit) {
		w, secret, _, id := recoveryWorld(t)
		codes := w.generate(t, secret, id)
		c := loginChallenge(t, w, "root", "root-pass").Challenge
		a := disable(t, w, c, back)
		token, _, err := w.svc.VerifyRecoveryCode(ctx, c, codes[0])
		return token, err, a
	}
	steps["enrollment"] = func(t *testing.T, back bool) (string, error, *detailedAudit) {
		w := mfaService(t)
		c := w.challenge(t, "root", "root-pass", domain.MFAEnroll)
		ec, _, err := w.svc.IssueEnrollmentCode(ctx, "admin-cli", domain.SourceLocal, "root")
		if err != nil {
			t.Fatal(err)
		}
		e, err := w.svc.StartEnrollment(ctx, c, ec, "", "")
		if err != nil {
			t.Fatal(err)
		}
		a := disable(t, w, c, back)
		token, _, err := w.svc.ConfirmEnrollment(ctx, c, code(t, e.Secret, *w.now))
		return token, err, a
	}
	steps["approval"] = func(t *testing.T, back bool) (string, error, *detailedAudit) {
		w := mfaService(t)
		w.svc.WithLoginApprovals(w.store, true)
		w.enroll(t)
		c := pushChallenge(t, w)
		started, err := w.svc.StartLoginApproval(ctx, c, "admin", "192.0.2.10")
		if err != nil {
			t.Fatal(err)
		}
		id := userIDForTest(t, w)
		pending, _, err := w.svc.PendingLoginApproval(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if err := w.svc.DecideLoginApproval(ctx, id, pending.ID, "approve", started.Number); err != nil {
			t.Fatal(err)
		}
		a := disable(t, w, c, back)
		out, err := w.svc.PollLoginApproval(ctx, c)
		return out.Token, err, a
	}
	for name, step := range steps {
		for _, back := range []bool{false, true} {
			token, err, a := step(t, back)
			if token != "" || !errors.Is(err, application.ErrMFARejected) {
				t.Errorf("%s (challenge put back: %v): %q %v", name, back, token, err)
			}
			if back && name != "approval" { // its approval went too: there is nothing to say no to
				refusedAsDisabled(t, a, "auth.login_refused")
				if err := left(); !errors.Is(err, domain.ErrChallengeNotFound) {
					t.Errorf("%s: the challenge refused is still there: %v", name, err)
				}
			}
		}
	}
}

// disabledAfter shows the account disabled once it was read left times: a disabling that falls
// anywhere in the middle of a login.
type disabledAfter struct {
	domain.UserRepository
	left int
}

func (r *disabledAfter) show(u *domain.User, err error) (*domain.User, error) {
	if r.left--; r.left < 0 && err == nil {
		at := time.Now()
		u.DisabledAt = &at
	}
	return u, err
}

func (r *disabledAfter) GetByID(ctx context.Context, id string) (*domain.User, error) {
	return r.show(r.UserRepository.GetByID(ctx, id))
}

func (r *disabledAfter) GetByUsername(ctx context.Context, name string) (*domain.User, error) {
	return r.show(r.UserRepository.GetByUsername(ctx, name))
}

func (r *disabledAfter) GetByExternalSubject(ctx context.Context, source, provider, subject string) (*domain.User, error) {
	return r.show(r.UserRepository.GetByExternalSubject(ctx, source, provider, subject))
}

// Whatever the reading after which the account is disabled, each way in gives its ordinary refusal,
// until the disabling comes after the last one. Each try has a world of its own.
func TestDisabled_AtAnyMomentOfALogin_TheAnswerIsTheOrdinaryRefusal(t *testing.T) {
	ctx := context.Background()
	is := func(want error) func(error) bool { return func(err error) bool { return errors.Is(err, want) } }
	type way struct {
		refused func(error) bool
		// prepare readies an account in a fresh world and gives its login, on a service over repo.
		prepare func(t *testing.T) (w *mfaWorld, login func(svc *application.AuthenticationService) (string, error))
		strict  []string
	}
	ways := map[string]way{
		"password": {refused: is(application.ErrInvalidCredentials), prepare: func(t *testing.T) (*mfaWorld, func(*application.AuthenticationService) (string, error)) {
			return mfaService(t), func(svc *application.AuthenticationService) (string, error) {
				token, _, err := svc.Login(ctx, "dba", "dba-pass")
				return token, err
			}
		}},
		"code": {refused: is(application.ErrMFARejected), prepare: func(t *testing.T) (*mfaWorld, func(*application.AuthenticationService) (string, error)) {
			w := mfaService(t)
			secret := w.enroll(t)
			*w.now = w.now.Add(30 * time.Second)
			c := w.challenge(t, "root", "root-pass", domain.MFAVerify)
			return w, func(svc *application.AuthenticationService) (string, error) {
				token, _, err := svc.VerifyMFA(ctx, c, code(t, secret, *w.now))
				return token, err
			}
		}},
		"passkey": {refused: is(application.ErrPasskeyRejected), strict: []string{"platform-admin"}, prepare: func(t *testing.T) (*mfaWorld, func(*application.AuthenticationService) (string, error)) {
			w, f, _ := passkeyWorld(t)
			enrollKind(t, w, domain.SourceLocal, "root", "root-pass", "pk-root", application.KindPasskey)
			id := userID(t, w, "root")
			st, err := w.svc.StartPasskeyLogin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return w, func(svc *application.AuthenticationService) (string, error) {
				token, _, err := svc.VerifyPasskeyLogin(ctx, st.Challenge, passkeyAnswer(f.lastPasskey, "pk-root", id))
				return token, err
			}
		}},
		"trusted device through the lock": {refused: isLocked, prepare: func(t *testing.T) (*mfaWorld, func(*application.AuthenticationService) (string, error)) {
			w, cookie, _ := lockedTrusted(t)
			return w.mfaWorld, func(svc *application.AuthenticationService) (string, error) {
				token, _, err := svc.LoginWithTrustedDevice(ctx, "root", "root-pass", cookie)
				return token, err
			}
		}},
		"trusted device of a directory account through the lock": {refused: isLocked, prepare: func(t *testing.T) (*mfaWorld, func(*application.AuthenticationService) (string, error)) {
			w, _, _ := lockedTrusted(t)
			if _, _, err := w.svc.LoginLDAP(ctx, "", "alice", "dir-pass"); err == nil {
				t.Fatal("no challenge")
			}
			cookie, err := w.svc.CreateTrustedDevice(ctx, userID(t, w.mfaWorld, "ldap:"+w.dir.id.ID), "Laptop")
			if err != nil {
				t.Fatal(err)
			}
			for range testLockout.Threshold {
				_, _, _ = w.svc.LoginLDAP(ctx, "", "alice", "wrong")
			}
			return w.mfaWorld, func(svc *application.AuthenticationService) (string, error) {
				token, _, err := svc.LoginLDAPWithTrustedDevice(ctx, "", "alice", "dir-pass", cookie)
				return token, err
			}
		}},
	}
	for name, way := range ways {
		t.Run(name, func(t *testing.T) {
			for left := 0; ; left++ {
				if left > 12 {
					t.Fatal("it never passes, disabled or not")
				}
				w, login := way.prepare(t)
				repo := &disabledAfter{UserRepository: w.store, left: left}
				a := &detailedAudit{}
				svc := application.NewAuthenticationService(repo, infrastructure.Argon2Hasher{}, w.tokens, time.Hour).
					WithClock(func() time.Time { return *w.now }).
					WithDirectory(w.dir, application.RoleMap{adminsDN: {"platform-admin"}}).
					WithMFA([]string{"platform-admin"}, w.store, mustSealer(t)).
					WithLockout(w.store, []byte("test lockout key"), testLockout).WithAudit(a, nil)
				if way.strict != nil {
					svc.WithWebAuthn(&fakeWebAuthn{}, way.strict).WithPasskeyLogin(w.store)
				}
				if err := svc.WithTrustedDevices(w.store, 7); err != nil {
					t.Fatal(err)
				}
				token, err := login(svc)
				if token != "" {
					if left == 0 || repo.left < 0 {
						t.Fatalf("a token, though shown disabled after %d readings", left)
					}
					return
				}
				if !way.refused(err) {
					t.Fatalf("disabled after %d readings: %v", left, err)
				}
				for _, e := range a.detailed {
					if e.action != "auth.login_refused" {
						t.Errorf("disabled after %d readings: %+v written", left, e)
					}
				}
			}
		})
	}
}

// The challenge of an account disabled since starts nothing either.
func TestDisabled_NoEnrollmentStarts(t *testing.T) {
	ctx := context.Background()
	w, _ := administered(mfaService(t))
	c := w.challenge(t, "root", "root-pass", domain.MFAEnroll)
	ec, _, err := w.svc.IssueEnrollmentCode(ctx, "admin-cli", domain.SourceLocal, "root")
	if err != nil {
		t.Fatal(err)
	}
	kept, _ := w.store.GetChallenge(ctx, hashOf(c))
	w.disable(t, "root")
	_ = w.store.SaveChallenge(ctx, kept)
	if e, err := w.svc.StartEnrollment(ctx, c, ec, "", ""); e.Secret != "" || !errors.Is(err, application.ErrMFARejected) {
		t.Fatalf("%+v %v", e, err)
	}
}

func TestDisabled_NoStepUpStarts(t *testing.T) {
	w, _ := administered(mfaService(t))
	w.enroll(t)
	binding := actionBinding()
	binding.UserID = userID(t, w, "root")
	if _, err := w.svc.StartMFAActionStepUp(context.Background(), binding); err != nil {
		t.Fatalf("before: %v", err)
	}
	w.disable(t, "root")
	_, err := w.svc.StartMFAActionStepUp(context.Background(), binding)
	if !errors.Is(err, application.ErrMFAActionRejected) {
		t.Fatalf("a step-up for a disabled account: %v", err)
	}
}

func TestToken_IsRefusedAtTheNextRequestOnceTheAccountIsDisabled_AndStaysSoOnceEnabled(t *testing.T) {
	w, _ := administered(mfaService(t))
	ctx := context.Background()
	old, _, err := w.svc.Login(ctx, "dba", "dba-pass")
	if err != nil {
		t.Fatal(err)
	}
	if _, name, roles, _, err := w.svc.VerifyToken(ctx, old); err != nil || name != "dba" || !slices.Equal(roles, []string{"dba"}) {
		t.Fatalf("before: %s %v %v", name, roles, err)
	}
	w.disable(t, "dba")
	if _, _, roles, _, err := w.svc.VerifyToken(ctx, old); !errors.Is(err, application.ErrTokenRevoked) || roles != nil {
		t.Fatalf("disabled: %v %v", roles, err)
	}
	if done, err := w.svc.EnableUser(ctx, "admin-cli", "dba", "came back to the team"); err != nil || !done {
		t.Fatalf("enable: %v %v", done, err)
	}
	if _, _, _, _, err := w.svc.VerifyToken(ctx, old); !errors.Is(err, application.ErrTokenRevoked) {
		t.Fatalf("the token of before, once enabled again: %v", err)
	}
	fresh, _, err := w.svc.Login(ctx, "dba", "dba-pass")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, err := w.svc.VerifyToken(ctx, fresh); err != nil {
		t.Fatalf("a new token: %v", err)
	}
}

func TestToken_ARoleTakenAwayStopsAtOnce_AndOneGivenWaitsForALogin(t *testing.T) {
	w, _ := administered(mfaService(t))
	ctx := context.Background()
	roles := func(token string) []string {
		t.Helper()
		_, _, r, _, err := w.svc.VerifyToken(ctx, token)
		if err != nil || r == nil {
			t.Fatalf("verify: %v %v", r, err)
		}
		return r
	}
	token, _, _ := w.svc.Login(ctx, "dba", "dba-pass")
	if added, removed, err := w.svc.SetRoles(ctx, "admin-cli", "dba", []string{"ops"}, "moved to operations"); err != nil ||
		!slices.Equal(added, []string{"ops"}) || !slices.Equal(removed, []string{"dba"}) {
		t.Fatalf("%v %v %v", added, removed, err)
	}
	if r := roles(token); len(r) != 0 {
		t.Fatalf("the token of before carries %v", r)
	}
	fresh, _, _ := w.svc.Login(ctx, "dba", "dba-pass")
	if r := roles(fresh); !slices.Equal(r, []string{"ops"}) {
		t.Fatalf("a new token carries %v", r)
	}
}

type brokenUsers struct{ domain.UserRepository }

func (brokenUsers) GetByID(context.Context, string) (*domain.User, error) {
	return nil, errors.New("connection refused")
}

func TestToken_AnAccountThatCannotBeRead_IsNoAnswer_AndOneThatIsGoneIsARefusal(t *testing.T) {
	w := mfaService(t)
	ctx := context.Background()
	token, _, _ := w.svc.Login(ctx, "dba", "dba-pass")
	broken := application.NewAuthenticationService(brokenUsers{w.store}, infrastructure.Argon2Hasher{}, w.tokens, time.Hour)
	if id, _, roles, _, err := broken.VerifyToken(ctx, token); !errors.Is(err, application.ErrTokenCheckUnavailable) || id != "" || roles != nil {
		t.Fatalf("%q %v %v", id, roles, err)
	}
	gone := application.NewAuthenticationService(infrastructure.NewInMemoryStore(), infrastructure.Argon2Hasher{}, w.tokens, time.Hour)
	if _, _, _, _, err := gone.VerifyToken(ctx, token); !errors.Is(err, application.ErrTokenRevoked) {
		t.Fatalf("an account that is gone: %v", err)
	}
}

func TestAdministration_WhatGivesAnAccessIsWrittenFirst_WithoutTheAuditNothingIsDone(t *testing.T) {
	w, a := administered(mfaService(t))
	ctx := context.Background()
	w.disable(t, "root")
	a.down = true
	if _, err := w.svc.CreateUser(ctx, "admin-cli", "new", "", "new-pass", []string{"dba"}); !errors.Is(err, application.ErrAuditUnavailable) {
		t.Fatalf("create: %v", err)
	}
	if _, err := w.store.GetByUsername(ctx, "new"); !errors.Is(err, domain.ErrUserNotFound) {
		t.Fatalf("created without the audit: %v", err)
	}
	if _, err := w.svc.EnableUser(ctx, "admin-cli", "root", "came back to the team"); !errors.Is(err, application.ErrAuditUnavailable) {
		t.Fatalf("enable: %v", err)
	}
	if u, _ := w.store.GetByUsername(ctx, "root"); u.DisabledAt == nil {
		t.Fatal("enabled without the audit")
	}
	// One added and one taken away: it gives, so it waits.
	if _, _, err := w.svc.SetRoles(ctx, "admin-cli", "dba", []string{"ops"}, "moved to operations"); !errors.Is(err, application.ErrAuditUnavailable) {
		t.Fatalf("roles: %v", err)
	}
	if u, _ := w.store.GetByUsername(ctx, "dba"); !slices.Equal(u.Roles, []string{"dba"}) {
		t.Fatalf("roles changed without the audit: %v", u.Roles)
	}

	a.down, a.detailed = false, nil
	a.onWrite = func() {
		if u, _ := w.store.GetByUsername(ctx, "dba"); !slices.Equal(u.Roles, []string{"dba"}) {
			t.Error("written after the change")
		}
	}
	if _, _, err := w.svc.SetRoles(ctx, "admin-cli", "dba", []string{"ops", "ops"}, " moved to operations "); err != nil {
		t.Fatal(err)
	}
	a.onWrite = nil
	e := a.find("auth.user_roles_changed")
	if len(e) != 1 || e[0].resourceType != "account" || e[0].resourceID != "dba" || e[0].details["roles_added"] != "ops" ||
		e[0].details["roles_removed"] != "dba" || e[0].details["reason"] != "moved to operations" || e[0].details["user_id"] == "" {
		t.Fatalf("%+v", e)
	}
	if _, err := w.svc.CreateUser(ctx, "admin-cli", "new", "", "new-pass", []string{"dba"}); err != nil {
		t.Fatal(err)
	}
	if u, _ := w.store.GetByUsername(ctx, "dba"); !slices.Equal(u.Roles, []string{"ops"}) {
		t.Fatalf("a role given twice is kept twice: %v", u.Roles)
	}
	if e := a.find("auth.user_created"); len(e) != 1 || e[0].resourceID != "new" || e[0].details["roles"] != "dba" {
		t.Fatalf("%+v", e)
	}
	// A name that is taken writes nothing.
	if _, err := w.svc.CreateUser(ctx, "admin-cli", "new", "", "x", nil); !errors.Is(err, application.ErrInvalidUser) {
		t.Fatalf("a name taken: %v", err)
	}
	if n := len(a.find("auth.user_created")); n != 1 {
		t.Fatalf("%d creations written", n)
	}
}

// dueAtOnce gives an event refused back without its lease.
type dueAtOnce struct{ application.UserAdministration }

func (d dueAtOnce) NextOwedAudit(ctx context.Context, _ time.Duration) (domain.AuditEvent, bool, error) {
	return d.UserAdministration.NextOwedAudit(ctx, 0)
}

func TestAdministration_WhatTakesAnAccessAwayDoesNotWaitForTheAudit_WhichGetsItLaterOnce(t *testing.T) {
	w, a := administered(mfaService(t))
	w.svc.WithUserAdministration(dueAtOnce{w.store})
	ctx := context.Background()
	a.down = true
	w.disable(t, "root")
	if added, removed, err := w.svc.SetRoles(ctx, "admin-cli", "dba", nil, "no longer on call"); err != nil || len(added) != 0 || !slices.Equal(removed, []string{"dba"}) {
		t.Fatalf("%v %v %v", added, removed, err)
	}
	if u, _ := w.store.GetByUsername(ctx, "root"); u.DisabledAt == nil {
		t.Fatal("not disabled")
	}
	if n, err := w.svc.SendOwedAudit(ctx); n != 0 || err == nil {
		t.Fatalf("the audit down: %d %v", n, err)
	}
	a.down = false
	if n, err := w.svc.SendOwedAudit(ctx); n != 2 || err != nil {
		t.Fatalf("back: %d %v", n, err)
	}
	if e := a.find("auth.user_roles_changed"); len(e) != 1 || e[0].details["changed_at"] == "" || e[0].details["reason"] != "no longer on call" {
		t.Fatalf("%+v", a.detailed)
	}
	e := a.find("auth.user_disabled")
	if len(e) != 1 || e[0].resourceID != "root" || e[0].details["reason"] != leaving || e[0].details["changed_at"] != w.now.Format(time.RFC3339) {
		t.Fatalf("%+v", e)
	}
	if n, err := w.svc.SendOwedAudit(ctx); n != 0 || err != nil || len(a.detailed) != 2 {
		t.Fatalf("sent again: %d %v", n, err)
	}
}

func TestAdministration_WhatIsRefused_AndWhatChangesNothing(t *testing.T) {
	w, a := administered(mfaService(t))
	ctx := context.Background()
	for name, reason := range map[string]string{"empty": "", "short": " too few ", "long": strings.Repeat("a", 257), "two lines": "left the\ncompany", "not UTF-8": "left the company\xff"} {
		if err := w.svc.DisableUser(ctx, "admin-cli", "dba", reason); !errors.Is(err, application.ErrInvalidUserChange) {
			t.Errorf("disable, reason %s: %v", name, err)
		}
		if _, err := w.svc.EnableUser(ctx, "admin-cli", "dba", reason); !errors.Is(err, application.ErrInvalidUserChange) {
			t.Errorf("enable, reason %s: %v", name, err)
		}
		if _, _, err := w.svc.SetRoles(ctx, "admin-cli", "dba", nil, reason); !errors.Is(err, application.ErrInvalidUserChange) {
			t.Errorf("roles, reason %s: %v", name, err)
		}
	}
	if err := w.svc.DisableUser(ctx, "admin-cli", "ghost", leaving); !errors.Is(err, application.ErrUnknownAccount) {
		t.Errorf("unknown: %v", err)
	}
	if done, err := w.svc.EnableUser(ctx, "admin-cli", "dba", "came back to the team"); done || err != nil {
		t.Errorf("enable an active account: %v %v", done, err)
	}
	if added, removed, err := w.svc.SetRoles(ctx, "admin-cli", "dba", []string{"dba"}, "no change at all"); err != nil || len(added)+len(removed) != 0 {
		t.Errorf("the same roles: %v %v %v", added, removed, err)
	}
	for _, role := range []string{"", "DBA", "a,b", strings.Repeat("a", 65)} {
		if _, _, err := w.svc.SetRoles(ctx, "admin-cli", "dba", []string{role}, "a role out of bounds"); !errors.Is(err, application.ErrInvalidUserChange) {
			t.Errorf("role %q: %v", role, err)
		}
	}
	for _, name := range []string{"", strings.Repeat("a", 257), "a\nb", "a\xff"} {
		if _, err := w.svc.CreateUser(ctx, "admin-cli", name, "", "pw", nil); !errors.Is(err, application.ErrInvalidUser) {
			t.Errorf("username %q: %v", name, err)
		}
	}
	if _, _, err := w.svc.LoginLDAP(ctx, "", "alice", "dir-pass"); err == nil { // a challenge: the account is made
		t.Fatal("no challenge")
	}
	before := len(a.detailed)
	if _, _, err := w.svc.SetRoles(ctx, "admin-cli", "ldap:"+w.dir.id.ID, []string{"dba"}, "not from here at all"); !errors.Is(err, application.ErrRolesFromProvider) {
		t.Errorf("the roles of a directory account: %v", err)
	}
	if len(a.detailed) != before || len(a.find("auth.user_enabled"))+len(a.find("auth.user_roles_changed"))+len(a.find("auth.user_created")) != 0 {
		t.Errorf("written for nothing done: %+v", a.detailed)
	}
	if n, _ := w.svc.SendOwedAudit(ctx); n != 0 {
		t.Errorf("%d events owed for nothing done", n)
	}
}

// An event holds 256 bytes a detail: a long list is in several, whole; one too long is refused.
func TestAdministration_ALongListOfRolesIsWrittenWhole_OrRefused(t *testing.T) {
	w, a := administered(mfaService(t))
	ctx := context.Background()
	many := func(n int) (out []string) {
		for i := range n {
			out = append(out, strings.Repeat("r", 60)+string(rune('a'+i%26))+string(rune('a'+i/26)))
		}
		return out
	}
	if _, _, err := w.svc.SetRoles(ctx, "admin-cli", "dba", many(20), "a very long list"); err != nil {
		t.Fatal(err)
	}
	d := a.find("auth.user_roles_changed")[0].details
	var written []string
	for k, v := range d {
		if len(v) > 256 {
			t.Errorf("%s holds %d bytes", k, len(v))
		}
		if strings.HasPrefix(k, "roles_added") {
			written = append(written, strings.Split(v, ",")...)
		}
	}
	slices.Sort(written)
	if want := slices.Sorted(slices.Values(many(20))); !slices.Equal(written, want) || len(d) > 16 {
		t.Fatalf("%d roles in %d details", len(written), len(d))
	}
	if _, _, err := w.svc.SetRoles(ctx, "admin-cli", "dba", many(45), "a list too long"); !errors.Is(err, application.ErrInvalidUserChange) {
		t.Fatalf("too long a list: %v", err)
	}
}

// Disabled again: what came since — an account may have been disabled by hand — is cut too.
func TestAdministration_DisablingAgainCutsAgain(t *testing.T) {
	w, _ := administered(mfaService(t))
	w.disable(t, "dba")
	first, _ := w.store.GetByUsername(context.Background(), "dba")
	*w.now = w.now.Add(time.Hour)
	w.disable(t, "dba")
	again, _ := w.store.GetByUsername(context.Background(), "dba")
	if !again.DisabledAt.Equal(*first.DisabledAt) || again.TokenEpoch <= first.TokenEpoch {
		t.Fatalf("%+v then %+v", first, again)
	}
}

func trustedHash(t *testing.T, cookie string) []byte {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(cookie)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(raw)
	return h[:]
}
