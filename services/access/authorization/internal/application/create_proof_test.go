package application_test

import (
	"context"
	"errors"
	"testing"

	"github.com/openbastion/openbastion/services/access/authorization/internal/application"
	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
)

// failing answers every question with err.
type failing struct{ err error }

func (f failing) Prove(context.Context, domain.Withdrawal, []byte) error { return f.err }
func (f failing) ProveCreation(context.Context, string, domain.Policy, []byte) error {
	return f.err
}

// ADR-0232 §1, §3: an allow exists once its author has proved exactly it, and the audit has it.
func TestCreatePolicy_AnAllowNeedsAProofAndTheAudit(t *testing.T) {
	svc, a, proofs := withdrawing(t)
	create := func(proof string) (*domain.Policy, error) {
		var given []byte
		if proof != "" {
			given = []byte(proof)
		}
		return svc.CreatePolicy(context.Background(), admin.Roles, "n", "ops", "vault:x", "open", grants, "alice", "usr_a", given)
	}
	open := func() bool { return allowed(t, svc, "ops", "vault:x", "open") }

	var need *application.ProofRequiredError
	if _, err := create(""); !errors.As(err, &need) || need.Challenge != "c" {
		t.Fatalf("without a proof: %v", err)
	}
	var refused *application.ProofRefusedError
	if _, err := create("bad"); !errors.As(err, &refused) {
		t.Fatalf("with a wrong proof: %v", err)
	}
	a.down = true
	if _, err := create("good"); !errors.Is(err, application.ErrAuditUnavailable) {
		t.Fatalf("without the audit: %v", err)
	}
	a.down = false
	if open() || len(a.got) != 0 {
		t.Fatalf("an access was given too soon, or audited: %+v", a.got)
	}
	p, err := create("good")
	if err != nil || !open() {
		t.Fatalf("%+v %v", p, err)
	}
	if last := proofs.got[len(proofs.got)-1]; last != "usr_a creates n ops vault:x open allow good" {
		t.Fatalf("asked %q", last)
	}
	if len(a.got) != 1 || a.signs != "+" || a.got[0].ResourceID != p.ID || a.got[0].Details["second_factor"] != "verified" {
		t.Fatalf("audited %+v", a.got)
	}
}

// ADR-0232 §6, §7: only an installation that has no second factor does without. Nothing else passes for it.
func TestCreatePolicy_OnlyAnInstallationWithoutASecondFactorDoesWithout(t *testing.T) {
	svc, a := readable(t)
	create := func() error {
		_, err := svc.CreatePolicy(context.Background(), admin.Roles, "n", "ops", "vault:x", "open", grants, "alice", "usr_a", nil)
		return err
	}
	svc.WithProofs(nil)
	if err := create(); !errors.Is(err, application.ErrNoProofVerifier) {
		t.Errorf("nobody checks: %v", err)
	}
	for _, err := range []error{
		errors.New("dial tcp: refused"),
		&application.ProofRefusedError{Word: "second_factor_not_enrolled"},
		&application.ProofRefusedError{Word: "second_factor_refused"},
		&application.ProofLockedError{},
	} {
		svc.WithProofs(failing{err})
		if got := create(); !errors.Is(got, err) {
			t.Errorf("%v: %v", err, got)
		}
	}
	if len(a.got) != 0 || allowed(t, svc, "ops", "vault:x", "open") {
		t.Fatalf("an access was given: %+v", a.got)
	}
	svc.WithProofs(noFactor{})
	if err := create(); err != nil || len(a.got) != 1 || a.got[0].Details["second_factor"] != "none" {
		t.Fatalf("%v, audited %+v", err, a.got)
	}
}

// ADR-0232 §2, §5: a cut waits for nothing, and nobody is asked for a proof that would serve nothing.
func TestCreatePolicy_WhatAsksForNoProof(t *testing.T) {
	ctx := context.Background()
	svc, a, proofs := withdrawing(t, stored("a", "ops", "vault:*", "open", grants))
	if _, err := svc.CreatePolicy(ctx, admin.Roles, "stop", "ops", "vault:x", "open", denies, "alice", "usr_a", nil); err != nil || allowed(t, svc, "ops", "vault:x", "open") {
		t.Fatalf("a deny: %v", err)
	}
	if _, err := svc.CreatePolicy(ctx, admin.Roles, "another name", "ops", "vault:*", "open", grants, "alice", "usr_a", nil); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Errorf("a duplicate: %v", err)
	}
	if _, err := svc.CreatePolicy(ctx, []string{"ops"}, "n", "ops", "vault:y", "*", grants, "bob", "usr_b", []byte("good")); !errors.Is(err, application.ErrAccessDenied) {
		t.Errorf("without the right: %v", err)
	}
	if _, err := svc.CreatePolicy(ctx, admin.Roles, "n", "ops", "a*b", "open", grants, "alice", "usr_a", nil); !errors.Is(err, domain.ErrInvalidPolicyPattern) {
		t.Errorf("a pattern: %v", err)
	}
	if len(proofs.got) != 0 {
		t.Errorf("a proof was asked: %v", proofs.got)
	}
	// Neither of the four rules that make a policy the same is forgotten.
	base := domain.Policy{Role: "r", ResourcePattern: "x", ActionPattern: "y", Effect: grants}
	for _, other := range []domain.Policy{
		{Role: "s", ResourcePattern: "x", ActionPattern: "y", Effect: grants}, {Role: "r", ResourcePattern: "z", ActionPattern: "y", Effect: grants},
		{Role: "r", ResourcePattern: "x", ActionPattern: "z", Effect: grants}, {Role: "r", ResourcePattern: "x", ActionPattern: "y", Effect: denies},
	} {
		if base.SameRule(other) {
			t.Errorf("%+v is not %+v", other, base)
		}
	}
	if n, err := svc.SendOwedAudit(ctx); n != 1 || err != nil || a.got[len(a.got)-1].Details["second_factor"] != "" {
		t.Errorf("the deny: %d event(s), %v: %+v", n, err, a.got)
	}
}
