package application_test

// ADR-0181 §5: a locked identifier is passed by a right password together with a trusted device
// of the account it names, and by nothing else. Each attack below gets the lock's own answer —
// the same as with no cookie at all — so the lock tells nothing about the password; a made-up
// cookie never makes the service ask the directory; and the identifier stays locked for whoever
// is failing on purpose.

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
)

type lockedWorld struct {
	*mfaWorld
	audit *fakeAudit
}

// lockedTrusted: root (a role that requires the second factor) holds a trusted device, and so
// does admin2; then root's identifier is locked by three wrong passwords.
func lockedTrusted(t *testing.T) (w lockedWorld, rootCookie, otherCookie string) {
	t.Helper()
	mw, a := audited(t)
	w = lockedWorld{mw, a}
	ctx := context.Background()
	w.svc.WithLockout(w.store, []byte("test lockout key"), testLockout)
	if err := w.svc.WithTrustedDevices(w.store, 7); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.CreateUser(ctx, "admin-cli", "admin2", "Admin 2", "admin2-pass", []string{"platform-admin"}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"root", "admin2"} {
		u, _ := w.store.GetByUsername(ctx, name)
		cookie, err := w.svc.CreateTrustedDevice(ctx, u.ID, "Laptop")
		if err != nil {
			t.Fatal(err)
		}
		if name == "root" {
			rootCookie = cookie
		} else {
			otherCookie = cookie
		}
	}
	w.lock(t, "root")
	return w, rootCookie, otherCookie
}

func (w lockedWorld) lock(t *testing.T, name string) {
	t.Helper()
	for i := 0; i < testLockout.Threshold; i++ {
		_, _, _ = w.svc.Login(context.Background(), name, "wrong")
	}
	if _, _, err := w.svc.Login(context.Background(), name, name+"-pass"); !isLocked(err) {
		t.Fatalf("%s is not locked: %v", name, err)
	}
}

func isLocked(err error) bool {
	var locked *application.LockedError
	return errors.As(err, &locked)
}

func TestLockThroughTrustedDevice_TheRightPasswordWithTheAccountsDevicePasses(t *testing.T) {
	w, cookie, _ := lockedTrusted(t)
	token, _, err := w.svc.LoginWithTrustedDevice(context.Background(), "root", "root-pass", cookie)
	if err != nil || token == "" {
		t.Fatalf("the holder with their trusted device: %v", err)
	}
	if _, username, _, _, _, _, err := w.tokens.Verify(token); err != nil || username != "root" {
		t.Fatalf("the token: %s %v", username, err)
	}
	saysSecondFactor(t, w.tokens, token, false)
	if !strings.Contains(w.audit.actions(), application.ActionLogin+":") {
		t.Fatalf("the login is not in the audit: %s", w.audit.actions())
	}
	// The holder's way in does not lift the lock for the one failing on purpose.
	if _, _, err := w.svc.Login(context.Background(), "root", "root-pass"); !isLocked(err) {
		t.Fatalf("after the holder's login, the identifier is no longer locked: %v", err)
	}
}

func TestLockThroughTrustedDevice_EveryOtherAttemptGetsTheLocksOwnAnswer(t *testing.T) {
	w, cookie, other := lockedTrusted(t)
	ctx := context.Background()
	_, _, without := w.svc.Login(ctx, "root", "root-pass")
	var want *application.LockedError
	if !errors.As(without, &want) {
		t.Fatalf("without a cookie: %v", without)
	}
	made := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	for name, c := range map[string]struct{ user, password, cookie string }{
		"a wrong password with the account's device": {"root", "wrong", cookie},
		"another account's device":                   {"root", "root-pass", other},
		"a made-up cookie":                           {"root", "root-pass", made},
		"a cookie out of shape":                      {"root", "root-pass", "not-a-cookie"},
		"an identifier with no account":              {"nobody", "root-pass", cookie},
	} {
		if c.user == "nobody" {
			w.lock(t, "nobody")
		}
		token, _, err := w.svc.LoginWithTrustedDevice(ctx, c.user, c.password, c.cookie)
		var got *application.LockedError
		if token != "" || !errors.As(err, &got) || got.RetryAfterSeconds() > want.RetryAfterSeconds() || got.RetryAfterSeconds() < want.RetryAfterSeconds()-1 {
			t.Fatalf("%s: token=%t %v, want the lock's own answer (%v)", name, token != "", err, want)
		}
	}
}

func TestLockThroughTrustedDevice_ARevokedDeviceOrAStrictRoleDoesNotPass(t *testing.T) {
	w, cookie, _ := lockedTrusted(t)
	ctx := context.Background()
	root, _ := w.store.GetByUsername(ctx, "root")
	devices, err := w.svc.MyDevices(ctx, root.ID)
	if err != nil {
		t.Fatal(err)
	}
	// A role made strict since the device was trusted: only the passkey passes its lock.
	w.svc.WithWebAuthn(&fakeWebAuthn{}, []string{"platform-admin"})
	failures := &countingFailures{InMemoryStore: w.store}
	w.svc.WithLockout(failures, []byte("test lockout key"), testLockout)
	if token, _, err := w.svc.LoginWithTrustedDevice(ctx, "root", "root-pass", cookie); token != "" || !isLocked(err) {
		t.Fatalf("a strict role passed its lock with a trusted device: %v", err)
	}
	if _, _, err := w.svc.LoginWithTrustedDevice(ctx, "root", "wrong", cookie); !isLocked(err) || failures.recorded != 0 {
		t.Fatalf("a strict role's device had its password checked: %v, %d failures", err, failures.recorded)
	}
	w.svc.WithWebAuthn(&fakeWebAuthn{}, nil)
	var id string
	for _, d := range devices.Devices {
		if d.Kind == "trusted-device" {
			id = d.ID
		}
	}
	if err := w.svc.RevokeTrustedDevice(ctx, root.ID, id); err != nil {
		t.Fatal(err)
	}
	if token, _, err := w.svc.LoginWithTrustedDevice(ctx, "root", "root-pass", cookie); token != "" || !isLocked(err) {
		t.Fatalf("a revoked device passed the lock: %v", err)
	}
}

// countingFailures counts the failures recorded, the lock's repository otherwise unchanged.
type countingFailures struct {
	*infrastructure.InMemoryStore
	recorded int
}

func (c *countingFailures) RecordFailure(ctx context.Context, mac []byte, now time.Time, p domain.LockoutPolicy) (time.Time, error) {
	c.recorded++
	return c.InMemoryStore.RecordFailure(ctx, mac, now, p)
}

func TestLockThroughTrustedDevice_AWrongPasswordBehindALiveCookieCounts_AnyOtherDoesNot(t *testing.T) {
	w, cookie, other := lockedTrusted(t)
	ctx := context.Background()
	failures := &countingFailures{InMemoryStore: w.store}
	w.svc.WithLockout(failures, []byte("test lockout key"), testLockout)
	if _, _, err := w.svc.LoginWithTrustedDevice(ctx, "root", "wrong", cookie); !isLocked(err) {
		t.Fatalf("a wrong password behind root's device: %v", err)
	}
	if failures.recorded != 1 {
		t.Fatalf("a wrong password behind a live cookie recorded %d failures, want 1", failures.recorded)
	}
	// Behind no cookie, a made-up one or another account's, the password is not even checked:
	// nothing is counted (ADR-0181 §6), and nothing is learnt.
	made := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	for _, c := range []string{"", made, other} {
		if _, _, err := w.svc.LoginWithTrustedDevice(ctx, "root", "wrong", c); !isLocked(err) {
			t.Fatalf("%q: %v", c, err)
		}
	}
	if failures.recorded != 1 {
		t.Fatalf("a refusal of the lock itself was counted: %d", failures.recorded)
	}
}

func TestLockThroughTrustedDevice_ADirectoryAccount_TheDirectoryIsAskedOnlyForItsOwnDevice(t *testing.T) {
	w := mfaService(t)
	ctx := context.Background()
	w.svc.WithLockout(w.store, []byte("test lockout key"), testLockout)
	if err := w.svc.WithTrustedDevices(w.store, 7); err != nil {
		t.Fatal(err)
	}
	// alice's first login makes her account (her role requires a second factor: a challenge).
	if token, _, err := w.svc.LoginLDAP(ctx, "", "alice", "dir-pass"); token != "" || err == nil {
		t.Fatalf("first login: %v", err)
	}
	alice, err := w.store.GetByExternalSubject(ctx, domain.SourceLDAP, "", w.dir.id.ID)
	if err != nil {
		t.Fatal(err)
	}
	cookie, err := w.svc.CreateTrustedDevice(ctx, alice.ID, "Laptop")
	if err != nil {
		t.Fatal(err)
	}
	root, _ := w.store.GetByUsername(ctx, "root")
	rootCookie, err := w.svc.CreateTrustedDevice(ctx, root.ID, "Laptop")
	if err != nil {
		t.Fatal(err)
	}
	// Another account of the same directory, with its own device.
	bob := &domain.User{ID: "user_ldap_bob", Username: "ldap:bob-guid", DisplayName: "Bob", Roles: []string{"platform-admin"},
		IdentitySource: domain.SourceLDAP, ExternalSubject: "bob-guid"}
	if err := w.store.Create(ctx, bob); err != nil {
		t.Fatal(err)
	}
	bobCookie, err := w.svc.CreateTrustedDevice(ctx, bob.ID, "Laptop")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < testLockout.Threshold; i++ {
		_, _, _ = w.svc.LoginLDAP(ctx, "", "alice", "wrong")
	}
	asked := w.dir.asked
	for name, c := range map[string]string{
		"no cookie":                "",
		"a made-up cookie":         base64.RawURLEncoding.EncodeToString(make([]byte, 32)),
		"a local account's device": rootCookie,
	} {
		if token, _, err := w.svc.LoginLDAPWithTrustedDevice(ctx, "", "alice", "dir-pass", c); token != "" || !isLocked(err) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if w.dir.asked != asked {
		t.Fatalf("the directory was asked %d times for cookies that are not alice's", w.dir.asked-asked)
	}
	// The directory vouches for alice, not for the holder of this device.
	if token, _, err := w.svc.LoginLDAPWithTrustedDevice(ctx, "", "alice", "dir-pass", bobCookie); token != "" || !isLocked(err) {
		t.Fatalf("alice's password with bob's device: %v", err)
	}
	if token, _, err := w.svc.LoginLDAPWithTrustedDevice(ctx, "", "alice", "wrong", cookie); token != "" || !isLocked(err) {
		t.Fatalf("a wrong password with alice's device: %v", err)
	}
	// The directory now gives alice a strict role, which her account does not say yet: refused.
	if err := w.store.UpdateIdentity(ctx, alice.ID, "Alice", []string{"dba"}); err != nil {
		t.Fatal(err)
	}
	w.svc.WithWebAuthn(&fakeWebAuthn{}, []string{"platform-admin"})
	if token, _, err := w.svc.LoginLDAPWithTrustedDevice(ctx, "", "alice", "dir-pass", cookie); token != "" || !isLocked(err) {
		t.Fatalf("a role the directory makes strict passed the lock: %v", err)
	}
	w.svc.WithWebAuthn(&fakeWebAuthn{}, nil)
	token, _, err := w.svc.LoginLDAPWithTrustedDevice(ctx, "", "alice", "dir-pass", cookie)
	if err != nil || token == "" {
		t.Fatalf("alice with her device: %v", err)
	}
	// alice's device does not open root's locked local identifier.
	for i := 0; i < testLockout.Threshold; i++ {
		_, _, _ = w.svc.Login(ctx, "root", "wrong")
	}
	if token, _, err := w.svc.LoginWithTrustedDevice(ctx, "root", "root-pass", cookie); token != "" || !isLocked(err) {
		t.Fatalf("a directory account's device opened a local identifier: %v", err)
	}
}
