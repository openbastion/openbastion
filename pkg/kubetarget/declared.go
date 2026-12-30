package kubetarget

import (
	"fmt"
	"slices"
	"strings"
)

// What target-discovery and the Vault agree on (ADR-0242): the namespaces read, how much one may
// declare, and why its state is not known.
const (
	MaxNamespaces       = 64
	MaxDeclarations     = 200
	MaxDeclarationBytes = 16 << 10

	// NamespaceUnreadable: it could not be read. It is not an empty one.
	NamespaceUnreadable = "unreadable"
	// NamespaceTooMany: it declares more than MaxDeclarations, and a list cut short would pass for
	// targets that disappeared.
	NamespaceTooMany = "too_many"
)

// IsNamespace says whether s is the name of a namespace, or of a declaration.
func IsNamespace(s string) bool { return label.MatchString(s) }

// ParseNamespaces reads the closed list of namespaces: exact names, separated by commas.
func ParseNamespaces(value string) ([]string, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	var out []string
	for name := range strings.SplitSeq(value, ",") {
		name = strings.TrimSpace(name)
		if !IsNamespace(name) {
			return nil, fmt.Errorf("%q is not the name of a namespace: there is no wildcard", name)
		}
		if slices.Contains(out, name) {
			return nil, fmt.Errorf("the namespace %s is listed twice", name)
		}
		out = append(out, name)
	}
	if len(out) > MaxNamespaces {
		return nil, fmt.Errorf("%d namespaces are listed, %d at most", len(out), MaxNamespaces)
	}
	return out, nil
}
