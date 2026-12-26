package application_test

// ADR-0176: a passkey, its user verified, signs in without a password — and nothing else does.

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/refusalbudget"
	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

// passkeyWorld: strictWorld (root holds a strict role), the passkey login on, the audit detailed.
func passkeyWorld(t *testing.T) (*mfaWorld, *fakeWebAuthn, *detailedAudit) {
	t.Helper()
	w, f := strictWorld(t)
	a := &detailedAudit{}
	w.svc.WithAudit(a, refusalbudget.New(100, 100)).WithPasskeyLogin(w.store)
	return w, f, a
}

// enrollKind enrolls key for user, of kind, through the enrollment of a login that holds no key.
func enrollKind(t *testing.T, w *mfaWorld, source, user, pw, key, kind string) {
	t.Helper()
	ctx := context.Background()
	var c *application.MFAChallengeRequired
	var err error
	if source == domain.SourceLocal {
		_, _, err = w.svc.Login(ctx, user, pw)
	} else {
		_, _, err = w.svc.LoginLDAP(ctx, "", user, pw)
	}
	if !errors.As(err, &c) || c.Kind != domain.MFAEnroll {
		t.Fatalf("login %s: %v, want an enrollment", user, err)
	}
	ec, _, err := w.svc.IssueEnrollmentCode(ctx, "admin-cli", source, user)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.StartEnrollment(ctx, c.Challenge, ec, application.FactorWebAuthn, kind); err != nil {
		t.Fatalf("enroll %s: %v", kind, err)
	}
	ch, _ := w.store.GetChallenge(ctx, hashOf(c.Challenge))
	if _, _, err := w.svc.ConfirmWebAuthnEnrollment(ctx, c.Challenge, answer(ch.WebAuthnSession, key), "Téléphone"); err != nil {
		t.Fatalf("confirm %s: %v", kind, err)
	}
}

func passkeyAnswer(session []byte, key, handle string) []byte {
	b, _ := json.Marshal(map[string]string{"Session": string(session), "Key": key, "Handle": handle})
	return b
}

// signIn starts a passkey login and answers it with key and handle.
func signIn(t *testing.T, w *mfaWorld, f *fakeWebAuthn, key, handle string) (string, error) {
	t.Helper()
	ctx := context.Background()
	st, err := w.svc.StartPasskeyLogin(ctx)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	token, _, err := w.svc.VerifyPasskeyLogin(ctx, st.Challenge, passkeyAnswer(f.lastPasskey, key, handle))
	return token, err
}

func TestPasskey_OffByDefault_NothingStarts_AndNoPasskeyIsEnrolled(t *testing.T) {
	w, _ := strictWorld(t)
	ctx := context.Background()
	if _, err := w.svc.StartPasskeyLogin(ctx); !errors.Is(err, application.ErrPasskeyOff) {
		t.Fatalf("start: %v", err)
	}
	if _, _, err := w.svc.VerifyPasskeyLogin(ctx, "c", []byte(`{}`)); !errors.Is(err, application.ErrPasskeyOff) {
		t.Fatalf("verify: %v", err)
	}
	c := loginChallenge(t, w, "root", "root-pass")
	ec, _, _ := w.svc.IssueEnrollmentCode(ctx, "admin-cli", domain.SourceLocal, "root")
	if _, err := w.svc.StartEnrollment(ctx, c.Challenge, ec, application.FactorWebAuthn, application.KindPasskey); !errors.Is(err, application.ErrPasskeyOff) {
		t.Fatalf("a passkey enrolled while the login is off: %v", err)
	}
	// Refused before the challenge was touched: the same challenge enrolls a security key.
	if _, err := w.svc.StartEnrollment(ctx, c.Challenge, ec, application.FactorWebAuthn, ""); err != nil {
		t.Fatalf("the challenge was used: %v", err)
	}
}

func TestPasskey_AStrictRoleSignsInWithItsPasskeyAlone_AuditedFirst_AndTheChallengeServesOnce(t *testing.T) {
	w, f, a := passkeyWorld(t)
	ctx := context.Background()
	enrollKind(t, w, domain.SourceLocal, "root", "root-pass", "pk-root", application.KindPasskey)
	root := userID(t, w, "root")
	if application.ActionLoginPasskey != "auth.login_passkey" { // the name the audit's readers search for
		t.Fatalf("action %q", application.ActionLoginPasskey)
	}

	st, err := w.svc.StartPasskeyLogin(ctx)
	if err != nil || st.Challenge == "" || st.ExpiresIn != 5*time.Minute || len(st.WebAuthn) == 0 {
		t.Fatalf("start: %+v %v", st, err)
	}
	session := f.lastPasskey
	a.detailed = nil
	token, _, err := w.svc.VerifyPasskeyLogin(ctx, st.Challenge, passkeyAnswer(session, "pk-root", root))
	if err != nil || token == "" {
		t.Fatalf("a passkey, a strict role: %q %v — want a token and no other step", token, err)
	}
	subject, _, roles, _, _, _, err := w.tokens.Verify(token)
	if err != nil || subject != root || len(roles) != 1 || roles[0] != "platform-admin" {
		t.Fatalf("token: %s %v %v", subject, roles, err)
	}
	saysSecondFactor(t, w.tokens, token, true)
	var logged *detailedEvent
	for i := range a.detailed {
		if a.detailed[i].action == application.ActionLoginPasskey {
			logged = &a.detailed[i]
		}
	}
	if logged == nil || logged.resourceID != "root" || logged.details["device_name"] != "Téléphone" || len(logged.details["device"]) != 24 ||
		logged.details["identity_source"] != domain.SourceLocal {
		t.Fatalf("audit: %+v", a.detailed)
	}
	// The same challenge, answered again: refused.
	if _, _, err := w.svc.VerifyPasskeyLogin(ctx, st.Challenge, passkeyAnswer(session, "pk-root", root)); !errors.Is(err, application.ErrPasskeyRejected) {
		t.Fatalf("a challenge used twice: %v", err)
	}
	// Its last use is kept, as a second factor's is.
	keys, _ := w.store.WebAuthnCredentials(ctx, root)
	if len(keys) != 1 || keys[0].Kind != domain.KeyPasskey || keys[0].LastUsedAt.IsZero() {
		t.Fatalf("keys: %+v", keys)
	}
}

func TestPasskey_NoAuditNoToken(t *testing.T) {
	w, f, a := passkeyWorld(t)
	enrollKind(t, w, domain.SourceLocal, "root", "root-pass", "pk-root", application.KindPasskey)
	a.down = true
	token, err := signIn(t, w, f, "pk-root", userID(t, w, "root"))
	if token != "" || !errors.Is(err, application.ErrAuditUnavailable) {
		t.Fatalf("audit down: %q %v", token, err)
	}
}

// Every refusal of ADR-0176 §4, alike.
func TestPasskey_WhatIsNotAPasskeyOfItsAccount_IsRefused(t *testing.T) {
	w, f, a := passkeyWorld(t)
	ctx := context.Background()
	enrollKind(t, w, domain.SourceLocal, "root", "root-pass", "pk-root", application.KindPasskey)
	enrollKind(t, w, domain.SourceLocal, "dba", "dba-pass", "sk-dba", "") // a security key
	root, dba := userID(t, w, "root"), userID(t, w, "dba")

	for name, c := range map[string]struct{ key, handle string }{
		"a security key, alone":            {"sk-dba", dba},
		"the handle of another account":    {"pk-root", dba},
		"no handle":                        {"pk-root", ""},
		"a credential no account holds":    {"pk-nobody", root},
		"a security key, another's handle": {"sk-dba", root},
	} {
		t.Run(name, func(t *testing.T) {
			a.detailed = nil
			if token, err := signIn(t, w, f, c.key, c.handle); token != "" || !errors.Is(err, application.ErrPasskeyRejected) {
				t.Fatalf("%q %v", token, err)
			}
			for _, e := range a.detailed {
				if e.action == application.ActionLoginPasskey {
					t.Fatalf("a login was written: %+v", e)
				}
			}
		})
	}
	// An answer to another ceremony, an unknown or expired challenge.
	st, _ := w.svc.StartPasskeyLogin(ctx)
	if _, _, err := w.svc.VerifyPasskeyLogin(ctx, st.Challenge, passkeyAnswer([]byte("another"), "pk-root", root)); !errors.Is(err, application.ErrPasskeyRejected) {
		t.Fatalf("another ceremony: %v", err)
	}
	if _, _, err := w.svc.VerifyPasskeyLogin(ctx, "made-up", passkeyAnswer(f.lastPasskey, "pk-root", root)); !errors.Is(err, application.ErrPasskeyRejected) {
		t.Fatalf("a made-up challenge: %v", err)
	}
	st, _ = w.svc.StartPasskeyLogin(ctx)
	*w.now = w.now.Add(5 * time.Minute)
	if _, _, err := w.svc.VerifyPasskeyLogin(ctx, st.Challenge, passkeyAnswer(f.lastPasskey, "pk-root", root)); !errors.Is(err, application.ErrPasskeyRejected) {
		t.Fatalf("an expired challenge: %v", err)
	}
	// A clone, whose counter went back.
	f.cloned = true
	if token, err := signIn(t, w, f, "pk-root", root); token != "" || !errors.Is(err, application.ErrPasskeyRejected) {
		t.Fatalf("a clone: %q %v", token, err)
	}
	f.cloned = false
	// A disabled account, whose passkey is kept.
	disabled := *w.now
	u := &domain.User{ID: "user-gone", Username: "gone", Roles: []string{"platform-admin"}, IdentitySource: domain.SourceLocal, DisabledAt: &disabled}
	if err := w.store.Create(ctx, u); err != nil {
		t.Fatal(err)
	}
	if ok, err := w.store.AddWebAuthnCredential(ctx, u.ID, domain.WebAuthnCredential{ID: []byte("pk-gone"), Data: []byte(`{}`), Kind: domain.KeyPasskey}, 5); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if token, err := signIn(t, w, f, "pk-gone", u.ID); token != "" || !errors.Is(err, application.ErrPasskeyRejected) {
		t.Fatalf("a disabled account: %q %v", token, err)
	}
	// Counter-proof: the same account, not disabled, signs in — the refusal above is the flag's.
	u2 := &domain.User{ID: "user-here", Username: "here", Roles: []string{"platform-admin"}, IdentitySource: domain.SourceLocal}
	if err := w.store.Create(ctx, u2); err != nil {
		t.Fatal(err)
	}
	if ok, err := w.store.AddWebAuthnCredential(ctx, u2.ID, domain.WebAuthnCredential{ID: []byte("pk-here"), Data: []byte(`{}`), Kind: domain.KeyPasskey}, 5); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if token, err := signIn(t, w, f, "pk-here", u2.ID); token == "" || err != nil {
		t.Fatalf("an account not disabled: %q %v", token, err)
	}
}

// An OIDC account is refused even if a passkey were found for it: its provider keeps the power to
// disable it.
func TestPasskey_AnOIDCAccountIsRefused(t *testing.T) {
	w, f, _ := passkeyWorld(t)
	ctx := context.Background()
	u := &domain.User{ID: "user-oidc", Username: "oidc:sub-1", Roles: []string{"platform-admin"}, IdentitySource: domain.SourceOIDC, ExternalSubject: "sub-1"}
	if err := w.store.Create(ctx, u); err != nil {
		t.Fatal(err)
	}
	if ok, err := w.store.AddWebAuthnCredential(ctx, u.ID, domain.WebAuthnCredential{ID: []byte("pk-oidc"), Data: []byte(`{}`), Kind: domain.KeyPasskey}, 5); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if token, err := signIn(t, w, f, "pk-oidc", u.ID); token != "" || !errors.Is(err, application.ErrPasskeyRejected) {
		t.Fatalf("an OIDC account: %q %v", token, err)
	}
}

// A directory account: its directory reads it again with the service account, and gives the roles
// of its groups now; gone or disabled there, refused; the directory down, no token and no refusal.
func TestPasskey_ADirectoryAccount_IsReadAgainFromItsDirectory(t *testing.T) {
	w, f, _ := passkeyWorld(t)
	ctx := context.Background()
	enrollKind(t, w, "ldap", "alice", "dir-pass", "pk-alice", application.KindPasskey)
	u, err := w.store.GetByExternalSubject(ctx, domain.SourceLDAP, "", w.dir.id.ID)
	if err != nil {
		t.Fatal(err)
	}
	asked := w.dir.asked

	token, err := signIn(t, w, f, "pk-alice", u.ID)
	if err != nil || token == "" || w.dir.lookup != 1 || w.dir.asked != asked {
		t.Fatalf("a directory account: %q %v, %d lookups, %d binds", token, err, w.dir.lookup, w.dir.asked-asked)
	}
	// Its groups changed in the directory: the token says so.
	w.dir.id.Groups = []string{dbasDN, adminsDN}
	w.svc.WithDirectory(w.dir, application.RoleMap{adminsDN: {"platform-admin"}, dbasDN: {"dba"}})
	token, err = signIn(t, w, f, "pk-alice", u.ID)
	_, _, roles, _, _, _, _ := w.tokens.Verify(token)
	if err != nil || len(roles) != 2 {
		t.Fatalf("roles read again: %v %v", roles, err)
	}
	// No group that maps a role: refused.
	w.dir.id.Groups = nil
	if token, err := signIn(t, w, f, "pk-alice", u.ID); token != "" || !errors.Is(err, application.ErrPasskeyRejected) {
		t.Fatalf("no role: %q %v", token, err)
	}
	w.dir.id.Groups = []string{adminsDN}
	w.dir.gone = true
	if token, err := signIn(t, w, f, "pk-alice", u.ID); token != "" || !errors.Is(err, application.ErrPasskeyRejected) {
		t.Fatalf("gone from the directory: %q %v", token, err)
	}
	w.dir.gone, w.dir.down = false, true
	if token, err := signIn(t, w, f, "pk-alice", u.ID); token != "" || err == nil || errors.Is(err, application.ErrPasskeyRejected) {
		t.Fatalf("the directory down: %q %v — want an error that is not a refusal", token, err)
	}
}

// ADR-0181 §5: a passkey names no identifier, so a lock on the password's identifier does not
// stop it — the holder keeps a way in while someone guesses.
func TestPasskey_PassesTheLockOfItsIdentifier(t *testing.T) {
	w, f, _ := passkeyWorld(t)
	ctx := context.Background()
	enrollKind(t, w, domain.SourceLocal, "root", "root-pass", "pk-root", application.KindPasskey)
	w.svc.WithLockout(w.store, []byte("test lockout key"), testLockout)
	for i := 0; i < testLockout.Threshold; i++ {
		_, _, _ = w.svc.Login(ctx, "root", "wrong")
	}
	if _, _, err := w.svc.Login(ctx, "root", "root-pass"); err == nil {
		t.Fatal("the identifier is not locked")
	} else if _, locked := lockedFor(err); !locked {
		t.Fatalf("the identifier is not locked: %v", err)
	}
	if token, err := signIn(t, w, f, "pk-root", userID(t, w, "root")); err != nil || token == "" {
		t.Fatalf("a passkey while the identifier is locked: %q %v", token, err)
	}
}

func TestPasskey_TheKindOfKey_AndASyncedOneIsShown(t *testing.T) {
	w, f, _ := passkeyWorld(t)
	ctx := context.Background()
	c := loginChallenge(t, w, "root", "root-pass")
	ec, _, _ := w.svc.IssueEnrollmentCode(ctx, "admin-cli", domain.SourceLocal, "root")
	for _, bad := range []struct{ factor, kind string }{{application.FactorWebAuthn, "platform-key"}, {application.FactorTOTP, application.KindPasskey}} {
		if _, err := w.svc.StartEnrollment(ctx, c.Challenge, ec, bad.factor, bad.kind); !errors.Is(err, application.ErrKind) {
			t.Fatalf("%+v: %v", bad, err)
		}
	}
	f.synced = true
	if _, err := w.svc.StartEnrollment(ctx, c.Challenge, ec, application.FactorWebAuthn, application.KindPasskey); err != nil {
		t.Fatalf("the challenge was used by a refusal: %v", err)
	}
	ch, _ := w.store.GetChallenge(ctx, hashOf(c.Challenge))
	if _, _, err := w.svc.ConfirmWebAuthnEnrollment(ctx, c.Challenge, answer(ch.WebAuthnSession, "pk-root"), ""); err != nil {
		t.Fatal(err)
	}
	d, err := w.svc.MyDevices(ctx, userID(t, w, "root"))
	if err != nil || len(d.Devices) != 1 || d.Devices[0].Kind != application.DeviceKindPasskey || !d.Devices[0].BackupEligible || !d.Devices[0].BackedUp {
		t.Fatalf("devices: %+v %v", d, err)
	}
	keys, err := w.svc.WebAuthnKeys(ctx, "root")
	if err != nil || len(keys) != 1 || keys[0].Kind != domain.KeyPasskey {
		t.Fatalf("the administrator's list: %+v %v", keys, err)
	}
	// A passkey is a second factor too (ADR-0176 §7).
	login := loginChallenge(t, w, "root", "root-pass")
	lc, _ := w.store.GetChallenge(ctx, hashOf(login.Challenge))
	if token, _, err := w.svc.VerifyWebAuthn(ctx, login.Challenge, answer(lc.WebAuthnSession, "pk-root")); err != nil || token == "" {
		t.Fatalf("a passkey as a second factor: %v", err)
	}
}

// A start names no account, so beyond the Gateway's budget per address, the passkey logins under
// way are bounded.
func TestPasskey_TheLoginsUnderWayAreBounded(t *testing.T) {
	w, _, _ := passkeyWorld(t)
	ctx := context.Background()
	for i := 0; i < application.MaxPasskeyChallenges; i++ {
		if _, err := w.svc.StartPasskeyLogin(ctx); err != nil {
			t.Fatalf("start %d: %v", i, err)
		}
	}
	if _, err := w.svc.StartPasskeyLogin(ctx); !errors.Is(err, domain.ErrPasskeyChallengesFull) {
		t.Fatalf("past the bound: %v", err)
	}
	*w.now = w.now.Add(application.PasskeyChallengeTTL)
	if _, err := w.svc.StartPasskeyLogin(ctx); err != nil {
		t.Fatalf("once they expired: %v", err)
	}
}
