package application_test

import (
	"context"
	"errors"
	"net/url"
	"reflect"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
)

// ADR-0169: the User Portal has its own OIDC return URL, recorded in the attempt.

// portalWorld: two providers, "corp" with a portal return URL, "partner" without.
func portalWorld(t *testing.T) (*application.AuthenticationService, *fakeProvider, *fakeProvider, *infrastructure.InMemoryStore, *detailedAudit) {
	t.Helper()
	key, _ := infrastructure.GenerateSigningKey()
	store := infrastructure.NewInMemoryStore()
	corp := &fakeProvider{attempts: map[string][2]string{}, portal: true}
	partner := &fakeProvider{attempts: map[string][2]string{}}
	audit := &detailedAudit{}
	svc := application.NewAuthenticationService(store, infrastructure.Argon2Hasher{}, infrastructure.NewTokenIssuer(key), time.Hour).
		WithOIDCProviders([]application.OIDCEntry{
			{ID: "corp", Label: "Corp", Provider: corp, Roles: application.RoleMap{"admins": {"dba"}}},
			{ID: "partner", Label: "Partner", Provider: partner, Roles: application.RoleMap{"admins": {"dba"}}},
		}, store).
		WithAudit(audit, nil)
	corp.next = application.OIDCIdentity{Subject: "7", Groups: []string{"admins"}}
	partner.next = corp.next
	return svc, corp, partner, store, audit
}

func startFor(t *testing.T, svc *application.AuthenticationService, provider, app string) string {
	t.Helper()
	u, err := svc.StartOIDCFor(context.Background(), provider, app)
	if err != nil {
		t.Fatalf("start %s for %s: %v", provider, app, err)
	}
	parsed, _ := url.Parse(u)
	return parsed.Query().Get("state")
}

func TestPortalOIDC_TheReturnURLFollowsTheAttemptsApplication_FromAuthorizationToExchange(t *testing.T) {
	svc, corp, _, _, audit := portalWorld(t)
	ctx := context.Background()
	for _, app := range []string{application.ApplicationUserPortal, application.ApplicationAdminUI} {
		state := startFor(t, svc, "corp", app)
		if corp.authorized[state] != app {
			t.Fatalf("%s: authorized with the return URL of %q", app, corp.authorized[state])
		}
		if _, _, err := svc.FinishOIDCFor(ctx, "code", state, app); err != nil {
			t.Fatalf("%s: %v", app, err)
		}
		if got := corp.exchangedFor[len(corp.exchangedFor)-1]; got != app {
			t.Fatalf("%s: the code was exchanged with the return URL of %q", app, got)
		}
		if got := audit.last(t, application.ActionLogin)["application"]; got != app {
			t.Fatalf("%s: auth.login names application %q", app, got)
		}
	}
}

func TestPortalOIDC_TheCallbackOfTheOtherApplicationIsRefused_AndTheAttemptIsSpent(t *testing.T) {
	svc, corp, _, _, _ := portalWorld(t)
	ctx := context.Background()
	for _, c := range []struct{ started, returned string }{
		{application.ApplicationUserPortal, application.ApplicationAdminUI},
		{application.ApplicationAdminUI, application.ApplicationUserPortal},
	} {
		state := startFor(t, svc, "corp", c.started)
		before := corp.exchanged
		if _, _, err := svc.FinishOIDCFor(ctx, "code", state, c.returned); !errors.Is(err, application.ErrOIDCRejected) {
			t.Fatalf("started for %s, returned to %s: %v, want refused", c.started, c.returned, err)
		}
		if corp.exchanged != before {
			t.Fatalf("started for %s, returned to %s: the code went to the provider", c.started, c.returned)
		}
		// Fail-closed: the right page cannot finish it afterwards.
		if _, _, err := svc.FinishOIDCFor(ctx, "code", state, c.started); !errors.Is(err, application.ErrOIDCRejected) {
			t.Fatalf("started for %s: the attempt survived a refused callback: %v", c.started, err)
		}
	}
}

func TestPortalOIDC_AProviderWithoutAPortalURLIsNotOffered_AndNothingIsRecorded(t *testing.T) {
	svc, _, partner, _, _ := portalWorld(t)
	if _, err := svc.StartOIDCFor(context.Background(), "partner", application.ApplicationUserPortal); !errors.Is(err, application.ErrNotOffered) {
		t.Fatalf("partner for the portal: %v, want ErrNotOffered", err)
	}
	if len(partner.attempts) != 0 {
		t.Fatal("an authorization was built for an application the provider does not offer")
	}
	// The Admin UI keeps it.
	startFor(t, svc, "partner", application.ApplicationAdminUI)
}

func TestPortalOIDC_AnUnknownApplicationIsRefused_AtStartAndAtCallback(t *testing.T) {
	svc, corp, _, _, _ := portalWorld(t)
	for _, app := range []string{"", "portal", "admin", "ADMIN-UI", "user-portal "} {
		if _, err := svc.StartOIDCFor(context.Background(), "corp", app); !errors.Is(err, application.ErrUnknownApplication) {
			t.Fatalf("start for %q: %v, want ErrUnknownApplication", app, err)
		}
	}
	if len(corp.attempts) != 0 {
		t.Fatal("an unknown application started an authorization")
	}
	state := startFor(t, svc, "corp", application.ApplicationAdminUI)
	if _, _, err := svc.FinishOIDCFor(context.Background(), "code", state, "user-portal "); err == nil {
		t.Fatal("a callback for an unknown application was accepted")
	}
}

func TestPortalOIDC_TheDiscoveryListsTheApplicationsOfEachProvider(t *testing.T) {
	svc, _, _, _, _ := portalWorld(t)
	want := []application.ProviderInfo{
		{ID: "corp", Label: "Corp", Applications: []string{application.ApplicationAdminUI, application.ApplicationUserPortal}},
		{ID: "partner", Label: "Partner", Applications: []string{application.ApplicationAdminUI}},
	}
	if got := svc.OIDCProviders(); !reflect.DeepEqual(got, want) {
		t.Fatalf("providers %+v, want %+v", got, want)
	}
}

// An attempt kept before ADR-0169 has no application: it is the Admin UI's, the only one that
// opened them.
func TestPortalOIDC_AnAttemptWithoutApplicationIsTheAdminUIs(t *testing.T) {
	svc, corp, _, store, _ := portalWorld(t)
	ctx := context.Background()
	state := startFor(t, svc, "corp", application.ApplicationAdminUI)
	a, err := store.TakeAttempt(ctx, state)
	if err != nil {
		t.Fatal(err)
	}
	a.Application = ""
	if err := store.SaveAttempt(ctx, a); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.FinishOIDCFor(ctx, "code", state, application.ApplicationUserPortal); !errors.Is(err, application.ErrOIDCRejected) {
		t.Fatalf("an old attempt finished by the portal: %v", err)
	}
	state = startFor(t, svc, "corp", application.ApplicationAdminUI)
	a, _ = store.TakeAttempt(ctx, state)
	a.Application = ""
	_ = store.SaveAttempt(ctx, a)
	if _, _, err := svc.FinishOIDC(ctx, "code", state); err != nil {
		t.Fatalf("an old attempt finished by the Admin UI: %v", err)
	}
	if got := corp.exchangedFor[len(corp.exchangedFor)-1]; got != application.ApplicationAdminUI {
		t.Fatalf("exchanged with %q", got)
	}
}
