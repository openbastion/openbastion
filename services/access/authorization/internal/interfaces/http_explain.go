package interfaces

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/openbastion/openbastion/services/access/authorization/internal/application"
	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
)

// The three readings of the policies (ADR-0225), for the Gateway alone. Their answers are those of
// GET /policies, POST /policies/explain and POST /policies/simulate: the Gateway relays them.

// maxReadingBody is above the 64 KiB the Gateway takes: it adds who asks.
const maxReadingBody = 128 << 10

type actorJSON struct {
	ActorID    string   `json:"actorId"`
	ActorRoles []string `json:"actorRoles"`
}

func (a actorJSON) actor() application.Actor {
	return application.Actor{ID: a.ActorID, Roles: a.ActorRoles}
}

type listPoliciesRequest struct {
	actorJSON
	Role     string `json:"role"`
	Effect   string `json:"effect"`
	Page     int    `json:"page"`
	PageSize int    `json:"pageSize"`
}

type policyJSON struct {
	ID              string    `json:"id"`
	Name            string    `json:"name"`
	Role            string    `json:"role"`
	ResourcePattern string    `json:"resourcePattern"`
	ActionPattern   string    `json:"actionPattern"`
	Effect          string    `json:"effect"`
	Conditions      any       `json:"conditions,omitempty"` // ADR-0236
	CreatedBy       string    `json:"createdBy"`
	CreatedAt       time.Time `json:"createdAt"`
}

func policyOf(p *domain.Policy) policyJSON {
	var conditions any
	switch {
	case p.Conditions == nil:
	case p.Conditions.Check() != nil: // written by a later version: it grants nothing here
		conditions = map[string]bool{"unreadable": true}
	default:
		conditions = p.Conditions
	}
	return policyJSON{ID: p.ID, Name: p.Name, Role: p.Role, ResourcePattern: p.ResourcePattern, ActionPattern: p.ActionPattern,
		Effect: string(p.Effect), Conditions: conditions, CreatedBy: p.CreatedBy, CreatedAt: p.CreatedAt.UTC()}
}

func policiesOf(policies []*domain.Policy) []policyJSON {
	out := make([]policyJSON, len(policies))
	for i, p := range policies {
		out[i] = policyOf(p)
	}
	return out
}

type policyPageJSON struct {
	Page       int          `json:"page"`
	PageSize   int          `json:"pageSize"`
	TotalItems int          `json:"totalItems"`
	Items      []policyJSON `json:"items"`
}

func (s *HTTPServer) handleListPolicies(w http.ResponseWriter, r *http.Request) {
	var req listPoliciesRequest
	if !readReading(w, r, &req) {
		return
	}
	page, err := s.svc.ListPolicies(r.Context(), req.actor(), domain.PolicyFilter{Role: req.Role, Effect: domain.Effect(req.Effect)}, req.Page, req.PageSize)
	answerReading(w, err, policyPageJSON{Page: req.Page, PageSize: req.PageSize, TotalItems: page.Total, Items: policiesOf(page.Items)})
}

// contextJSON is the request a reading supposes (ADR-0236 §15); absent, now and from nowhere known.
type contextJSON struct {
	At            *time.Time `json:"at"`
	SourceAddress string     `json:"sourceAddress"`
	SecondFactor  bool       `json:"secondFactor"`
}

func (c contextJSON) assumed() application.Assumed {
	a := application.Assumed{SourceAddress: c.SourceAddress, SecondFactor: c.SecondFactor}
	if c.At != nil {
		a.At = *c.At
	}
	return a
}

type explainRequest struct {
	actorJSON
	UserID   string      `json:"userId"`
	Roles    []string    `json:"roles"`
	Resource string      `json:"resource"`
	Action   string      `json:"action"`
	Context  contextJSON `json:"context"`
}

type appliedPolicyJSON struct {
	Policy policyJSON     `json:"policy"`
	Part   string         `json:"part"`
	Unmet  []domain.Unmet `json:"unmet,omitempty"`
}

type explanationJSON struct {
	Allowed       bool                `json:"allowed"`
	Outcome       string              `json:"outcome"`
	Unmet         []domain.Unmet      `json:"unmet,omitempty"`
	AllowedUntil  string              `json:"allowedUntil,omitempty"`
	Roles         []string            `json:"roles"`
	Policies      []appliedPolicyJSON `json:"policies"`
	TotalPolicies int                 `json:"totalPolicies"`
}

func (s *HTTPServer) handleExplain(w http.ResponseWriter, r *http.Request) {
	var req explainRequest
	if !readReading(w, r, &req) {
		return
	}
	e, err := s.svc.Explain(r.Context(), req.actor(), req.UserID, application.Question{Roles: req.Roles, Resource: req.Resource, Action: req.Action}, req.Context.assumed())
	out := explanationJSON{Allowed: e.Outcome == domain.OutcomeAllowed, Outcome: string(e.Outcome), Unmet: e.Unmet, AllowedUntil: untilText(e.Until), Roles: append([]string{}, e.Roles...),
		Policies: make([]appliedPolicyJSON, len(e.Applied)), TotalPolicies: e.Total}
	for i, a := range e.Applied {
		out.Policies[i] = appliedPolicyJSON{Policy: policyOf(a.Policy), Part: string(a.Part), Unmet: a.Unmet}
	}
	answerReading(w, err, out)
}

type candidateJSON struct {
	Name            string          `json:"name"`
	Role            string          `json:"role"`
	ResourcePattern string          `json:"resourcePattern"`
	ActionPattern   string          `json:"actionPattern"`
	Effect          string          `json:"effect"`
	Conditions      json.RawMessage `json:"conditions"`
}

type questionJSON struct {
	Roles    []string `json:"roles"`
	Resource string   `json:"resource"`
	Action   string   `json:"action"`
}

type simulateRequest struct {
	actorJSON
	Policy    *candidateJSON `json:"policy"`   // the one to create,
	Withdraw  *string        `json:"withdraw"` // or the identifier of the one to withdraw (ADR-0231)
	Questions []questionJSON `json:"questions"`
	Context   contextJSON    `json:"context"`
}

type overlapsJSON struct {
	Policies []policyJSON `json:"policies"`
	Total    int          `json:"total"`
}

type answerJSON struct {
	Allowed bool   `json:"allowed"`
	Outcome string `json:"outcome"`
}

type trialJSON struct {
	Before answerJSON `json:"before"`
	After  answerJSON `json:"after"`
}

type simulationJSON struct {
	Refusal   string      `json:"refusal,omitempty"`
	Redundant *policyJSON `json:"redundant,omitempty"`
	Overlaps  struct {
		SameRole   overlapsJSON `json:"sameRole"`
		OtherRoles overlapsJSON `json:"otherRoles"`
	} `json:"overlaps"`
	Questions []trialJSON `json:"questions"`
}

func (s *HTTPServer) handleSimulate(w http.ResponseWriter, r *http.Request) {
	var req simulateRequest
	if !readReading(w, r, &req) {
		return
	}
	questions := make([]application.Question, len(req.Questions))
	for i, q := range req.Questions {
		questions[i] = application.Question(q)
	}
	var sim application.Simulation
	var err error
	switch c := req.Policy; {
	case (c == nil) == (req.Withdraw == nil):
		http.Error(w, "either policy or withdraw is required, not both", http.StatusBadRequest)
		return
	case c == nil:
		sim, err = s.svc.SimulateWithdrawal(r.Context(), req.actor(), *req.Withdraw, questions, req.Context.assumed())
	default:
		sim, err = s.svc.Simulate(r.Context(), req.actor(), domain.Policy{Name: c.Name, Role: c.Role, ResourcePattern: c.ResourcePattern,
			ActionPattern: c.ActionPattern, Effect: domain.Effect(c.Effect), Conditions: domain.ReadConditions(c.Conditions)}, questions, req.Context.assumed())
	}
	out := simulationJSON{Refusal: string(sim.Refusal), Questions: make([]trialJSON, len(sim.Trials))}
	if sim.Redundant != nil {
		p := policyOf(sim.Redundant)
		out.Redundant = &p
	}
	out.Overlaps.SameRole = overlapsJSON{policiesOf(sim.SameRole.Policies), sim.SameRole.Total}
	out.Overlaps.OtherRoles = overlapsJSON{policiesOf(sim.OtherRoles.Policies), sim.OtherRoles.Total}
	answer := func(o domain.Outcome) answerJSON { return answerJSON{o == domain.OutcomeAllowed, string(o)} }
	for i, t := range sim.Trials {
		out.Questions[i] = trialJSON{answer(t.Before), answer(t.After)}
	}
	answerReading(w, err, out)
}

func readReading(w http.ResponseWriter, r *http.Request, into any) bool {
	w.Header().Set("Cache-Control", "no-store")
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxReadingBody))
	dec.DisallowUnknownFields()
	if dec.Decode(into) != nil || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "the body cannot be read, or has a field that is not of this route", http.StatusBadRequest)
		return false
	}
	return true
}

func answerReading(w http.ResponseWriter, err error, out any) {
	switch {
	case err == nil:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	case errors.Is(err, application.ErrInvalidReading):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, application.ErrAccessDenied):
		http.Error(w, err.Error(), http.StatusForbidden)
	default:
		log.Printf("authorization: reading the policies failed: %v", err)
		http.Error(w, "the policies cannot be read now", http.StatusServiceUnavailable)
	}
}
