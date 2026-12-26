package domain_test

import (
	"math/rand/v2"
	"testing"

	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
)

// The comparisons and the evaluation, held to a second writing of the rule on every resource and
// action of a small world: what a policy covers, or crosses, is what the answers say.

var (
	worldValues = []string{"a", "ab", "abc", "b", "breakglass", "breakglass:", "breakglass:x", "breakglass:xy", "breakglass-", "breakglass-approve:x", "breakglass-review:x", "breakglassZ", "c"}
	worldRes    = append(append([]string{}, worldValues...), "*", "a*", "ab*", "b*", "breakglass*", "breakglass:*", "breakglass:x*", "breakglass-*", "breakglass-approve:*", "abc*")
	worldAct    = []string{"r", "rw", "s", "*", "r*"}
	worldActs   = []string{"r", "rw", "rwx", "s", "t"}
)

func acts(p domain.Policy, resource, action string) bool {
	return p.Effect == domain.EffectDeny && p.Matches(resource, action) || p.Effect == domain.EffectAllow && p.AllowGrants(resource, action)
}

// anywhere: resources of the world, and one more letter under each, so that a prefix is never alone.
func anywhere(f func(resource, action string)) {
	for _, r := range worldValues {
		for _, suffix := range []string{"", "~", "q"} {
			for _, a := range worldActs {
				f(r+suffix, a)
			}
		}
	}
}

func TestCoversAndOpposes_AreWhatTheAnswersSay(t *testing.T) {
	covering, opposing := 0, 0
	for _, r1 := range worldRes {
		for _, a1 := range worldAct {
			for _, r2 := range worldRes {
				for _, a2 := range worldAct {
					for _, effect := range []domain.Effect{domain.EffectAllow, domain.EffectDeny} {
						p := domain.Policy{Role: "x", ResourcePattern: r1, ActionPattern: a1, Effect: effect}
						q := domain.Policy{Role: "x", ResourcePattern: r2, ActionPattern: a2, Effect: effect}
						// A candidate allow never covers break-glass without naming it: it is refused before.
						if effect == domain.EffectDeny || !domain.CoversBreakGlassUnnamed(r2) {
							all := true
							anywhere(func(r, a string) { all = all && (!acts(q, r, a) || acts(p, r, a)) })
							if got := p.Covers(q); got != all {
								t.Fatalf("%+v covers %+v: %v, want %v", p, q, got, all)
							}
							if all {
								covering++
							}
						}
						q.Effect = domain.EffectAllow
						if effect == domain.EffectAllow {
							q.Effect = domain.EffectDeny
						}
						some := false
						anywhere(func(r, a string) { some = some || acts(p, r, a) && acts(q, r, a) })
						if got := p.Opposes(q); got != some {
							t.Fatalf("%+v opposes %+v: %v, want %v", p, q, got, some)
						}
						if some {
							opposing++
						}
					}
				}
			}
		}
	}
	if covering < 100 || opposing < 100 {
		t.Fatalf("%d and %d cases: the world is too small", covering, opposing)
	}
	p := domain.Policy{Role: "x", ResourcePattern: "*", ActionPattern: "*", Effect: domain.EffectDeny}
	for _, q := range []domain.Policy{{Role: "y", ResourcePattern: "a", ActionPattern: "r", Effect: domain.EffectDeny}, {Role: "x", ResourcePattern: "a", ActionPattern: "r", Effect: domain.EffectAllow}} {
		if p.Covers(q) {
			t.Errorf("%+v covers %+v", p, q)
		}
	}
	if p.Opposes(p) {
		t.Error("a policy opposes one of its own effect")
	}
}

func TestEvaluate_IsTheRule_AndSaysWhatEachPolicyDoes(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	seen := map[domain.Outcome]int{}
	parts := map[domain.Part]int{}
	for range 20000 {
		policies := make([]*domain.Policy, rnd.IntN(6))
		for i := range policies {
			policies[i] = &domain.Policy{ResourcePattern: worldRes[rnd.IntN(len(worldRes))], ActionPattern: worldAct[rnd.IntN(len(worldAct))], Effect: domain.EffectAllow}
			if rnd.IntN(4) == 0 {
				policies[i].Effect = domain.EffectDeny
			}
		}
		resource, action := worldValues[rnd.IntN(len(worldValues))], worldActs[rnd.IntN(len(worldActs))]
		denied, granted, covering := false, false, 0
		for _, p := range policies {
			denied = denied || p.Effect == domain.EffectDeny && acts(*p, resource, action)
			granted = granted || p.Effect == domain.EffectAllow && acts(*p, resource, action)
			if p.Matches(resource, action) {
				covering++
			}
		}
		want := domain.OutcomeNoPolicy
		if denied {
			want = domain.OutcomeDenied
		} else if granted {
			want = domain.OutcomeAllowed
		}
		e := domain.Evaluate(policies, resource, action, domain.Facts{})
		if e.Outcome != want || len(e.Applied) != covering {
			t.Fatalf("%s %s: %+v, want %s with %d policies", resource, action, e, want, covering)
		}
		for _, a := range e.Applied {
			part := domain.PartDecides
			switch {
			case !acts(*a.Policy, resource, action):
				part = domain.PartInert
			case denied && a.Policy.Effect == domain.EffectAllow:
				part = domain.PartOverridden
			}
			if a.Part != part {
				t.Fatalf("%s %s: %+v is %s, want %s", resource, action, a.Policy, a.Part, part)
			}
			parts[a.Part]++
		}
		seen[e.Outcome]++
	}
	if len(seen) != 3 || len(parts) != 3 {
		t.Fatalf("%v %v: not every case was drawn", seen, parts)
	}
	// An effect that is neither, which the database refuses, grants nothing.
	if e := domain.Evaluate([]*domain.Policy{{ResourcePattern: "*", ActionPattern: "*", Effect: "Allow"}}, "a", "r", domain.Facts{}); e.Outcome != domain.OutcomeNoPolicy {
		t.Fatalf("%+v", e)
	}
}
