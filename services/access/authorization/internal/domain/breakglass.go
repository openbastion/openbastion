package domain

import "strings"

// namedOnlyPrefixes are the resources an allow policy grants only by naming them (ADR-0191): a
// break-glass session ("breakglass:account:{id}", the Session Broker's BreakGlassResourcePrefix)
// and the approval of one ("breakglass-approve:account:{id}"). A pattern names them when it starts
// with "breakglass:" or "breakglass-approve:": ADR-0009's "breakglass:*" policy for the requesters
// still grants, and still does not approve (ADR-0011). A wildcard written for something else
// ("*", "b*", "breakglass*", "breakglass-*") must not reach them: before this rule, the naming
// convention was their only frontier (docs/security/known-limitations.md).
//
// The review of a break-glass ("breakglass-review:account:{id}", ADR-0193 §4) joins them: being
// trusted with everything else is not being the third person who accounts for an emergency.
var namedOnlyPrefixes = []string{"breakglass:", "breakglass-approve:", "breakglass-review:"}

// namedOnlyPrefix returns the prefix resource falls under, if it is one an allow must name.
func namedOnlyPrefix(resource string) (string, bool) {
	for _, prefix := range namedOnlyPrefixes {
		if strings.HasPrefix(resource, prefix) {
			return prefix, true
		}
	}
	return "", false
}

// grantsByName reports whether an allow policy whose resource pattern is pattern may grant
// resource: always, unless resource is a break-glass resource the pattern does not name.
func grantsByName(pattern, resource string) bool {
	prefix, ok := namedOnlyPrefix(resource)
	return !ok || strings.HasPrefix(pattern, prefix)
}

// AllowGrants reports whether this policy, an allow, grants action on resource: it matches both,
// and names the resource's prefix when that is a break-glass one (ADR-0191). A deny is not
// concerned: it denies whatever it matches.
func (p Policy) AllowGrants(resource, action string) bool {
	return p.Matches(resource, action) && grantsByName(p.ResourcePattern, resource)
}

// CoversBreakGlassUnnamed reports whether pattern, a wildcard, matches some break-glass resource
// without naming its prefix: an allow written with it would be inert for those resources, so it
// is refused at creation rather than left to surprise its author (ADR-0191).
func CoversBreakGlassUnnamed(pattern string) bool {
	if !strings.HasSuffix(pattern, "*") {
		return false
	}
	stem := strings.TrimSuffix(pattern, "*")
	for _, prefix := range namedOnlyPrefixes {
		if strings.HasPrefix(prefix, stem) && !strings.HasPrefix(stem, prefix) {
			return true
		}
	}
	return false
}
