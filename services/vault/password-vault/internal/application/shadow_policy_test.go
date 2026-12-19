package application_test

import (
	"context"
	"errors"
	"testing"

	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

func TestShadowPolicyIsOptInAuthorizedAndAudited(t *testing.T) {
	svc, store, authz, audit := pinnedService(t)
	ctx := context.Background()
	if err := svc.OnboardPinned(ctx, adminRoles, application.OnboardInput{ID: "shadow-rdp", Name: "rdp", Username: "Administrator", TargetHost: "10.0.0.5:3389", Protocol: "rdp", Policy: domain.RotationManual, InitialSecret: []byte("pw")}); err != nil {
		t.Fatal(err)
	}
	if err := onboardTest(svc, ctx, adminRoles, "shadow-ssh", "ssh", "root", host, "ssh", domain.RotationManual, []byte("pw")); err != nil {
		t.Fatal(err)
	}
	initial, err := svc.GetShadowPolicy(ctx, "shadow-rdp")
	if err != nil || initial != domain.DefaultShadowPolicy() {
		t.Fatalf("new account Shadow policy = %+v, err=%v", initial, err)
	}

	want := domain.ShadowPolicy{Enabled: true, ConsentRequired: true, DefaultDurationMinutes: 45}
	authz.allowed, audit.down = false, true
	if err := svc.SetShadowPolicy(ctx, "operator", adminRoles, "shadow-rdp", want); !errors.Is(err, application.ErrAuditUnavailable) {
		t.Fatalf("unaudited denial = %v", err)
	}
	audit.down = false
	if err := svc.SetShadowPolicy(ctx, "operator", adminRoles, "shadow-rdp", want); !errors.Is(err, application.ErrAccessDenied) {
		t.Fatalf("unauthorized write = %v", err)
	}
	if authz.lastResource != "vault:account-admin:shadow-rdp" || authz.lastAction != "vault:account:shadow-policy" {
		t.Fatalf("authorization checked %s %s", authz.lastResource, authz.lastAction)
	}

	authz.allowed = true
	audit.down = true
	if err := svc.SetShadowPolicy(ctx, "operator", adminRoles, "shadow-rdp", want); !errors.Is(err, application.ErrAuditUnavailable) {
		t.Fatalf("audit outage = %v", err)
	}
	got, _ := store.GetShadowPolicy(ctx, "shadow-rdp")
	if got != domain.DefaultShadowPolicy() {
		t.Fatalf("policy changed without audit: %+v", got)
	}
	audit.down = false
	if err := svc.SetShadowPolicy(ctx, "operator", adminRoles, "shadow-rdp", want); err != nil {
		t.Fatal(err)
	}
	got, err = svc.GetShadowPolicy(ctx, "shadow-rdp")
	if err != nil || got != want {
		t.Fatalf("stored policy = %+v, err=%v", got, err)
	}
	if len(audit.events) != 2 || audit.events[0] != "operator|vault.shadow_policy_set|shadow-rdp|false" || audit.events[1] != "operator|vault.shadow_policy_set|shadow-rdp|true" {
		t.Fatalf("audit events = %v", audit.events)
	}

	if err := svc.SetShadowPolicy(ctx, "operator", adminRoles, "shadow-rdp", domain.ShadowPolicy{Enabled: true, ConsentRequired: true, DefaultDurationMinutes: 61}); !errors.Is(err, domain.ErrInvalidShadowPolicy) {
		t.Fatalf("overlong policy accepted: %v", err)
	}
	if err := svc.SetShadowPolicy(ctx, "operator", adminRoles, "shadow-ssh", want); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("SSH account accepted Shadow policy: %v", err)
	}
}
