package application_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/infrastructure"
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
		"a bad name": {func(i *application.OnboardInput) { i.Site = "Paris/.." }, application.ErrBadSite},
		"a rotation, by a Vault that reaches no site": {func(i *application.OnboardInput) {
			i.Policy, i.RotationIntervalDays, i.ReconciliationAccountID = domain.RotationScheduled, 30, "adm"
		}, application.ErrSitesOff},
		"a reconciliation there": {func(i *application.OnboardInput) { i.ReconciliationAccountID = "adm" }, application.ErrSitesOff},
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
	if err := svc.Rotate(ctx, adminRoles, "paris", nil); !errors.Is(err, application.ErrSitesOff) {
		t.Errorf("a rotation, by a Vault that reaches no site: %v", err)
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

	cluster := kubernetesInput(t)
	cluster.Site = "paris"
	if err := svc.OnboardPinned(ctx, adminRoles, cluster); err != nil {
		t.Fatal(err)
	}
	token, _, err = svc.AuthorizeSessionScope(ctx, application.ScopeRequest{SessionID: "s", AccountID: cluster.ID, ProxyServiceID: "kubernetes-proxy", TTL: time.Minute, Site: "paris"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := svc.FetchCredential(ctx, token, "kubernetes-proxy", ""); err != nil || got.Site != "paris" {
		t.Fatalf("the proxy of a cluster is told site %q, %v", got.Site, err)
	}
}

// ADR-0250 (b): a rotation goes to the site of the account, for it and for whoever asked.
func TestSite_ARotationGoesThere(t *testing.T) {
	kms, _ := infrastructure.NewLocalKMS()
	store, target, audit := infrastructure.NewInMemoryStore(), newFakeTarget(), &fakeAudit{}
	svc := application.NewVaultService(store, store, store, kms, &fakeAuthz{allowed: true}).WithRotation(target, audit).WithSites(true)
	ctx := context.Background()
	onboard := func(id, user, site, reconciliation string) error {
		i := application.OnboardInput{ID: id, Name: id, Username: user, TargetHost: host, Protocol: "ssh", Policy: domain.RotationManual, InitialSecret: []byte("old-" + id), HostKey: testHostKey, Site: site}
		if reconciliation != "" {
			i.Policy, i.ReconciliationAccountID = domain.RotationPostUse, reconciliation
		}
		return svc.OnboardPinned(ctx, adminRoles, i)
	}
	for _, site := range []string{"paris", ""} {
		if err := onboard("root"+site, "root", site, ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := onboard("app", "app", "paris", "root"); !errors.Is(err, application.ErrNoReconciliation) {
		t.Fatalf("the same address, reconciled from another site: %v", err)
	}
	if err := onboard("app", "app", "paris", "rootparis"); err != nil {
		t.Fatal(err)
	}
	target.passwords["paris"+host+"|app"] = "old-app"
	if err := svc.RotateAs(ctx, "ann", adminRoles, "app", []byte("new-app-password")); err != nil {
		t.Fatal(err)
	}
	if got := target.has("paris"+host, "app"); got != "new-app-password" || target.has(host, "app") != "" {
		t.Errorf("in the site %q, directly %q", got, target.has(host, "app"))
	}
	if target.last.AccountID != "app" || target.last.ActorID != "ann" {
		t.Errorf("for %+v", target.last)
	}
}

// The account of a session is made in the site of its creator, which the proxy is told.
func TestSite_TheAccountOfASessionIsMadeThere(t *testing.T) {
	svc, store, _, _ := pinnedService(t)
	db := &fakeDatabase{roles: map[string]string{}}
	svc.WithPerSessionAccounts(db, store)
	ctx := context.Background()
	id := onboardDatabase(t, svc, func(i *application.OnboardInput) { i.Site = "paris" })
	if err := svc.SetDatabasePerSession(ctx, "ann", adminRoles, id, "app_ro"); !errors.Is(err, application.ErrSitesOff) {
		t.Fatalf("a Vault that reaches no site: %v", err)
	}
	svc.WithSites(true)
	if err := svc.SetDatabasePerSession(ctx, "ann", adminRoles, id, "app_ro"); err != nil {
		t.Fatal(err)
	}
	token, _, err := svc.AuthorizeSessionScope(ctx, application.ScopeRequest{SessionID: "s1", AccountID: id, ProxyServiceID: "database-proxy", TTL: time.Minute, OperatorID: "alice", SessionEndsAt: time.Now().Add(time.Hour), Site: "paris"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc.FetchCredential(ctx, token, "database-proxy", "")
	if err != nil || got.Site != "paris" {
		t.Fatalf("the proxy is told site %q, %v", got.Site, err)
	}
	if db.target.Site != "paris" || db.target.AccountID != id || db.target.SessionID != "s1" || db.target.ActorID != "alice" {
		t.Errorf("made in %+v", db.target)
	}
}
