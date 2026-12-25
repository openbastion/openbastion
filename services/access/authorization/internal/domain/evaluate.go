package domain

import (
	"cmp"
	"slices"
)

// Outcome is why a question is answered as it is (ADR-0225 §1).
type Outcome string

const (
	OutcomeAllowed  Outcome = "allowed"
	OutcomeDenied   Outcome = "denied_by_policy"
	OutcomeNoPolicy Outcome = "no_policy"
)

// Part is what a policy that covers a question does to its answer.
type Part string

const (
	PartDecides    Part = "decides"    // it gives the answer, alone or with others
	PartOverridden Part = "overridden" // an allow that a deny cancels
	PartInert      Part = "inert"      // an allow that does not name the break-glass it covers (ADR-0191)
)

// Applied is a policy that covers a question, and its part in the answer.
type Applied struct {
	Policy *Policy
	Part   Part
}

// Evaluation is the answer to a question, and every policy that covers it.
type Evaluation struct {
	Outcome Outcome
	Applied []Applied
}

// Evaluate is the one rule of access (docs/security/authorization-rbac-abac.md): every decision, and every
// explanation of one, comes from here (ADR-0225 §2). A policy counts when it matches BOTH resource
// and action. No policy that counts: refused. A deny: refused, whatever allows. An allow and no deny:
// allowed.
func Evaluate(policies []*Policy, resource, action string) Evaluation {
	out := Evaluation{Outcome: OutcomeNoPolicy}
	for _, p := range policies {
		if !p.Matches(resource, action) {
			continue
		}
		part := PartInert
		switch {
		case p.Effect == EffectDeny:
			part, out.Outcome = PartDecides, OutcomeDenied
		case p.Effect == EffectAllow && p.AllowGrants(resource, action):
			part = PartDecides
			if out.Outcome == OutcomeNoPolicy {
				out.Outcome = OutcomeAllowed
			}
		}
		out.Applied = append(out.Applied, Applied{p, part})
	}
	if out.Outcome == OutcomeDenied {
		for i, a := range out.Applied {
			if a.Part == PartDecides && a.Policy.Effect == EffectAllow {
				out.Applied[i].Part = PartOverridden
			}
		}
	}
	return out
}

// SortApplied puts the deciding policies first, then the overridden, then the inert.
func SortApplied(applied []Applied) {
	rank := map[Part]int{PartDecides: 0, PartOverridden: 1, PartInert: 2}
	slices.SortFunc(applied, func(a, b Applied) int {
		return cmp.Or(cmp.Compare(rank[a.Part], rank[b.Part]), comparePolicies(a.Policy, b.Policy))
	})
}
