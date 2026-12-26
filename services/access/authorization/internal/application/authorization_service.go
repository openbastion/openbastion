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

	"github.com/openbastion/openbastion/pkg/accesscontext"
	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
)

type AuthorizationService struct {
	policies domain.PolicyRepository
	audit    AuditEmitter
	proofs   ProofVerifier // of a withdrawal that gives an access back; nil, none is possible
	now      func() time.Time
}

func NewAuthorizationService(policies domain.PolicyRepository, audit AuditEmitter) *AuthorizationService {
	return &AuthorizationService{policies: policies, audit: audit, now: time.Now}
}

// WithClock sets the clock the schedules of the policies are read against (ADR-0236).
func (s *AuthorizationService) WithClock(now func() time.Time) *AuthorizationService {
	s.now = now
	return s
}

func (s *AuthorizationService) facts(known accesscontext.Facts) domain.Facts {
	return domain.Facts{Now: s.now(), Facts: known}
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

// requirePolicyRight is the gate of what is done with policies. It calls CheckAccess in-process:
// Authorization is its own authority here, and an error of the policy store is an error, never an
// allow (fail-closed).
func (s *AuthorizationService) requirePolicyRight(ctx context.Context, actorRoles []string, action string) error {
	decision, err := s.CheckAccess(ctx, actorRoles, PolicyAdminResource, action)
	if err != nil {
		return fmt.Errorf("checking access (fail-closed): %w", err)
	}
	if !decision.Allowed {
		return fmt.Errorf("%w: %s", ErrAccessDenied, decision.Reason)
	}
	return nil
}

// ErrAccessDenied: the caller may not create, read or withdraw policies (ADR-0043: its message, the reason, is
// what a client reads; any other error is a failure, never shown).
var ErrAccessDenied = errors.New("access denied")

// ErrLocksAuthorOut refuses a deny that would take from its own author the right to create policies
// (ADR-0225 §10): a deny wins over any allow added later, and they could not withdraw it (ADR-0231).
var ErrLocksAuthorOut = errors.New("this policy would take away your own right to create policies, and no policy could restore it")

// checkPolicy refuses what no author may create. Simulate asks it too (ADR-0225 §4).
func checkPolicy(p domain.Policy) error {
	if !p.Effect.Valid() {
		return domain.ErrInvalidEffect
	}
	for _, text := range []string{p.Name, p.Role, p.ResourcePattern, p.ActionPattern} {
		if !domain.ValidText(text) {
			return domain.ErrInvalidPolicyText
		}
	}
	if !domain.ValidPattern(p.ResourcePattern) || !domain.ValidPattern(p.ActionPattern) {
		return domain.ErrInvalidPolicyPattern
	}
	// ADR-0191: such an allow would grant no break-glass (AllowGrants); refused rather than
	// written, so that its author does not believe otherwise.
	if p.Effect == domain.EffectAllow && domain.CoversBreakGlassUnnamed(p.ResourcePattern) {
		return domain.ErrBreakGlassNotNamed
	}
	return p.CheckConditions()
}

// checkAuthorStaysIn refuses a deny that takes from its author, who holds actorRoles, the right to
// create policies.
func checkAuthorStaysIn(p domain.Policy, actorRoles []string) error {
	if p.Effect == domain.EffectDeny && slices.Contains(actorRoles, p.Role) && p.Matches(PolicyAdminResource, PolicyCreateAction) {
		return ErrLocksAuthorOut
	}
	return nil
}

// CreatePolicy mirrors POST /policies (docs/api/rest/openapi.yaml). Closes the RBAC gap
// this increment addresses: creating a policy — the platform's own
// access-control configuration — now requires the caller to hold
// PolicyAdminResource itself, exactly like any other administrative
// write in the system (docs/security/authorization-rbac-abac.md: "aucun service ne réimplémente
// sa propre logique d'autorisation" — this service is no exception to
// its own rule, even for its own writes).
//
// An allow gives an access: its author proves again who they are, for exactly this policy, and proof is
// their answer to an earlier challenge, nil at first (ADR-0232). An installation without a second factor
// still creates, and the audit says so; whatever else is not a proof refuses.
//
// createdBy is the author's login name, kept with the policy; actorID is who the audit names, and proves.
func (s *AuthorizationService) CreatePolicy(ctx context.Context, actorRoles []string, name, role, resourcePattern, actionPattern string, effect domain.Effect, createdBy, actorID string, proof []byte) (*domain.Policy, error) {
	return s.CreatePolicyUnder(ctx, actorRoles, name, role, resourcePattern, actionPattern, effect, nil, createdBy, actorID, proof)
}

// CreatePolicyUnder is CreatePolicy with the conditions of an allow (ADR-0236), nil for none.
func (s *AuthorizationService) CreatePolicyUnder(ctx context.Context, actorRoles []string, name, role, resourcePattern, actionPattern string, effect domain.Effect, conditions *domain.Conditions, createdBy, actorID string, proof []byte) (*domain.Policy, error) {
	p := &domain.Policy{
		ID: randomID("policy"), Name: name, Role: role,
		ResourcePattern: resourcePattern, ActionPattern: actionPattern, Effect: effect, Conditions: conditions, CreatedBy: createdBy,
		CreatedAt: time.Now().UTC(),
	}
	if err := checkPolicy(*p); err != nil {
		return nil, err
	}
	event := creationEvent(p, actorID)
	if err := s.requirePolicyRight(ctx, actorRoles, PolicyCreateAction); err != nil {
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
		if err := checkAuthorStaysIn(*p, actorRoles); err != nil {
			return nil, err
		}
		// The right again, on the policies in force: another deny, or a withdrawal, may have taken it
		// since, and two authors who lock each other out would leave nobody (ADR-0231 §3).
		still := func(inForce []*domain.Policy) error {
			if !holds(inForce, actorRoles, PolicyCreateAction) {
				return fmt.Errorf("%w: the right to create policies was taken away", ErrAccessDenied)
			}
			return nil
		}
		if err := s.policies.CreateOwing(ctx, p, event, still); err != nil {
			return nil, err
		}
		return p, nil
	}
	// Known before the second factor is asked for: nobody proves for nothing.
	existing, err := s.policies.ForRoles(ctx, []string{role})
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(existing, func(q *domain.Policy) bool { return q.SameRule(*p) }) {
		return nil, domain.ErrAlreadyExists
	}
	if event.Details["second_factor"], err = s.proveCreation(ctx, actorID, *p, proof); err != nil {
		return nil, err
	}
	err = s.policies.Create(ctx, p, func() error {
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

// proveCreation has the author of p prove it, and returns what the audit says of it. Only the
// Authentication Service can say that there is no second factor here: neither the author nor the Gateway
// can claim it, and an author who has none enrolled is refused.
func (s *AuthorizationService) proveCreation(ctx context.Context, actorID string, p domain.Policy, proof []byte) (string, error) {
	if s.proofs == nil {
		return "", ErrNoProofVerifier
	}
	err := s.proofs.ProveCreation(ctx, actorID, p, proof)
	var refused *ProofRefusedError
	if errors.As(err, &refused) && refused.Word == NoSecondFactorHere {
		return "none", nil
	}
	return "verified", err
}

// BootstrapAdminPolicy grants role the right to create further policies —
// the one seam where the chicken-and-egg problem CreatePolicy's own RBAC
// gate would otherwise create is deliberately broken: on a brand-new
// deployment, the policy store is empty, so no actor could ever pass
// requirePolicyRight, and nobody could ever create the first policy at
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
	if err := s.policies.CreateOwing(ctx, p, creationEvent(p, ""), nil); err != nil {
		return false, err
	}
	return true, nil
}

// Decision mirrors CheckAccessResponse (docs/api/grpc/README.md §8).
type Decision struct {
	Allowed          bool
	RequiresApproval bool // reserved; ADR-0138 N+1 assignment is resolved by Workflow Service, not this flag
	Reason           string
	Outcome          domain.Outcome
	Unmet            []domain.Unmet // the kinds of conditions that are missing, of conditions_not_met
	Conditional      bool           // the facts of the request decided
	Until            time.Time      // when the schedule that allows ends; zero, never (ADR-0236 §9)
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

// CheckAccess is CheckAccessIn when nothing is known of the request.
func (s *AuthorizationService) CheckAccess(ctx context.Context, actorRoles []string, resource, action string) (Decision, error) {
	return s.CheckAccessIn(ctx, actorRoles, resource, action, accesscontext.Facts{})
}

// CheckAccessIn answers one question for the caller's roles, by domain.Evaluate, the one rule.
func (s *AuthorizationService) CheckAccessIn(ctx context.Context, actorRoles []string, resource, action string, known accesscontext.Facts) (Decision, error) {
	if resource == "" || action == "" {
		return Decision{Allowed: false, Reason: "resource and action are required"}, nil
	}
	policies, err := s.policies.ForRoles(ctx, actorRoles)
	if err != nil {
		return Decision{}, err
	}
	return decide(policies, resource, action, s.facts(known)), nil
}

// decide is CheckAccess's rule on policies already read: Capabilities asks it many times on one
// read of the store.
func decide(policies []*domain.Policy, resource, action string, f domain.Facts) Decision {
	if resource == "" || action == "" {
		return Decision{Allowed: false, Reason: "resource and action are required"}
	}
	e := domain.Evaluate(policies, resource, action, f)
	d := Decision{Outcome: e.Outcome, Unmet: e.Unmet, Conditional: e.Conditional, Until: e.Until}
	switch e.Outcome {
	case domain.OutcomeAllowed:
		d.Allowed, d.Reason = true, "allow policy matched"
	case domain.OutcomeDenied:
		// Not which one: this goes to whoever is refused (ADR-0225 §11).
		d.Reason = "an explicit policy denies this access"
	case domain.OutcomeConditions:
		d.Reason = "the conditions of the access are not met"
	default:
		d.Reason = "no policy matches this resource for the caller's roles"
	}
	return d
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

// Capability is the answer to a CapabilityQuery. Unmet: refused for want of these conditions alone, so it
// may be allowed later, or from elsewhere (ADR-0236); never said of a Prefix.
type Capability struct {
	Allowed bool
	Unmet   []domain.Unmet
}

// Capabilities answers each query for actorRoles on one read of the policy store, in order. A
// store error is an error (fail closed: nothing is answered), never "no".
func (s *AuthorizationService) Capabilities(ctx context.Context, actorRoles []string, queries []CapabilityQuery, known accesscontext.Facts) ([]Capability, error) {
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
	answers, facts := make([]Capability, len(queries)), s.facts(known)
	for i, q := range queries {
		if q.Prefix {
			answers[i].Allowed = domain.AllowsSomeUnder(policies, q.Resource, q.Action)
		} else {
			d := decide(policies, q.Resource, q.Action, facts)
			answers[i] = Capability{d.Allowed, d.Unmet}
		}
	}
	return answers, nil
}

func randomID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}
