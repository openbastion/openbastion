package application_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/services/access/authorization/internal/application"
	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
	"github.com/openbastion/openbastion/services/access/authorization/internal/infrastructure"
)

func stored(id, role, resource, action string, effect domain.Effect) *domain.Policy {
	return &domain.Policy{ID: id, Name: "n-" + id, Role: role, ResourcePattern: resource, ActionPattern: action, Effect: effect}
}

const grants, denies = domain.EffectAllow, domain.EffectDeny

// readable is a service whose "reader" may read the policies, and "admin" create them too.
func readable(t *testing.T, policies ...*domain.Policy) (*application.AuthorizationService, *fakeAudit) {
	t.Helper()
	s, a := infrastructure.NewInMemoryStore(), &fakeAudit{}
	for _, p := range append(policies, stored("r1", "reader", "authz:policy-admin", "authz:policy:read", grants), stored("r2", "admin", "authz:policy-admin", "*", grants)) {
		if err := s.Create(context.Background(), p, func() error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	return application.NewAuthorizationService(s, a).WithProofs(noFactor{}), a
}

var reader = application.Actor{ID: "usr_r", Roles: []string{"reader"}}

func ids(policies []*domain.Policy) (out string) {
	for _, p := range policies {
		out += p.ID + " "
	}
	return strings.TrimSpace(out)
}

func question(resource, action string, roles ...string) application.Question {
	return application.Question{Roles: roles, Resource: resource, Action: action}
}

// Each reading asks for the right, is written before it is answered, and says nothing otherwise.
func TestReadings_AskForTheRightAndAreAuditedFirst(t *testing.T) {
	ctx := context.Background()
	for name, read := range map[string]func(*application.AuthorizationService, application.Actor) (string, error){
		"authz.policies_read": func(s *application.AuthorizationService, a application.Actor) (string, error) {
			page, err := s.ListPolicies(ctx, a, domain.PolicyFilter{Role: "ops", Effect: denies}, 1, 50)
			return ids(page.Items), err
		},
		"authz.decision_explained": func(s *application.AuthorizationService, a application.Actor) (string, error) {
			e, err := s.Explain(ctx, a, "usr_bob", question("vault:x", "open", "ops"), application.Assumed{})
			return string(e.Outcome), err
		},
		"authz.policy_simulated": func(s *application.AuthorizationService, a application.Actor) (string, error) {
			sim, err := s.Simulate(ctx, a, *stored("", "ops", "vault:*", "open", grants), []application.Question{question("vault:x", "open", "ops")}, application.Assumed{})
			return fmt.Sprint(len(sim.Trials)), err
		},
	} {
		svc, a := readable(t, stored("d", "ops", "vault:*", "*", denies))
		for _, roles := range [][]string{nil, {"ops"}} {
			if _, err := read(svc, application.Actor{ID: "x", Roles: roles}); !errors.Is(err, application.ErrAccessDenied) {
				t.Errorf("%s by %v: %v", name, roles, err)
			}
		}
		if len(a.got) != 0 {
			t.Errorf("%s: a refusal was audited as a reading: %+v", name, a.got)
		}
		if got, err := read(svc, reader); err != nil || got == "" {
			t.Fatalf("%s: %q %v", name, got, err)
		}
		if len(a.got) != 1 || a.signs != "+" || a.got[0].Action != name || a.got[0].ActorID != "usr_r" || a.got[0].ResourceType != "policy" || a.got[0].ResourceID != "authz:policy-admin" {
			t.Errorf("%s: audited %+v", name, a.got)
		}
		for key, value := range a.got[0].Details {
			if !domain.ValidText(value) {
				t.Errorf("%s: detail %s is %q, which the audit refuses", name, key, value)
			}
		}
		want := map[string]map[string]string{
			"authz.policies_read":      {"role": "ops", "effect": "deny", "page": "1", "page_size": "50", "returned_count": "1", "total_count": "1"},
			"authz.decision_explained": {"user_id": "usr_bob", "resource": "vault:x", "action": "open", "roles": "ops", "role_count": "1", "policy_count": "1"},
			"authz.policy_simulated":   {"role": "ops", "effect": "allow", "resource_pattern": "vault:*", "action_pattern": "open", "question_count": "1", "overlap_count": "1"},
		}[name]
		if fmt.Sprint(a.got[0].Details) != fmt.Sprint(want) {
			t.Errorf("%s: details %v, want %v", name, a.got[0].Details, want)
		}
		a.down = true
		if _, err := read(svc, reader); !errors.Is(err, application.ErrAuditUnavailable) {
			t.Errorf("%s without the audit: %v", name, err)
		}
	}
}

func TestListPolicies_PagesInOneOrder(t *testing.T) {
	svc, _ := readable(t, stored("c", "b", "z", "a", grants), stored("b", "a", "z", "b", denies), stored("a", "a", "z", "b", grants), stored("d", "a", "y", "c", grants))
	list := func(f domain.PolicyFilter, page, size int) string {
		p, err := svc.ListPolicies(context.Background(), reader, f, page, size)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("%s/%d", ids(p.Items), p.Total)
	}
	for _, tc := range []struct{ got, want string }{
		{list(domain.PolicyFilter{}, 1, 100), "d a b r2 c r1/6"},
		{list(domain.PolicyFilter{}, 1, 2), "d a/6"},
		{list(domain.PolicyFilter{}, 3, 2), "c r1/6"},
		{list(domain.PolicyFilter{}, 9, 2), "/6"},
		{list(domain.PolicyFilter{Role: "a"}, 1, 50), "d a b/3"},
		{list(domain.PolicyFilter{Role: "a", Effect: denies}, 1, 50), "b/1"},
		{list(domain.PolicyFilter{Role: "none"}, 1, 50), "/0"},
	} {
		if tc.got != tc.want {
			t.Errorf("got %s, want %s", tc.got, tc.want)
		}
	}
	for _, tc := range []struct {
		f          domain.PolicyFilter
		page, size int
	}{{domain.PolicyFilter{}, 0, 50}, {domain.PolicyFilter{}, 100_001, 50}, {domain.PolicyFilter{}, 1, 0}, {domain.PolicyFilter{}, 1, 101}, {domain.PolicyFilter{Effect: "Deny"}, 1, 50}, {domain.PolicyFilter{Role: "a\n"}, 1, 50}} {
		if _, err := svc.ListPolicies(context.Background(), reader, tc.f, tc.page, tc.size); !errors.Is(err, application.ErrInvalidReading) {
			t.Errorf("%+v: %v", tc, err)
		}
	}
}

func TestExplain_NamesEveryPolicyThatCounts(t *testing.T) {
	svc, _ := readable(t, stored("a1", "ops", "*", "*", grants), stored("d2", "ops", "breakglass:*", "*", denies), stored("d1", "dba", "breakglass:account:x", "open", denies),
		stored("a2", "ops", "breakglass:*", "open", grants), stored("z", "ops", "vault:*", "open", grants), stored("other", "hr", "*", "*", denies))
	e, err := svc.Explain(context.Background(), reader, "", question("breakglass:account:x", "open", "ops", "dba", "ops"), application.Assumed{})
	if err != nil {
		t.Fatal(err)
	}
	got := ""
	for _, a := range e.Applied {
		got += a.Policy.ID + ":" + string(a.Part) + " "
	}
	if got != "d1:decides d2:decides a2:overridden a1:inert " || e.Outcome != domain.OutcomeDenied || e.Total != 4 || !slices.Equal(e.Roles, []string{"dba", "ops"}) {
		t.Fatalf("%s %+v", got, e)
	}

	var many []*domain.Policy
	for i := range 120 {
		many = append(many, stored(fmt.Sprintf("p%03d", i), "ops", "vault:*", fmt.Sprintf("%s*", strings.Repeat("o", i+1)), grants))
	}
	svc, _ = readable(t, append(many, stored("last", "zz", "vault:x", strings.Repeat("o", 200), denies))...)
	e, err = svc.Explain(context.Background(), reader, "", question("vault:x", strings.Repeat("o", 200), "ops", "zz"), application.Assumed{})
	if err != nil || e.Total != 121 || len(e.Applied) != 100 || e.Applied[0].Policy.ID != "last" {
		t.Fatalf("%d of %d, %v: the one that decides must be shown", len(e.Applied), e.Total, err)
	}
}

func TestExplain_BoundsTheQuestion(t *testing.T) {
	svc, a := readable(t)
	roles := func(n int) (out []string) {
		for i := range n {
			out = append(out, fmt.Sprintf("role-%04d", i))
		}
		return out
	}
	for _, tc := range []struct {
		user string
		q    application.Question
		ok   bool
	}{
		{"", question("r", "a", roles(32)...), true},
		{"", question("r", "a", roles(33)...), false},
		{"", question("r", "a"), false},
		{"usr", question("r", "a"), true}, // an account without any role
		{"usr", question("r", "a", roles(1024)...), true},
		{"usr", question("r", "a", roles(1025)...), false},
		{"", question("r*", "a", "x"), false},
		{"", question("r", "*", "x"), false},
		{"", question("", "a", "x"), false},
		{"", question("r", "", "x"), false},
		{"", question(strings.Repeat("r", 257), "a", "x"), false},
		{"", question("r", "a", ""), false},
	} {
		_, err := svc.Explain(context.Background(), reader, tc.user, tc.q, application.Assumed{})
		if (err == nil) != tc.ok || !tc.ok && !errors.Is(err, application.ErrInvalidReading) {
			t.Errorf("user %q, %d roles, %q %q: %v", tc.user, len(tc.q.Roles), tc.q.Resource, tc.q.Action, err)
		}
	}
	last := a.got[len(a.got)-1].Details // 1,024 roles: as many whole names as fit
	if len(last["roles"]) > 256 || !strings.HasSuffix(last["roles"], ",role-0024") || last["role_count"] != "1024" {
		t.Errorf("audited %v", last)
	}
	if _, err := svc.Simulate(context.Background(), reader, *stored("", "x", "r", "a", grants), []application.Question{question("r*", "a", "x")}, application.Assumed{}); !errors.Is(err, application.ErrInvalidReading) {
		t.Errorf("simulate with a wildcard: %v", err)
	}
	var hundred []application.Question
	for range 100 {
		hundred = append(hundred, question("r", "a", "x"))
	}
	if _, err := svc.Simulate(context.Background(), reader, *stored("", "x", "r", "a", grants), hundred, application.Assumed{}); err != nil {
		t.Errorf("100 questions: %v", err)
	}
	if _, err := svc.Simulate(context.Background(), reader, *stored("", "x", "r", "a", grants), append(hundred, hundred[0]), application.Assumed{}); !errors.Is(err, application.ErrInvalidReading) {
		t.Errorf("101 questions: %v", err)
	}
}

func TestSimulate_SaysWhatCreationWouldDo_AndWritesNothing(t *testing.T) {
	ctx, admin := context.Background(), application.Actor{ID: "usr_a", Roles: []string{"admin"}}
	base := []*domain.Policy{
		stored("wide", "ops", "vault:*", "open", grants), stored("block", "ops", "vault:prod-*", "*", denies),
		stored("hr", "hr", "vault:prod-1", "open", grants), stored("star", "ops", "*", "*", grants),
	}
	svc, _ := readable(t, base...)
	ask := []application.Question{question("vault:prod-1", "open", "hr"), question("vault:prod-1", "open", "hr", "ops"), question("vault:dev", "open", "ops")}

	sim, err := svc.Simulate(ctx, admin, *stored("", "ops", "vault:dev", "open", denies), ask, application.Assumed{})
	if err != nil || sim.Refusal != "" || sim.Redundant != nil || ids(sim.SameRole.Policies) != "star wide" || sim.SameRole.Total != 2 || sim.OtherRoles.Total != 0 {
		t.Fatalf("%+v %v", sim, err)
	}
	want := []application.Trial{{domain.OutcomeAllowed, domain.OutcomeAllowed}, {domain.OutcomeDenied, domain.OutcomeDenied}, {domain.OutcomeAllowed, domain.OutcomeDenied}}
	if !slices.Equal(sim.Trials, want) {
		t.Fatalf("trials %+v", sim.Trials)
	}
	sim, _ = svc.Simulate(ctx, admin, *stored("", "ops", "vault:prod-1", "open", denies), nil, application.Assumed{})
	if sim.Redundant == nil || sim.Redundant.ID != "block" || ids(sim.OtherRoles.Policies) != "hr" {
		t.Fatalf("%+v", sim)
	}
	// "*" does not grant break-glass: this allow adds something to it.
	if sim, _ = svc.Simulate(ctx, admin, *stored("", "ops", "breakglass:*", "open", grants), nil, application.Assumed{}); sim.Redundant != nil {
		t.Fatalf("redundant with %+v", sim.Redundant)
	}

	for _, tc := range []struct {
		candidate *domain.Policy
		actor     application.Actor
		want      application.Refusal
	}{
		{stored("", "ops", "x", "y", "Allow"), admin, application.RefusedInvalidEffect},
		{stored("", "ops\n", "x", "y", grants), admin, application.RefusedInvalidText},
		{stored("", "ops", "x*y", "y", grants), admin, application.RefusedInvalidPattern},
		{stored("", "ops", "b*", "y", grants), admin, application.RefusedBreakGlass},
		{stored("", "ops", "x", "y", grants), reader, application.RefusedNoRight},
		{stored("", "admin", "authz:*", "*", denies), admin, application.RefusedLocksAuthorOut},
		{stored("", "ops", "vault:*", "open", grants), admin, application.RefusedDuplicate},
		{stored("", "ops", "vault:*", "open", denies), admin, ""}, // the other effect is another policy
		{stored("", "ops", "x", "y", grants), admin, ""},
	} {
		sim, err := svc.Simulate(ctx, tc.actor, *tc.candidate, ask, application.Assumed{})
		if err != nil || sim.Refusal != tc.want {
			t.Errorf("%+v: %q %v, want %q", tc.candidate, sim.Refusal, err, tc.want)
		}
		invalid := slices.Contains([]application.Refusal{application.RefusedInvalidEffect, application.RefusedInvalidText, application.RefusedInvalidPattern, application.RefusedBreakGlass}, tc.want)
		if invalid && (sim.Redundant != nil || sim.SameRole.Total+sim.OtherRoles.Total != 0 || slices.ContainsFunc(sim.Trials, func(tr application.Trial) bool { return tr.Before != tr.After }) || len(sim.Trials) != 3) {
			t.Errorf("%+v, refused, changes something: %+v", tc.candidate, sim)
		}
		// The creation itself says the same.
		_, err = svc.CreatePolicy(ctx, tc.actor.Roles, tc.candidate.Name, tc.candidate.Role, tc.candidate.ResourcePattern, tc.candidate.ActionPattern, tc.candidate.Effect, "a", "a", nil)
		if (err == nil) != (tc.want == "") && tc.want != application.RefusedDuplicate { // the in-memory store has no unique key
			t.Errorf("%+v: created with %v, simulated %q", tc.candidate, err, tc.want)
		}
	}
	// Refused to this actor, a policy that somebody else could create is weighed all the same.
	svc, _ = readable(t, base...)
	sim, _ = svc.Simulate(ctx, reader, *stored("", "ops", "vault:dev", "open", denies), ask, application.Assumed{})
	if sim.Refusal != application.RefusedNoRight || sim.SameRole.Total != 2 || sim.Trials[2].After != domain.OutcomeDenied {
		t.Errorf("for a reader: %+v", sim)
	}
	if sim, _ = svc.Simulate(ctx, admin, *stored("", "ops", "vault:*", "open", grants), nil, application.Assumed{}); sim.Refusal != application.RefusedDuplicate || sim.Redundant == nil || sim.Redundant.ID != "star" {
		t.Errorf("a duplicate: %+v", sim)
	}
	if _, err := svc.Simulate(ctx, admin, *stored("", "zz", "x", "y", denies), nil, application.Assumed{}); err != nil {
		t.Fatal(err)
	}
	if page, _ := svc.ListPolicies(ctx, admin, domain.PolicyFilter{}, 1, 100); page.Total != len(base)+2 {
		t.Fatalf("%d policies after a trial", page.Total)
	}
}

// What the audit would refuse in a candidate is left out of its event, which is written all the same;
// and the policies shown are bounded where their number is not.
func TestSimulate_BoundsWhatItWritesAndShows(t *testing.T) {
	var many []*domain.Policy
	for i := range 101 {
		many = append(many, stored(fmt.Sprintf("p%03d", i), "ops", fmt.Sprintf("vault:%03d", i), "open", grants))
	}
	svc, a := readable(t, many...)
	if _, err := svc.Simulate(context.Background(), reader, *stored("", "ops\n", strings.Repeat("x", 257), "open", "no"), nil, application.Assumed{}); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(a.got[0].Details); got != "map[action_pattern:open effect:no overlap_count:0 question_count:0]" {
		t.Errorf("audited %s", got)
	}
	sim, err := svc.Simulate(context.Background(), reader, *stored("", "ops", "vault:*", "*", denies), nil, application.Assumed{})
	if err != nil || sim.SameRole.Total != 101 || len(sim.SameRole.Policies) != 100 {
		t.Errorf("%d of %d shown, %v", len(sim.SameRole.Policies), sim.SameRole.Total, err)
	}
}

func TestReadings_FailClosedWithTheStore(t *testing.T) {
	svc := application.NewAuthorizationService(erroringPolicyRepository{}, &fakeAudit{}).WithProofs(noFactor{})
	if _, err := svc.Explain(context.Background(), reader, "", question("r", "a", "x"), application.Assumed{}); err == nil || errors.Is(err, application.ErrAccessDenied) {
		t.Errorf("%v", err)
	}
}
