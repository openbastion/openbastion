package application_test

// ADR-0175: each key carries the name its holder gives it; the holder lists and renames their means
// of signing in; a name decides nothing, and a rename is written to the audit first.

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/refusalbudget"
	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

func TestDeviceName_IsNormalizedAndBounded(t *testing.T) {
	for _, c := range []struct{ raw, want string }{
		{"", ""}, // optional at enrollment
		{"  Clé USB du bureau  ", "Clé USB du bureau"}, // spaces at both ends
		{"Clé", "Clé"}, // NFC: one character, as typed or composed
		{strings.Repeat("é", 64), strings.Repeat("é", 64)},
	} {
		got, err := application.NormalizeDeviceName(c.raw)
		if err != nil || got != c.want {
			t.Errorf("%q: %q, %v; want %q", c.raw, got, err, c.want)
		}
	}
	for _, raw := range []string{
		"   ",                   // nothing left
		strings.Repeat("é", 65), // too long, in characters, not bytes
		"Clé\nUSB",              // a line break (Cc)
		"Clé\x00",               // NUL (Cc)
		"Clé ‮BSU",              // a bidirectional override (Cf)
		"Clé​",                  // a zero-width space (Cf)
		"Clé USB",               // a line separator (Zl)
		"Clé USB",               // a paragraph separator (Zp)
		"Cl\xff",                // not UTF-8
	} {
		if got, err := application.NormalizeDeviceName(raw); !errors.Is(err, application.ErrDeviceName) {
			t.Errorf("%q: %q, %v; want ErrDeviceName", raw, got, err)
		}
	}
}

// enrollNamed enrolls key for user with name, as enrollKey does.
func enrollNamed(t *testing.T, w *mfaWorld, user, pw, key, name string) error {
	t.Helper()
	ctx := context.Background()
	c := loginChallenge(t, w, user, pw)
	ec, _, err := w.svc.IssueEnrollmentCode(ctx, "admin-cli", domain.SourceLocal, user)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.StartEnrollment(ctx, c.Challenge, ec, application.FactorWebAuthn, ""); err != nil {
		t.Fatal(err)
	}
	ch, _ := w.store.GetChallenge(ctx, hashOf(c.Challenge))
	_, _, err = w.svc.ConfirmWebAuthnEnrollment(ctx, c.Challenge, answer(ch.WebAuthnSession, key), name)
	return err
}

func userID(t *testing.T, w *mfaWorld, username string) string {
	t.Helper()
	u, err := w.store.GetByUsername(context.Background(), username)
	if err != nil {
		t.Fatal(err)
	}
	return u.ID
}

func TestDevices_ANameIsGivenAtEnrollment_AndOneOutOfBoundsUsesNothing(t *testing.T) {
	w, _ := strictWorld(t)
	ctx := context.Background()
	// Out of bounds: refused before the challenge, the key, or the enrollment code is touched.
	c := loginChallenge(t, w, "root", "root-pass")
	ec, _, _ := w.svc.IssueEnrollmentCode(ctx, "admin-cli", domain.SourceLocal, "root")
	if _, err := w.svc.StartEnrollment(ctx, c.Challenge, ec, application.FactorWebAuthn, ""); err != nil {
		t.Fatal(err)
	}
	ch, _ := w.store.GetChallenge(ctx, hashOf(c.Challenge))
	if _, _, err := w.svc.ConfirmWebAuthnEnrollment(ctx, c.Challenge, answer(ch.WebAuthnSession, "k1"), "Clé\nUSB"); !errors.Is(err, application.ErrDeviceName) {
		t.Fatalf("a name with a line break: %v", err)
	}
	if keys, _ := w.store.WebAuthnCredentials(ctx, userID(t, w, "root")); len(keys) != 0 {
		t.Fatalf("a key was kept: %d", len(keys))
	}
	// The same challenge and code still end the enrollment, with a name in bounds.
	if _, _, err := w.svc.ConfirmWebAuthnEnrollment(ctx, c.Challenge, answer(ch.WebAuthnSession, "k1"), " YubiKey 5 "); err != nil {
		t.Fatalf("the same enrollment, a good name: %v", err)
	}
	d, err := w.svc.MyDevices(ctx, userID(t, w, "root"))
	if err != nil || len(d.Devices) != 1 || d.Devices[0].Name != "YubiKey 5" || d.Devices[0].Kind != application.DeviceKindSecurityKey {
		t.Fatalf("devices: %+v %v", d, err)
	}
}

func TestDevices_TheListSaysNothingOfTheCredentialIdentifier_AndAnUnknownAccountHasNone(t *testing.T) {
	w, f := strictWorld(t)
	ctx := context.Background()
	enrollKey(t, w, f, "root", "root-pass", "credential-root-1")
	d, err := w.svc.MyDevices(ctx, userID(t, w, "root"))
	if err != nil || !d.Exists || !d.Active || len(d.Devices) != 1 {
		t.Fatalf("%+v %v", d, err)
	}
	id := d.Devices[0].ID
	raw := base64.RawURLEncoding.EncodeToString([]byte("credential-root-1"))
	if len(id) != 24 || !strings.HasPrefix(id, "k_") || strings.Contains(id, raw) || strings.Contains(id, "credential") {
		t.Fatalf("the identifier %q carries the credential's", id)
	}
	if d.Devices[0].Name != "" || d.Devices[0].CreatedAt.IsZero() {
		t.Fatalf("a key enrolled without a name: %+v", d.Devices[0])
	}
	unknown, err := w.svc.MyDevices(ctx, "no-such-user")
	if err != nil || unknown.Exists || unknown.Active || unknown.Devices != nil {
		t.Fatalf("an unknown account: %+v %v", unknown, err)
	}
}

func TestDevices_ARenameIsWrittenFirst_TheAuditDownNothingChanges(t *testing.T) {
	w, f := strictWorld(t)
	a := &fakeAudit{}
	w.svc.WithAudit(a, refusalbudget.New(3, 1))
	ctx := context.Background()
	enrollKey(t, w, f, "root", "root-pass", "k1")
	root := userID(t, w, "root")
	d, _ := w.svc.MyDevices(ctx, root)
	id := d.Devices[0].ID

	a.down = true
	if err := w.svc.RenameDevice(ctx, root, id, "Bureau"); !errors.Is(err, application.ErrAuditUnavailable) {
		t.Fatalf("the audit down: %v", err)
	}
	if d, _ := w.svc.MyDevices(ctx, root); d.Devices[0].Name != "" {
		t.Fatalf("renamed without its audit: %q", d.Devices[0].Name)
	}
	a.down = false
	if err := w.svc.RenameDevice(ctx, root, id, "  Bureau "); err != nil {
		t.Fatal(err)
	}
	if d, _ := w.svc.MyDevices(ctx, root); d.Devices[0].Name != "Bureau" {
		t.Fatalf("name %q", d.Devices[0].Name)
	}
	if !strings.Contains(a.actions(), application.ActionDeviceRenamed+":root/"+id) {
		t.Fatalf("audit: %s", a.actions())
	}
	// A login keeps the name: it changes the counter and the last use only.
	if err := keyLogin(t, w, "root", "root-pass", "k1"); err != nil {
		t.Fatal(err)
	}
	if d, _ := w.svc.MyDevices(ctx, root); d.Devices[0].Name != "Bureau" || d.Devices[0].LastUsedAt.IsZero() {
		t.Fatalf("after a login: %+v", d.Devices[0])
	}
	// The administrator's list shows it too.
	keys, err := w.svc.WebAuthnKeys(ctx, "root")
	if err != nil || len(keys) != 1 || keys[0].Name != "Bureau" {
		t.Fatalf("the administrator's list: %+v %v", keys, err)
	}
}

func TestDevices_OnlyTheHolderRenames_AndOnlyWithinBounds(t *testing.T) {
	w, f := strictWorld(t)
	ctx := context.Background()
	enrollKey(t, w, f, "root", "root-pass", "k-root")
	// dba holds a role that requires a factor: a key of its own.
	enrollKey(t, w, f, "dba", "dba-pass", "k-dba")
	root, dba := userID(t, w, "root"), userID(t, w, "dba")
	rootDevices, _ := w.svc.MyDevices(ctx, root)
	rootKey := rootDevices.Devices[0].ID

	if err := w.svc.RenameDevice(ctx, dba, rootKey, "pris"); !errors.Is(err, application.ErrUnknownDevice) {
		t.Fatalf("another account's key: %v", err)
	}
	if err := w.svc.RenameDevice(ctx, "no-such-user", rootKey, "pris"); !errors.Is(err, application.ErrUnknownDevice) {
		t.Fatalf("an unknown account: %v", err)
	}
	if err := w.svc.RenameDevice(ctx, root, "k_AAAAAAAAAAAAAAAAAAAAAA", "x"); !errors.Is(err, application.ErrUnknownDevice) {
		t.Fatalf("an unknown key: %v", err)
	}
	for _, bad := range []string{"", "   ", "a‮b", strings.Repeat("x", 65)} {
		if err := w.svc.RenameDevice(ctx, root, rootKey, bad); !errors.Is(err, application.ErrDeviceName) {
			t.Fatalf("%q: %v", bad, err)
		}
	}
	if d, _ := w.svc.MyDevices(ctx, root); d.Devices[0].Name != "" {
		t.Fatalf("root's key renamed: %q", d.Devices[0].Name)
	}
}
