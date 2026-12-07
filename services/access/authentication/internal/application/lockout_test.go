package application_test

// ADR-0181: the server locks a login identifier after too many failures, whether an account holds
// it or not; while it is locked everything is refused, a right password included; a successful
// login starts the count again; the lock's start is audited; an administrator lifts it.

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/refusalbudget"
	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
)

var testLockout = domain.LockoutPolicy{Threshold: 3, Window: 15 * time.Minute, Duration: 15 * time.Minute}

// locking is mfaService with the lock on and the audit recorded.
func locking(t *testing.T) (*mfaWorld, *fakeAudit) {
	t.Helper()
	w := mfaService(t)
	a := &fakeAudit{}
	w.svc.WithAudit(a, refusalbudget.New(100, 100)).WithLockout(w.store, []byte("test lockout key"), testLockout)
	return w, a
}

func lockedFor(err error) (time.Duration, bool) {
	var l *application.LockedError
	if !errors.As(err, &l) {
		return 0, false
	}
	return l.RetryAfter, true
}

func TestLockout_TheThresholdLocks_AndARightPasswordIsRefusedUntilTheLockEnds(t *testing.T) {
	w, _ := locking(t)
	ctx := context.Background()
	for _, typed := range []string{"dba", "DBA", " dba "} { // one identifier, however typed
		if _, _, err := w.svc.Login(ctx, typed, "wrong"); !errors.Is(err, application.ErrInvalidCredentials) {
			t.Fatalf("%q: %v", typed, err)
		}
	}
	*w.now = w.now.Add(time.Minute)
	_, _, err := w.svc.Login(ctx, "dba", "dba-pass")
	if left, ok := lockedFor(err); !ok || left != 14*time.Minute {
		t.Fatalf("the right password while locked: %v", err)
	}
	var l *application.LockedError
	errors.As(err, &l)
	if l.RetryAfterSeconds() != 14*60 {
		t.Fatalf("Retry-After %d", l.RetryAfterSeconds())
	}
	// Another identifier is not locked.
	if token, _, err := w.svc.Login(ctx, "root", "wrong"); token != "" || !errors.Is(err, application.ErrInvalidCredentials) {
		t.Fatalf("root: %v", err)
	}
	*w.now = w.now.Add(14 * time.Minute)
	if token, _, err := w.svc.Login(ctx, "dba", "dba-pass"); err != nil || token == "" {
		t.Fatalf("after the lock: %v", err)
	}
}

func TestLockout_AnIdentifierWithoutAnAccountLocksTheSame_SoTheLockSaysNothingOfWhoExists(t *testing.T) {
	w, _ := locking(t)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		_, _, errGhost := w.svc.Login(ctx, "ghost", "wrong")
		_, _, errDBA := w.svc.Login(ctx, "dba", "wrong")
		if errGhost.Error() != errDBA.Error() {
			t.Fatalf("failure %d: %v / %v", i, errGhost, errDBA)
		}
	}
	_, _, errGhost := w.svc.Login(ctx, "ghost", "whatever")
	_, _, errDBA := w.svc.Login(ctx, "dba", "dba-pass")
	g, okG := lockedFor(errGhost)
	d, okD := lockedFor(errDBA)
	if !okG || !okD || g != d {
		t.Fatalf("locked: %v (%s) / %v (%s)", errGhost, g, errDBA, d)
	}
}

func TestLockout_ASuccessfulLoginStartsTheCountAgain_AndAPastWindowToo(t *testing.T) {
	w, _ := locking(t)
	ctx := context.Background()
	fail := func(n int) {
		for i := 0; i < n; i++ {
			if _, _, err := w.svc.Login(ctx, "dba", "wrong"); !errors.Is(err, application.ErrInvalidCredentials) {
				t.Fatalf("failure: %v", err)
			}
		}
	}
	fail(2)
	if _, _, err := w.svc.Login(ctx, "dba", "dba-pass"); err != nil {
		t.Fatal(err)
	}
	fail(2)
	*w.now = w.now.Add(15 * time.Minute) // the window of these two is past
	fail(2)
	if _, _, err := w.svc.Login(ctx, "dba", "dba-pass"); err != nil {
		t.Fatalf("2 + success + 2, then a past window and 2: %v", err)
	}
}

func TestLockout_AWrongSecondFactorCounts_AndAChallengeTakenBeforeTheLockIsRefused(t *testing.T) {
	w, _ := locking(t)
	ctx := context.Background()
	// root holds a role that requires a second factor and has none: an enrollment challenge, which
	// a wrong administrator's code fails.
	early := w.challenge(t, "root", "root-pass", domain.MFAEnroll)
	for i := 0; i < 3; i++ {
		c := w.challenge(t, "root", "root-pass", domain.MFAEnroll)
		if _, err := w.svc.StartEnrollment(ctx, c, "not-the-code", application.FactorTOTP, ""); !errors.Is(err, application.ErrMFARejected) {
			t.Fatalf("a wrong enrollment code: %v", err)
		}
	}
	if _, _, err := w.svc.Login(ctx, "root", "root-pass"); err == nil {
		t.Fatal("logged in while locked")
	} else if _, ok := lockedFor(err); !ok {
		t.Fatalf("the password after three wrong second factors: %v", err)
	}
	ec, _, err := w.svc.IssueEnrollmentCode(ctx, "admin-cli", domain.SourceLocal, "root")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.StartEnrollment(ctx, early, ec, application.FactorTOTP, ""); err == nil {
		t.Fatal("a challenge taken before the lock went on")
	} else if _, ok := lockedFor(err); !ok {
		t.Fatalf("a challenge taken before the lock, with the right code: %v", err)
	}
}

func TestLockout_TheDirectoryIsNotAskedForALockedIdentifier_AndItsIdentifiersAreItsOwn(t *testing.T) {
	svc, d, store, _ := ldapService(t)
	now := time.Now().UTC()
	svc.WithClock(func() time.Time { return now }).WithLockout(store, []byte("test lockout key"), testLockout)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if _, _, err := svc.LoginLDAP(ctx, "", "alice", "wrong"); !errors.Is(err, application.ErrDirectoryRejected) {
			t.Fatalf("a wrong directory password: %v", err)
		}
	}
	asked := d.asked
	if _, _, err := svc.LoginLDAP(ctx, "", "Alice", "s3cret pass"); err == nil {
		t.Fatal("logged in while locked")
	} else if _, ok := lockedFor(err); !ok || d.asked != asked {
		t.Fatalf("locked: %v, the directory asked %d more times", err, d.asked-asked)
	}
	// A local account of the same name is another identifier.
	if _, _, err := svc.Login(ctx, "alice", "x"); !errors.Is(err, application.ErrInvalidCredentials) {
		t.Fatalf("local alice: %v", err)
	}
	d.down = true // a directory that does not answer is no failure of the identifier
	now = now.Add(15 * time.Minute)
	for i := 0; i < 5; i++ {
		if _, _, err := svc.LoginLDAP(ctx, "", "alice", "s3cret pass"); err == nil || errors.Is(err, application.ErrDirectoryRejected) {
			t.Fatalf("the directory down: %v", err)
		}
	}
	d.down = false
	if _, _, err := svc.LoginLDAP(ctx, "", "alice", "s3cret pass"); err != nil {
		t.Fatalf("after the lock and an outage: %v", err)
	}
}

func TestLockout_TheLocksStartIsAuditedOnce_WithTheAccountWhenOneHoldsTheIdentifier(t *testing.T) {
	w, a := locking(t)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		_, _, _ = w.svc.Login(ctx, "dba", "wrong")
		_, _, _ = w.svc.Login(ctx, "ghost", "wrong")
	}
	for i := 0; i < 3; i++ { // refused while locked: nothing more is written about the lock
		_, _, _ = w.svc.Login(ctx, "dba", "dba-pass")
		_, _, _ = w.svc.Login(ctx, "ghost", "wrong")
	}
	got := a.actions()
	if strings.Count(got, application.ActionIdentifierLocked) != 2 ||
		!strings.Contains(got, application.ActionIdentifierLocked+":dba") ||
		!strings.Contains(got, application.ActionIdentifierLocked+":local:ghost") {
		t.Fatalf("audit: %s", got)
	}
	if strings.Contains(got, "wrong") || strings.Contains(got, "dba-pass") {
		t.Fatalf("a password in the audit: %s", got)
	}
	// The audit down: the lock holds all the same.
	a.down = true
	for i := 0; i < 3; i++ {
		_, _, _ = w.svc.Login(ctx, "root", "wrong")
	}
	if _, _, err := w.svc.Login(ctx, "root", "root-pass"); err == nil {
		t.Fatal("the lock went with the audit")
	} else if _, ok := lockedFor(err); !ok {
		t.Fatalf("the audit down: %v", err)
	}
}

// failingFailures is a repository that cannot be read nor written.
type failingFailures struct{ domain.LoginFailureRepository }

func (failingFailures) LockedUntil(context.Context, []byte, time.Time) (time.Time, error) {
	return time.Time{}, errors.New("pq: connection refused")
}
func (failingFailures) RecordFailure(context.Context, []byte, time.Time, domain.LockoutPolicy) (time.Time, error) {
	return time.Time{}, errors.New("pq: connection refused")
}

func TestLockout_TheCountUnavailableRefusesTheLogin_NeverLetsItThroughUnchecked(t *testing.T) {
	w := mfaService(t)
	w.svc.WithLockout(failingFailures{}, []byte("k"), testLockout)
	if token, _, err := w.svc.Login(context.Background(), "dba", "dba-pass"); token != "" || !errors.Is(err, application.ErrLockoutUnavailable) {
		t.Fatalf("a right password, the count unreadable: %q %v", token, err)
	}
}

// recordingFailures keeps the identifiers the service hands to the repository.
type recordingFailures struct {
	*infrastructure.InMemoryStore
	macs [][]byte
}

func (r *recordingFailures) RecordFailure(ctx context.Context, mac []byte, now time.Time, p domain.LockoutPolicy) (time.Time, error) {
	r.macs = append(r.macs, append([]byte(nil), mac...))
	return r.InMemoryStore.RecordFailure(ctx, mac, now, p)
}

func TestLockout_TheIdentifierIsKeptAsAKeyedMAC_NeverAsTyped(t *testing.T) {
	w := mfaService(t)
	rec := &recordingFailures{InMemoryStore: infrastructure.NewInMemoryStore()}
	w.svc.WithLockout(rec, []byte("key one"), testLockout)
	ctx := context.Background()
	secret := "Correct-Horse-Battery"
	_, _, _ = w.svc.Login(ctx, secret, "x") // a password typed in the identifier's field
	_, _, _ = w.svc.Login(ctx, "  correct-horse-battery ", "x")
	if len(rec.macs) != 2 || len(rec.macs[0]) != 32 || !bytes.Equal(rec.macs[0], rec.macs[1]) {
		t.Fatalf("macs %x", rec.macs)
	}
	if bytes.Contains(bytes.ToLower(rec.macs[0]), []byte("horse")) {
		t.Fatal("the identifier is in what is kept")
	}
	// Under another key, another MAC: the table says nothing without the key.
	w.svc.WithLockout(rec, []byte("key two"), testLockout)
	_, _, _ = w.svc.Login(ctx, secret, "x")
	if bytes.Equal(rec.macs[2], rec.macs[0]) {
		t.Fatal("the same MAC under another key")
	}
}

func TestLockout_AnAdministratorUnlocks_WrittenFirst(t *testing.T) {
	w, a := locking(t)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		_, _, _ = w.svc.Login(ctx, "dba", "wrong")
	}
	a.down = true
	if _, err := w.svc.Unlock(ctx, "admin-cli", domain.SourceLocal, "DBA"); !errors.Is(err, application.ErrAuditUnavailable) {
		t.Fatalf("the audit down: %v", err)
	}
	if _, _, err := w.svc.Login(ctx, "dba", "dba-pass"); err == nil {
		t.Fatal("unlocked without its audit")
	}
	a.down = false
	for _, bad := range []struct{ source, name string }{{"oidc", "dba"}, {"ldap:unknown", "dba"}, {domain.SourceLocal, ""}, {domain.SourceLocal, "a\nb"}} {
		if _, err := w.svc.Unlock(ctx, "admin-cli", bad.source, bad.name); !errors.Is(err, application.ErrUnknownSource) {
			t.Fatalf("%+v: %v", bad, err)
		}
	}
	if cleared, err := w.svc.Unlock(ctx, "admin-cli", domain.SourceLocal, " DBA "); err != nil || !cleared {
		t.Fatalf("unlock: %t %v", cleared, err)
	}
	if !strings.Contains(a.actions(), application.ActionIdentifierUnlocked+":local:"+" DBA ") {
		t.Fatalf("audit: %s", a.actions())
	}
	if token, _, err := w.svc.Login(ctx, "dba", "dba-pass"); err != nil || token == "" {
		t.Fatalf("after the unlock: %v", err)
	}
	if cleared, err := w.svc.Unlock(ctx, "admin-cli", domain.SourceLocal, "nobody"); err != nil || cleared {
		t.Fatalf("nothing to clear: %t %v", cleared, err)
	}
	off := mfaService(t)
	if _, err := off.svc.Unlock(ctx, "admin-cli", domain.SourceLocal, "dba"); !errors.Is(err, application.ErrLockoutOff) {
		t.Fatalf("the lock off: %v", err)
	}
}

func TestLockout_TheConfigurationIsBounded_OnByDefault_ZeroIsOff(t *testing.T) {
	env := func(kv ...string) func(string) (string, bool) {
		m := map[string]string{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
	}
	p, err := application.ParseLockoutConfig(env())
	if err != nil || p != (domain.LockoutPolicy{Threshold: 10, Window: 15 * time.Minute, Duration: 15 * time.Minute}) {
		t.Fatalf("defaults: %+v %v", p, err)
	}
	if p, err := application.ParseLockoutConfig(env("LOGIN_LOCKOUT_THRESHOLD", "0", "LOGIN_LOCKOUT_WINDOW", "nonsense")); err != nil || p.Threshold != 0 {
		t.Fatalf("off: %+v %v", p, err)
	}
	if p, err := application.ParseLockoutConfig(env("LOGIN_LOCKOUT_THRESHOLD", "5", "LOGIN_LOCKOUT_WINDOW", "1h", "LOGIN_LOCKOUT_DURATION", "24h")); err != nil || p.Threshold != 5 || p.Window != time.Hour || p.Duration != 24*time.Hour {
		t.Fatalf("set: %+v %v", p, err)
	}
	for _, bad := range [][]string{
		{"LOGIN_LOCKOUT_THRESHOLD", "2"}, {"LOGIN_LOCKOUT_THRESHOLD", "101"}, {"LOGIN_LOCKOUT_THRESHOLD", "-1"}, {"LOGIN_LOCKOUT_THRESHOLD", "ten"},
		{"LOGIN_LOCKOUT_WINDOW", "30s"}, {"LOGIN_LOCKOUT_WINDOW", "25h"}, {"LOGIN_LOCKOUT_WINDOW", "15"},
		{"LOGIN_LOCKOUT_DURATION", "59s"}, {"LOGIN_LOCKOUT_DURATION", "24h1s"},
	} {
		if p, err := application.ParseLockoutConfig(env(bad...)); err == nil {
			t.Fatalf("%v accepted: %+v", bad, p)
		}
	}
	k := application.LockoutKey([]byte("signing key"))
	if len(k) != 32 || bytes.Equal(k, []byte("signing key")) || !bytes.Equal(k, application.LockoutKey([]byte("signing key"))) || bytes.Equal(k, application.LockoutKey([]byte("other key"))) {
		t.Fatalf("derived key %x", k)
	}
}
