package domain

import (
	"cmp"
	"slices"
	"time"
)

// Outcome is why a question is answered as it is (ADR-0225 §1).
type Outcome string

const (
	OutcomeAllowed  Outcome = "allowed"
	OutcomeDenied   Outcome = "denied_by_policy"
	OutcomeNoPolicy Outcome = "no_policy"
	// OutcomeConditions: a policy would allow, if its conditions were met (ADR-0236).
	OutcomeConditions Outcome = "conditions_not_met"
)

// Part is what a policy that covers a question does to its answer.
type Part string

const (
	PartDecides    Part = "decides"    // it gives the answer, alone or with others
	PartOverridden Part = "overridden" // an allow that a deny cancels
	PartInert      Part = "inert"      // an allow that does not name the break-glass it covers (ADR-0191)
	PartUnmet      Part = "unmet"      // an allow whose conditions are not met (ADR-0236)
)

// Applied is a policy that covers a question, and its part in the answer.
type Applied struct {
	Policy *Policy
	Part   Part
	Unmet  []Unmet // of PartUnmet
}

// Evaluation is the answer to a question, and every policy that covers it.
type Evaluation struct {
	Outcome Outcome
	Applied []Applied
	Unmet   []Unmet   // of OutcomeConditions: every kind that is missing somewhere
	Until   time.Time // of OutcomeAllowed: when the last schedule that allows ends; zero, never
	// Conditional: no allow without conditions decides, so the facts of the request do. Only then may the
	// audit of a session hold them (ADR-0236 §18).
	Conditional bool
}

// Evaluate is the one rule of access (docs/security/authorization-rbac-abac.md): every decision, and every
// explanation of one, comes from here (ADR-0225 §2). A policy counts when it matches BOTH resource
// and action. No policy that counts: refused. A deny: refused, whatever allows. An allow and no deny:
// allowed. An allow whose conditions f does not meet does not allow (ADR-0236).
func Evaluate(policies []*Policy, resource, action string, f Facts) Evaluation {
	out := Evaluation{Outcome: OutcomeNoPolicy}
	endless, plain := false, false
	for _, p := range policies {
		if !p.Matches(resource, action) {
			continue
		}
		part := PartInert
		var unmet []Unmet
		switch {
		case p.Effect == EffectDeny:
			part, out.Outcome = PartDecides, OutcomeDenied
		case p.Effect == EffectAllow && p.AllowGrants(resource, action):
			var until time.Time
			if unmet, until = p.Conditions.judge(f); len(unmet) > 0 {
				part = PartUnmet
				out.Unmet = append(out.Unmet, unmet...)
				if out.Outcome == OutcomeNoPolicy {
					out.Outcome = OutcomeConditions
				}
				break
			}
			part = PartDecides
			plain = plain || p.Conditions == nil
			if out.Outcome != OutcomeDenied {
				out.Outcome = OutcomeAllowed
			}
			if endless = endless || until.IsZero(); until.After(out.Until) {
				out.Until = until
			}
		}
		out.Applied = append(out.Applied, Applied{p, part, unmet})
	}
	out.Conditional = out.Outcome == OutcomeConditions || out.Outcome == OutcomeAllowed && !plain
	if out.Outcome != OutcomeAllowed || endless {
		out.Until = time.Time{}
	}
	if out.Outcome != OutcomeConditions {
		out.Unmet = nil
	}
	slices.Sort(out.Unmet)
	out.Unmet = slices.Compact(out.Unmet)
	if out.Outcome == OutcomeDenied {
		for i, a := range out.Applied {
			if a.Part == PartDecides && a.Policy.Effect == EffectAllow {
				out.Applied[i].Part = PartOverridden
			}
		}
	}
	return out
}

// SortApplied puts the deciding policies first, then those whose conditions are not met, the overridden, the inert.
func SortApplied(applied []Applied) {
	rank := map[Part]int{PartDecides: 0, PartUnmet: 1, PartOverridden: 2, PartInert: 3}
	slices.SortFunc(applied, func(a, b Applied) int {
		return cmp.Or(cmp.Compare(rank[a.Part], rank[b.Part]), comparePolicies(a.Policy, b.Policy))
	})
}
