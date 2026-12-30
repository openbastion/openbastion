package application_test

import (
	"context"
	"errors"
	"testing"

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/cmdpolicy/judge"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/infrastructure"
)

func TestSetCommandPolicyIsAuthorizedAuditedAndSSHOnly(t *testing.T) {
	svc, store, authz, audit := pinnedService(t)
	ctx := context.Background()
	if err := onboardTest(svc, ctx, adminRoles, "shell", "s", "root", host, "ssh", domain.RotationManual, []byte("pw")); err != nil {
		t.Fatal(err)
	}
	if err := svc.OnboardPinned(ctx, adminRoles, application.OnboardInput{ID: "desk", Name: "d", Username: "operator", TargetHost: "10.0.0.5:3389", Protocol: "rdp", Policy: domain.RotationManual, InitialSecret: []byte("pw")}); err != nil {
		t.Fatal(err)
	}
	policy := func() cmdpolicy.Policy { a, _ := store.Get(ctx, "shell"); return a.CommandPolicy }
	if got := policy(); len(got.Rules) != 0 {
		t.Fatalf("new account permits every command by default: %+v", got)
	}

	want := cmdpolicy.Policy{Rules: []cmdpolicy.Rule{{Command: "systemctl   stop", Outcome: cmdpolicy.Deny}, {Command: "passwd", Outcome: cmdpolicy.Alert}}, Otherwise: cmdpolicy.Allow}
	authz.allowed, audit.down = false, true
	if _, err := svc.SetCommandPolicy(ctx, "operator", []string{"dba"}, "shell", want); !errors.Is(err, application.ErrAuditUnavailable) || len(policy().Rules) != 0 {
		t.Fatalf("unaudited refusal changed policy: %v %+v", err, policy())
	}
	audit.down = false
	if _, err := svc.SetCommandPolicy(ctx, "operator", []string{"dba"}, "shell", want); !errors.Is(err, application.ErrAccessDenied) || len(policy().Rules) != 0 {
		t.Fatalf("unauthorized caller changed policy: %v %+v", err, policy())
	}
	if authz.lastResource != "vault:account-admin:shell" || authz.lastAction != "vault:account:command-policy" {
		t.Fatalf("authorization checked %s %s", authz.lastResource, authz.lastAction)
	}

	authz.allowed = true
	later := cmdpolicy.Policy{Rules: []cmdpolicy.Rule{{Command: "reboot", Outcome: "later"}}, Otherwise: cmdpolicy.Allow}
	if _, err := svc.SetCommandPolicy(ctx, "operator", adminRoles, "shell", later); !errors.Is(err, cmdpolicy.ErrInvalidPolicy) || len(policy().Rules) != 0 {
		t.Fatalf("a policy that nothing applies is stored: %v %+v", err, policy())
	}
	invalid := cmdpolicy.Policy{Rules: []cmdpolicy.Rule{{Command: "reboot", Outcome: cmdpolicy.Deny}, {Command: " reboot", Outcome: cmdpolicy.Allow}}}
	if _, err := svc.SetCommandPolicy(ctx, "operator", adminRoles, "shell", invalid); !errors.Is(err, cmdpolicy.ErrInvalidPolicy) || len(policy().Rules) != 0 {
		t.Fatalf("duplicate rule accepted or stored: %v %+v", err, policy())
	}
	audit.down = true
	if _, err := svc.SetCommandPolicy(ctx, "operator", adminRoles, "shell", want); !errors.Is(err, application.ErrAuditUnavailable) || len(policy().Rules) != 0 {
		t.Fatalf("policy changed without audit: %v %+v", err, policy())
	}
	audit.down = false
	got, err := svc.SetCommandPolicy(ctx, "operator", adminRoles, "shell", want)
	if err != nil || len(got.Rules) != 2 || got.Rules[0] != (cmdpolicy.Rule{Command: "systemctl stop", Outcome: cmdpolicy.Deny}) {
		t.Fatalf("normalized policy = %+v, error %v", got, err)
	}
	stored := policy()
	if len(stored.Rules) != 2 || stored.Rules[0].Command != "systemctl stop" {
		t.Fatalf("stored policy = %+v", stored)
	}
	stored.Rules[0].Command = "mutated"
	if policy().Rules[0].Command != "systemctl stop" {
		t.Fatal("in-memory account copies share the stored rules")
	}
	if _, err := svc.SetCommandPolicy(ctx, "operator", adminRoles, "desk", want); !errors.Is(err, application.ErrNoShell) {
		t.Fatalf("RDP account accepted command policy: %v", err)
	}
	if got := policy(); len(got.Rules) != 2 {
		t.Fatalf("failed RDP policy write affected SSH account: %+v", got)
	}

	wantEvents := []string{
		"operator|vault.command_policy_set|shell|false",
		"operator|vault.command_policy_set|shell|true",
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
	if len(audit.details) != 2 || audit.details[0]["rule_count"] != "2" || audit.details[0]["policy_sha256"] != digest || audit.details[1]["policy_sha256"] != digest {
		t.Fatalf("policy digest was not covered by the signed audit event: %+v", audit.details)
	}
}

func TestSetCommandPolicyNeedsAnAuditAndALiveAccount(t *testing.T) {
	_, store, authz, _ := pinnedService(t)
	kms, _ := infrastructure.NewLocalKMS()
	unaudited := application.NewVaultService(store, store, store, kms, authz)
	ctx := context.Background()
	audited := application.NewVaultService(store, store, store, kms, authz).WithRotation(newFakeTarget(), &fakeAudit{})
	if err := onboardTest(audited, ctx, adminRoles, "shell", "s", "root", host, "ssh", domain.RotationManual, []byte("pw")); err != nil {
		t.Fatal(err)
	}
	policy := cmdpolicy.Policy{Rules: []cmdpolicy.Rule{{Command: "reboot", Outcome: cmdpolicy.Deny}}, Otherwise: cmdpolicy.Allow}
	if _, err := unaudited.SetCommandPolicy(ctx, "operator", adminRoles, "shell", policy); !errors.Is(err, application.ErrAuditUnavailable) {
		t.Fatalf("without an audit: %v", err)
	}
	audit := &fakeAudit{}
	svc := unaudited.WithRotation(newFakeTarget(), audit)
	if err := store.Disable(ctx, "shell"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetCommandPolicy(ctx, "operator", adminRoles, "shell", policy); !errors.Is(err, domain.ErrNotFound) || len(audit.events) != 0 {
		t.Fatalf("a disabled account: %v, audited %v", err, audit.events)
	}
}

// A trial is not a change: it is authorized as one, and stores and audits nothing.
func TestTryCommandPolicyIsAuthorizedAndChangesNothing(t *testing.T) {
	svc, store, authz, audit := pinnedService(t)
	ctx := context.Background()
	if err := onboardTest(svc, ctx, adminRoles, "shell", "s", "root", host, "ssh", domain.RotationManual, []byte("pw")); err != nil {
		t.Fatal(err)
	}
	policy := cmdpolicy.Policy{Rules: []cmdpolicy.Rule{{Command: "reboot", Outcome: cmdpolicy.Deny}}, Otherwise: cmdpolicy.Allow}
	audit.down = true
	got, err := svc.TryCommandPolicy(ctx, adminRoles, "shell", policy, []string{"sudo reboot"})
	if err != nil || len(got) != 1 || got[0].Effect != judge.Refused || got[0].Rule != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	if a, _ := store.Get(ctx, "shell"); len(a.CommandPolicy.Rules) != 0 {
		t.Fatalf("a trial stored a policy: %+v", a.CommandPolicy)
	}
	authz.allowed = false
	if got, err := svc.TryCommandPolicy(ctx, []string{"dba"}, "shell", policy, []string{"ls"}); !errors.Is(err, application.ErrAccessDenied) || got != nil {
		t.Fatalf("without the right: %+v %v", got, err)
	}
	if authz.lastResource != "vault:account-admin:shell" || authz.lastAction != "vault:account:command-policy" {
		t.Fatalf("authorization checked %s %s", authz.lastResource, authz.lastAction)
	}
	authz.allowed, audit.down = true, false
	if err := svc.DisableAccount(ctx, "ann", adminRoles, "shell"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.TryCommandPolicy(ctx, adminRoles, "shell", policy, []string{"ls"}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a disabled account: %v", err)
	}
}
