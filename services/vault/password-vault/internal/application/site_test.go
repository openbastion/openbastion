package application_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

// ADR-0250: the site is chosen at the creation, and nothing is handed out for another.
func TestSite(t *testing.T) {
	svc, _, _, _ := pinnedService(t)
	ctx := context.Background()
	in := func(id string, change func(*application.OnboardInput)) error {
		i := application.OnboardInput{ID: id, Name: "db", Username: "root", TargetHost: "10.0.0.1:22", Protocol: "ssh", Policy: domain.RotationManual,
			InitialSecret: []byte("s"), HostKey: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIC4DoGHWLAW6lDc2nUPEk0OinOIhont/UMnJzJUQCiKK", Site: "paris"}
		change(&i)
		return svc.OnboardPinned(ctx, adminRoles, i)
	}
	for name, tc := range map[string]struct {
		change func(*application.OnboardInput)
		want   error
	}{
		"a bad name":       {func(i *application.OnboardInput) { i.Site = "Paris/.." }, application.ErrBadSite},
		"another protocol": {func(i *application.OnboardInput) { i.Protocol = "vnc" }, application.ErrSiteUnsupported},
		"a rotation":       {func(i *application.OnboardInput) { i.Policy = domain.RotationScheduled }, application.ErrSiteRotation},
		"a reconciliation": {func(i *application.OnboardInput) { i.ReconciliationAccountID = "adm" }, application.ErrSiteRotation},
	} {
		if err := in("bad", tc.change); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := in("paris", func(*application.OnboardInput) {}); err != nil {
		t.Fatal(err)
	}
	if err := in("rome", func(i *application.OnboardInput) { i.Site = "rome" }); err != nil {
		t.Fatalf("the same address and name in another site is another target: %v", err)
	}
	if err := in("here", func(i *application.OnboardInput) { i.Site = "" }); err != nil {
		t.Fatalf("and so is the one reached directly: %v", err)
	}
	if err := in("again", func(*application.OnboardInput) {}); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Errorf("twice in one site: %v", err)
	}
	if a, err := svc.GetAccount(ctx, "paris"); err != nil || a.Site != "paris" {
		t.Fatalf("%+v, %v", a, err)
	}
	if err := svc.Rotate(ctx, adminRoles, "paris", nil); !errors.Is(err, application.ErrSiteRotation) {
		t.Errorf("a rotation: %v", err)
	}
	scope := func(account, site string) (string, error) {
		token, _, err := svc.AuthorizeSessionScope(ctx, application.ScopeRequest{SessionID: "s", AccountID: account, ProxyServiceID: "ssh-proxy", TTL: time.Minute, Site: site})
		return token, err
	}
	for account, site := range map[string]string{"paris": "", "rome": "paris", "here": "paris"} {
		if _, err := scope(account, site); !errors.Is(err, application.ErrSiteMismatch) {
			t.Errorf("a scope on %s for a session through %q: %v", account, site, err)
		}
	}
	token, err := scope("paris", "paris")
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc.FetchCredential(ctx, token, "ssh-proxy", "")
	if err != nil || got.Site != "paris" {
		t.Fatalf("the proxy is told site %q, %v", got.Site, err)
	}
}
