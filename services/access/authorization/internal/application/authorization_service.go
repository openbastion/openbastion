// Package application implements Authorization.CheckAccess
// (proto/authz/v1/authorization.proto, docs/api/grpc/README.md §8) — the single decision
// point every other service defers to (docs/security/security-overview.md, docs/security/authorization-rbac-abac.md).
package application

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
)

type AuthorizationService struct {
	policies domain.PolicyRepository
	audit    AuditEmitter
}

func NewAuthorizationService(policies domain.PolicyRepository, audit AuditEmitter) *AuthorizationService {
	return &AuthorizationService{policies: policies, audit: audit}
}

// PolicyAdminResource gates who may create or modify policies — the
// platform's own root of trust, deliberately distinct from any resource a
// policy itself can grant (an actor with "allow" on "vault:account:*"
// gains nothing here). Unlike vault's "vault:account-admin:<id>" (ADR-0003
// companion, services/vault/password-vault/internal/application), there is
// nothing to parametrize by target: policy creation is a single
// platform-wide capability, not one per resource. See
// BootstrapAdminPolicy for how the very first grant of this resource is
// made, and NOTES_SANDBOX.md for the full rationale. ADR-0114 scopes the
// bootstrap grant to action authz:policy:create as well as this resource.
const PolicyAdminResource = "authz:policy-admin"

// PolicyCreateAction is the action CreatePolicy asks for on PolicyAdminResource.
const PolicyCreateAction = "authz:policy:create"

// requirePolicyAdmin is CreatePolicy's gate. It calls CheckAccess
// in-process — Authorization is its own authority here, there is no
// network hop and so no "unreachable" failure mode distinct from a
// repository error, which already propagates as an error (fail-closed:
// an error from the policy store is never treated as an allow).
func (s *AuthorizationService) requirePolicyAdmin(ctx context.Context, actorRoles []string) error {
	decision, err := s.CheckAccess(ctx, actorRoles, PolicyAdminResource, PolicyCreateAction)
	if err != nil {
		return fmt.Errorf("checking access (fail-closed): %w", err)
	}
	if !decision.Allowed {
		return fmt.Errorf("%w: %s", ErrAccessDenied, decision.Reason)
	}
	return nil
}

// ErrAccessDenied: the caller may not create policies (ADR-0043: its message, the reason, is
// what a client reads; any other error is a failure, never shown).
var ErrAccessDenied = errors.New("access denied")

// ErrLocksAuthorOut refuses a deny that would take from its own author the right to create policies
// (ADR-0225 §10). Nothing removes a policy, and a deny wins over any allow added later: only SQL
// would undo it.
var ErrLocksAuthorOut = errors.New("this policy would take away your own right to create policies, and no policy could restore it")

// CreatePolicy mirrors POST /policies (docs/api/rest/openapi.yaml). Closes the RBAC gap
// this increment addresses: creating a policy — the platform's own
// access-control configuration — now requires the caller to hold
// PolicyAdminResource itself, exactly like any other administrative
// write in the system (docs/security/authorization-rbac-abac.md: "aucun service ne réimplémente
// sa propre logique d'autorisation" — this service is no exception to
// its own rule, even for its own writes).
//
// createdBy is the author's login name, kept with the policy; actorID is who the audit names.
func (s *AuthorizationService) CreatePolicy(ctx context.Context, actorRoles []string, name, role, resourcePattern, actionPattern string, effect domain.Effect, createdBy, actorID string) (*domain.Policy, error) {
	if effect != domain.EffectAllow && effect != domain.EffectDeny {
		return nil, domain.ErrInvalidEffect
	}
	for _, text := range []string{name, role, resourcePattern, actionPattern} {
		if !domain.ValidText(text) {
			return nil, domain.ErrInvalidPolicyText
		}
	}
	if !domain.ValidPattern(resourcePattern) || !domain.ValidPattern(actionPattern) {
		return nil, domain.ErrInvalidPolicyPattern
	}
	// ADR-0191: such an allow would grant no break-glass (AllowGrants); refused rather than
	// written, so that its author does not believe otherwise.
	if effect == domain.EffectAllow && domain.CoversBreakGlassUnnamed(resourcePattern) {
		return nil, domain.ErrBreakGlassNotNamed
	}
	p := &domain.Policy{
		ID: randomID("policy"), Name: name, Role: role,
		ResourcePattern: resourcePattern, ActionPattern: actionPattern, Effect: effect, CreatedBy: createdBy,
		CreatedAt: time.Now().UTC(),
	}
	event := creationEvent(p, actorID)
	if err := s.requirePolicyAdmin(ctx, actorRoles); err != nil {
		if errors.Is(err, ErrAccessDenied) {
			refused := event
			refused.ResourceID = PolicyAdminResource // what was asked for: there is no policy
			if auditErr := s.audit.Emit(ctx, refused, false); auditErr != nil {
				log.Printf("authorization: a refused policy creation could not be written to the audit: %v", auditErr)
			}
		}
		return nil, err
	}
	if effect == domain.EffectDeny {
		if slices.Contains(actorRoles, role) && p.Matches(PolicyAdminResource, PolicyCreateAction) {
			return nil, ErrLocksAuthorOut
		}
		if err := s.policies.CreateOwing(ctx, p, event); err != nil {
			return nil, err
		}
		return p, nil
	}
	err := s.policies.Create(ctx, p, func() error {
		if err := s.audit.Emit(ctx, event, true); err != nil {
			return fmt.Errorf("%w: %v", ErrAuditUnavailable, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return p, nil
}

// BootstrapAdminPolicy grants role the right to create further policies —
// the one seam where the chicken-and-egg problem CreatePolicy's own RBAC
// gate would otherwise create is deliberately broken: on a brand-new
// deployment, the policy store is empty, so no actor could ever pass
// requirePolicyAdmin, and nobody could ever create the first policy at
// all. This method bypasses that gate, but ONLY when the store currently
// has zero policies of ANY kind — not just zero policies for
// PolicyAdminResource. On every other call it is a deliberate no-op,
// so a later caller (including a compromised one) can never use it to
// mint itself a fresh admin role on a system that has already been
// initialized. It is meant to run exactly once, at first boot
// (cmd/authorization/main.go, BOOTSTRAP_ADMIN_ROLE), the same way a real
// deployment hands its first operator a break-glass credential out of
// band (cf. HashiCorp Vault's root token at init, Keycloak's bootstrap
// admin) — here expressed as a policy because that is this system's own
// native unit of access, not a special-cased credential type.
func (s *AuthorizationService) BootstrapAdminPolicy(ctx context.Context, role, createdBy string) (created bool, err error) {
	count, err := s.policies.Count(ctx)
	if err != nil {
		return false, fmt.Errorf("checking existing policy count (fail-closed): %w", err)
	}
	if count > 0 {
		return false, nil
	}
	p := &domain.Policy{
		ID: randomID("policy"), Name: "bootstrap-admin", Role: role,
		ResourcePattern: PolicyAdminResource, ActionPattern: PolicyCreateAction, Effect: domain.EffectAllow, CreatedBy: createdBy,
		CreatedAt: time.Now().UTC(),
	}
	// Owed, though it is an allow: the Audit Service may start after this one, and a platform that
	// has just been installed must not depend on that order.
	if err := s.policies.CreateOwing(ctx, p, creationEvent(p, "")); err != nil {
		return false, err
	}
	return true, nil
}

// Decision mirrors CheckAccessResponse (docs/api/grpc/README.md §8).
type Decision struct {
	Allowed          bool
	RequiresApproval bool // reserved; ADR-0138 N+1 assignment is resolved by Workflow Service, not this flag
	Reason           string
}

// InertBreakGlassAllows returns the stored allow policies that ADR-0191 makes inert for
// break-glass: their wildcard covers a break-glass resource without naming it, so they still grant
// everything else they match, never that. Creation refuses them now; these were written before
// (or straight into the database). The caller says so at startup, since whoever relied on one has
// silently lost emergency access.
func (s *AuthorizationService) InertBreakGlassAllows(ctx context.Context) ([]*domain.Policy, error) {
	candidates, err := s.policies.WildcardAllows(ctx)
	if err != nil {
		return nil, err
	}
	var out []*domain.Policy
	for _, p := range candidates {
		if p.Effect == domain.EffectAllow && domain.CoversBreakGlassUnnamed(p.ResourcePattern) {
			out = append(out, p)
		}
	}
	return out, nil
}

// CheckAccess evaluates every policy attached to any of the caller's roles
// against BOTH resource and action. A match on only one dimension grants nothing. The rule, in order:
//
//  1. No matching policy at all -> deny (deny-by-default, docs/security/authorization-rbac-abac.md:
//     "un rôle sans politique associée n'ouvre l'accès à rien").
//  2. Any matching policy with Effect == deny -> deny, even if another
//     matching policy allows it. An explicit deny always wins.
//  3. Otherwise, any matching policy with Effect == allow -> allow.
func (s *AuthorizationService) CheckAccess(ctx context.Context, actorRoles []string, resource, action string) (Decision, error) {
	if resource == "" || action == "" {
		return Decision{Allowed: false, Reason: "resource and action are required"}, nil
	}
	policies, err := s.policies.ForRoles(ctx, actorRoles)
	if err != nil {
		return Decision{}, err
	}
	return decide(policies, resource, action), nil
}

// decide is CheckAccess's rule on policies already read: Capabilities asks it many times on one
// read of the store.
func decide(policies []*domain.Policy, resource, action string) Decision {
	if resource == "" || action == "" {
		return Decision{Allowed: false, Reason: "resource and action are required"}
	}
	matched := false
	allowed := false
	for _, p := range policies {
		if !p.Matches(resource, action) {
			continue
		}
		// ADR-0191: an allow grants a break-glass resource only by naming it; a deny denies
		// whatever it matches.
		if p.Effect == domain.EffectAllow && !p.AllowGrants(resource, action) {
			continue
		}
		matched = true
		if p.Effect == domain.EffectDeny {
			// Not which one: this goes to whoever is refused (ADR-0225 §11).
			return Decision{Allowed: false, Reason: "an explicit policy denies this access"}
		}
		if p.Effect == domain.EffectAllow {
			allowed = true
		}
	}

	if !matched {
		return Decision{Allowed: false, Reason: "no policy matches this resource for the caller's roles"}
	}
	if !allowed {
		return Decision{Allowed: false, Reason: "matching policies present but none grant allow"}
	}
	return Decision{Allowed: true, Reason: "allow policy matched"}
}

// MaxCapabilityQueries bounds one Capabilities call (ADR-0131): the Gateway's catalogue is a
// closed list far below it, the Vault asks an operator's accounts in batches of this size
// (ADR-0161), and a caller cannot make one request cost an unbounded evaluation. One read of the
// policies serves every question of the call.
const MaxCapabilityQueries = 100

// CapabilityQuery is one question of ADR-0131. Exact asks CheckAccess's own question on Resource;
// Prefix asks whether the action is allowed on at least one resource whose name starts with
// Resource (domain.AllowsSomeUnder). Neither grants anything: the answer only shapes a screen.
type CapabilityQuery struct {
	Resource string
	Action   string
	Prefix   bool
}

// ErrInvalidCapabilityQuery: an empty, oversized or malformed list of questions.
var ErrInvalidCapabilityQuery = errors.New("invalid capability query")

// Capabilities answers each query for actorRoles on one read of the policy store, in order. A
// store error is an error (fail closed: nothing is answered), never "no".
func (s *AuthorizationService) Capabilities(ctx context.Context, actorRoles []string, queries []CapabilityQuery) ([]bool, error) {
	if len(queries) == 0 || len(queries) > MaxCapabilityQueries {
		return nil, fmt.Errorf("%w: between 1 and %d queries", ErrInvalidCapabilityQuery, MaxCapabilityQueries)
	}
	for _, q := range queries {
		if q.Resource == "" || q.Action == "" || len(q.Resource) > 256 || len(q.Action) > 256 {
			return nil, fmt.Errorf("%w: a resource and an action of 1 to 256 bytes", ErrInvalidCapabilityQuery)
		}
	}
	policies, err := s.policies.ForRoles(ctx, actorRoles)
	if err != nil {
		return nil, err
	}
	answers := make([]bool, len(queries))
	for i, q := range queries {
		if q.Prefix {
			answers[i] = domain.AllowsSomeUnder(policies, q.Resource, q.Action)
		} else {
			answers[i] = decide(policies, q.Resource, q.Action).Allowed
		}
	}
	return answers, nil
}

func randomID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}
