package application

// Reading the policies, asking why, and trying one before it is created (ADR-0225 §1 to §8). The three
// show the same thing, the map of the rights: one right opens them, and each is written to the audit
// before it is answered.

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/accesscontext"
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

// Assumed is the request a reading supposes (ADR-0236 §15): when, from where, and after which login. The
// zero value is now, from nowhere known, without a second factor.
type Assumed struct {
	At            time.Time
	SourceAddress string
	SecondFactor  bool
}

func (s *AuthorizationService) assume(a Assumed) (domain.Facts, error) {
	f := s.facts(accesscontext.JSON{SourceAddress: a.SourceAddress, SecondFactor: a.SecondFactor}.Facts())
	if a.SourceAddress != "" && (!f.SourceAddress.IsValid() || strings.Contains(a.SourceAddress, "%")) {
		return f, fmt.Errorf("%w: sourceAddress is not an address", ErrInvalidReading)
	}
	if !a.At.IsZero() {
		if year := a.At.UTC().Year(); year < 2000 || year > 2200 {
			return f, fmt.Errorf("%w: at is out of its bounds", ErrInvalidReading)
		}
		f.Now = a.At
	}
	return f, nil
}

func (a Assumed) describe(into map[string]string) {
	if !a.At.IsZero() {
		into["assumed_at"] = a.At.UTC().Format(time.RFC3339)
	}
	if a.SourceAddress != "" {
		into["assumed_source_address"] = a.SourceAddress
	}
	if a.SecondFactor {
		into["assumed_second_factor"] = "true"
	}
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
	Unmet   []domain.Unmet
	Until   time.Time // when the schedule that allows ends; zero, never
	Roles   []string
	Applied []domain.Applied // the deciding first, MaxShownPolicies at most
	Total   int
}

// Explain answers q as CheckAccess would, with every policy that covers it. userID is the account whose
// roles they are, if the question was about one: it only goes to the audit.
func (s *AuthorizationService) Explain(ctx context.Context, actor Actor, userID string, q Question, assumed Assumed) (Explanation, error) {
	least, most := 1, MaxQuestionRoles
	if userID != "" {
		least, most = 0, MaxAccountRoles
	}
	if err := q.check(least, most); err != nil {
		return Explanation{}, err
	}
	facts, err := s.assume(assumed)
	if err != nil {
		return Explanation{}, err
	}
	if err := s.requirePolicyRight(ctx, actor.Roles, PolicyReadAction); err != nil {
		return Explanation{}, err
	}
	policies, err := s.policies.ForRoles(ctx, q.Roles)
	if err != nil {
		return Explanation{}, err
	}
	e := domain.Evaluate(policies, q.Resource, q.Action, facts)
	domain.SortApplied(e.Applied)
	roles := slices.Clone(q.Roles)
	slices.Sort(roles)
	roles = slices.Compact(roles)
	out := Explanation{Outcome: e.Outcome, Unmet: e.Unmet, Until: e.Until, Roles: roles, Total: len(e.Applied), Applied: e.Applied[:min(len(e.Applied), MaxShownPolicies)]}
	details := map[string]string{
		"user_id": userID, "resource": q.Resource, "action": q.Action, "roles": rolesForAudit(roles),
		"role_count": strconv.Itoa(len(roles)), "policy_count": strconv.Itoa(out.Total),
	}
	assumed.describe(details)
	return out, s.recordReading(ctx, actor, ActionDecisionExplained, details)
}

// Refusal is why CreatePolicy, or WithdrawPolicy, would refuse. Empty: it would do it.
type Refusal string

const (
	RefusedInvalidEffect  Refusal = "invalid_effect"
	RefusedInvalidText    Refusal = "invalid_text"
	RefusedInvalidPattern Refusal = "invalid_pattern"
	RefusedBreakGlass     Refusal = "break_glass_not_named"
	RefusedConditions     Refusal = "invalid_conditions" // ADR-0236
	RefusedNoRight        Refusal = "right_missing"
	RefusedLocksAuthorOut Refusal = "locks_author_out"
	RefusedDuplicate      Refusal = "already_exists"
	RefusedNotFound       Refusal = "not_found" // of a withdrawal alone
)

var refusals = []struct {
	err  error
	word Refusal
}{
	{domain.ErrInvalidEffect, RefusedInvalidEffect},
	{domain.ErrInvalidPolicyText, RefusedInvalidText},
	{domain.ErrInvalidPolicyPattern, RefusedInvalidPattern},
	{domain.ErrBreakGlassNotNamed, RefusedBreakGlass},
	{domain.ErrInvalidConditions, RefusedConditions},
	{ErrAccessDenied, RefusedNoRight},
	{ErrLocksAuthorOut, RefusedLocksAuthorOut},
	{domain.ErrAlreadyExists, RefusedDuplicate},
	{ErrWithdrawalLocksOut, RefusedLocksAuthorOut},
	{domain.ErrNoSuchPolicy, RefusedNotFound},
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

// Simulation is what the change would do: a candidate if it existed, a policy if it were withdrawn. Refusal says why this actor could not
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
func (s *AuthorizationService) Simulate(ctx context.Context, actor Actor, candidate domain.Policy, questions []Question, assumed Assumed) (Simulation, error) {
	return s.simulate(ctx, actor, questions, assumed, func(all []*domain.Policy) (change, error) {
		c := change{others: all, after: all, details: map[string]string{}}
		var err error
		if c.refusal, err = refusalOf(candidate, actor.Roles, all); err == nil && checkPolicy(candidate) == nil {
			c.policy, c.after = &candidate, append(slices.Clone(all), &candidate)
		}
		// A candidate may hold what the audit does not take; the trial says so, and the event leaves it out.
		for name, text := range describe(candidate) {
			if domain.ValidText(text) {
				c.details[name] = text
			}
		}
		return c, err
	})
}

// SimulateWithdrawal tries the withdrawal of the policy id without doing it (ADR-0231 §9): the checks
// of WithdrawPolicy, then what the others would answer without it. Redundant is then a policy that
// makes the withdrawal change nothing.
func (s *AuthorizationService) SimulateWithdrawal(ctx context.Context, actor Actor, id string, questions []Question, assumed Assumed) (Simulation, error) {
	if !domain.ValidText(id) {
		return Simulation{}, fmt.Errorf("%w: a policy identifier is 1 to %d bytes", ErrInvalidReading, domain.MaxTextBytes)
	}
	return s.simulate(ctx, actor, questions, assumed, func(all []*domain.Policy) (change, error) {
		c := change{others: all, after: all, details: map[string]string{}}
		p, rest, err := withdrawable(all, actor.Roles, id)
		if p != nil {
			c.policy, c.others, c.after, c.details = p, rest, rest, describe(*p)
		}
		c.details["withdrawn_policy_id"] = id
		c.refusal, err = refusalWord(err)
		return c, err
	})
}

func describe(p domain.Policy) map[string]string {
	out := p.Conditions.Details()
	maps.Copy(out, map[string]string{"role": p.Role, "effect": string(p.Effect), "resource_pattern": p.ResourcePattern, "action_pattern": p.ActionPattern})
	return out
}

// change is what a trial weighs: the policy that would come or go, nil if none could, the others, and
// the policies that would be in force after.
type change struct {
	policy        *domain.Policy
	others, after []*domain.Policy
	refusal       Refusal
	details       map[string]string // for the audit
}

func (s *AuthorizationService) simulate(ctx context.Context, actor Actor, questions []Question, assumed Assumed, weigh func(all []*domain.Policy) (change, error)) (Simulation, error) {
	if len(questions) > MaxSimulatedQuestions {
		return Simulation{}, fmt.Errorf("%w: at most %d questions", ErrInvalidReading, MaxSimulatedQuestions)
	}
	for _, q := range questions {
		if err := q.check(1, MaxQuestionRoles); err != nil {
			return Simulation{}, err
		}
	}
	facts, err := s.assume(assumed)
	if err != nil {
		return Simulation{}, err
	}
	if err := s.requirePolicyRight(ctx, actor.Roles, PolicyReadAction); err != nil {
		return Simulation{}, err
	}
	all, err := s.policies.All(ctx)
	if err != nil {
		return Simulation{}, err
	}
	domain.SortPolicies(all)
	c, err := weigh(all)
	if err != nil {
		return Simulation{}, err
	}
	out := Simulation{Refusal: c.refusal}
	if c.policy != nil {
		for _, p := range c.others {
			switch {
			case out.Redundant == nil && p.Covers(*c.policy):
				out.Redundant = p
			case !p.Opposes(*c.policy):
			case p.Role == c.policy.Role:
				out.SameRole.add(p)
			default:
				out.OtherRoles.add(p)
			}
		}
	}
	for _, q := range questions {
		out.Trials = append(out.Trials, Trial{
			Before: domain.Evaluate(ofRoles(all, q.Roles), q.Resource, q.Action, facts).Outcome,
			After:  domain.Evaluate(ofRoles(c.after, q.Roles), q.Resource, q.Action, facts).Outcome,
		})
	}
	assumed.describe(c.details)
	c.details["question_count"] = strconv.Itoa(len(questions))
	c.details["overlap_count"] = strconv.Itoa(out.SameRole.Total + out.OtherRoles.Total)
	return out, s.recordReading(ctx, actor, ActionPolicySimulated, c.details)
}

// refusalOf is why CreatePolicy would refuse candidate, by its own checks, on the policies of all.
func refusalOf(candidate domain.Policy, actorRoles []string, all []*domain.Policy) (Refusal, error) {
	err := checkPolicy(candidate)
	if err == nil {
		if d := decide(ofRoles(all, actorRoles), PolicyAdminResource, PolicyCreateAction, domain.Facts{}); !d.Allowed {
			err = ErrAccessDenied
		}
	}
	if err == nil {
		err = checkAuthorStaysIn(candidate, actorRoles)
	}
	if err == nil && slices.ContainsFunc(all, func(p *domain.Policy) bool {
		return p.SameRule(candidate)
	}) {
		err = domain.ErrAlreadyExists
	}
	return refusalWord(err)
}

// refusalWord is the word of err, "" for none; an err that has no word is a failure.
func refusalWord(err error) (Refusal, error) {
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
