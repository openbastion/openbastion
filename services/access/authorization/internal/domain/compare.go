package domain

import (
	"cmp"
	"slices"
	"strings"
)

// Comparing policies with one another (ADR-0225 §4), where Matches compares one with a question.
// A pattern is an exact value or a prefix: two patterns that meet are nested, so what they have in
// common is the narrower of the two.

// within reports whether every value of narrow is one of wide.
func within(narrow, wide string) bool {
	stem, wildcard := strings.CutSuffix(wide, "*")
	if !wildcard {
		return narrow == wide
	}
	return strings.HasPrefix(strings.TrimSuffix(narrow, "*"), stem)
}

// reaches reports whether p does something on the resources of pattern, which lies within its own: a
// deny always does, an allow must name a break-glass resource to grant it (ADR-0191).
func (p Policy) reaches(pattern string) bool {
	return p.Effect == EffectDeny || grantsByName(p.ResourcePattern, strings.TrimSuffix(pattern, "*"))
}

// Covers reports whether p, of the same role and effect as q, already does all that q does. One with
// conditions only covers one that has the same.
func (p Policy) Covers(q Policy) bool {
	return p.Role == q.Role && p.Effect == q.Effect &&
		(p.Conditions == nil || p.Conditions.Canonical() == q.Conditions.Canonical()) &&
		within(q.ResourcePattern, p.ResourcePattern) && within(q.ActionPattern, p.ActionPattern) && p.reaches(q.ResourcePattern)
}

// Opposes reports whether one of p and q denies something that the other allows, for whoever holds
// both roles.
func (p Policy) Opposes(q Policy) bool {
	if p.Effect == q.Effect || !within(p.ActionPattern, q.ActionPattern) && !within(q.ActionPattern, p.ActionPattern) {
		return false
	}
	common := p.ResourcePattern
	switch {
	case within(p.ResourcePattern, q.ResourcePattern):
	case within(q.ResourcePattern, p.ResourcePattern):
		common = q.ResourcePattern
	default:
		return false
	}
	return p.reaches(common) && q.reaches(common)
}

// SortPolicies puts policies in the one order they are listed in: that of their unique key.
func SortPolicies(policies []*Policy) {
	slices.SortFunc(policies, comparePolicies)
}

func comparePolicies(a, b *Policy) int {
	return cmp.Or(cmp.Compare(a.Role, b.Role), cmp.Compare(a.ResourcePattern, b.ResourcePattern),
		cmp.Compare(a.ActionPattern, b.ActionPattern), cmp.Compare(a.Effect, b.Effect),
		cmp.Compare(a.Conditions.Canonical(), b.Conditions.Canonical()), cmp.Compare(a.ID, b.ID))
}
