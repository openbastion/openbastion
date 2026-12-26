package application_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openbastion/openbastion/pkg/hostkey/sshcert"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/infrastructure"
)

// fakeAuthority signs like the SSH engine does, or badly.
type fakeAuthority struct {
	key    ssh.Signer
	asked  []sshcert.Request
	change func(*ssh.Certificate)
	fails  error
}

func (f *fakeAuthority) SignSSHKey(_ context.Context, r sshcert.Request) (string, error) {
	f.asked = append(f.asked, r)
	if f.fails != nil {
		return "", f.fails
	}
	now := time.Now()
	c := &ssh.Certificate{Key: r.Key, CertType: ssh.UserCert, KeyId: r.KeyID, Serial: 42, ValidPrincipals: []string{r.Principal},
		ValidAfter: uint64(now.Add(-30 * time.Second).Unix()), ValidBefore: uint64(now.Add(r.TTL).Unix()),
		Permissions: ssh.Permissions{Extensions: map[string]string{"permit-pty": ""}}}
	if r.SourceAddress != "" {
		c.CriticalOptions = map[string]string{"source-address": r.SourceAddress}
	}
	if f.change != nil {
		f.change(c)
	}
	if err := c.SignCert(rand.Reader, f.key); err != nil {
		return "", err
	}
	return string(ssh.MarshalAuthorizedKey(c)), nil
}

func ed25519Signer(t *testing.T) ssh.Signer {
	t.Helper()
	_, private, _ := ed25519.GenerateKey(rand.Reader)
	s, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

type certificateVault struct {
	*application.VaultService
	store *infrastructure.InMemoryStore
	ca    *fakeAuthority
	audit *fakeAudit
}

func newCertificateVault(t *testing.T) *certificateVault {
	t.Helper()
	kms, err := infrastructure.NewLocalKMS()
	if err != nil {
		t.Fatal(err)
	}
	v := &certificateVault{store: infrastructure.NewInMemoryStore(), ca: &fakeAuthority{key: ed25519Signer(t)}, audit: &fakeAudit{}}
	v.VaultService = application.NewVaultService(v.store, v.store, v.store, kms, &fakeAuthz{allowed: true}).WithRotation(newFakeTarget(), v.audit)
	if err := v.WithSSHAuthority(context.Background(), application.SSHAuthority{Signer: v.ca, PublicKey: v.ca.key.PublicKey(), TTL: time.Minute}); err != nil {
		t.Fatal(err)
	}
	v.ca.asked = nil
	return v
}

func certificateAccount(id string) application.OnboardInput {
	return application.OnboardInput{ID: id, Name: id, Username: "root", TargetHost: "10.0.0.5:22", Protocol: "ssh",
		Policy: domain.RotationManual, HostKey: testHostKey, SSHAuthentication: domain.SSHCertificate}
}

func (v *certificateVault) redeem(t *testing.T, account string, ttl time.Duration, publicKey string) (application.Delivered, error) {
	t.Helper()
	scope, _, err := v.AuthorizeScope(context.Background(), "sess_7", account, "ssh-proxy", ttl)
	if err != nil {
		t.Fatal(err)
	}
	return v.FetchCredential(context.Background(), scope, "ssh-proxy", publicKey)
}

func TestSSHCertificate_IsSignedForTheSessionAndNoSecretIsStored(t *testing.T) {
	v, ctx := newCertificateVault(t), context.Background()
	if err := v.OnboardPinned(ctx, nil, certificateAccount("acc_c")); err != nil {
		t.Fatal(err)
	}
	if _, err := v.store.CurrentVersion(ctx, "acc_c"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a secret was stored: %v", err)
	}
	account, _ := v.GetAccount(ctx, "acc_c")
	if want := sshcert.AuthorizedKeysLine("openbastion-acc_c", v.ca.key.PublicKey()); v.SSHAuthorityLine(account) != want {
		t.Fatalf("line to install: %q", v.SSHAuthorityLine(account))
	}

	key := ed25519Signer(t).PublicKey()
	d, err := v.redeem(t, "acc_c", time.Hour, string(ssh.MarshalAuthorizedKey(key)))
	if err != nil {
		t.Fatal(err)
	}
	if d.Type != "ssh-certificate" || d.TargetHost != "10.0.0.5:22" || d.HostKey != testHostKey || d.TargetUser != "root" {
		t.Fatalf("%+v", d)
	}
	cert, err := sshcert.Parse(string(d.Material), key, "openbastion-acc_c")
	if err != nil || cert.KeyId != "sess_7" {
		t.Fatalf("%v", err)
	}
	if len(v.ca.asked) != 1 || v.ca.asked[0].TTL != time.Minute {
		t.Fatalf("asked: %+v", v.ca.asked)
	}
	if got := strings.Join(v.audit.events, ","); got != "|vault.ssh_certificate_issued|acc_c|true" {
		t.Fatalf("audit: %s", got)
	}
	if got := v.audit.details[0]; got["session_id"] != "sess_7" || got["serial"] != "42" || got["expires_at"] != time.Unix(int64(cert.ValidBefore), 0).UTC().Format(time.RFC3339) {
		t.Fatalf("details: %v", got)
	}
}

func TestSSHCertificate_NeverOutlivesTheSession(t *testing.T) {
	v := newCertificateVault(t)
	if err := v.OnboardPinned(context.Background(), nil, certificateAccount("acc_c")); err != nil {
		t.Fatal(err)
	}
	key := string(ssh.MarshalAuthorizedKey(ed25519Signer(t).PublicKey()))
	if _, err := v.redeem(t, "acc_c", 20*time.Second, key); err != nil {
		t.Fatal(err)
	}
	if ttl := v.ca.asked[0].TTL; ttl > 20*time.Second || ttl < 18*time.Second {
		t.Fatalf("a session with 20 s left got a certificate of %s", ttl)
	}
	if d, err := v.redeem(t, "acc_c", 900*time.Millisecond, key); !errors.Is(err, application.ErrSSHAuthorityUnavailable) || d.Material != nil || len(v.ca.asked) != 1 {
		t.Fatalf("under a second left: %v", err)
	}
}

// Fail-closed: each of these delivers nothing.
func TestSSHCertificate_NothingIsDeliveredWhenAnythingIsWrong(t *testing.T) {
	good := string(ssh.MarshalAuthorizedKey(ed25519Signer(t).PublicKey()))
	for name, c := range map[string]struct {
		key  string
		do   func(*certificateVault)
		want error
	}{
		"no public key":         {"", nil, application.ErrSSHPublicKeyRequired},
		"not a public key":      {"hello", nil, application.ErrSSHPublicKeyRequired},
		"the authority is down": {good, func(v *certificateVault) { v.ca.fails = errors.New("connection refused") }, application.ErrSSHAuthorityUnavailable},
		"the audit is down":     {good, func(v *certificateVault) { v.audit.down = true }, application.ErrAuditUnavailable},
		"the authority names root": {good, func(v *certificateVault) {
			v.ca.change = func(c *ssh.Certificate) { c.ValidPrincipals = []string{"root"} }
		}, application.ErrSSHAuthorityUnavailable},
		"another authority answers": {good, func(v *certificateVault) { v.ca.key = ed25519Signer(t) }, application.ErrSSHAuthorityUnavailable},
		"the authority signs for years": {good, func(v *certificateVault) {
			v.ca.change = func(c *ssh.Certificate) { c.ValidBefore = ssh.CertTimeInfinity }
		}, application.ErrSSHAuthorityUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			v := newCertificateVault(t)
			if err := v.OnboardPinned(context.Background(), nil, certificateAccount("acc_c")); err != nil {
				t.Fatal(err)
			}
			if c.do != nil {
				c.do(v)
			}
			d, err := v.redeem(t, "acc_c", time.Hour, c.key)
			if !errors.Is(err, c.want) || d.Material != nil || d.Type != "" {
				t.Fatalf("%v, %+v", err, d)
			}
			for _, e := range v.audit.events {
				if e != "|vault.ssh_certificate_issued|acc_c|false" {
					t.Fatalf("audit: %s", e)
				}
			}
			if c.want == application.ErrSSHAuthorityUnavailable && len(v.audit.events) != 1 {
				t.Fatal("the failure is not on the record")
			}
		})
	}
}

func TestSSHCertificate_OnboardingRefusesWhatHasNoMeaning(t *testing.T) {
	v, ctx := newCertificateVault(t), context.Background()
	password := certificateAccount("acc_p")
	password.SSHAuthentication, password.InitialSecret = "", []byte("pw")
	if err := v.OnboardPinned(ctx, nil, password); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		change func(*application.OnboardInput)
		want   error
	}{
		"an unknown way":           {func(in *application.OnboardInput) { in.SSHAuthentication = "agent" }, application.ErrBadSSHAuthentication},
		"an initial secret":        {func(in *application.OnboardInput) { in.InitialSecret = []byte("x") }, application.ErrBadSSHAuthentication},
		"a rotation after use":     {func(in *application.OnboardInput) { in.Policy = domain.RotationPostUse }, application.ErrBadSSHAuthentication},
		"a rotation interval":      {func(in *application.OnboardInput) { in.RotationIntervalDays = 3 }, application.ErrBadSSHAuthentication},
		"a reconciliation account": {func(in *application.OnboardInput) { in.ReconciliationAccountID = "acc_p" }, application.ErrBadSSHAuthentication},
		"a screen":                 {func(in *application.OnboardInput) { in.Protocol, in.HostKey = "vnc", "" }, application.ErrBadSSHAuthentication},
		"a second name":            {func(in *application.OnboardInput) { in.ID = "acc_1,root" }, sshcert.ErrAccountID},
		"no pinned target":         {func(in *application.OnboardInput) { in.HostKey = "" }, application.ErrBadHostKey},
	} {
		in := certificateAccount("acc_x")
		c.change(&in)
		if err := v.OnboardPinned(ctx, nil, in); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := v.store.Get(ctx, in.ID); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("%s: the account was created", name)
		}
	}
	bare := application.NewVaultService(v.store, v.store, v.store, nil, &fakeAuthz{allowed: true})
	if err := bare.OnboardPinned(ctx, nil, certificateAccount("acc_x")); !errors.Is(err, application.ErrNoSSHAuthority) {
		t.Errorf("without an authority: %v", err)
	}
}

func TestSSHCertificate_NoSecretToRotateNorToReconcileWith(t *testing.T) {
	v, ctx := newCertificateVault(t), context.Background()
	password := certificateAccount("acc_p")
	password.SSHAuthentication, password.InitialSecret = domain.SSHPassword, []byte("pw")
	for _, in := range []application.OnboardInput{password, certificateAccount("acc_c")} {
		if err := v.OnboardPinned(ctx, nil, in); err != nil {
			t.Fatal(err)
		}
	}
	if err := v.Rotate(ctx, nil, "acc_c", nil); !errors.Is(err, application.ErrNoStoredSecret) {
		t.Errorf("rotation: %v", err)
	}
	if err := v.SetReconciliationAccount(ctx, nil, "acc_c", "acc_p"); !errors.Is(err, application.ErrNoStoredSecret) {
		t.Errorf("a reconciliation account for it: %v", err)
	}
	if err := v.SetReconciliationAccount(ctx, nil, "acc_p", "acc_c"); !errors.Is(err, application.ErrNoReconciliation) {
		t.Errorf("itself as a reconciliation account: %v", err)
	}
	if r, err := v.RotateAfterUse(ctx, "acc_c", time.Now()); err != nil || r.Owed {
		t.Errorf("after use: %+v, %v", r, err)
	}
	// A password account is served as before, whatever key comes with the scope.
	d, err := v.redeem(t, "acc_p", time.Hour, string(ssh.MarshalAuthorizedKey(ed25519Signer(t).PublicKey())))
	if err != nil || d.Type != "password" || string(d.Material) != "pw" || len(v.ca.asked) != 0 {
		t.Errorf("password account: %+v, %v", d.Type, err)
	}
	// Its line is known before the conversion, so that the target holds it first.
	account, _ := v.GetAccount(ctx, "acc_p")
	if line := v.SSHAuthorityLine(account); line != sshcert.AuthorizedKeysLine("openbastion-acc_p", v.ca.key.PublicKey()) {
		t.Errorf("line of a password account: %q", line)
	}
	for _, none := range []domain.PrivilegedAccount{{ID: "acc_v", Protocol: "vnc"}, {ID: "acc_1,root", Protocol: "ssh"}} {
		if line := v.SSHAuthorityLine(&none); line != "" {
			t.Errorf("%s shows a line to install: %s", none.ID, line)
		}
	}
}

func TestSSHAuthority_IsProvedAtStartup(t *testing.T) {
	for name, c := range map[string]struct {
		ttl  time.Duration
		pin  func(*fakeAuthority) ssh.PublicKey
		fail bool
	}{
		"works, 30 s":              {30 * time.Second, nil, false},
		"works, 5 min":             {5 * time.Minute, nil, false},
		"too short":                {29 * time.Second, nil, true},
		"too long":                 {301 * time.Second, nil, true},
		"another key than the pin": {time.Minute, func(*fakeAuthority) ssh.PublicKey { return ed25519Signer(t).PublicKey() }, true},
	} {
		ca := &fakeAuthority{key: ed25519Signer(t)}
		pin := ca.key.PublicKey()
		if c.pin != nil {
			pin = c.pin(ca)
		}
		svc := application.NewVaultService(nil, nil, nil, nil, nil)
		if err := svc.WithSSHAuthority(context.Background(), application.SSHAuthority{Signer: ca, PublicKey: pin, TTL: c.ttl}); (err != nil) != c.fail {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestNormalizeSourceAddresses(t *testing.T) {
	for in, want := range map[string]string{"": "", " ": "", "10.0.0.5": "10.0.0.5", " 10.0.0.5 , 10.1.0.0/24": "10.0.0.5,10.1.0.0/24", "2001:DB8::1": "2001:db8::1"} {
		if got, err := application.NormalizeSourceAddresses(in); err != nil || got != want {
			t.Errorf("%q gave %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"proxy.example", "10.0.0.5/24", "10.0.0.5,", "!10.0.0.5", "fe80::1%eth0"} {
		if got, err := application.NormalizeSourceAddresses(bad); err == nil {
			t.Errorf("%q was accepted as %q", bad, got)
		}
	}
}
