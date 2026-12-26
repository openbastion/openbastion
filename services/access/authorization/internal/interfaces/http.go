// Package interfaces exposes Authorization.CheckAccess
// (proto/authz/v1/authorization.proto) and policy management over
// JSON/HTTP. See password-vault/internal/interfaces/http.go for the
// sandbox network note this mirrors.
package interfaces

import (
	"cmp"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/openbastion/openbastion/pkg/accesscontext"
	"github.com/openbastion/openbastion/services/access/authorization/internal/application"
	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
)

type HTTPServer struct {
	svc     *application.AuthorizationService
	metrics http.Handler
}

// WithMetrics installs the internal PostgreSQL pool metrics handler (ADR-0135).
func (s *HTTPServer) WithMetrics(handler http.Handler) *HTTPServer {
	s.metrics = handler
	return s
}

func NewHTTPServer(svc *application.AuthorizationService) *HTTPServer {
	return &HTTPServer{svc: svc}
}

func (s *HTTPServer) Routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/authz/v1/policies", s.handleCreatePolicy)
	mux.HandleFunc("POST /authz/v1/policies/conditional", s.handleCreatePolicy) // ADR-0236
	mux.HandleFunc("POST /authz/v1/policies/list", s.handleListPolicies)        // ADR-0225
	mux.HandleFunc("POST /authz/v1/policies/explain", s.handleExplain)
	mux.HandleFunc("POST /authz/v1/policies/simulate", s.handleSimulate)
	mux.HandleFunc("POST /authz/v1/policies/{policy_id}/withdraw", s.handleWithdraw) // ADR-0231
	mux.HandleFunc("/authz/v1/check-access", s.handleCheckAccess)
	mux.HandleFunc("/authz/v1/capabilities", s.handleCapabilities)
	mux.HandleFunc("/healthz", s.handleHealthz)
	if s.metrics != nil {
		mux.Handle("/metrics", s.metrics)
	} else {
		mux.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			http.Error(w, "metrics unavailable", http.StatusServiceUnavailable)
		})
	}
	return mux
}

func (s *HTTPServer) handleHealthz(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
}

// -- policies (mirrors POST /policies, docs/api/rest/openapi.yaml) ---------------------

type createPolicyRequest struct {
	Name            string          `json:"name"`
	Role            string          `json:"role"`
	ResourcePattern string          `json:"resourcePattern"`
	ActionPattern   json.RawMessage `json:"actionPattern"`
	Effect          string          `json:"effect"`
	Conditions      json.RawMessage `json:"conditions"` // of an allow (ADR-0236)
	CreatedBy       string          `json:"createdBy"`
	ActorID         string          `json:"actorId"`
	ActorRoles      []string        `json:"actorRoles"`
	Proof           json.RawMessage `json:"proof"` // of an allow (ADR-0232); the Authentication Service's to read
}

type createPolicyResponse struct {
	ID string `json:"id"`
}

// handleCreatePolicy serves both creations. The Gateway sends a policy with conditions to
// /policies/conditional, which an earlier version of this service does not have: on /policies it would
// ignore the field, and create the policy without them (ADR-0236).
func (s *HTTPServer) handleCreatePolicy(w http.ResponseWriter, r *http.Request) {
	var req createPolicyRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// Every policy must declare its action scope. A wildcard remains available only
	// when an administrator explicitly requests it; omission must never widen access.
	var actionPattern string
	if len(req.ActionPattern) == 0 || json.Unmarshal(req.ActionPattern, &actionPattern) != nil || actionPattern == "" {
		http.Error(w, domain.ErrInvalidPolicyPattern.Error(), http.StatusBadRequest)
		return
	}
	p, err := s.svc.CreatePolicyUnder(r.Context(), req.ActorRoles, req.Name, req.Role, req.ResourcePattern, actionPattern, domain.Effect(req.Effect), domain.ReadConditions(req.Conditions), req.CreatedBy, cmp.Or(req.ActorID, req.CreatedBy), given(req.Proof))
	if err != nil {
		// A refusal says why; a duplicate is a conflict; anything else is the store failing —
		// a 503 whose cause stays in this log (ADR-0043): the Gateway relays this body.
		switch {
		case writeProofError(w, err):
		case errors.Is(err, application.ErrAccessDenied):
			http.Error(w, err.Error(), http.StatusForbidden)
		case errors.Is(err, domain.ErrAlreadyExists):
			http.Error(w, domain.ErrAlreadyExists.Error(), http.StatusConflict)
		case errors.Is(err, application.ErrLocksAuthorOut):
			http.Error(w, application.ErrLocksAuthorOut.Error(), http.StatusConflict)
		case errors.Is(err, domain.ErrInvalidPolicyPattern):
			http.Error(w, domain.ErrInvalidPolicyPattern.Error(), http.StatusBadRequest)
		case errors.Is(err, domain.ErrInvalidEffect):
			http.Error(w, domain.ErrInvalidEffect.Error(), http.StatusBadRequest)
		case errors.Is(err, domain.ErrInvalidConditions): // its words are this service's own
			http.Error(w, err.Error(), http.StatusBadRequest)
		case errors.Is(err, domain.ErrInvalidPolicyText):
			http.Error(w, domain.ErrInvalidPolicyText.Error(), http.StatusBadRequest)
		case errors.Is(err, application.ErrAuditUnavailable):
			log.Printf("authorization: creating a policy failed: %v", err)
			http.Error(w, application.ErrAuditUnavailable.Error(), http.StatusServiceUnavailable)
		case errors.Is(err, domain.ErrBreakGlassNotNamed): // ADR-0191
			http.Error(w, domain.ErrBreakGlassNotNamed.Error(), http.StatusBadRequest)
		default:
			log.Printf("authorization: creating a policy failed: %v", err)
			http.Error(w, "the policy was not created: a dependency is unavailable, try again shortly", http.StatusServiceUnavailable)
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(createPolicyResponse{ID: p.ID})
}

// -- check-access (Authorization.CheckAccess, docs/api/grpc/README.md §8) ---------------

type checkAccessRequest struct {
	ActorRoles []string `json:"actor_roles"`
	Resource   string   `json:"resource"`
	Action     string   `json:"action"`
	// Context is what the Gateway knows of the request (ADR-0236 §13); absent, nothing is.
	Context *accesscontext.JSON `json:"context"`
}

// known is the facts of a question, none if it has no context.
func known(context *accesscontext.JSON) accesscontext.Facts {
	if context == nil {
		return accesscontext.Facts{}
	}
	return context.Facts()
}

type checkAccessResponse struct {
	Allowed          bool   `json:"allowed"`
	RequiresApproval bool   `json:"requires_approval"`
	DecisionReason   string `json:"decision_reason"`
	// ADR-0236, for a question asked with a context, even empty: another caller may be of a version, or of
	// a mind, that refuses a field it does not know. Its answer is the one of before.
	Outcome      string         `json:"outcome,omitempty"`
	Unmet        []domain.Unmet `json:"unmet,omitempty"`
	Conditional  bool           `json:"conditional,omitempty"`
	AllowedUntil string         `json:"allowed_until,omitempty"`
}

// untilText is when a schedule ends, to the second: never after it.
func untilText(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func (s *HTTPServer) handleCheckAccess(w http.ResponseWriter, r *http.Request) {
	var req checkAccessRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	decision, err := s.svc.CheckAccessIn(r.Context(), req.ActorRoles, req.Resource, req.Action, known(req.Context))
	if err != nil {
		log.Printf("authorization: check-access failed: %v", err)
		http.Error(w, "the access decision could not be made", http.StatusServiceUnavailable)
		return
	}
	out := checkAccessResponse{Allowed: decision.Allowed, RequiresApproval: decision.RequiresApproval, DecisionReason: decision.Reason}
	if req.Context != nil {
		out.Outcome, out.Unmet, out.Conditional, out.AllowedUntil = string(decision.Outcome), decision.Unmet, decision.Conditional, untilText(decision.Until)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// -- capabilities (ADR-0131) -----------------------------------------------------------------

// maxCapabilitiesBody bounds the request: MaxCapabilityQueries questions of 2 × 256 bytes fit
// inside it, with their JSON.
const maxCapabilitiesBody = 64 << 10

type capabilityQueryJSON struct {
	Resource string `json:"resource"`
	Action   string `json:"action"`
	Prefix   bool   `json:"prefix"`
}

type capabilitiesRequest struct {
	ActorRoles []string              `json:"actor_roles"`
	Queries    []capabilityQueryJSON `json:"queries"`
	Context    *accesscontext.JSON   `json:"context"` // ADR-0236
}

type capabilitiesResponse struct {
	Allowed []bool `json:"allowed"`
	// Unmet, for each question, is what is missing when nothing else is; absent if no question has any,
	// or if they were asked without a context.
	Unmet [][]domain.Unmet `json:"unmet,omitempty"`
}

// handleCapabilities answers the Gateway's closed list of Admin UI questions for one caller's
// roles (ADR-0131): booleans in the order asked, never a reason, never a policy. A malformed or
// unbounded list is a 400; a failing store a 503 that says nothing of it.
func (s *HTTPServer) handleCapabilities(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req capabilitiesRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxCapabilitiesBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "invalid capabilities request", http.StatusBadRequest)
		return
	}
	queries := make([]application.CapabilityQuery, len(req.Queries))
	for i, q := range req.Queries {
		queries[i] = application.CapabilityQuery{Resource: q.Resource, Action: q.Action, Prefix: q.Prefix}
	}
	answers, err := s.svc.Capabilities(r.Context(), req.ActorRoles, queries, known(req.Context))
	if errors.Is(err, application.ErrInvalidCapabilityQuery) {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err != nil {
		log.Printf("authorization: capabilities failed: %v", err)
		http.Error(w, "the capabilities could not be evaluated", http.StatusServiceUnavailable)
		return
	}
	out := capabilitiesResponse{Allowed: make([]bool, len(answers))}
	for i, a := range answers {
		out.Allowed[i] = a.Allowed
		if req.Context != nil && len(a.Unmet) > 0 {
			if out.Unmet == nil {
				out.Unmet = make([][]domain.Unmet, len(answers))
			}
			out.Unmet[i] = a.Unmet
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(out)
}
