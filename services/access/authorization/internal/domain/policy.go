// Package domain holds the Authorization Service's entities. See
// docs/architecture/data-architecture.md §3 (policies) and docs/security/authorization-rbac-abac.md
// (deny-by-default, principe du moindre privilège).
package domain

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type Effect string

const (
	EffectAllow Effect = "allow"
	EffectDeny  Effect = "deny"
)

// Valid reports whether e is one of the two effects.
func (e Effect) Valid() bool { return e == EffectAllow || e == EffectDeny }

// Policy mirrors the policies table. A policy is scoped to a single role —
// CheckAccess evaluates it against the caller's roles, never against an
// individual user directly (docs/architecture/data-architecture.md §3).
type Policy struct {
	ID              string
	Name            string
	Role            string
	ResourcePattern string
	ActionPattern   string
	Effect          Effect
	Conditions      *Conditions // of an allow (ADR-0236); nil, none
	CreatedBy       string
	CreatedAt       time.Time
}

// Matches reports whether both resource and action satisfy the policy patterns.
// Patterns support a single trailing "*" wildcard; any other pattern is exact.
// A policy is applicable only when BOTH dimensions match (ADR-0114).
func (p Policy) Matches(resource, action string) bool {
	return matchesPattern(p.ResourcePattern, resource) && matchesPattern(p.ActionPattern, action)
}

// SameRule reports whether p and q say the same: the store keeps such a policy once, whatever its name.
func (p Policy) SameRule(q Policy) bool {
	return p.Role == q.Role && p.ResourcePattern == q.ResourcePattern && p.ActionPattern == q.ActionPattern && p.Effect == q.Effect &&
		p.Conditions.Canonical() == q.Conditions.Canonical()
}

// ValidPattern accepts a non-empty exact value or a value with one trailing wildcard.
func ValidPattern(pattern string) bool {
	if pattern == "" {
		return false
	}
	index := strings.IndexByte(pattern, '*')
	return index == -1 || (index == len(pattern)-1 && strings.LastIndexByte(pattern, '*') == index)
}

// MaxTextBytes bounds each text of a policy. It is what the Audit Service takes for one detail: a
// longer one could never be written there (ADR-0225 §9).
const MaxTextBytes = 256

// ValidText accepts 1 to MaxTextBytes bytes of UTF-8 without control characters.
func ValidText(text string) bool {
	return text != "" && len(text) <= MaxTextBytes && utf8.ValidString(text) && !strings.ContainsFunc(text, unicode.IsControl)
}

func matchesPattern(pattern, value string) bool {
	if pattern == "" || value == "" {
		return false
	}
	if strings.HasSuffix(pattern, "*") {
		prefix := strings.TrimSuffix(pattern, "*")
		return strings.HasPrefix(value, prefix)
	}
	return pattern == value
}
