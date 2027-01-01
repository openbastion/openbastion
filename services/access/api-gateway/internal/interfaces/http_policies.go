package interfaces

// The readings of the access policies (ADR-0225): the list, why a decision is what it is, and what a
// policy, or its withdrawal, would change; and the withdrawal itself (ADR-0231). The Authorization
// Service checks the rights and writes the audit; the Gateway says who asks, and gives the roles of the
// account the question is about.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const (
	maxPolicyBody     = 64 << 10
	maxPolicyAnswer   = 4 << 20
	defaultPolicyPage = 50

	// longer than the second factor and the audit, 5 s each, that the Authorization Service waits for
	policyChangeTimeout = 15 * time.Second
)

type policyActorJSON struct {
	ActorID    string   `json:"actorId"`
	ActorRoles []string `json:"actorRoles"`
}

func policyActor(id identity) policyActorJSON {
	return policyActorJSON{ActorID: id.UserID, ActorRoles: id.Roles}
}

type listPoliciesRequestBody struct {
	policyActorJSON
	Role     string `json:"role"`
	Effect   string `json:"effect"`
	Page     int    `json:"page"`
	PageSize int    `json:"pageSize"`
}

type explainRequestBody struct {
	policyActorJSON
	UserID   string          `json:"userId"`
	Roles    []string        `json:"roles"`
	Resource string          `json:"resource"`
	Action   string          `json:"action"`
	Context  json.RawMessage `json:"context,omitempty"` // the request supposed (ADR-0236 §15)
}

type simulateRequestBody struct {
	policyActorJSON
	Policy    json.RawMessage `json:"policy,omitempty"`
	Withdraw  json.RawMessage `json:"withdraw,omitempty"`
	Questions json.RawMessage `json:"questions,omitempty"`
	Context   json.RawMessage `json:"context,omitempty"`
}

type withdrawRequestBody struct {
	policyActorJSON
	Reason string         `json:"reason"`
	Proof  *userProofJSON `json:"proof,omitempty"`
}

func (g *GatewayServer) listPolicies(w http.ResponseWriter, r *http.Request, id identity) {
	ask := listPoliciesRequestBody{policyActorJSON: policyActor(id), Page: 1, PageSize: defaultPolicyPage}
	query, err := url.ParseQuery(r.URL.RawQuery)
	ok := err == nil
	for name, values := range query {
		if len(values) != 1 || values[0] == "" {
			ok = false
			break
		}
		var err error
		switch name { // the Authorization Service holds each to its bounds
		case "page":
			ask.Page, err = strconv.Atoi(values[0])
		case "pageSize":
			ask.PageSize, err = strconv.Atoi(values[0])
		case "role":
			ask.Role = values[0]
		case "effect":
			ask.Effect = values[0]
		default:
			ok = false
		}
		ok = ok && err == nil
	}
	if !ok {
		http.Error(w, "only page, pageSize, role and effect are accepted, each at most once", http.StatusBadRequest)
		return
	}
	g.askPolicies(w, r, "list", ask, nil)
}

func (g *GatewayServer) handleExplainPolicies(w http.ResponseWriter, r *http.Request, id identity) {
	var req struct {
		UserID   *string         `json:"userId"`
		Roles    *[]string       `json:"roles"`
		Resource string          `json:"resource"`
		Action   string          `json:"action"`
		Context  json.RawMessage `json:"context"`
	}
	if !readPolicyBody(w, r, &req) {
		return
	}
	ask := explainRequestBody{policyActorJSON: policyActor(id), Resource: req.Resource, Action: req.Action, Context: req.Context}
	switch {
	case (req.UserID == nil) == (req.Roles == nil), req.UserID != nil && !userAccountIDPattern.MatchString(*req.UserID):
		http.Error(w, "either userId or roles is required, not both", http.StatusBadRequest)
		return
	case req.Roles != nil:
		ask.Roles = *req.Roles
		g.askPolicies(w, r, "explain", ask, nil)
		return
	}
	// Whose roles they are is the directory's to tell: it has its own right (ADR-0229).
	if !g.mayAdministerUsers(w, r, id, "", userAdminRead) {
		return
	}
	account, ok := g.userAccount(w, r, *req.UserID, "")
	if !ok {
		return
	}
	ask.UserID, ask.Roles = account.ID, account.Roles
	active, _ := json.Marshal(account.State == "active")
	user, _ := json.Marshal(account.ID)
	g.askPolicies(w, r, "explain", ask, map[string]json.RawMessage{"userId": user, "userActive": active})
}

func (g *GatewayServer) handleSimulatePolicy(w http.ResponseWriter, r *http.Request, id identity) {
	var req struct {
		Policy    json.RawMessage `json:"policy"`
		Withdraw  json.RawMessage `json:"withdraw"`
		Questions json.RawMessage `json:"questions"`
		Context   json.RawMessage `json:"context"`
	}
	if !readPolicyBody(w, r, &req) {
		return
	}
	if (len(req.Policy) == 0) == (len(req.Withdraw) == 0) {
		http.Error(w, "either policy or withdraw is required, not both", http.StatusBadRequest)
		return
	}
	g.askPolicies(w, r, "simulate", simulateRequestBody{policyActorJSON: policyActor(id), Policy: req.Policy, Withdraw: req.Withdraw, Questions: req.Questions, Context: req.Context}, nil)
}

// handleWithdrawPolicy serves POST /policies/{policyId}/withdraw. The second factor of a deny is
// between the Authorization and the Authentication Services: here it only passes.
func (g *GatewayServer) handleWithdrawPolicy(w http.ResponseWriter, r *http.Request, id identity) {
	target := r.PathValue("policyId")
	if !userAccountIDPattern.MatchString(target) {
		http.NotFound(w, r)
		return
	}
	if !g.admitSessionAction(w, id) {
		return
	}
	var req struct {
		Reason string         `json:"reason"`
		Proof  *userProofJSON `json:"proof"`
	}
	if !readPolicyBody(w, r, &req) {
		return
	}
	ctx, cancel := policyChange(r)
	defer cancel()
	g.askPolicies(w, r.WithContext(ctx), target+"/withdraw", withdrawRequestBody{policyActorJSON: policyActor(id), Reason: req.Reason, Proof: req.Proof}, nil)
}

// policyChange: a change of the policies under way is finished even if the client goes away, since it may
// be in the audit already, and its proof spent.
func policyChange(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.Context()), policyChangeTimeout)
}

// readPolicyBody refuses a field it does not know: who asks is the token's to say.
func readPolicyBody(w http.ResponseWriter, r *http.Request, into any) bool {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return false
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPolicyBody))
	if err != nil || r.URL.RawQuery != "" || !decodeStrict(data, into) {
		http.Error(w, "the body cannot be read, or has a field that is not of this route", http.StatusBadRequest)
		return false
	}
	return true
}

// askPolicies relays the answer of the Authorization Service, with what is added to it.
func (g *GatewayServer) askPolicies(w http.ResponseWriter, r *http.Request, route string, ask any, added map[string]json.RawMessage) {
	w.Header().Set("Cache-Control", "no-store")
	body, err := json.Marshal(ask)
	if err != nil {
		internalError(w, err)
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, g.authorizationURL+"/authz/v1/policies/"+route, bytes.NewReader(body))
	if err != nil {
		internalError(w, err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.httpClient.Do(req)
	if err != nil {
		http.Error(w, "upstream unavailable", http.StatusServiceUnavailable)
		return
	}
	defer resp.Body.Close()
	if rejectUpstreamError(w, resp) {
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxPolicyAnswer+1))
	var out map[string]json.RawMessage
	if err != nil || len(data) > maxPolicyAnswer || json.Unmarshal(data, &out) != nil || out == nil {
		http.Error(w, "upstream unavailable", http.StatusServiceUnavailable)
		return
	}
	for name, value := range added {
		out[name] = value
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}
