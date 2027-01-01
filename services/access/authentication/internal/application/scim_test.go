package application_test

// ADR-0244: who may sign in once a provider announces its persons, and what its secret is worth.

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
)

type scimWorld struct {
	svc      *application.AuthenticationService
	store    *infrastructure.InMemoryStore
	audit    *detailedAudit
	now      *time.Time
	provider *fakeProvider
	saml     *fakeSAML
}

// newSCIMWorld has an OIDC provider "entra", a SAML one "corp", and an OIDC one, "plain", without SCIM.
func newSCIMWorld(t *testing.T, require bool) *scimWorld {
	t.Helper()
	return newSCIMWorldWith(t, application.SCIMOptions{RequireProvisioned: require})
}

func newSCIMWorldWith(t *testing.T, options application.SCIMOptions) *scimWorld {
	t.Helper()
	key, _ := infrastructure.GenerateSigningKey()
	now := time.Now()
	groups := []string{"admins"}
	provider := func() *fakeProvider {
		return &fakeProvider{attempts: map[string][2]string{}, next: application.OIDCIdentity{Subject: "pairwise-1", Name: "Alice", Groups: groups, AnnouncedID: "oid-1"}}
	}
	w := &scimWorld{store: infrastructure.NewInMemoryStore(), audit: &detailedAudit{}, now: &now, provider: provider(),
		saml: &fakeSAML{apps: []string{application.ApplicationAdminUI}, next: application.SAMLIdentity{Subject: "7", Name: "Bob", Groups: groups}}}
	roles, scim := application.RoleMap{"admins": {"dba"}}, &options
	w.svc = application.NewAuthenticationService(w.store, infrastructure.Argon2Hasher{}, infrastructure.NewTokenIssuer(key), time.Hour).
		WithClock(func() time.Time { return *w.now }).
		WithOIDCProviders([]application.OIDCEntry{{ID: "entra", Label: "E", Provider: w.provider, Roles: roles, SCIM: scim}, {ID: "plain", Label: "P", Provider: provider(), Roles: roles}}, w.store).
		WithSAML([]application.SAMLEntry{{ID: "corp", Label: "C", Provider: w.saml, Roles: roles, SCIM: scim}}, w.store, w.store).
		WithAudit(w.audit, nil).WithUserAdministration(w.store).WithSCIM(w.store)
	return w
}

func (w *scimWorld) oidc(t *testing.T) (string, error) {
	t.Helper()
	address, err := w.svc.StartOIDC(context.Background(), "entra")
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := w.svc.FinishOIDC(context.Background(), "code", stateOf(t, address))
	return token, err
}

func (w *scimWorld) samlLogin(t *testing.T) (string, error) {
	t.Helper()
	begin(t, w.svc, w.saml, application.ApplicationAdminUI)
	_, code, err := w.svc.AcceptSAML(context.Background(), "corp", "r")
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := w.svc.FinishSAML(context.Background(), code, application.ApplicationAdminUI, samlTabSecret)
	return token, err
}

func (w *scimWorld) announce(t *testing.T, provider, external string, active bool) domain.SCIMPerson {
	t.Helper()
	p, err := w.svc.CreatePerson(context.Background(), provider, domain.SCIMPersonChange{ExternalID: &external, UserName: &external, Active: &active})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (w *scimWorld) wantRefusal(t *testing.T, err error, reason string) {
	t.Helper()
	if !errors.Is(err, application.ErrOIDCRejected) {
		t.Fatalf("not refused: %v", err)
	}
	if d := w.audit.last(t, application.ActionLoginRefused); d["reason"] != reason {
		t.Fatalf("audited %v, want %s", d, reason)
	}
}

func TestSCIMLogin_FollowsWhatTheProviderAnnounces(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		provider, external, actor string
		login                     func(*scimWorld, *testing.T) (string, error)
	}{
		"OIDC": {"entra", "oid-1", "oidc:entra:pairwise-1", (*scimWorld).oidc},
		"SAML": {"corp", "7", "saml:corp:7", (*scimWorld).samlLogin},
	} {
		t.Run(name, func(t *testing.T) {
			w := newSCIMWorld(t, false)
			token, err := c.login(w, t)
			if err != nil {
				t.Fatalf("not announced, and not required to be: %v", err)
			}
			p := w.announce(t, c.provider, c.external, true)
			if _, _, roles, _, err := w.svc.VerifyToken(ctx, token); err != nil || len(roles) != 1 {
				t.Fatalf("%v %v", roles, err)
			}
			off, on := false, true
			w.audit.down = true // a departure does not wait for the audit
			if _, err := w.svc.ChangePerson(ctx, c.provider, p.ID, domain.SCIMPersonChange{Active: &off}); err != nil {
				t.Fatal(err)
			}
			if _, _, _, _, err := w.svc.VerifyToken(ctx, token); !errors.Is(err, application.ErrTokenRevoked) {
				t.Fatalf("the token of before: %v", err)
			}
			w.audit.down = false
			if n, err := w.svc.SendOwedAudit(ctx); n != 1 || err != nil {
				t.Fatalf("%d events owed, %v", n, err)
			}
			if d := w.audit.last(t, application.ActionSCIMUserRevoked); d["reason"] != "inactive" || d["roles_removed"] != "dba" || d["identity_provider"] != c.provider || d["changed_at"] == "" {
				t.Fatalf("%v", d)
			}
			_, err = c.login(w, t)
			w.wantRefusal(t, err, "scim_inactive")

			if _, err := w.svc.ChangePerson(ctx, c.provider, p.ID, domain.SCIMPersonChange{Active: &on}); err != nil {
				t.Fatal(err)
			}
			if _, _, _, _, err := w.svc.VerifyToken(ctx, token); err == nil {
				t.Fatal("the token of before lives again")
			}
			if _, err := c.login(w, t); err != nil {
				t.Fatalf("active again: %v", err)
			}
			if err := w.svc.DeletePerson(ctx, c.provider, p.ID); err != nil {
				t.Fatal(err)
			}
			_, err = c.login(w, t)
			w.wantRefusal(t, err, "scim_deleted")
			if u, err := w.store.GetByUsername(ctx, c.actor); err != nil || len(u.Roles) != 0 {
				t.Fatalf("%+v %v", u, err)
			}

			required := newSCIMWorld(t, true)
			_, err = c.login(required, t)
			required.wantRefusal(t, err, "scim_not_announced")
			required.announce(t, c.provider, c.external, true)
			if _, err := c.login(required, t); err != nil {
				t.Fatalf("announced: %v", err)
			}
		})
	}
}

// The provider must sign who it announces: without it, a departure would never be seen.
func TestSCIMLogin_WithoutTheAnnouncedIdentifierIsRefused(t *testing.T) {
	w := newSCIMWorld(t, false)
	w.provider.next.AnnouncedID = ""
	_, err := w.oidc(t)
	w.wantRefusal(t, err, "scim_no_identifier")
}

// Cut between the provider's word and the token: the token is not given.
func TestSCIMLogin_CutBeforeItsToken(t *testing.T) {
	w := newSCIMWorld(t, false)
	p := w.announce(t, "entra", "oid-1", true)
	if _, err := w.oidc(t); err != nil {
		t.Fatal(err)
	}
	u, _ := w.store.GetByUsername(context.Background(), "oidc:entra:pairwise-1")
	cut := &cutAfterSignIn{InMemoryStore: w.store, cut: func() {
		off := false
		if _, err := w.svc.ChangePerson(context.Background(), "entra", p.ID, domain.SCIMPersonChange{Active: &off}); err != nil {
			t.Error(err)
		}
	}}
	w.svc.WithSCIM(cut)
	token, err := w.oidc(t)
	if token != "" {
		t.Fatal("a token after the cut")
	}
	w.wantRefusal(t, err, "account_disabled")
	if after, _ := w.store.GetByID(context.Background(), u.ID); len(after.Roles) != 0 {
		t.Fatalf("%+v", after)
	}
}

type cutAfterSignIn struct {
	*infrastructure.InMemoryStore
	cut func()
}

func (s *cutAfterSignIn) SignInAnnounced(ctx context.Context, realm domain.SCIMRealm, externalID string, required bool, u domain.User) (*domain.User, error) {
	out, err := s.InMemoryStore.SignInAnnounced(ctx, realm, externalID, required, u)
	s.cut()
	return out, err
}

func TestSCIMToken_IsWorthItsProvider_WhileItLasts(t *testing.T) {
	ctx, w := context.Background(), newSCIMWorld(t, false)
	create := func(provider string, days int) (string, domain.SCIMToken) {
		t.Helper()
		secret, tok, err := w.svc.CreateSCIMToken(ctx, "admin-cli", provider, days)
		if err != nil {
			t.Fatal(err)
		}
		return secret, tok
	}
	secret, tok := create("entra", 90)
	if p, err := w.svc.AuthenticateSCIM(ctx, secret); err != nil || p != "entra" {
		t.Fatalf("%q %v", p, err)
	}
	if len(secret) != len("obscim_")+43 || strings.Contains(tok.ID, secret) {
		t.Fatalf("%q", secret)
	}
	if d := w.audit.last(t, application.ActionSCIMTokenCreated); d["identity_provider"] != "entra" || d["expires_at"] == "" {
		t.Fatalf("%v", d)
	}
	for _, e := range w.audit.detailed {
		for _, v := range e.details {
			if strings.Contains(v, secret) {
				t.Fatal("the secret is in the audit")
			}
		}
	}
	all, err := w.svc.SCIMTokens(ctx)
	if err != nil || len(all) != 1 || all[0].Hash != nil {
		t.Fatalf("%+v %v", all, err)
	}
	token, _ := w.oidc(t)
	refused := func(name, s string) {
		t.Helper()
		if p, err := w.svc.AuthenticateSCIM(ctx, s); !errors.Is(err, application.ErrSCIMUnauthorized) || p != "" {
			t.Errorf("%s: %q %v", name, p, err)
		}
	}
	refused("none", "")
	refused("another", "obscim_"+strings.Repeat("A", 43))
	refused("a user's token", token)
	refused("shortened", secret[:len(secret)-1])
	refused("too long", secret+strings.Repeat("A", 200))
	if _, _, _, _, err := w.svc.VerifyToken(ctx, secret); err == nil {
		t.Error("the secret is a user's token")
	}

	// Two at once, to replace one; not three.
	next, _ := create("entra", 365)
	if _, _, err := w.svc.CreateSCIMToken(ctx, "admin-cli", "entra", 1); !errors.Is(err, application.ErrTooManySCIMTokens) {
		t.Fatalf("a third: %v", err)
	}
	w.audit.down = true
	if err := w.svc.RevokeSCIMToken(ctx, "admin-cli", tok.ID); err != nil {
		t.Fatalf("a revocation waits for the audit: %v", err)
	}
	refused("revoked", secret)
	if _, _, err := w.svc.CreateSCIMToken(ctx, "admin-cli", "entra", 1); !errors.Is(err, application.ErrAuditUnavailable) {
		t.Fatalf("a secret nobody wrote down: %v", err)
	}
	w.audit.down = false
	if n, err := w.svc.SendOwedAudit(ctx); n != 1 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	w.audit.last(t, application.ActionSCIMTokenRevoked)
	if _, err := w.svc.AuthenticateSCIM(ctx, next); err != nil {
		t.Fatalf("the other: %v", err)
	}
	at := *w.now
	*w.now = at.AddDate(0, 0, 366)
	refused("expired", next)
	*w.now = at

	for _, days := range []int{0, -1, 366} {
		if _, _, err := w.svc.CreateSCIMToken(ctx, "admin-cli", "corp", days); !errors.Is(err, application.ErrInvalidSCIMToken) {
			t.Errorf("%d days: %v", days, err)
		}
	}
	for _, provider := range []string{"plain", "nobody", ""} {
		if _, _, err := w.svc.CreateSCIMToken(ctx, "admin-cli", provider, 1); !errors.Is(err, application.ErrSCIMOff) {
			t.Errorf("%q: %v", provider, err)
		}
	}

	// A provider that no longer declares SCIM; and then none does.
	key, _ := infrastructure.GenerateSigningKey()
	without := application.NewAuthenticationService(w.store, infrastructure.Argon2Hasher{}, infrastructure.NewTokenIssuer(key), time.Hour).
		WithSAML([]application.SAMLEntry{{ID: "corp", Provider: w.saml, SCIM: &application.SCIMOptions{}}}, w.store, w.store).WithSCIM(w.store)
	if _, err := without.AuthenticateSCIM(ctx, next); !errors.Is(err, application.ErrSCIMUnauthorized) {
		t.Fatalf("%v", err)
	}
	if _, err := without.WithSAML(nil, w.store, w.store).WithSCIM(w.store).AuthenticateSCIM(ctx, next); !errors.Is(err, application.ErrSCIMOff) {
		t.Fatalf("%v", err)
	}
}

func TestSCIMToken_ItsEndIsSaidAMonthBefore_Once(t *testing.T) {
	ctx, w := context.Background(), newSCIMWorld(t, false)
	if _, _, err := w.svc.CreateSCIMToken(ctx, "admin-cli", "corp", 60); err != nil {
		t.Fatal(err)
	}
	said := func() int {
		t.Helper()
		if err := w.svc.WarnSCIMTokens(ctx); err != nil {
			t.Fatal(err)
		}
		n, err := w.svc.SendOwedAudit(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := said(); n != 0 {
		t.Fatalf("%d said two months before", n)
	}
	*w.now = w.now.AddDate(0, 0, 31)
	if n := said(); n != 1 {
		t.Fatalf("%d said", n)
	}
	last := w.audit.detailed[len(w.audit.detailed)-1]
	if last.action != application.ActionSCIMTokenExpiring || last.resourceID != "corp" || last.details["scim_token"] == "" {
		t.Fatalf("%+v", last)
	}
	if n := said(); n != 0 {
		t.Fatal("said twice")
	}
}

func TestSCIMPerson_WhatIsRefused_AndWhatIsMadeToFit(t *testing.T) {
	ctx, w := context.Background(), newSCIMWorld(t, false)
	s := func(v string) *string { return &v }
	for name, c := range map[string]domain.SCIMPersonChange{
		"no externalId":       {UserName: s("a")},
		"no userName":         {ExternalID: s("a")},
		"an empty externalId": {UserName: s("a"), ExternalID: s(" ")},
		"a long userName":     {UserName: s(strings.Repeat("a", 257)), ExternalID: s("a")},
		"a control character": {UserName: s("a\nb"), ExternalID: s("a")},
		"not UTF-8":           {UserName: s("a"), ExternalID: s("\xff")},
	} {
		if _, err := w.svc.CreatePerson(ctx, "corp", c); !errors.Is(err, application.ErrInvalidSCIMValue) {
			t.Errorf("%s: %v", name, err)
		}
	}
	p, err := w.svc.CreatePerson(ctx, "corp", domain.SCIMPersonChange{UserName: s("a"), ExternalID: s("a"), DisplayName: s("A\n" + strings.Repeat("é", 300))})
	if err != nil || !p.Active || len(p.DisplayName) > 256 || !strings.HasPrefix(p.DisplayName, "A é") {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := w.svc.CreatePerson(ctx, "plain", domain.SCIMPersonChange{UserName: s("a"), ExternalID: s("a")}); !errors.Is(err, application.ErrSCIMOff) {
		t.Fatalf("%v", err)
	}
}

func stateOf(t *testing.T, address string) string {
	t.Helper()
	u, err := url.Parse(address)
	if err != nil || u.Query().Get("state") == "" {
		t.Fatalf("no state in %q: %v", address, err)
	}
	return u.Query().Get("state")
}
