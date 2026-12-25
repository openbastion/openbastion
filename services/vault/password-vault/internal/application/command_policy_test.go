package application_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/openbastion/openbastion/pkg/commandpolicy"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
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
	stored := func() commandpolicy.Policy { a, _ := store.Get(ctx, "shell"); return a.CommandPolicy }
	if !stored().Empty() {
		t.Fatalf("a new account judges commands: %+v", stored())
	}
	want := commandpolicy.Policy{Rules: []commandpolicy.Rule{{Program: "systemctl", Words: []string{"stop"}, Outcome: commandpolicy.Deny}, {Program: "rm", Outcome: commandpolicy.Alert}}}

	refused := func(when string, wantErr error, account string, policy commandpolicy.Policy) {
		t.Helper()
		if _, err := svc.SetCommandPolicy(ctx, "operator", []string{"dba"}, account, policy); !errors.Is(err, wantErr) {
			t.Fatalf("%s: %v, want %v", when, err, wantErr)
		}
		if !stored().Empty() {
			t.Fatalf("%s: the policy changed: %+v", when, stored())
		}
	}
	authz.allowed, audit.down = false, true
	refused("a refusal nobody can audit", application.ErrAuditUnavailable, "shell", want)
	audit.down = false
	refused("without the right", application.ErrAccessDenied, "shell", want)
	if authz.lastResource != "vault:account-admin:shell" || authz.lastAction != "vault:account:command-policy" {
		t.Fatalf("authorization checked %s %s", authz.lastResource, authz.lastAction)
	}
	authz.allowed = true
	refused("review, not enforced yet", commandpolicy.ErrInvalidPolicy, "shell", commandpolicy.Policy{Rules: []commandpolicy.Rule{{Program: "rm", Outcome: commandpolicy.Review}}})
	refused("an RDP account", application.ErrNotSSH, "desk", want)
	refused("an unknown account", domain.ErrNotFound, "nobody", want)
	audit.down = true
	refused("without audit", application.ErrAuditUnavailable, "shell", want)
	audit.down = false

	got, err := svc.SetCommandPolicy(ctx, "operator", adminRoles, "shell", want)
	normalized, _ := want.Normalized()
	if err != nil || !reflect.DeepEqual(got, normalized) || !reflect.DeepEqual(stored(), normalized) {
		t.Fatalf("answered %+v, stored %+v, error %v", got, stored(), err)
	}
	stored().Rules[0].Words[0] = "start"
	stored().Rules[1].Outcome = commandpolicy.Allow
	if !reflect.DeepEqual(stored(), normalized) {
		t.Fatal("a caller changed the stored policy through its copy")
	}

	if err := svc.DisableAccount(ctx, adminRoles, "shell"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetCommandPolicy(ctx, "operator", adminRoles, "shell", commandpolicy.Policy{}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a disabled account: %v", err)
	}

	wantEvents := []string{"operator|vault.command_policy_set|shell|false", "operator|vault.command_policy_set|shell|true"}
	if !reflect.DeepEqual(audit.events, wantEvents) {
		t.Fatalf("audit events = %v", audit.events)
	}
	digest, _ := want.Digest()
	for _, d := range audit.details {
		if !reflect.DeepEqual(d, map[string]string{"rule_count": "2", "default_outcome": "allow", "policy_sha256": digest}) {
			t.Fatalf("audit details = %v", d)
		}
	}
}
