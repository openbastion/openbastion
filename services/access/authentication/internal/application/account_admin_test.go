package application_test

// ADR-0229 §3 to §10, by the public API: nobody acts on their own account; what gives an access needs a
// second factor for this gesture, this account and these very words, once; an activation code is the
// holder's, once, for a day, and lifts nothing else.

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
)

const (
	why     = "joined the database team"
	chosen  = "correct horse battery"
	someone = "user_someone"
)

type accountWorld struct {
	*mfaWorld
	audit  *detailedAudit
	secret string
	root   string // the administrator, who has a TOTP
}

func accounts(t *testing.T) *accountWorld {
	t.Helper()
	m := mfaService(t)
	secret := m.enroll(t)
	m, a := administered(m)
	return &accountWorld{mfaWorld: m, audit: a, secret: secret, root: userID(t, m, "root")}
}

func (w *accountWorld) read(t *testing.T, name string) domain.Account {
	t.Helper()
	a, err := w.svc.Account(context.Background(), userID(t, w.mfaWorld, name))
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func (w *accountWorld) change(t *testing.T, name string) application.AccountChange {
	t.Helper()
	a := w.read(t, name)
	return application.AccountChange{Actor: w.root, UserID: a.ID, Revision: a.Revision, Reason: why}
}

// answer is the proof that err asks for, with a TOTP code not used yet.
func (w *accountWorld) answer(t *testing.T, err error) *application.ActionProof {
	t.Helper()
	var asked *application.ProofRequiredError
	if !errors.As(err, &asked) {
		t.Fatalf("%v, want a second factor asked", err)
	}
	*w.now = w.now.Add(30 * time.Second)
	return &application.ActionProof{Challenge: asked.Challenge.Challenge, Factor: application.FactorTOTP, Code: code(t, w.secret, *w.now)}
}

func (w *accountWorld) create(t *testing.T, name string, roles ...string) (domain.Account, application.ActivationCode) {
	t.Helper()
	n := application.NewAccount{Actor: w.root, Username: name, DisplayName: name, Roles: roles, Reason: why}
	_, _, err := w.svc.CreateAccount(context.Background(), n)
	n.Proof = w.answer(t, err)
	a, c, err := w.svc.CreateAccount(context.Background(), n)
	if err != nil {
		t.Fatal(err)
	}
	return a, c
}

// gestures are the four that give an access, on the account that is read.
func (w *accountWorld) gestures() map[string]func(application.AccountChange) error {
	ctx := context.Background()
	return map[string]func(application.AccountChange) error{
		"roles": func(c application.AccountChange) error {
			_, err := w.svc.SetAccountRoles(ctx, c, []string{"dba", "ops"})
			return err
		},
		"enable": func(c application.AccountChange) error { _, err := w.svc.EnableAccount(ctx, c); return err },
		"code":   func(c application.AccountChange) error { _, err := w.svc.IssueAccountCode(ctx, c); return err },
		"create": func(c application.AccountChange) error {
			_, _, err := w.svc.CreateAccount(ctx, application.NewAccount{Actor: c.Actor, Username: "newcomer", DisplayName: "New", Roles: []string{"dba"}, Reason: c.Reason, Proof: c.Proof})
			return err
		},
	}
}

func TestAccounts_WhatGivesAnAccessNeedsASecondFactor_ForThisGestureOnly_Once(t *testing.T) {
	for name := range (&accountWorld{}).gestures() {
		t.Run(name, func(t *testing.T) {
			w := accounts(t)
			do := w.gestures()[name]
			if name == "enable" {
				w.disable(t, "dba")
			}
			before := w.read(t, "dba")
			c := w.change(t, "dba")
			err := do(c)
			if w.read(t, "dba").Revision != before.Revision {
				t.Fatal("changed without a second factor")
			}
			c.Proof = w.answer(t, err)

			// The same proof for other words, for another gesture, by another administrator.
			other := c
			other.Reason = "a reason nobody confirmed"
			if err := do(other); !errors.Is(err, application.ErrMFAActionRejected) {
				t.Fatalf("other words: %v", err)
			}
			for g, elsewhere := range w.gestures() {
				if g == name || g == "enable" { // enable does nothing on an account that is enabled
					continue
				}
				if err := elsewhere(c); !errors.Is(err, application.ErrMFAActionRejected) && !errors.Is(err, application.ErrCodeForDisabled) {
					t.Fatalf("used for %s: %v", g, err)
				}
			}
			other = c
			other.Actor = userID(t, w.mfaWorld, "root") + "x"
			if err := do(other); !errors.Is(err, application.ErrMFAActionRejected) {
				t.Fatalf("another administrator: %v", err)
			}
			if len(w.audit.find("auth.user_created"))+len(w.audit.find("auth.user_enabled"))+len(w.audit.find("auth.user_roles_changed"))+len(w.audit.find("auth.user_activation_code_issued")) != 0 {
				t.Fatalf("a refused gesture is in the audit as done: %+v", w.audit.detailed)
			}

			if err := do(c); err != nil {
				t.Fatalf("with its proof: %v", err)
			}
			if e := w.audit.find("auth.mfa_action_verified"); len(e) != 1 || e[0].resourceType != "account" || e[0].details["factor"] != "totp" ||
				e[0].resourceID != map[bool]string{true: "newcomer", false: c.UserID}[name == "create"] || !strings.HasPrefix(e[0].details["action"], "directory:user:"+map[string]string{"roles": "update", "code": "reset"}[name]) {
				t.Fatalf("%+v", e)
			}
			// Played again, on the account as it is now and on the one before.
			if name == "create" {
				if err := do(c); !errors.Is(err, application.ErrUsernameTaken) {
					t.Fatalf("again: %v", err)
				}
				return
			}
			if name == "enable" {
				w.disable(t, "dba")
			}
			again := w.change(t, "dba")
			again.Proof = c.Proof
			if name == "roles" {
				if _, err := w.svc.SetAccountRoles(context.Background(), again, []string{"dba", "ops", "net"}); !errors.Is(err, application.ErrMFAActionRejected) {
					t.Fatalf("replayed: %v", err)
				}
			} else if err := do(again); !errors.Is(err, application.ErrMFAActionRejected) {
				t.Fatalf("replayed: %v", err)
			}
		})
	}
}

// The target is in what is proved, not only its state: two accounts in the same state are two accounts.
func TestAccounts_AProofForOneAccountIsNotForAnother(t *testing.T) {
	w := accounts(t)
	ctx := context.Background()
	a, _ := w.create(t, "first", "dba")
	b, _ := w.create(t, "second", "dba")
	ca, cb := w.change(t, a.Username), w.change(t, b.Username)
	_, err := w.svc.IssueAccountCode(ctx, ca)
	cb.Proof = w.answer(t, err)
	if _, err := w.svc.IssueAccountCode(ctx, cb); !errors.Is(err, application.ErrMFAActionRejected) {
		t.Fatalf("%v", err)
	}
	da, first := w.change(t, a.Username), []string{"dba", "ops"}
	_, err = w.svc.SetAccountRoles(ctx, da, first)
	da.Proof = w.answer(t, err)
	if _, err := w.svc.SetAccountRoles(ctx, da, []string{"dba", "platform-admin"}); !errors.Is(err, application.ErrMFAActionRejected) {
		t.Fatalf("proved for ops, used for platform-admin: %v", err)
	}
	ca.Proof = cb.Proof
	if _, err := w.svc.IssueAccountCode(ctx, ca); err != nil {
		t.Fatalf("the refusal spent the proof: %v", err)
	}
	for _, name := range []string{"third", "fourth"} { // a creation: the name, and the roles
		n := application.NewAccount{Actor: w.root, Username: name, DisplayName: "N", Roles: []string{"dba"}, Reason: why}
		_, _, err := w.svc.CreateAccount(ctx, n)
		proof := w.answer(t, err)
		for what, twist := range map[string]func(*application.NewAccount){
			"name": func(n *application.NewAccount) { n.Username = "mallory" },
			"role": func(n *application.NewAccount) { n.Roles = []string{"platform-admin"} },
			"show": func(n *application.NewAccount) { n.DisplayName = "Someone Else" },
		} {
			m := n
			m.Proof = proof
			twist(&m)
			if _, _, err := w.svc.CreateAccount(ctx, m); !errors.Is(err, application.ErrMFAActionRejected) {
				t.Fatalf("%s: %v", what, err)
			}
		}
	}
}

func TestAccounts_NobodyActsOnTheirOwn_NorOnOneThatChanged(t *testing.T) {
	w := accounts(t)
	all := w.gestures()
	delete(all, "create")
	all["disable"] = func(c application.AccountChange) error {
		_, err := w.svc.DisableAccount(context.Background(), c)
		return err
	}
	for name, do := range all {
		if err := do(w.change(t, "root")); !errors.Is(err, application.ErrOwnAccount) {
			t.Errorf("%s one's own: %v", name, err)
		}
		c := w.change(t, "dba")
		c.Actor = ""
		if err := do(c); !errors.Is(err, application.ErrOwnAccount) {
			t.Errorf("%s by nobody: %v", name, err)
		}
		c = w.change(t, "dba")
		c.Revision = ""
		if err := do(c); !errors.Is(err, application.ErrUserChanged) {
			t.Errorf("%s without a revision: %v", name, err)
		}
		c.Revision = w.read(t, "root").Revision
		if err := do(c); !errors.Is(err, application.ErrUserChanged) {
			t.Errorf("%s on another state: %v", name, err)
		}
		c = w.change(t, "dba")
		c.UserID = "nobody"
		if err := do(c); !errors.Is(err, application.ErrUnknownAccount) {
			t.Errorf("%s on nobody: %v", name, err)
		}
		c = w.change(t, "dba")
		c.Reason = "short"
		if err := do(c); !errors.Is(err, application.ErrInvalidUserChange) {
			t.Errorf("%s without a reason: %v", name, err)
		}
	}
	if u := w.read(t, "root"); u.State() != domain.AccountActive || !slices.Equal(u.Roles, []string{"platform-admin"}) {
		t.Fatalf("%+v", u)
	}
}

func TestAccounts_TakingAwayNeedsNeitherASecondFactorNorTheAudit(t *testing.T) {
	w := accounts(t)
	ctx := context.Background()
	w.audit.down = true
	got, err := w.svc.SetAccountRoles(ctx, w.change(t, "dba"), nil)
	if err != nil || len(got.Roles) != 0 {
		t.Fatalf("%+v %v", got, err)
	}
	got, err = w.svc.DisableAccount(ctx, w.change(t, "dba"))
	if err != nil || got.State() != domain.AccountDisabled {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := w.svc.EnableAccount(ctx, w.change(t, "dba")); !errors.Is(err, application.ErrAuditUnavailable) {
		t.Fatalf("enabled, the audit down: %v", err)
	}
	w.audit.down = false
	if n, err := w.svc.SendOwedAudit(ctx); n != 2 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	// One role for another gives one: proved.
	c := w.change(t, "root")
	c.Actor = someone
	if _, err := w.svc.SetAccountRoles(ctx, c, []string{"ops"}); errors.Is(err, application.ErrOwnAccount) || err == nil {
		t.Fatalf("%v", err)
	}
}

func TestAccounts_WithoutTheAuditAfterTheProof_NothingIsDone_AndTheProofIsSpent(t *testing.T) {
	w := accounts(t)
	ctx := context.Background()
	c := w.change(t, "dba")
	_, err := w.svc.SetAccountRoles(ctx, c, []string{"dba", "ops"})
	c.Proof = w.answer(t, err)
	w.audit.down = true
	if _, err := w.svc.SetAccountRoles(ctx, c, []string{"dba", "ops"}); !errors.Is(err, application.ErrAuditUnavailable) {
		t.Fatalf("%v", err)
	}
	w.audit.down = false
	if a := w.read(t, "dba"); !slices.Equal(a.Roles, []string{"dba"}) {
		t.Fatalf("%+v", a)
	}
	if _, err := w.svc.SetAccountRoles(ctx, c, []string{"dba", "ops"}); !errors.Is(err, application.ErrMFAActionRejected) {
		t.Fatalf("%v", err)
	}
}

func TestAccounts_WithoutASecondFactor_TheCLIAloneGivesAnAccess(t *testing.T) {
	w := accounts(t)
	ctx := context.Background()
	c := w.change(t, "root")
	c.Actor = userID(t, w.mfaWorld, "dba") // an administrator who enrolled none
	if _, err := w.svc.IssueAccountCode(ctx, c); !errors.Is(err, application.ErrMFAActionNotEnrolled) {
		t.Fatalf("%v", err)
	}
	w.svc.WithMFA(nil, nil, nil) // an installation that has none
	for _, name := range []string{"roles", "code", "create", "enable"} {
		do := w.gestures()[name]
		if name == "enable" {
			w.disable(t, "dba")
		}
		if err := do(w.change(t, "dba")); !errors.Is(err, application.ErrNoSecondFactor) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := w.svc.IssueActivationCode(ctx, "admin-cli", "root", why); err != nil {
		t.Fatalf("the CLI: %v", err)
	}
	if e := w.audit.find("auth.user_activation_code_issued"); len(e) != 1 || e[0].resourceID != "root" || e[0].details["reason"] != why || e[0].details["roles"] != "platform-admin" {
		t.Fatalf("%+v", e)
	}
}

func TestAccounts_WrongProofsLockTheAdministratorsGestures_NotTheirLogin(t *testing.T) {
	w := accounts(t)
	w.svc.WithLockout(w.store, []byte("test lockout key"), testLockout)
	ctx := context.Background()
	c := w.change(t, "dba")
	for i := 0; i < testLockout.Threshold; i++ {
		c.Proof = nil
		_, err := w.svc.IssueAccountCode(ctx, c)
		c.Proof = w.answer(t, err)
		c.Proof.Code = "000000"
		if _, err := w.svc.IssueAccountCode(ctx, c); !errors.Is(err, application.ErrMFAActionRejected) {
			t.Fatalf("%d: %v", i, err)
		}
	}
	c.Proof = nil
	if _, err := w.svc.IssueAccountCode(ctx, c); !isLocked(err) {
		t.Fatalf("%v", err)
	}
	if _, _, err := w.svc.Login(ctx, w.root, "x"); isLocked(err) { // a login name that is their identifier
		t.Fatal("the lock of the gestures is that of a login")
	}
	if _, err := w.svc.DisableAccount(ctx, c); err != nil {
		t.Fatalf("a lock must not keep an access open: %v", err)
	}
	w.challenge(t, "root", "root-pass", domain.MFAVerify)
}

func TestAccounts_ARoleOfAProvider_AndACodeForItsAccount_AreRefused(t *testing.T) {
	w := accounts(t)
	ctx := context.Background()
	if _, _, err := w.svc.LoginLDAP(ctx, "", "alice", "dir-pass"); err == nil {
		t.Fatal("alice needs a second factor")
	}
	name := "ldap:" + w.dir.id.ID
	if _, err := w.svc.SetAccountRoles(ctx, w.change(t, name), []string{"dba", "platform-admin"}); !errors.Is(err, application.ErrRolesFromProvider) {
		t.Fatalf("%v", err)
	}
	if _, err := w.svc.IssueAccountCode(ctx, w.change(t, name)); !errors.Is(err, application.ErrNotLocal) {
		t.Fatalf("%v", err)
	}
	if _, err := w.svc.IssueActivationCode(ctx, "admin-cli", name, why); !errors.Is(err, application.ErrNotLocal) {
		t.Fatalf("%v", err)
	}
	if err := w.svc.Activate(ctx, name, "whatever", chosen); !errors.Is(err, application.ErrActivationRefused) {
		t.Fatalf("%v", err)
	}
	if err := w.store.PutActivationCode(ctx, userID(t, w.mfaWorld, name), "", domain.ActivationCode{Hash: digest("leftbehind"), ExpiresAt: w.now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := w.svc.Activate(ctx, name, "leftbehind", chosen); !errors.Is(err, application.ErrActivationRefused) {
		t.Fatalf("a password here for an account of the directory: %v", err)
	}
	if a, err := w.svc.DisableAccount(ctx, w.change(t, name)); err != nil || a.State() != domain.AccountDisabled {
		t.Fatalf("disabled whatever its provider: %+v %v", a, err)
	}
}

func TestActivation_TheHolderChoosesTheirPassword_Once_WithinADay(t *testing.T) {
	w := accounts(t)
	ctx := context.Background()
	a, c := w.create(t, "newcomer", "dba")
	if a.State() != domain.AccountPending || !c.ExpiresAt.Equal(w.now.Add(24*time.Hour)) {
		t.Fatalf("%+v %+v", a, c)
	}
	e := w.audit.find("auth.user_created")
	if len(e) != 1 || e[0].details["reason"] != why || e[0].details["roles"] != "dba" || e[0].details["user_id"] != a.ID {
		t.Fatalf("%+v", e)
	}
	for _, password := range []string{"", c.Code, chosen} {
		if token, _, err := w.svc.Login(ctx, "newcomer", password); token != "" || !errors.Is(err, application.ErrInvalidCredentials) {
			t.Fatalf("signed in before the activation: %v", err)
		}
	}
	for _, password := range []string{"", "elevenchars", strings.Repeat("x", 257), "twelve chars\n", "\xff" + chosen} {
		if err := w.svc.Activate(ctx, "newcomer", c.Code, password); !errors.Is(err, application.ErrInvalidPassword) {
			t.Fatalf("%q: %v", password, err)
		}
	}
	for what, try := range map[string][2]string{"another code": {"newcomer", strings.Repeat("a", 26)}, "no code": {"newcomer", ""}, "another account": {"dba", c.Code}, "nobody": {"ghost", c.Code}} {
		if err := w.svc.Activate(ctx, try[0], try[1], chosen); !errors.Is(err, application.ErrActivationRefused) {
			t.Fatalf("%s: %v", what, err)
		}
	}
	if err := w.svc.Activate(ctx, "newcomer", strings.ToUpper(c.Code[:4])+"-"+c.Code[4:], chosen); err != nil {
		t.Fatal(err)
	}
	if token, _, err := w.svc.Login(ctx, "newcomer", chosen); token == "" || err != nil {
		t.Fatalf("%v", err)
	}
	if err := w.svc.Activate(ctx, "newcomer", c.Code, "another "+chosen); !errors.Is(err, application.ErrActivationRefused) {
		t.Fatalf("used twice: %v", err)
	}
	if e := w.audit.find("auth.login_refused"); !slices.ContainsFunc(e, func(e detailedEvent) bool { return e.details["reason"] == "activation_code" }) {
		t.Fatalf("%+v", e)
	}
	if e := w.audit.find("auth.user_activated"); len(e) != 1 || e[0].resourceID != "newcomer" {
		t.Fatalf("%+v", e)
	}
	for _, e := range w.audit.detailed { // §10: never the code, nor a password
		if all := fmt.Sprintf("%+v", e); strings.Contains(all, c.Code) || strings.Contains(all, chosen) {
			t.Fatalf("a secret in the audit: %s", all)
		}
	}

	// Two holders of one code at once: the second is refused, whatever the first check said.
	_, raced := w.create(t, "raced", "dba")
	w.audit.onWrite = func() {
		_, _ = w.store.Activate(ctx, userID(t, w.mfaWorld, "raced"), digest(raced.Code), "x", *w.now)
	}
	if err := w.svc.Activate(ctx, "raced", raced.Code, chosen); !errors.Is(err, application.ErrActivationRefused) {
		t.Fatalf("raced: %v", err)
	}
	w.audit.onWrite = nil

	_, late := w.create(t, "late", "dba")
	*w.now = w.now.Add(24 * time.Hour)
	if err := w.svc.Activate(ctx, "late", late.Code, chosen); !errors.Is(err, application.ErrActivationRefused) {
		t.Fatalf("after a day: %v", err)
	}
}

func TestActivation_EndsWhatThePasswordOfBeforeOpened_AndLeavesTheSecondFactor(t *testing.T) {
	w := accounts(t)
	ctx := context.Background()
	token, _, err := w.svc.Login(ctx, "dba", "dba-pass")
	if err != nil {
		t.Fatal(err)
	}
	pending := w.challenge(t, "root", "root-pass", domain.MFAVerify)
	for _, name := range []string{"dba", "root"} {
		c, err := w.svc.IssueActivationCode(ctx, "admin-cli", name, why)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, _, _, err := w.svc.VerifyToken(ctx, token); name == "dba" && err != nil {
			t.Fatalf("a code not used yet ended a token: %v", err)
		}
		w.audit.down = true
		if err := w.svc.Activate(ctx, name, c.Code, chosen); !errors.Is(err, application.ErrAuditUnavailable) {
			t.Fatalf("the audit down: %v", err)
		}
		w.audit.down = false
		if err := w.svc.Activate(ctx, name, c.Code, chosen); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, _, _, err := w.svc.VerifyToken(ctx, token); !errors.Is(err, application.ErrTokenRevoked) {
		t.Fatalf("a token of before: %v", err)
	}
	*w.now = w.now.Add(30 * time.Second)
	if token, _, err := w.svc.VerifyMFA(ctx, pending, code(t, w.secret, *w.now)); token != "" || err == nil {
		t.Fatal("a login opened with the password of before was ended with a second factor")
	}
	if token, _, err := w.svc.Login(ctx, "dba", "dba-pass"); token != "" || err == nil {
		t.Fatal("the password of before still opens")
	}
	w.challenge(t, "root", chosen, domain.MFAVerify) // still asked, still enrolled
}

// Whoever gave a code answered for the roles of that day: not for one given since, nor for an account
// that was cut since.
func TestActivation_ACodeOfBeforeIsWorthNothing_OnceARoleIsAdded_OrTheAccountDisabled(t *testing.T) {
	w := accounts(t)
	ctx := context.Background()
	issue := func() string {
		c, err := w.svc.IssueActivationCode(ctx, "admin-cli", "dba", why)
		if err != nil {
			t.Fatal(err)
		}
		return c.Code
	}
	roles := func(roles ...string) {
		if _, _, err := w.svc.SetRoles(ctx, "admin-cli", "dba", roles, why); err != nil {
			t.Fatal(err)
		}
	}
	old := issue()
	roles("dba", "platform-admin")
	if err := w.svc.Activate(ctx, "dba", old, chosen); !errors.Is(err, application.ErrActivationRefused) {
		t.Fatalf("a role was added: %v", err)
	}
	old = issue()
	w.disable(t, "dba")
	if err := w.svc.Activate(ctx, "dba", old, chosen); !errors.Is(err, application.ErrActivationRefused) {
		t.Fatalf("disabled: %v", err)
	}
	if _, err := w.svc.IssueActivationCode(ctx, "admin-cli", "dba", why); !errors.Is(err, application.ErrCodeForDisabled) {
		t.Fatalf("a code for a disabled account: %v", err)
	}
	if _, err := w.svc.EnableUser(ctx, "admin-cli", "dba", why); err != nil {
		t.Fatal(err)
	}
	if err := w.svc.Activate(ctx, "dba", old, chosen); !errors.Is(err, application.ErrActivationRefused) {
		t.Fatalf("enabled since: %v", err)
	}
	old = issue()
	kept := issue()
	if err := w.svc.Activate(ctx, "dba", old, chosen); !errors.Is(err, application.ErrActivationRefused) {
		t.Fatalf("replaced: %v", err)
	}
	roles("dba") // a role taken away leaves the code
	if err := w.svc.Activate(ctx, "dba", kept, chosen); err != nil {
		t.Fatal(err)
	}
}

func TestActivation_CodesTriedLockTheName_WithOrWithoutAnAccount(t *testing.T) {
	w := accounts(t)
	w.svc.WithLockout(w.store, []byte("test lockout key"), testLockout)
	ctx := context.Background()
	_, c := w.create(t, "newcomer", "dba")
	for _, name := range []string{"newcomer", "ghost"} {
		for i := 0; i < testLockout.Threshold; i++ {
			if err := w.svc.Activate(ctx, name, "wrong", chosen); !errors.Is(err, application.ErrActivationRefused) {
				t.Fatalf("%s %d: %v", name, i, err)
			}
		}
		if err := w.svc.Activate(ctx, name, c.Code, chosen); !isLocked(err) {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestAccounts_ACreationOutOfBounds_OrOfANameTaken_AsksNoSecondFactor(t *testing.T) {
	w := accounts(t)
	ctx := context.Background()
	many := make([]string, application.MaxAccountRoles+1)
	for i := range many {
		many[i] = fmt.Sprint("r", i)
	}
	good := application.NewAccount{Actor: w.root, Username: "newcomer", DisplayName: "New", Roles: []string{"dba"}, Reason: why}
	for what, twist := range map[string]func(*application.NewAccount){
		"no name":    func(n *application.NewAccount) { n.Username = "" },
		"spaces":     func(n *application.NewAccount) { n.Username = "root " },
		"control":    func(n *application.NewAccount) { n.Username = "a\nb" },
		"no display": func(n *application.NewAccount) { n.DisplayName = "  " },
		"long":       func(n *application.NewAccount) { n.DisplayName = strings.Repeat("d", 257) },
		"role":       func(n *application.NewAccount) { n.Roles = []string{"A*"} },
		"many":       func(n *application.NewAccount) { n.Roles = many },
		"no reason":  func(n *application.NewAccount) { n.Reason = "" },
	} {
		n := good
		twist(&n)
		if _, _, err := w.svc.CreateAccount(ctx, n); !errors.Is(err, application.ErrInvalidUserChange) {
			t.Errorf("%s: %v", what, err)
		}
	}
	good.Username = "dba"
	if _, _, err := w.svc.CreateAccount(ctx, good); !errors.Is(err, application.ErrUsernameTaken) {
		t.Errorf("%v", err)
	}
	if e := w.audit.find("auth.mfa_action_challenge_issued"); len(e) != 0 {
		t.Errorf("%+v", e)
	}
	for _, q := range []struct {
		text, state string
		page        int
	}{{"", "", 0}, {"", "gone", 1}, {strings.Repeat("a", 129), "", 1}, {"a\x00", "", 1}, {"", "", application.MaxAccountsPage + 1}} {
		if _, _, err := w.svc.SearchAccounts(ctx, q.text, q.state, q.page); !errors.Is(err, application.ErrInvalidSearch) {
			t.Errorf("%+v: %v", q, err)
		}
	}
}

// What the Session Broker may ask cannot stand for a gesture on an account, nor the reverse.
func TestAccounts_NoGrantIsEverMadeForAGestureOnAnAccount(t *testing.T) {
	w := accounts(t)
	ctx := context.Background()
	c := w.change(t, "dba")
	_, err := w.svc.IssueAccountCode(ctx, c)
	proof := w.answer(t, err)
	for _, b := range []domain.MFAActionGrantBinding{
		{UserID: w.root, Action: domain.ActionUserReset},
		{UserID: w.root, Action: domain.ActionUserReset, SessionID: "s", AccountID: "a", Protocol: "ssh"},
		{UserID: w.root, Action: "secret:inject", SessionID: "s", AccountID: "a", Protocol: "ssh", Target: c.UserID},
		{UserID: w.root, Action: "directory:user:disable", Target: c.UserID, RequestDigest: strings.Repeat("a", 64)},
	} {
		if _, err := w.svc.StartMFAActionStepUp(ctx, b); !errors.Is(err, application.ErrMFAActionRejected) {
			t.Errorf("%+v started: %v", b, err)
		}
		if _, err := w.svc.VerifyMFAActionStepUp(ctx, proof.Challenge, b, proof.Factor, proof.Code, nil); !errors.Is(err, application.ErrMFAActionRejected) {
			t.Errorf("%+v granted: %v", b, err)
		}
	}
	b := domain.MFAActionGrantBinding{UserID: w.root, Action: domain.ActionUserReset, Target: c.UserID, RequestDigest: strings.Repeat("a", 64)}
	started, err := w.svc.StartMFAActionStepUp(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	*w.now = w.now.Add(30 * time.Second)
	if g, err := w.svc.VerifyMFAActionStepUp(ctx, started.Challenge, b, "totp", code(t, w.secret, *w.now), nil); err == nil || g.Grant != "" {
		t.Fatalf("a grant for an account: %+v %v", g, err)
	}
}

func TestAccounts_AStrictAdministratorProvesWithTheirKey(t *testing.T) {
	m, f := strictWorld(t)
	enrollKey(t, m, f, "root", "root-pass", "key-1")
	m, _ = administered(m)
	w := &accountWorld{mfaWorld: m, root: userID(t, m, "root")}
	c := w.change(t, "dba")
	_, err := w.svc.IssueAccountCode(context.Background(), c)
	var asked *application.ProofRequiredError
	if !errors.As(err, &asked) || !slices.Equal(asked.Challenge.Factors, []string{"webauthn"}) || len(asked.Challenge.WebAuthn) == 0 {
		t.Fatalf("%v", err)
	}
	c.Proof = &application.ActionProof{Challenge: asked.Challenge.Challenge, Factor: "webauthn", WebAuthn: answer([]byte(fmt.Sprintf("login-%d-%s", f.n, w.root)), "key-1")}
	if _, err := w.svc.IssueAccountCode(context.Background(), c); err != nil {
		t.Fatal(err)
	}
}

// slowHasher runs during once, while a password is being verified.
type slowHasher struct {
	infrastructure.Argon2Hasher
	during func()
}

func (h *slowHasher) Verify(hash, password string) error {
	err := h.Argon2Hasher.Verify(hash, password)
	if do := h.during; do != nil {
		h.during = nil
		do()
	}
	return err
}

// The password of before, verified as the holder replaces it, must not end in a token of after.
func TestActivation_ALoginUnderWayWithThePasswordOfBeforeGetsNoToken(t *testing.T) {
	ctx, store, h := context.Background(), infrastructure.NewInMemoryStore(), &slowHasher{}
	key, _ := infrastructure.GenerateSigningKey()
	svc := application.NewAuthenticationService(store, h, infrastructure.NewTokenIssuer(key), time.Hour).
		WithAudit(&detailedAudit{}, nil).WithUserAdministration(store)
	if _, err := svc.CreateUser(ctx, "admin-cli", "dba", "DBA", "dba-pass", []string{"dba"}); err != nil {
		t.Fatal(err)
	}
	c, err := svc.IssueActivationCode(ctx, "admin-cli", "dba", why)
	if err != nil {
		t.Fatal(err)
	}
	h.during = func() {
		if err := svc.Activate(ctx, "dba", c.Code, chosen); err != nil {
			t.Error(err)
		}
	}
	if token, _, err := svc.Login(ctx, "dba", "dba-pass"); token != "" || !errors.Is(err, application.ErrInvalidCredentials) {
		t.Fatalf("a token for the password of before: %v", err)
	}
	if token, _, err := svc.Login(ctx, "dba", chosen); token == "" || err != nil {
		t.Fatal(err)
	}
}

func digest(v string) []byte {
	h := sha256.Sum256([]byte(v))
	return h[:]
}

// deafTo fails for one event only: each of them, alone, must stop what it is written before.
type deafTo struct {
	*detailedAudit
	action string
}

func (a deafTo) EmitEventWithDetails(ctx context.Context, actor, action, rt, rid string, details map[string]string, success bool) error {
	if action == a.action {
		return errors.New("audit-service: connection refused")
	}
	return a.detailedAudit.EmitEventWithDetails(ctx, actor, action, rt, rid, details, success)
}

func TestAccounts_EachEventIsWrittenBeforeWhatItSays(t *testing.T) {
	for name, own := range map[string]string{"roles": "auth.user_roles_changed", "enable": "auth.user_enabled", "code": "auth.user_activation_code_issued", "create": "auth.user_created"} {
		for _, action := range []string{own, "auth.mfa_action_verified"} {
			w := accounts(t)
			if name == "enable" {
				w.disable(t, "dba")
			}
			do, c := w.gestures()[name], w.change(t, "dba")
			c.Proof = w.answer(t, do(c))
			w.svc.WithAudit(deafTo{w.audit, action}, nil)
			if err := do(c); !errors.Is(err, application.ErrAuditUnavailable) {
				t.Errorf("%s without %s: %v", name, action, err)
			}
			if w.read(t, "dba").Revision != c.Revision {
				t.Errorf("%s without %s: done", name, action)
			}
			if _, err := w.store.GetByUsername(context.Background(), "newcomer"); err == nil {
				t.Errorf("%s without %s: created", name, action)
			}
		}
	}
}

// Another administrator gives a role while this gesture is under way: it was not judged for that one.
func TestAccounts_ARoleGivenWhileAnAccessIsGiven_StopsIt(t *testing.T) {
	for _, name := range []string{"enable", "code"} {
		w := accounts(t)
		if name == "enable" {
			w.disable(t, "dba")
		}
		do, c := w.gestures()[name], w.change(t, "dba")
		c.Proof = w.answer(t, do(c))
		w.audit.onWrite = func() {
			_ = w.store.SetRoles(context.Background(), c.UserID, []string{"dba"}, []string{"dba", "platform-admin"}, nil)
		}
		if err := do(c); !errors.Is(err, application.ErrUserChanged) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestAccounts_WhatIsAlreadySoAsksNothing_AndASuccessClearsTheFailures(t *testing.T) {
	w := accounts(t)
	w.svc.WithLockout(w.store, []byte("test lockout key"), testLockout)
	ctx := context.Background()
	if a, err := w.svc.EnableAccount(ctx, w.change(t, "dba")); err != nil || a.State() != domain.AccountActive {
		t.Fatalf("%+v %v", a, err)
	}
	if _, err := w.svc.SetAccountRoles(ctx, w.change(t, "dba"), []string{"dba"}); err != nil {
		t.Fatal(err)
	}
	_, first := w.create(t, "database-newcomer", "dba")
	if err := w.svc.Activate(ctx, "database-newcomer", first.Code, "Database-Newcomer"); !errors.Is(err, application.ErrInvalidPassword) {
		t.Fatalf("the name as a password: %v", err)
	}
	for round := range 2 { // threshold less one, twice, with a success between
		for range testLockout.Threshold - 1 {
			if err := w.svc.Activate(ctx, "database-newcomer", "wrong", chosen); !errors.Is(err, application.ErrActivationRefused) {
				t.Fatalf("round %d: %v", round, err)
			}
			c := w.change(t, "dba")
			_, err := w.svc.IssueAccountCode(ctx, c)
			c.Proof = w.answer(t, err)
			c.Proof.Code = "000000"
			if _, err := w.svc.IssueAccountCode(ctx, c); !errors.Is(err, application.ErrMFAActionRejected) {
				t.Fatalf("round %d: %v", round, err)
			}
		}
		c := w.change(t, "database-newcomer")
		_, err := w.svc.IssueAccountCode(ctx, c)
		c.Proof = w.answer(t, err)
		code, err := w.svc.IssueAccountCode(ctx, c)
		if err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		if err := w.svc.Activate(ctx, "database-newcomer", code.Code, chosen); err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
	}
}

func TestAccount_RevisionAndState(t *testing.T) {
	at := time.Now()
	base := domain.User{ID: "u", Roles: []string{"a", "b"}, IdentitySource: domain.SourceLocal, TokenEpoch: 1}
	twist := func(f func(*domain.User)) domain.User { u := base; f(&u); return u }
	for what, u := range map[string]domain.User{
		"another account": twist(func(u *domain.User) { u.ID = "v" }), "disabled": twist(func(u *domain.User) { u.DisabledAt = &at }),
		"a role": twist(func(u *domain.User) { u.Roles = []string{"a"} }), "its tokens": twist(func(u *domain.User) { u.TokenEpoch = 2 }),
	} {
		if u.Revision() == base.Revision() {
			t.Errorf("%s has the same revision", what)
		}
	}
	if u := twist(func(u *domain.User) { u.Roles = []string{"b", "a", "a"} }); u.Revision() != base.Revision() {
		t.Error("the order of the roles is not a change")
	}
	none, empty := domain.User{ID: "u"}, domain.User{ID: "u", Roles: []string{}}
	if none.Revision() != empty.Revision() {
		t.Error("no roles and an empty list differ")
	}
	if u := twist(func(u *domain.User) { u.DisabledAt = &at }); domain.AccountOf(&u).State() != domain.AccountDisabled {
		t.Error("disabled before its holder chose a password is disabled")
	}
}

func TestMFAActionBinding_AnAccountOrASession_NeverBoth(t *testing.T) {
	account := domain.MFAActionGrantBinding{UserID: "u", Action: domain.ActionUserReset, Target: "t", RequestDigest: strings.Repeat("a", 64)}
	session := domain.MFAActionGrantBinding{UserID: "u", Action: "secret:inject", SessionID: "s", AccountID: "a", Protocol: "ssh"}
	if account.Validate() != nil || session.Validate() != nil {
		t.Fatal("refused")
	}
	for what, f := range map[string]func(b *domain.MFAActionGrantBinding){
		"session": func(b *domain.MFAActionGrantBinding) { b.SessionID = "s" }, "account": func(b *domain.MFAActionGrantBinding) { b.AccountID = "a" },
		"protocol": func(b *domain.MFAActionGrantBinding) { b.Protocol = "ssh" }, "target": func(b *domain.MFAActionGrantBinding) { b.Target = "" },
		"user": func(b *domain.MFAActionGrantBinding) { b.UserID = "" }, "digest": func(b *domain.MFAActionGrantBinding) { b.RequestDigest = "aa" },
	} {
		b := account
		f(&b)
		if b.Validate() == nil {
			t.Errorf("an account's with another %s is accepted", what)
		}
	}
	for _, b := range []domain.MFAActionGrantBinding{{Target: "t"}, {RequestDigest: strings.Repeat("a", 64)}} {
		b.UserID, b.Action, b.SessionID, b.AccountID, b.Protocol = "u", "secret:inject", "s", "a", "ssh"
		if b.Validate() == nil {
			t.Errorf("%+v is accepted", b)
		}
	}
}

// ADR-0231 §6: the proof of a withdrawal is for this policy, this reason and this actor, once.
func TestProvePolicyWithdrawal_IsForOneGesture_Once(t *testing.T) {
	w := accounts(t)
	prove := func(actor, policy, reason string, p *application.ActionProof) error {
		return w.svc.ProvePolicyWithdrawal(context.Background(), actor, policy, reason, p)
	}
	p := w.answer(t, prove(w.root, "policy_1", why, nil))
	for _, other := range [][3]string{{w.root, "policy_2", why}, {w.root, "policy_1", "another reason"}, {w.root + "x", "policy_1", why}} {
		if err := prove(other[0], other[1], other[2], p); !errors.Is(err, application.ErrMFAActionRejected) {
			t.Fatalf("%v: %v", other, err)
		}
	}
	c := w.change(t, "dba")
	c.Proof = p
	if _, err := w.svc.IssueAccountCode(context.Background(), c); !errors.Is(err, application.ErrMFAActionRejected) {
		t.Fatalf("used on an account: %v", err)
	}
	if err := prove(w.root, "policy_1", why, p); err != nil {
		t.Fatal(err)
	}
	if e := w.audit.find("auth.mfa_action_verified"); len(e) != 1 || e[0].resourceType != "policy" || e[0].resourceID != "policy_1" || e[0].details["action"] != "authz:policy:withdraw" {
		t.Fatalf("%+v", e)
	}
	if err := prove(w.root, "policy_1", why, p); !errors.Is(err, application.ErrMFAActionRejected) {
		t.Fatalf("played again: %v", err)
	}
}

// ADR-0232 §3: the proof of a creation is for this actor and exactly this policy, once.
func TestProvePolicyCreation_IsForOnePolicy_Once(t *testing.T) {
	w := accounts(t)
	prove := func(actor string, c application.CreatedPolicy, p *application.ActionProof) error {
		return w.svc.ProvePolicyCreation(context.Background(), actor, c, p)
	}
	policy := application.CreatedPolicy{Name: "n", Role: "r", ResourcePattern: "x", ActionPattern: "y", Effect: "allow"}
	p := w.answer(t, prove(w.root, policy, nil))
	for _, other := range []application.CreatedPolicy{
		{Name: "other", Role: "r", ResourcePattern: "x", ActionPattern: "y", Effect: "allow"},
		{Name: "n", Role: "other", ResourcePattern: "x", ActionPattern: "y", Effect: "allow"},
		{Name: "n", Role: "r", ResourcePattern: "*", ActionPattern: "y", Effect: "allow"},
		{Name: "n", Role: "r", ResourcePattern: "x", ActionPattern: "*", Effect: "allow"},
		{Name: "n", Role: "r", ResourcePattern: "x", ActionPattern: "y", Effect: "deny"},
		{Name: "n", Role: "r", ResourcePattern: "x", ActionPattern: "y", Effect: "allow", Conditions: `{"secondFactor":"required"}`},
	} {
		if err := prove(w.root, other, p); !errors.Is(err, application.ErrMFAActionRejected) {
			t.Fatalf("%+v: %v", other, err)
		}
	}
	if err := prove(w.root+"x", policy, p); !errors.Is(err, application.ErrMFAActionRejected) {
		t.Fatalf("another actor: %v", err)
	}
	if err := w.svc.ProvePolicyWithdrawal(context.Background(), w.root, "authz:policy-admin", why, p); !errors.Is(err, application.ErrMFAActionRejected) {
		t.Fatalf("used for a withdrawal: %v", err)
	}
	if err := prove(w.root, policy, p); err != nil {
		t.Fatal(err)
	}
	if e := w.audit.find("auth.mfa_action_verified"); len(e) != 1 || e[0].resourceType != "policy" || e[0].resourceID != "authz:policy-admin" || e[0].details["action"] != "authz:policy:create" {
		t.Fatalf("%+v", e)
	}
	if err := prove(w.root, policy, p); !errors.Is(err, application.ErrMFAActionRejected) {
		t.Fatalf("played again: %v", err)
	}
	// ADR-0236 §16: a proof given for conditions creates neither others nor none.
	policy.Conditions = `{"networks":["10.0.0.0/8"]}`
	p = w.answer(t, prove(w.root, policy, nil))
	for _, conditions := range []string{"", `{"networks":["0.0.0.0/1"]}`} {
		other := policy
		other.Conditions = conditions
		if err := prove(w.root, other, p); !errors.Is(err, application.ErrMFAActionRejected) {
			t.Fatalf("under %q: %v", conditions, err)
		}
	}
	if err := prove(w.root, policy, p); err != nil {
		t.Fatal(err)
	}
}
