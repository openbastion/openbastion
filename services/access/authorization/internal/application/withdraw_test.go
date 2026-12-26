package application_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/services/access/authorization/internal/application"
	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
	"github.com/openbastion/openbastion/services/access/authorization/internal/infrastructure"
)

// asked is the Authentication Service: it takes "good" as a proof, and keeps what it was asked.
type asked struct {
	got   []string
	after func() // what happens elsewhere while it answers
}

func (a *asked) Prove(_ context.Context, w domain.Withdrawal, proof []byte) error {
	return a.answer(fmt.Sprint(w), proof)
}

func (a *asked) ProveCreation(_ context.Context, actorID string, p domain.Policy, proof []byte) error {
	return a.answer(fmt.Sprint(actorID, " creates ", p.Name, " ", p.Role, " ", p.ResourcePattern, " ", p.ActionPattern, " ", p.Effect), proof)
}

func (a *asked) answer(what string, proof []byte) error {
	a.got = append(a.got, what+" "+string(proof))
	if a.after != nil {
		a.after()
	}
	switch string(proof) {
	case "good":
		return nil
	case "":
		return &application.ProofRequiredError{Challenge: "c"}
	}
	return &application.ProofRefusedError{Word: "second_factor_refused"}
}

const because = "the incident is over"

var admin = application.Actor{ID: "usr_a", Roles: []string{"admin"}}

func withdrawing(t *testing.T, policies ...*domain.Policy) (*application.AuthorizationService, *fakeAudit, *asked) {
	t.Helper()
	svc, a := readable(t, policies...)
	p := &asked{}
	return svc.WithProofs(p), a, p
}

// ADR-0231 §6: a deny goes with a second factor, once the audit has it; not before, not without.
func TestWithdraw_ADenyNeedsAProofAndTheAudit(t *testing.T) {
	ctx := context.Background()
	svc, a, proofs := withdrawing(t, stored("a", "ops", "vault:*", "open", grants), stored("d", "ops", "vault:x", "open", denies))
	open := func() bool { return allowed(t, svc, "ops", "vault:x", "open") }

	var need *application.ProofRequiredError
	if _, err := svc.WithdrawPolicy(ctx, admin, "d", because, nil); !errors.As(err, &need) || need.Challenge != "c" {
		t.Fatalf("without a proof: %v", err)
	}
	var refused *application.ProofRefusedError
	if _, err := svc.WithdrawPolicy(ctx, admin, "d", because, []byte("bad")); !errors.As(err, &refused) {
		t.Fatalf("with a wrong proof: %v", err)
	}
	a.down = true
	if _, err := svc.WithdrawPolicy(ctx, admin, "d", because, []byte("good")); !errors.Is(err, application.ErrAuditUnavailable) {
		t.Fatalf("without the audit: %v", err)
	}
	a.down = false
	if open() || len(a.got) != 0 {
		t.Fatalf("an access came back too soon, or was audited: %+v", a.got)
	}

	p, err := svc.WithdrawPolicy(ctx, admin, "d", "  "+because+" ", []byte("good"))
	if err != nil || p.ID != "d" || !open() {
		t.Fatalf("%+v %v", p, err)
	}
	if want := (domain.Withdrawal{PolicyID: "d", By: "usr_a", Reason: because}); proofs.got[len(proofs.got)-1] != fmt.Sprint(want, " good") {
		t.Fatalf("asked %q", proofs.got)
	}
	want := map[string]string{"name": "n-d", "role": "ops", "effect": "deny", "resource_pattern": "vault:x", "action_pattern": "open", "reason": because}
	if len(a.got) != 1 || a.signs != "+" || a.got[0].Action != "authz.policy_withdrawn" || a.got[0].ActorID != "usr_a" || a.got[0].ResourceType != "policy" || a.got[0].ResourceID != "d" ||
		fmt.Sprint(a.got[0].Details) != fmt.Sprint(want) {
		t.Fatalf("audited %+v", a.got)
	}
	if _, err := svc.WithdrawPolicy(ctx, admin, "d", because, []byte("good")); !errors.Is(err, domain.ErrNoSuchPolicy) {
		t.Fatalf("again: %v", err)
	}
	// No service to check it: a deny stays.
	svc, _ = readable(t, stored("d", "ops", "vault:x", "open", denies))
	svc.WithProofs(nil)
	if _, err := svc.WithdrawPolicy(ctx, admin, "d", because, []byte("good")); !errors.Is(err, application.ErrNoProofVerifier) {
		t.Fatalf("nobody checks: %v", err)
	}
}

// ADR-0231 §5: an allow goes at once, the audit down or not, and asks for no proof.
func TestWithdraw_AnAllowWaitsForNothing(t *testing.T) {
	ctx := context.Background()
	svc, a, proofs := withdrawing(t, stored("a", "ops", "vault:*", "open", grants))
	a.down = true
	if p, err := svc.WithdrawPolicy(ctx, admin, "a", because, nil); err != nil || p.ID != "a" || len(proofs.got) != 0 {
		t.Fatalf("%+v %v, proofs %v", p, err, proofs.got)
	}
	if allowed(t, svc, "ops", "vault:x", "open") {
		t.Fatal("the access is still there")
	}
	a.down = false
	if n, err := svc.SendOwedAudit(ctx); n != 1 || err != nil || a.got[0].Action != "authz.policy_withdrawn" || a.got[0].Details["reason"] != because || a.signs != "+" {
		t.Fatalf("%d owed event(s), %v: %+v", n, err, a.got)
	}
	// Created again: another policy, another identifier.
	if p, err := svc.CreatePolicy(ctx, admin.Roles, "again", "ops", "vault:*", "open", grants, "adm", "usr_a", []byte("good")); err != nil || p.ID == "a" {
		t.Fatalf("%+v %v", p, err)
	}
}

func TestWithdraw_WhoMay_AndWhyIsSaid(t *testing.T) {
	ctx := context.Background()
	svc, a, proofs := withdrawing(t, stored("d", "ops", "vault:x", "open", denies),
		stored("c1", "creator", "authz:policy-admin", "authz:policy:create", grants), stored("w1", "withdrawer", "authz:policy-admin", "authz:policy:withdraw", grants))
	for _, role := range []string{"ops", "reader", "creator", "withdrawer"} {
		for _, id := range []string{"d", "none"} { // the same answer: they learn nothing of what exists
			before := len(a.got)
			if _, err := svc.WithdrawPolicy(ctx, application.Actor{ID: "x", Roles: []string{role}}, id, because, []byte("good")); !errors.Is(err, application.ErrAccessDenied) {
				t.Errorf("%s %s: %v", role, id, err)
			}
			if e := a.got[len(a.got)-1]; len(a.got) != before+1 || a.signs[before] != '-' || e.Action != "authz.policy_withdrawn" || e.ResourceID != "authz:policy-admin" || e.Details["policy_id"] != id {
				t.Errorf("%s %s: audited %+v", role, id, a.got[before:])
			}
		}
	}
	for _, reason := range []string{"", "too short", "         short         ", "two\nlines of text", strings.Repeat("x", 257), "not utf-8 \xff at all"} {
		if _, err := svc.WithdrawPolicy(ctx, admin, "d", reason, []byte("good")); !errors.Is(err, application.ErrInvalidReason) {
			t.Errorf("%q: %v", reason, err)
		}
	}
	if _, err := svc.WithdrawPolicy(ctx, admin, "none", because, nil); !errors.Is(err, domain.ErrNoSuchPolicy) {
		t.Errorf("unknown: %v", err)
	}
	if len(proofs.got) != 0 {
		t.Errorf("a proof was asked for nothing: %v", proofs.got)
	}
	// Both rights, from two roles, are enough.
	if _, err := svc.WithdrawPolicy(ctx, application.Actor{ID: "x", Roles: []string{"creator", "withdrawer"}}, "d", strings.Repeat("é", 10), []byte("good")); err != nil {
		t.Errorf("with both rights: %v", err)
	}
}

// ADR-0231 §3: whoever withdraws can still create and withdraw, so somebody always can.
func TestWithdraw_ItsAuthorKeepsBothRights(t *testing.T) {
	ctx := context.Background()
	svc, _, _ := withdrawing(t, stored("c1", "admin", "authz:policy-admin", "authz:policy:create", grants))
	if _, err := svc.WithdrawPolicy(ctx, admin, "r2", because, nil); !errors.Is(err, application.ErrWithdrawalLocksOut) {
		t.Fatalf("the only right to withdraw: %v", err)
	}
	if _, err := svc.WithdrawPolicy(ctx, admin, "c1", because, nil); err != nil {
		t.Fatalf("one that another covers: %v", err)
	}
	if _, err := svc.CreatePolicy(ctx, admin.Roles, "w", "admin", "authz:policy-admin", "authz:policy:withdraw", grants, "adm", "usr_a", []byte("good")); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.WithdrawPolicy(ctx, admin, "r2", because, nil); !errors.Is(err, application.ErrWithdrawalLocksOut) {
		t.Fatalf("the only right to create: %v", err)
	}
	if created, err := svc.BootstrapAdminPolicy(ctx, "intruder", "x"); created || err != nil {
		t.Fatalf("the bootstrap plays again: %v %v", created, err)
	}
}

// Between the check and the write, the world changes: the rights are asked for again behind the lock.
func TestWithdrawAndDeny_AskForTheRightAgainWhenTheyWrite(t *testing.T) {
	ctx := context.Background()
	for name, meanwhile := range map[string]func(*application.AuthorizationService) error{
		"the right was withdrawn": func(s *application.AuthorizationService) error {
			_, err := s.WithdrawPolicy(ctx, application.Actor{ID: "usr_b", Roles: []string{"other"}}, "r2", because, nil)
			return err
		},
		"the right was denied": func(s *application.AuthorizationService) error {
			_, err := s.CreatePolicy(ctx, []string{"other"}, "n", "admin", "*", "*", denies, "b", "usr_b", nil)
			return err
		},
	} {
		svc, a, proofs := withdrawing(t, stored("d", "ops", "vault:x", "open", denies), stored("o", "other", "authz:policy-admin", "*", grants))
		proofs.after = func() {
			proofs.after = nil
			if err := meanwhile(svc); err != nil {
				t.Fatal(name, err)
			}
		}
		if _, err := svc.WithdrawPolicy(ctx, admin, "d", because, []byte("good")); !errors.Is(err, application.ErrAccessDenied) {
			t.Errorf("%s: %v", name, err)
		}
		for _, e := range a.got {
			if e.ResourceID == "d" {
				t.Errorf("%s: audited as done: %+v", name, e)
			}
		}
	}

	// A deny that is created: its author's right goes between the two.
	s := &racing{PolicyRepository: infrastructure.NewInMemoryStore()}
	for _, p := range []*domain.Policy{stored("r2", "admin", "authz:policy-admin", "*", grants), stored("o", "other", "authz:policy-admin", "*", grants)} {
		if err := s.Create(ctx, p, func() error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	svc := application.NewAuthorizationService(s, &fakeAudit{}).WithProofs(noFactor{})
	s.before = func() {
		if _, err := svc.CreatePolicy(ctx, []string{"other"}, "n", "admin", "authz:*", "*", denies, "b", "usr_b", nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.CreatePolicy(ctx, admin.Roles, "n", "other", "authz:*", "*", denies, "a", "usr_a", nil); !errors.Is(err, application.ErrAccessDenied) {
		t.Fatalf("two authors locked each other out: %v", err)
	}
	if !allowed(t, svc, "other", "authz:policy-admin", "authz:policy:create") {
		t.Fatal("nobody can create a policy any more")
	}
}

// racing lets something happen just before a deny is written.
type racing struct {
	domain.PolicyRepository
	before func()
}

func (r *racing) CreateOwing(ctx context.Context, p *domain.Policy, e domain.AuditEvent, g domain.Guard) error {
	if f := r.before; f != nil {
		r.before = nil
		f()
	}
	return r.PolicyRepository.CreateOwing(ctx, p, e, g)
}

// ADR-0231 §9: what the withdrawal would change, and why it would be refused; nothing is done.
func TestSimulateWithdrawal(t *testing.T) {
	ctx := context.Background()
	svc, a, _ := withdrawing(t, stored("a", "ops", "vault:*", "open", grants), stored("d", "ops", "vault:x", "open", denies), stored("d2", "ops", "vault:x*", "*", denies),
		stored("far", "dba", "vault:x", "open", grants))
	q := []application.Question{question("vault:x", "open", "ops"), question("vault:y", "open", "ops")}
	try := func(actor application.Actor, id string) application.Simulation {
		t.Helper()
		sim, err := svc.SimulateWithdrawal(ctx, actor, id, q, application.Assumed{})
		if err != nil {
			t.Fatal(err)
		}
		return sim
	}
	sim := try(admin, "d")
	if sim.Refusal != "" || sim.Redundant == nil || sim.Redundant.ID != "d2" || ids(sim.SameRole.Policies) != "a" || ids(sim.OtherRoles.Policies) != "far" ||
		fmt.Sprint(sim.Trials) != "[{denied_by_policy denied_by_policy} {allowed allowed}]" {
		t.Errorf("one that another covers: %+v", sim)
	}
	if e := a.got[0]; e.Action != "authz.policy_simulated" || e.Details["withdrawn_policy_id"] != "d" || e.Details["effect"] != "deny" || e.Details["overlap_count"] != "2" {
		t.Errorf("audited %+v", e)
	}
	if sim = try(admin, "a"); sim.Redundant != nil || ids(sim.SameRole.Policies) != "d d2" || fmt.Sprint(sim.Trials[1]) != "{allowed no_policy}" {
		t.Errorf("an allow: %+v", sim)
	}
	for _, tc := range []struct {
		who  application.Actor
		id   string
		want application.Refusal
	}{{reader, "a", application.RefusedNoRight}, {reader, "none", application.RefusedNoRight}, {admin, "none", application.RefusedNotFound}, {admin, "r2", application.RefusedLocksAuthorOut}} {
		if got := try(application.Actor{ID: "u", Roles: append(tc.who.Roles, "reader")}, tc.id); got.Refusal != tc.want {
			t.Errorf("%s: %q, want %q", tc.id, got.Refusal, tc.want)
		}
	}
	for _, id := range []string{"", "a\nb", strings.Repeat("x", 257)} {
		if _, err := svc.SimulateWithdrawal(ctx, admin, id, nil, application.Assumed{}); !errors.Is(err, application.ErrInvalidReading) {
			t.Errorf("%.9q: %v", id, err)
		}
	}
	if _, err := svc.SimulateWithdrawal(ctx, application.Actor{Roles: []string{"ops"}}, "a", nil, application.Assumed{}); !errors.Is(err, application.ErrAccessDenied) {
		t.Errorf("without the right to read: %v", err)
	}
	if !allowed(t, svc, "ops", "vault:y", "open") {
		t.Error("a trial withdrew the policy")
	}
}
