package application_test

import (
	"context"
	"errors"
	"testing"

	"github.com/openbastion/openbastion/pkg/sshtunnel"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

func TestSetSSHTunnelPolicyIsAuthorizedAuditedAndSSHOnly(t *testing.T) {
	svc, store, authz, audit := pinnedService(t)
	ctx := context.Background()
	if err := onboardTest(svc, ctx, adminRoles, "shell", "s", "root", host, "ssh", domain.RotationManual, []byte("pw")); err != nil {
		t.Fatal(err)
	}
	if err := svc.OnboardPinned(ctx, adminRoles, application.OnboardInput{ID: "desk", Name: "d", Username: "operator", TargetHost: "10.0.0.5:3389", Protocol: "rdp", Policy: domain.RotationManual, InitialSecret: []byte("pw")}); err != nil {
		t.Fatal(err)
	}
	policy := func() sshtunnel.Policy { a, _ := store.Get(ctx, "shell"); return a.SSHTunnelPolicy }
	if got := policy(); len(got.Destinations) != 0 {
		t.Fatalf("new account must deny tunnels by default: %+v", got)
	}

	want := sshtunnel.Policy{Destinations: []sshtunnel.Destination{{Host: "DB.INTERNAL.", Port: 5432}, {Host: "10.20.30.40", Port: 8443}}}
	authz.allowed, audit.down = false, true
	if _, err := svc.SetSSHTunnelPolicy(ctx, "operator", []string{"dba"}, "shell", want); !errors.Is(err, application.ErrAuditUnavailable) || len(policy().Destinations) != 0 {
		t.Fatalf("unaudited refusal changed policy: %v %+v", err, policy())
	}
	audit.down = false
	if _, err := svc.SetSSHTunnelPolicy(ctx, "operator", []string{"dba"}, "shell", want); !errors.Is(err, application.ErrAccessDenied) || len(policy().Destinations) != 0 {
		t.Fatalf("unauthorized caller changed policy: %v %+v", err, policy())
	}
	if authz.lastResource != "vault:account-admin:shell" || authz.lastAction != "vault:account:ssh-tunnel-policy" {
		t.Fatalf("authorization checked %s %s", authz.lastResource, authz.lastAction)
	}

	authz.allowed = true
	invalid := sshtunnel.Policy{Destinations: []sshtunnel.Destination{{Host: "db.internal", Port: 5432}, {Host: "DB.INTERNAL.", Port: 5432}}}
	if _, err := svc.SetSSHTunnelPolicy(ctx, "operator", adminRoles, "shell", invalid); !errors.Is(err, sshtunnel.ErrInvalidPolicy) || len(policy().Destinations) != 0 {
		t.Fatalf("duplicate destination accepted or stored: %v %+v", err, policy())
	}
	audit.down = true
	if _, err := svc.SetSSHTunnelPolicy(ctx, "operator", adminRoles, "shell", want); !errors.Is(err, application.ErrAuditUnavailable) || len(policy().Destinations) != 0 {
		t.Fatalf("policy changed without audit: %v %+v", err, policy())
	}
	audit.down = false
	got, err := svc.SetSSHTunnelPolicy(ctx, "operator", adminRoles, "shell", want)
	if err != nil || len(got.Destinations) != 2 || got.Destinations[0] != (sshtunnel.Destination{Host: "db.internal", Port: 5432}) {
		t.Fatalf("normalized policy = %+v, error %v", got, err)
	}
	stored := policy()
	if len(stored.Destinations) != 2 || stored.Destinations[0].Host != "db.internal" {
		t.Fatalf("stored policy = %+v", stored)
	}
	stored.Destinations[0].Host = "mutated"
	if policy().Destinations[0].Host != "db.internal" {
		t.Fatal("in-memory account copies share the stored destination slice")
	}
	if _, err := svc.SetSSHTunnelPolicy(ctx, "operator", adminRoles, "desk", want); !errors.Is(err, application.ErrNotSSH) {
		t.Fatalf("RDP account accepted SSH tunnel policy: %v", err)
	}
	if got := policy(); len(got.Destinations) != 2 {
		t.Fatalf("failed RDP policy write affected SSH account: %+v", got)
	}

	wantEvents := []string{
		"operator|vault.ssh_tunnel_policy_set|shell|false",
		"operator|vault.ssh_tunnel_policy_set|shell|true",
	}
	if len(audit.events) != len(wantEvents) {
		t.Fatalf("audit events=%v", audit.events)
	}
	for i := range wantEvents {
		if audit.events[i] != wantEvents[i] {
			t.Fatalf("audit events=%v", audit.events)
		}
	}
	digest, err := want.Digest()
	if err != nil {
		t.Fatal(err)
	}
	if len(audit.details) != 2 || audit.details[0]["destination_count"] != "2" || audit.details[0]["policy_sha256"] != digest || audit.details[1]["policy_sha256"] != digest {
		t.Fatalf("policy digest was not covered by the signed audit event: %+v", audit.details)
	}
}
