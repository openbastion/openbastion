package application

// Reading the policies, asking why, and trying one before it is created (ADR-0225 §1 to §8). The three
// show the same thing, the map of the rights: one right opens them, and each is written to the audit
// before it is answered.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
)

// PolicyReadAction is the action the three readings ask for on PolicyAdminResource.
const PolicyReadAction = "authz:policy:read"

// The actions of the readings, as they appear in the chain.
const (
	ActionPoliciesRead      = "authz.policies_read"
	ActionDecisionExplained = "authz.decision_explained"
	ActionPolicySimulated   = "authz.policy_simulated"
)

const (
	MaxPolicyPageSize     = 100
	MaxPolicyPage         = 100_000
	MaxQuestionRoles      = 32
	MaxAccountRoles       = 1024 // those of an account, which its author did not type
	MaxShownPolicies      = 100
	MaxSimulatedQuestions = 100
)

// ErrInvalidReading refuses a reading that is out of its bounds; its message says which.
var ErrInvalidReading = errors.New("invalid request")

// Actor is who asks: the identity the Gateway verified.
type Actor struct {
	ID    string
	Roles []string
}

// Question is an exact resource and action, for whoever holds Roles.
type Question struct {
	Roles    []string
	Resource string
	Action   string
}

func (q Question) check(minRoles, maxRoles int) error {
	for _, text := range []string{q.Resource, q.Action} {
		if !domain.ValidText(text) || strings.Contains(text, "*") {
			return fmt.Errorf("%w: a question names one resource and one action, of 1 to %d bytes, without a wildcard", ErrInvalidReading, domain.MaxTextBytes)
		}
	}
	if len(q.Roles) < minRoles || len(q.Roles) > maxRoles || slices.ContainsFunc(q.Roles, func(role string) bool { return !domain.ValidText(role) }) {
		return fmt.Errorf("%w: a question is asked for %d to %d roles", ErrInvalidReading, minRoles, maxRoles)
	}
	return nil
}

// PolicyPage is one page of the policies, in the order of their unique key.
type PolicyPage struct {
	Items []*domain.Policy
	Total int
}

// ListPolicies returns page page of the policies that filter keeps.
func (s *AuthorizationService) ListPolicies(ctx context.Context, actor Actor, filter domain.PolicyFilter, page, pageSize int) (PolicyPage, error) {
	if page < 1 || page > MaxPolicyPage || pageSize < 1 || pageSize > MaxPolicyPageSize ||
		filter.Role != "" && !domain.ValidText(filter.Role) || filter.Effect != "" && !filter.Effect.Valid() {
		return PolicyPage{}, fmt.Errorf("%w: page, pageSize, role or effect is out of its bounds", ErrInvalidReading)
	}
	if err := s.requirePolicyRight(ctx, actor.Roles, PolicyReadAction); err != nil {
		return PolicyPage{}, err
	}
	items, total, err := s.policies.List(ctx, filter, pageSize, (page-1)*pageSize)
	if err != nil {
		return PolicyPage{}, err
	}
	err = s.recordReading(ctx, actor, ActionPoliciesRead, map[string]string{
		"role": filter.Role, "effect": string(filter.Effect), "page": strconv.Itoa(page), "page_size": strconv.Itoa(pageSize),
		"returned_count": strconv.Itoa(len(items)), "total_count": strconv.Itoa(total),
	})
	return PolicyPage{Items: items, Total: total}, err
}

// Explanation is the answer to a question, and why.
type Explanation struct {
	Outcome domain.Outcome
	Roles   []string
	Applied []domain.Applied // the deciding first, MaxShownPolicies at most
	Total   int
}

// Explain answers q as CheckAccess would, with every policy that covers it. userID is the account whose
// roles they are, if the question was about one: it only goes to the audit.
func (s *AuthorizationService) Explain(ctx context.Context, actor Actor, userID string, q Question) (Explanation, error) {
	least, most := 1, MaxQuestionRoles
	if userID != "" {
		least, most = 0, MaxAccountRoles
	}
	if err := q.check(least, most); err != nil {
		return Explanation{}, err
	}
	if err := s.requirePolicyRight(ctx, actor.Roles, PolicyReadAction); err != nil {
		return Explanation{}, err
	}
	policies, err := s.policies.ForRoles(ctx, q.Roles)
	if err != nil {
		return Explanation{}, err
	}
	e := domain.Evaluate(policies, q.Resource, q.Action)
	domain.SortApplied(e.Applied)
	roles := slices.Clone(q.Roles)
	slices.Sort(roles)
	roles = slices.Compact(roles)
	out := Explanation{Outcome: e.Outcome, Roles: roles, Total: len(e.Applied), Applied: e.Applied[:min(len(e.Applied), MaxShownPolicies)]}
	return out, s.recordReading(ctx, actor, ActionDecisionExplained, map[string]string{
		"user_id": userID, "resource": q.Resource, "action": q.Action, "roles": rolesForAudit(roles),
		"role_count": strconv.Itoa(len(roles)), "policy_count": strconv.Itoa(out.Total),
	})
}

// Refusal is why CreatePolicy would refuse a policy. Empty: it would create it.
type Refusal string

const (
	RefusedInvalidEffect  Refusal = "invalid_effect"
	RefusedInvalidText    Refusal = "invalid_text"
	RefusedInvalidPattern Refusal = "invalid_pattern"
	RefusedBreakGlass     Refusal = "break_glass_not_named"
	RefusedNoRight        Refusal = "right_missing"
	RefusedLocksAuthorOut Refusal = "locks_author_out"
	RefusedDuplicate      Refusal = "already_exists"
)

var refusals = []struct {
	err  error
	word Refusal
}{
	{domain.ErrInvalidEffect, RefusedInvalidEffect},
	{domain.ErrInvalidPolicyText, RefusedInvalidText},
	{domain.ErrInvalidPolicyPattern, RefusedInvalidPattern},
	{domain.ErrBreakGlassNotNamed, RefusedBreakGlass},
	{ErrAccessDenied, RefusedNoRight},
	{ErrLocksAuthorOut, RefusedLocksAuthorOut},
	{domain.ErrAlreadyExists, RefusedDuplicate},
}

// Overlaps are policies of the other effect that cross the candidate: what it takes away, or what
// resists it. Total counts them all, Policies shows MaxShownPolicies at most.
type Overlaps struct {
	Policies []*domain.Policy
	Total    int
}

func (o *Overlaps) add(p *domain.Policy) {
	if o.Total++; len(o.Policies) < MaxShownPolicies {
		o.Policies = append(o.Policies, p)
	}
}

// Trial is the answer to one question, now and once the candidate would exist.
type Trial struct{ Before, After domain.Outcome }

// Simulation is what the candidate would change if it existed. Refusal says why this actor could not
// create it, which does not hide the rest: whoever may only read the policies may weigh one. A
// candidate that nobody could create changes nothing: its trials have the same answer twice.
type Simulation struct {
	Refusal    Refusal
	Redundant  *domain.Policy // of the same role and effect, it does already all that the candidate does
	SameRole   Overlaps
	OtherRoles Overlaps // count only for whoever holds both roles
	Trials     []Trial
}

// Simulate tries candidate without writing it: the checks of CreatePolicy, then the policies as they
// are, read once.
func (s *AuthorizationService) Simulate(ctx context.Context, actor Actor, candidate domain.Policy, questions []Question) (Simulation, error) {
	if len(questions) > MaxSimulatedQuestions {
		return Simulation{}, fmt.Errorf("%w: at most %d questions", ErrInvalidReading, MaxSimulatedQuestions)
	}
	for _, q := range questions {
		if err := q.check(1, MaxQuestionRoles); err != nil {
			return Simulation{}, err
		}
	}
	if err := s.requirePolicyRight(ctx, actor.Roles, PolicyReadAction); err != nil {
		return Simulation{}, err
	}
	all, err := s.policies.All(ctx)
	if err != nil {
		return Simulation{}, err
	}
	domain.SortPolicies(all)
	var out Simulation
	out.Refusal, err = refusalOf(candidate, actor.Roles, all)
	if err != nil {
		return Simulation{}, err
	}
	after := all
	if checkPolicy(candidate) == nil {
		after = append(slices.Clone(all), &candidate)
		for _, p := range all {
			switch {
			case out.Redundant == nil && p.Covers(candidate):
				out.Redundant = p
			case !p.Opposes(candidate):
			case p.Role == candidate.Role:
				out.SameRole.add(p)
			default:
				out.OtherRoles.add(p)
			}
		}
	}
	for _, q := range questions {
		out.Trials = append(out.Trials, Trial{
			Before: domain.Evaluate(ofRoles(all, q.Roles), q.Resource, q.Action).Outcome,
			After:  domain.Evaluate(ofRoles(after, q.Roles), q.Resource, q.Action).Outcome,
		})
	}
	details := map[string]string{
		"question_count": strconv.Itoa(len(questions)), "overlap_count": strconv.Itoa(out.SameRole.Total + out.OtherRoles.Total),
	}
	// A candidate may hold what the audit does not take; the trial says so, and the event leaves it out.
	for name, text := range map[string]string{"role": candidate.Role, "effect": string(candidate.Effect), "resource_pattern": candidate.ResourcePattern, "action_pattern": candidate.ActionPattern} {
		if domain.ValidText(text) {
			details[name] = text
		}
	}
	return out, s.recordReading(ctx, actor, ActionPolicySimulated, details)
}

// refusalOf is why CreatePolicy would refuse candidate, by its own checks, on the policies of all.
func refusalOf(candidate domain.Policy, actorRoles []string, all []*domain.Policy) (Refusal, error) {
	err := checkPolicy(candidate)
	if err == nil {
		if d := decide(ofRoles(all, actorRoles), PolicyAdminResource, PolicyCreateAction); !d.Allowed {
			err = ErrAccessDenied
		}
	}
	if err == nil {
		err = checkAuthorStaysIn(candidate, actorRoles)
	}
	if err == nil && slices.ContainsFunc(all, func(p *domain.Policy) bool {
		return p.Role == candidate.Role && p.ResourcePattern == candidate.ResourcePattern && p.ActionPattern == candidate.ActionPattern && p.Effect == candidate.Effect
	}) {
		err = domain.ErrAlreadyExists
	}
	if err == nil {
		return "", nil
	}
	for _, r := range refusals {
		if errors.Is(err, r.err) {
			return r.word, nil
		}
	}
	return "", err
}

func ofRoles(policies []*domain.Policy, roles []string) (out []*domain.Policy) {
	for _, p := range policies {
		if slices.Contains(roles, p.Role) {
			out = append(out, p)
		}
	}
	return out
}

// recordReading writes a reading before it is answered. An empty detail is left out.
func (s *AuthorizationService) recordReading(ctx context.Context, actor Actor, action string, details map[string]string) error {
	for name, value := range details {
		if value == "" {
			delete(details, name)
		}
	}
	if err := s.audit.Emit(ctx, domain.AuditEvent{ActorID: actor.ID, Action: action, ResourceType: "policy", ResourceID: PolicyAdminResource, Details: details}, true); err != nil {
		return fmt.Errorf("%w: %v", ErrAuditUnavailable, err)
	}
	return nil
}

// rolesForAudit is as many of the roles, whole, as one detail holds; role_count says how many there are.
func rolesForAudit(roles []string) string {
	out := ""
	for i, role := range roles {
		if i > 0 {
			role = "," + role
		}
		if len(out)+len(role) > domain.MaxTextBytes {
			break
		}
		out += role
	}
	return out
}
