package application_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

func TestTrustedDevice_GrantedAfterTOTP_UsedAfterPassword_ExpiresWithoutSliding_Revocable(t *testing.T) {
	w := mfaService(t)
	if err := w.svc.WithTrustedDevices(w.store, 14); err != nil {
		t.Fatal(err)
	}
	secret := w.enroll(t)
	*w.now = w.now.Add(30 * time.Second) // TOTP steps are single-use, including the enrollment proof.
	ctx := context.Background()
	challenge := w.challenge(t, "root", "root-pass", domain.MFAVerify)
	token, _, cookie, err := w.svc.VerifyMFAWithTrustedDevice(ctx, challenge, code(t, secret, *w.now), true, "Laptop du bureau")
	if err != nil || token == "" || len(cookie) != 43 {
		t.Fatalf("trusted TOTP login: token=%t cookie length=%d err=%v", token != "", len(cookie), err)
	}
	saysSecondFactor(t, w.tokens, token, true)
	id := userID(t, w, "root")
	devices, err := w.svc.MyDevices(ctx, id)
	if err != nil || len(devices.Devices) != 1 || devices.Devices[0].Kind != "trusted-device" ||
		devices.Devices[0].Name != "Laptop du bureau" || !devices.Devices[0].ExpiresAt.Equal(w.now.Add(14*24*time.Hour)) {
		t.Fatalf("trusted device: %+v %v", devices, err)
	}
	// The password is still required; only the second factor is dispensed with.
	token, _, err = w.svc.LoginWithTrustedDevice(ctx, "root", "wrong", cookie)
	if token != "" || !errors.Is(err, application.ErrInvalidCredentials) {
		t.Fatalf("wrong password with a trusted cookie: token=%q err=%v", token, err)
	}
	token, _, err = w.svc.LoginWithTrustedDevice(ctx, "root", "root-pass", cookie)
	if token == "" || err != nil {
		t.Fatalf("trusted login: token=%t err=%v", token != "", err)
	}
	saysSecondFactor(t, w.tokens, token, false)
	// Use does not extend the fixed expiry.
	*w.now = w.now.Add(14*24*time.Hour + time.Second)
	if _, _, err := w.svc.LoginWithTrustedDevice(ctx, "root", "root-pass", cookie); err == nil {
		t.Fatal("an expired device bypassed MFA")
	} else {
		var challenge *application.MFAChallengeRequired
		if !errors.As(err, &challenge) {
			t.Fatalf("expired device: %v", err)
		}
	}
	// The expired record is not offered for revocation; the holder sees no active trust.
	devices, err = w.svc.MyDevices(ctx, id)
	if err != nil || len(devices.Devices) != 0 {
		t.Fatalf("expired device listed: %+v %v", devices, err)
	}
}

func TestTrustedDevice_CreateAuditFailureDoesNotIssueOrRetainDevice(t *testing.T) {
	w, audit := audited(t)
	if err := w.svc.WithTrustedDevices(w.store, 7); err != nil {
		t.Fatal(err)
	}
	audit.down = true
	id := userID(t, w, "root")
	cookie, err := w.svc.CreateTrustedDevice(context.Background(), id, "Browser")
	if cookie != "" || !errors.Is(err, application.ErrAuditUnavailable) {
		t.Fatalf("audit outage returned cookie %q or wrong error: %v", cookie, err)
	}
	devices, err := w.store.ListTrustedDevices(context.Background(), id, *w.now)
	if err != nil || len(devices) != 0 {
		t.Fatalf("device retained after audit failure: %+v %v", devices, err)
	}
}

func TestTrustedDevice_RevocationIsAccountBound_AndAuditFirst(t *testing.T) {
	w, audit := audited(t)
	if err := w.svc.WithTrustedDevices(w.store, 7); err != nil {
		t.Fatal(err)
	}
	secret := w.enroll(t)
	*w.now = w.now.Add(30 * time.Second)
	ctx := context.Background()
	challenge := w.challenge(t, "root", "root-pass", domain.MFAVerify)
	_, _, cookie, err := w.svc.VerifyMFAWithTrustedDevice(ctx, challenge, code(t, secret, *w.now), true, "Workstation")
	if err != nil {
		t.Fatal(err)
	}
	id := userID(t, w, "root")
	devices, _ := w.svc.MyDevices(ctx, id)
	deviceID := devices.Devices[0].ID
	if err := w.svc.RevokeTrustedDevice(ctx, userID(t, w, "dba"), deviceID); !errors.Is(err, application.ErrUnknownDevice) {
		t.Fatalf("another account's device: %v", err)
	}
	audit.down = true
	if err := w.svc.RevokeTrustedDevice(ctx, id, deviceID); !errors.Is(err, application.ErrAuditUnavailable) {
		t.Fatalf("audit down: %v", err)
	}
	devices, _ = w.svc.MyDevices(ctx, id)
	if len(devices.Devices) != 1 {
		t.Fatal("device was removed without its audit")
	}
	audit.down = false
	if err := w.svc.RevokeTrustedDevice(ctx, id, deviceID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.svc.LoginWithTrustedDevice(ctx, "root", "root-pass", cookie); err == nil {
		t.Fatal("a revoked cookie bypassed MFA")
	}
}

func TestTrustedDevice_MFAResetAlsoRevokesEveryBrowserTrust(t *testing.T) {
	w, _ := audited(t)
	if err := w.svc.WithTrustedDevices(w.store, 7); err != nil {
		t.Fatal(err)
	}
	secret := w.enroll(t)
	*w.now = w.now.Add(30 * time.Second)
	ctx := context.Background()
	challenge := w.challenge(t, "root", "root-pass", domain.MFAVerify)
	_, _, _, err := w.svc.VerifyMFAWithTrustedDevice(ctx, challenge, code(t, secret, *w.now), true, "Browser")
	if err != nil {
		t.Fatal(err)
	}
	id := userID(t, w, "root")
	devices, err := w.store.ListTrustedDevices(ctx, id, *w.now)
	if err != nil || len(devices) != 1 {
		t.Fatalf("before reset: %+v %v", devices, err)
	}
	if err := w.svc.ResetMFA(ctx, "security-admin", "root"); err != nil {
		t.Fatal(err)
	}
	devices, err = w.store.ListTrustedDevices(ctx, id, *w.now)
	if err != nil || len(devices) != 0 {
		t.Fatalf("MFA reset retained trusted devices: %+v %v", devices, err)
	}
}

func TestTrustedDevice_ConfigurationIsBoundedAndOffByDefault(t *testing.T) {
	w := mfaService(t)
	if err := w.svc.WithTrustedDevices(w.store, 31); err == nil {
		t.Fatal("accepted a duration above 30 days")
	}
	if err := w.svc.WithTrustedDevices(w.store, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.CreateTrustedDevice(context.Background(), userID(t, w, "root"), "Browser"); !errors.Is(err, application.ErrTrustedDevicesOff) {
		t.Fatalf("disabled trust: %v", err)
	}
}

func TestTrustedDevice_StrictRoleErasesPriorTrustAndStillRequiresWebAuthn(t *testing.T) {
	w, _ := strictWorld(t)
	if err := w.svc.WithTrustedDevices(w.store, 14); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	id := userID(t, w, "root")
	raw := make([]byte, 32)
	deviceID := make([]byte, 16)
	_, _ = rand.Read(raw)
	_, _ = rand.Read(deviceID)
	hash := sha256.Sum256(raw)
	now := *w.now
	if err := w.store.CreateTrustedDevice(ctx, domain.TrustedDevice{ID: deviceID, UserID: id, TokenHash: hash[:], Name: "old browser", CreatedAt: now, ExpiresAt: now.Add(14 * 24 * time.Hour)}, 10); err != nil {
		t.Fatal(err)
	}
	cookie := base64.RawURLEncoding.EncodeToString(raw)
	_, _, err := w.svc.LoginWithTrustedDevice(ctx, "root", "root-pass", cookie)
	var challenge *application.MFAChallengeRequired
	if !errors.As(err, &challenge) {
		t.Fatalf("strict role got a token or no challenge: %v", err)
	}
	devices, err := w.store.ListTrustedDevices(ctx, id, now)
	if err != nil || len(devices) != 0 {
		t.Fatalf("strict-role trust not erased: %+v %v", devices, err)
	}
}
