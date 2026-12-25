package domain

import (
	"context"
	"errors"
	"time"
)

// ErrAlreadyExists: a policy for this role, resource pattern, action pattern and effect exists already
// (ADR-0043); the database's own message, which names its constraint, never reaches a client.
var ErrAlreadyExists = errors.New("a policy for this role, resource pattern, action pattern and effect already exists")

// ErrInvalidPolicyPattern rejects empty or unsupported wildcard patterns.
var ErrInvalidPolicyPattern = errors.New("resource and action patterns must be exact values or use one trailing wildcard")

// ErrInvalidEffect: the effect is neither allow nor deny.
var ErrInvalidEffect = errors.New("the effect must be allow or deny")

// ErrInvalidPolicyText refuses a text that the audit could not take.
var ErrInvalidPolicyText = errors.New("the name, the role and both patterns must be 1 to 256 bytes of text without control characters")

// ErrNoSuchPolicy: no policy in force has this identifier.
var ErrNoSuchPolicy = errors.New("no policy in force has this identifier")

// Withdrawal takes a policy out of force (ADR-0231): which, who did it, and why.
type Withdrawal struct {
	PolicyID string
	By       string // the user of the token
	Reason   string
}

// Guard is asked about the policies in force, once nobody else can change what it answers: every
// withdrawal and every creation of a deny waits for the one before (ADR-0231 §3).
type Guard func(inForce []*Policy) error

// PolicyFilter keeps the policies of a role, of an effect; empty, all.
type PolicyFilter struct {
	Role   string
	Effect Effect
}

type PolicyRepository interface {
	// Create writes p once recorded has returned nil: recorded is called when nothing but the commit
	// is left, so a policy that exists already is refused without an audit event that says otherwise.
	Create(ctx context.Context, p *Policy, recorded func() error) error
	// CreateOwing writes p and its audit event, owed, in one transaction (ADR-0225 §9), if guard
	// lets it. A nil guard asks nothing: only the bootstrap has none.
	CreateOwing(ctx context.Context, p *Policy, owed AuditEvent, guard Guard) error
	// Withdraw takes a policy out of force, and keeps it with who and why, if guard lets it and once
	// recorded has returned nil, when nothing but the commit is left. ErrNoSuchPolicy: it is not in force.
	Withdraw(ctx context.Context, w Withdrawal, guard Guard, recorded func() error) error
	// WithdrawOwing is Withdraw with its audit event, owed, in the same transaction.
	WithdrawOwing(ctx context.Context, w Withdrawal, guard Guard, owed AuditEvent) error
	// NextOwedAudit gives the owed event due first, and gives it to nobody else for lease. False:
	// none is due.
	NextOwedAudit(ctx context.Context, lease time.Duration) (AuditEvent, bool, error)
	// OwedAuditSent drops the owed event seq: the Audit Service has it.
	OwedAuditSent(ctx context.Context, seq int64) error
	// ForRoles returns every policy whose Role is in roles — CheckAccess
	// evaluates only these, never the full policy set (deny-by-default:
	// a role with zero matching policies gets zero access, docs/architecture/data-architecture.md §3).
	ForRoles(ctx context.Context, roles []string) ([]*Policy, error)
	// List returns limit policies of those filter keeps, after the first offset, in the order of
	// SortPolicies, and how many it keeps.
	List(ctx context.Context, filter PolicyFilter, limit, offset int) ([]*Policy, int, error)
	// All returns every policy in force: a trial and a withdrawal weigh them all.
	All(ctx context.Context) ([]*Policy, error)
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
