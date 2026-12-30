package application_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openbastion/openbastion/pkg/hostkey/sshcert"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

const convertedOnce = "adm|vault.ssh_authentication_set|acc_p|true"

func passwordAccount(id, user string) application.OnboardInput {
	in := certificateAccount(id)
	in.Username, in.SSHAuthentication, in.InitialSecret = user, domain.SSHPassword, []byte("pw-"+id)
	return in
}

// newConvertibleVault holds acc_p, rotated every 3 days by acc_root.
func newConvertibleVault(t *testing.T) *certificateVault {
	t.Helper()
	v, ctx := newCertificateVault(t), context.Background()
	scheduled := passwordAccount("acc_p", "app")
	scheduled.Policy, scheduled.RotationIntervalDays, scheduled.ReconciliationAccountID = domain.RotationScheduled, 3, "acc_root"
	for _, in := range []application.OnboardInput{passwordAccount("acc_root", "root"), scheduled} {
		if err := v.OnboardPinned(ctx, nil, in); err != nil {
			t.Fatal(err)
		}
	}
	return v
}

func (v *certificateVault) convert(id string) error {
	return v.ConvertToSSHCertificate(context.Background(), "adm", nil, id, "certificate", true)
}

func (v *certificateVault) password(t *testing.T, id string) string {
	t.Helper()
	d, err := v.redeem(t, id, time.Hour, string(ssh.MarshalAuthorizedKey(ed25519Signer(t).PublicKey())))
	if err != nil || d.Type != "password" {
		t.Fatalf("%s no longer opens with its password: %q, %v", id, d.Type, err)
	}
	return string(d.Material)
}

func TestConversion_ErasesTheSecretAndOpensWithACertificate(t *testing.T) {
	v, ctx := newConvertibleVault(t), context.Background()
	if err := v.store.MarkRotationOwed(ctx, "acc_p", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := v.convert("acc_p"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(v.audit.events, ","); got != convertedOnce {
		t.Fatalf("audit: %s", got)
	}
	if _, err := v.store.CurrentVersion(ctx, "acc_p"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("the password is still stored: %v", err)
	}
	a, _ := v.GetAccount(ctx, "acc_p")
	if a.SSHAuthentication != "certificate" || a.RotationPolicy != domain.RotationManual || a.RotationIntervalDays != 0 || a.ReconciliationAccountID != "" || a.RotationOwedSince != nil {
		t.Fatalf("%+v", a)
	}
	// The authority signed for this account before anything was erased.
	if len(v.ca.asked) != 1 || v.ca.asked[0].Principal != "openbastion-acc_p" || v.ca.asked[0].KeyID != "conversion-probe" {
		t.Fatalf("asked: %+v", v.ca.asked)
	}
	key := ed25519Signer(t).PublicKey()
	d, err := v.redeem(t, "acc_p", time.Hour, string(ssh.MarshalAuthorizedKey(key)))
	if err != nil || d.Type != sshcert.CredentialType {
		t.Fatalf("%q, %v", d.Type, err)
	}
	if got := v.password(t, "acc_root"); got != "pw-acc_root" {
		t.Fatalf("another account changed: %q", got)
	}
	// Sent twice: nothing more happens, and nothing more is written.
	events := len(v.audit.events)
	if err := v.convert("acc_p"); err != nil || len(v.audit.events) != events {
		t.Fatalf("sent twice: %v, %v", err, v.audit.events)
	}
}

// Each of these leaves the account and its password as they were.
func TestConversion_NothingIsErasedWhenAnythingIsWrong(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		do   func(*certificateVault)
		call func(*certificateVault) error
		want error
	}{
		"not confirmed": {nil, func(v *certificateVault) error {
			return v.ConvertToSSHCertificate(ctx, "adm", nil, "acc_p", "certificate", false)
		}, application.ErrErasureNotConfirmed},
		"back to a password": {nil, func(v *certificateVault) error {
			return v.ConvertToSSHCertificate(ctx, "adm", nil, "acc_p", "password", true)
		}, application.ErrErasureNotConfirmed},
		"the audit is down":        {func(v *certificateVault) { v.audit.down = true }, nil, application.ErrAuditUnavailable},
		"the authority is down":    {func(v *certificateVault) { v.ca.fails = errors.New("refused") }, nil, application.ErrSSHAuthorityUnavailable},
		"another authority":        {func(v *certificateVault) { v.ca.key = ed25519Signer(t) }, nil, application.ErrSSHAuthorityUnavailable},
		"the target is not pinned": {func(v *certificateVault) { _ = v.store.SetHostKey(ctx, "acc_p", "") }, nil, application.ErrNoHostKey},
		"a rotation is under way": {func(v *certificateVault) {
			_ = v.store.AddPending(ctx, &domain.SecretVersion{ID: "s2", PrivilegedAccountID: "acc_p", Version: 2})
		}, nil, domain.ErrRotationInProgress},
		"it reconciles another": {func(v *certificateVault) {
			if err := v.OnboardPinned(ctx, nil, passwordAccount("acc_q", "q")); err != nil {
				t.Fatal(err)
			}
			_ = v.store.SetReconciliation(ctx, "acc_q", "acc_p")
		}, nil, domain.ErrReconcilesOthers},
	} {
		t.Run(name, func(t *testing.T) {
			v := newConvertibleVault(t)
			if c.do != nil {
				c.do(v)
			}
			call := c.call
			if call == nil {
				call = func(v *certificateVault) error { return v.convert("acc_p") }
			}
			if err := call(v); !errors.Is(err, c.want) {
				t.Fatalf("%v, want %v", err, c.want)
			}
			if got := strings.Join(v.audit.events, ","); got != "" {
				t.Fatalf("audit: %s", got)
			}
			a, _ := v.store.Get(ctx, "acc_p")
			if a.SSHAuthentication != "password" || a.RotationPolicy != domain.RotationScheduled || a.ReconciliationAccountID != "acc_root" {
				t.Fatalf("the account changed: %+v", a)
			}
			if secret, err := v.store.CurrentVersion(ctx, "acc_p"); err != nil || len(secret.EncryptedMaterial) == 0 {
				t.Fatalf("the password is gone: %v", err)
			}
		})
	}
}

func TestConversion_WhoAndWhat(t *testing.T) {
	v, ctx := newConvertibleVault(t), context.Background()
	screen := certificateAccount("acc_v")
	screen.Protocol, screen.HostKey, screen.SSHAuthentication, screen.InitialSecret = "vnc", "", "", []byte("pw")
	comma := passwordAccount("acc_1,root", "x")
	off := passwordAccount("acc_off", "off")
	for _, in := range []application.OnboardInput{screen, comma, off} {
		if err := v.OnboardPinned(ctx, nil, in); err != nil {
			t.Fatal(err)
		}
	}
	if err := v.DisableAccount(ctx, "ann", nil, "acc_off"); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]error{"acc_v": application.ErrBadSSHAuthentication, "acc_1,root": sshcert.ErrAccountID, "acc_off": domain.ErrNotFound, "acc_none": domain.ErrNotFound} {
		if err := v.convert(id); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", id, err, want)
		}
	}
	if len(v.audit.events) != 0 {
		t.Errorf("audit: %v", v.audit.events)
	}

	// Without the right to: refused, and on the record; without the record, still refused.
	rbac := &fakeAuthz{allowed: false}
	refused := application.NewVaultService(v.store, v.store, v.store, nil, rbac).WithRotation(newFakeTarget(), v.audit)
	if err := refused.ConvertToSSHCertificate(ctx, "eve", []string{"dba"}, "acc_p", "certificate", true); !errors.Is(err, application.ErrAccessDenied) {
		t.Fatal(err)
	}
	if rbac.lastResource != "vault:account-admin:acc_p" || rbac.lastAction != "vault:account:ssh-authentication" {
		t.Fatalf("asked: %s on %s", rbac.lastAction, rbac.lastResource)
	}
	if got := strings.Join(v.audit.events, ","); got != "eve|vault.ssh_authentication_set|acc_p|false" {
		t.Fatalf("audit: %s", got)
	}
	v.audit.down = true
	if err := refused.ConvertToSSHCertificate(ctx, "eve", []string{"dba"}, "acc_p", "certificate", true); !errors.Is(err, application.ErrAuditUnavailable) {
		t.Fatal(err)
	}
	v.audit.down = false
	bare := application.NewVaultService(v.store, v.store, v.store, nil, &fakeAuthz{allowed: true}).WithRotation(newFakeTarget(), v.audit)
	if err := bare.ConvertToSSHCertificate(ctx, "adm", nil, "acc_p", "certificate", true); !errors.Is(err, application.ErrNoSSHAuthority) {
		t.Fatal(err)
	}
	if got := v.password(t, "acc_p"); got != "pw-acc_p" {
		t.Fatalf("%q", got)
	}
}
