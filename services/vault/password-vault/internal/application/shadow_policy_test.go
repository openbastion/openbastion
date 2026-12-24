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

	want := domain.ShadowPolicy{Enabled: true, ConsentRequired: true, DefaultDurationMinutes: 45, TakeoverMaxMinutes: 5}
	authz.allowed, audit.down = false, true
	if _, err := svc.SetShadowPolicy(ctx, "operator", adminRoles, "shadow-rdp", want); !errors.Is(err, application.ErrAuditUnavailable) {
		t.Fatalf("unaudited denial = %v", err)
	}
	audit.down = false
	if _, err := svc.SetShadowPolicy(ctx, "operator", adminRoles, "shadow-rdp", want); !errors.Is(err, application.ErrAccessDenied) {
		t.Fatalf("unauthorized write = %v", err)
	}
	if authz.lastResource != "vault:account-admin:shadow-rdp" || authz.lastAction != "vault:account:shadow-policy" {
		t.Fatalf("authorization checked %s %s", authz.lastResource, authz.lastAction)
	}

	authz.allowed = true
	audit.down = true
	if _, err := svc.SetShadowPolicy(ctx, "operator", adminRoles, "shadow-rdp", want); !errors.Is(err, application.ErrAuditUnavailable) {
		t.Fatalf("audit outage = %v", err)
	}
	got, _ := store.GetShadowPolicy(ctx, "shadow-rdp")
	if got != domain.DefaultShadowPolicy() {
		t.Fatalf("policy changed without audit: %+v", got)
	}
	audit.down = false
	if _, err := svc.SetShadowPolicy(ctx, "operator", adminRoles, "shadow-rdp", want); err != nil {
		t.Fatal(err)
	}
	got, err = svc.GetShadowPolicy(ctx, "shadow-rdp")
	if err != nil || got != want {
		t.Fatalf("stored policy = %+v, err=%v", got, err)
	}
	if len(audit.events) != 2 || audit.events[0] != "operator|vault.shadow_policy_set|shadow-rdp|false" || audit.events[1] != "operator|vault.shadow_policy_set|shadow-rdp|true" {
		t.Fatalf("audit events = %v", audit.events)
	}

	if _, err := svc.SetShadowPolicy(ctx, "operator", adminRoles, "shadow-rdp", domain.ShadowPolicy{Enabled: true, ConsentRequired: true, DefaultDurationMinutes: 61}); !errors.Is(err, domain.ErrInvalidShadowPolicy) {
		t.Fatalf("overlong policy accepted: %v", err)
	}
	if _, err := svc.SetShadowPolicy(ctx, "operator", adminRoles, "shadow-ssh", want); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("SSH account accepted Shadow policy: %v", err)
	}
}

// ADR-0206: a policy only shortens a takeover, and a client that does not know the field changes nothing.
func TestTakeoverMaximumOfAnAccount(t *testing.T) {
	svc, store, _, audit := pinnedService(t)
	ctx := context.Background()
	if err := svc.OnboardPinned(ctx, adminRoles, application.OnboardInput{ID: "rdp", Name: "rdp", Username: "Administrator", TargetHost: "10.0.0.5:3389", Protocol: "rdp", Policy: domain.RotationManual, InitialSecret: []byte("pw")}); err != nil {
		t.Fatal(err)
	}
	set := func(minutes int) (domain.ShadowPolicy, error) {
		return svc.SetShadowPolicy(ctx, "operator", adminRoles, "rdp", domain.ShadowPolicy{Enabled: true, ConsentRequired: true, DefaultDurationMinutes: 30, TakeoverMaxMinutes: minutes})
	}
	for _, c := range []struct {
		set, stored int
		audited     string
	}{{0, 15, "unchanged"}, {5, 5, "5"}, {0, 5, "unchanged"}, {15, 15, "15"}, {1, 1, "1"}} {
		got, err := set(c.set)
		if err != nil || got.TakeoverMaxMinutes != c.stored {
			t.Fatalf("set %d: %+v, %v, want %d", c.set, got, err, c.stored)
		}
		if stored, err := store.GetShadowPolicy(ctx, "rdp"); err != nil || stored != got {
			t.Fatalf("stored %+v, %v, want %+v", stored, err, got)
		}
		if audit.details[len(audit.details)-1]["takeover_max_minutes"] != c.audited {
			t.Fatalf("set %d: audited %v, want %q", c.set, audit.details[len(audit.details)-1], c.audited)
		}
	}
	for _, minutes := range []int{-1, 16, 60} {
		if _, err := set(minutes); !errors.Is(err, domain.ErrInvalidShadowPolicy) {
			t.Errorf("%d minutes accepted: %v", minutes, err)
		}
	}
	if stored, _ := store.GetShadowPolicy(ctx, "rdp"); stored.TakeoverMaxMinutes != 1 {
		t.Fatalf("a refused change was stored: %+v", stored)
	}
}
