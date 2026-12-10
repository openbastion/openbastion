package application_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/refusalbudget"
	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
)

// ADR-0186: a refused federated login is written to the audit (auth.login_refused), at best,
// within the refusal budget, under a name the attacker does not choose, with a reason from a
// fixed list — never the code, the state, the token or what the provider said.

func refusedOIDC(t *testing.T, a *detailedAudit) []detailedEvent {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []detailedEvent
	for _, e := range a.detailed {
		if e.action == application.ActionLoginRefused {
			out = append(out, e)
		}
	}
	return out
}

func lastRefusal(t *testing.T, a *detailedAudit) detailedEvent {
	t.Helper()
	r := refusedOIDC(t, a)
	if len(r) == 0 {
		t.Fatal("no auth.login_refused was written")
	}
	return r[len(r)-1]
}

func wantRefusal(t *testing.T, e detailedEvent, name, provider, app, reason string) {
	t.Helper()
	if e.resourceType != "login" || e.resourceID != name {
		t.Errorf("refusal written under %s/%s, want login/%s", e.resourceType, e.resourceID, name)
	}
	want := map[string]string{"identity_source": "oidc", "reason": reason}
	if provider != "" {
		want["identity_provider"] = provider
	}
	if app != "" {
		want["application"] = app
	}
	for k, v := range want {
		if e.details[k] != v {
			t.Errorf("detail %s = %q, want %q (all: %v)", k, e.details[k], v, e.details)
		}
	}
	for k := range e.details {
		if _, ok := want[k]; !ok && k != "callback_application" {
			t.Errorf("unexpected detail %s=%q", k, e.details[k])
		}
	}
}

func TestOIDCRefusals_EachRefusalIsWrittenWithItsReason_NeverWhatTheCallbackCarried(t *testing.T) {
	svc, corp, partner, _, audit := portalWorld(t)
	ctx := context.Background()
	const secretCode = "code-SECRET-4f2a"

	// A callback without code or state.
	if _, _, err := svc.FinishOIDCFor(ctx, "", "", application.ApplicationAdminUI); !errors.Is(err, application.ErrOIDCRejected) {
		t.Fatalf("empty callback: %v", err)
	}
	wantRefusal(t, lastRefusal(t, audit), "oidc", "", "", "malformed_callback")

	// A state nobody issued.
	if _, _, err := svc.FinishOIDCFor(ctx, secretCode, "state-INVENTED", application.ApplicationAdminUI); !errors.Is(err, application.ErrOIDCRejected) {
		t.Fatalf("unknown state: %v", err)
	}
	wantRefusal(t, lastRefusal(t, audit), "oidc", "", "", "unknown_attempt")

	// The callback of the other application.
	state := startFor(t, svc, "corp", application.ApplicationUserPortal)
	if _, _, err := svc.FinishOIDCFor(ctx, secretCode, state, application.ApplicationAdminUI); !errors.Is(err, application.ErrOIDCRejected) {
		t.Fatalf("wrong application: %v", err)
	}
	e := lastRefusal(t, audit)
	wantRefusal(t, e, "oidc:corp", "corp", application.ApplicationUserPortal, "wrong_application")
	if e.details["callback_application"] != application.ApplicationAdminUI {
		t.Errorf("callback_application = %q", e.details["callback_application"])
	}

	// An application nobody knows is not written as the callback spelled it.
	state = startFor(t, svc, "corp", application.ApplicationAdminUI)
	if _, _, err := svc.FinishOIDCFor(ctx, secretCode, state, "user-portal\n<script>"); !errors.Is(err, application.ErrOIDCRejected) {
		t.Fatalf("unknown application: %v", err)
	}
	if got := lastRefusal(t, audit).details["callback_application"]; got != "unknown" {
		t.Errorf("callback_application = %q, want \"unknown\"", got)
	}

	// A code the provider refuses.
	corp.refuse = true
	state = startFor(t, svc, "corp", application.ApplicationAdminUI)
	if _, _, err := svc.FinishOIDCFor(ctx, secretCode, state, application.ApplicationAdminUI); !errors.Is(err, application.ErrOIDCRejected) {
		t.Fatalf("refused code: %v", err)
	}
	wantRefusal(t, lastRefusal(t, audit), "oidc:corp", "corp", application.ApplicationAdminUI, "exchange_refused")
	corp.refuse = false

	// An ID token that does not verify: the provider answers for another attempt's nonce.
	state = startFor(t, svc, "partner", application.ApplicationAdminUI)
	delete(partner.attempts, state)
	partner.attempts["other"] = [2]string{"v", "n"}
	if _, _, err := svc.FinishOIDCFor(ctx, secretCode, state, application.ApplicationAdminUI); !errors.Is(err, application.ErrOIDCRejected) {
		t.Fatalf("bad id token: %v", err)
	}
	wantRefusal(t, lastRefusal(t, audit), "oidc:partner", "partner", application.ApplicationAdminUI, "id_token_refused")

	// A verified identity with no mapped role: named by its subject, as its account would be.
	corp.next = application.OIDCIdentity{Subject: "42", Name: "Eve", Groups: []string{"guests"}}
	state = startFor(t, svc, "corp", application.ApplicationUserPortal)
	if _, _, err := svc.FinishOIDCFor(ctx, secretCode, state, application.ApplicationUserPortal); !errors.Is(err, application.ErrNoRole) {
		t.Fatalf("no role: %v", err)
	}
	wantRefusal(t, lastRefusal(t, audit), "oidc:corp:42", "corp", application.ApplicationUserPortal, "no_role")

	if n := len(refusedOIDC(t, audit)); n != 7 {
		t.Errorf("%d refusals written, want 7", n)
	}
	for _, e := range audit.detailed {
		for k, v := range e.details {
			for _, leak := range []string{secretCode, "state-INVENTED", state, "idtoken", "invalid_grant", "Eve"} {
				if strings.Contains(v, leak) || strings.Contains(e.resourceID, leak) {
					t.Errorf("%s carries %q in %s=%q / %s", e.action, leak, k, v, e.resourceID)
				}
			}
		}
	}
}

func TestOIDCRefusals_AnExpiredAttemptAndARemovedProviderAreWritten(t *testing.T) {
	svc, p, store, now, _ := oidcService(t)
	audit := &detailedAudit{}
	svc.WithAudit(audit, nil)
	ctx := context.Background()

	state := start(t, svc)
	*now = now.Add(11 * time.Minute)
	if _, _, err := svc.FinishOIDC(ctx, "c", state); !errors.Is(err, application.ErrOIDCRejected) {
		t.Fatalf("expired: %v", err)
	}
	wantRefusal(t, lastRefusal(t, audit), "oidc", "", application.ApplicationAdminUI, "expired_attempt")
	*now = now.Add(-11 * time.Minute)

	// The attempt names a provider no longer configured.
	other := &fakeProvider{attempts: map[string][2]string{}}
	key, _ := infrastructure.GenerateSigningKey()
	restarted := application.NewAuthenticationService(store, infrastructure.Argon2Hasher{}, infrastructure.NewTokenIssuer(key), time.Hour).
		WithOIDCProviders([]application.OIDCEntry{{ID: "partner", Provider: other, Roles: application.RoleMap{"g": {"dba"}}}}, store).
		WithAudit(audit, nil)
	state = start(t, svc)
	if _, _, err := restarted.FinishOIDC(ctx, "c", state); !errors.Is(err, application.ErrOIDCRejected) {
		t.Fatalf("removed provider: %v", err)
	}
	wantRefusal(t, lastRefusal(t, audit), "oidc", "", application.ApplicationAdminUI, "provider_removed")
	_ = p
}

func TestOIDCRefusals_ASuccessWritesNoRefusal_AnAuditDownChangesNoAnswer(t *testing.T) {
	svc, corp, _, _, audit := portalWorld(t)
	ctx := context.Background()
	state := startFor(t, svc, "corp", application.ApplicationAdminUI)
	if _, _, err := svc.FinishOIDCFor(ctx, "c", state, application.ApplicationAdminUI); err != nil {
		t.Fatal(err)
	}
	if n := len(refusedOIDC(t, audit)); n != 0 {
		t.Fatalf("a success wrote %d refusals", n)
	}
	// At best: the audit down, a refusal is still the same refusal.
	audit.down = true
	corp.refuse = true
	state = startFor(t, svc, "corp", application.ApplicationAdminUI)
	if _, _, err := svc.FinishOIDCFor(ctx, "c", state, application.ApplicationAdminUI); !errors.Is(err, application.ErrOIDCRejected) {
		t.Fatalf("audit down: %v, want the same refusal", err)
	}
}

func TestOIDCRefusals_AFloodOfForgedCallbacksStaysWithinItsBudget(t *testing.T) {
	svc, _, _, _, audit := portalWorld(t)
	svc.WithAudit(audit, refusalbudget.New(3, 1))
	ctx := context.Background()
	for i := 0; i < 20; i++ {
		_, _, _ = svc.FinishOIDCFor(ctx, "c", "forged", application.ApplicationAdminUI)
	}
	if n := len(refusedOIDC(t, audit)); n != 3 {
		t.Fatalf("%d forged callbacks written, want the burst of 3", n)
	}
}
