package domain

import (
	"context"
	"errors"
)

// ErrAlreadyExists: a policy for this role, resource pattern, action pattern and effect exists already
// (ADR-0043); the database's own message, which names its constraint, never reaches a client.
var ErrAlreadyExists = errors.New("a policy for this role, resource pattern, action pattern and effect already exists")

// ErrInvalidPolicyPattern rejects empty or unsupported wildcard patterns.
var ErrInvalidPolicyPattern = errors.New("resource and action patterns must be exact values or use one trailing wildcard")

type PolicyRepository interface {
	Create(ctx context.Context, p *Policy) error
	// ForRoles returns every policy whose Role is in roles — CheckAccess
	// evaluates only these, never the full policy set (deny-by-default:
	// a role with zero matching policies gets zero access, docs/architecture/data-architecture.md §3).
	ForRoles(ctx context.Context, roles []string) ([]*Policy, error)
	// Count reports how many policies exist in total. Its only consumer
	// is AuthorizationService.BootstrapAdminPolicy, which must act only
	// on a truly empty store — see that method's doc comment.
	Count(ctx context.Context) (int, error)
	// WildcardAllows returns every allow policy whose resource pattern ends with the wildcard,
	// whatever its role. Its only consumer is AuthorizationService.InertBreakGlassAllows, read
	// once at startup (ADR-0191): never on the hot path.
	WildcardAllows(ctx context.Context) ([]*Policy, error)
}

// ErrBreakGlassNotNamed refuses an allow policy whose resource pattern would cover a break-glass
// session or its approval without naming it (ADR-0191).
var ErrBreakGlassNotNamed = errors.New("an allow policy grants break-glass only by naming it: its resource pattern must start with breakglass: or breakglass-approve:")
