package interfaces

// The accounts for the API Gateway alone (ADR-0229 §3, callers.go), which has checked the rights of
// the actor it names, and POST /auth/v1/activate, for whoever holds an activation code. A refusal the
// client may act on is a word of the contract, which the Gateway relays.

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

type accountResponse struct {
	ID               string     `json:"id"`
	Username         string     `json:"username"`
	DisplayName      string     `json:"display_name"`
	IdentitySource   string     `json:"identity_source"`
	IdentityProvider string     `json:"identity_provider"`
	Roles            []string   `json:"roles"`
	State            string     `json:"state"`
	DisabledAt       *time.Time `json:"disabled_at"`
	Revision         string     `json:"revision"`
	// SCIM is of the reading of one account that asks for it, by scim=true (ADR-0244 c).
	SCIM *accountSCIM `json:"scim,omitempty"`
}

func accountBody(a domain.Account) accountResponse {
	return accountResponse{ID: a.ID, Username: a.Username, DisplayName: a.DisplayName, IdentitySource: a.IdentitySource,
		IdentityProvider: a.IdentityProvider, Roles: a.Roles, State: a.State(), DisabledAt: a.DisabledAt, Revision: a.Revision}
}

type accountSearchRequest struct {
	Text  string `json:"text"`
	State string `json:"state"`
	Page  int    `json:"page"`
}

type accountSearchResponse struct {
	Page     int               `json:"page"`
	PageSize int               `json:"page_size"`
	Total    int               `json:"total"`
	Accounts []accountResponse `json:"accounts"`
}

// accountProof is the answer to a 428: a TOTP code or a WebAuthn assertion.
type accountProof struct {
	Challenge string          `json:"challenge"`
	Factor    string          `json:"factor"`
	Code      string          `json:"code"`
	WebAuthn  json.RawMessage `json:"webauthn"`
}

func (p *accountProof) proof() *application.ActionProof {
	if p == nil {
		return nil
	}
	return &application.ActionProof{Challenge: p.Challenge, Factor: p.Factor, Code: p.Code, WebAuthn: p.WebAuthn}
}

type accountCreateRequest struct {
	ActorUserID string        `json:"actor_user_id"`
	Username    string        `json:"username"`
	DisplayName string        `json:"display_name"`
	Roles       []string      `json:"roles"`
	Reason      string        `json:"reason"`
	Proof       *accountProof `json:"proof"`
}

type accountChangeRequest struct {
	ActorUserID string        `json:"actor_user_id"`
	Revision    string        `json:"revision"`
	Reason      string        `json:"reason"`
	Roles       *[]string     `json:"roles"` // of the roles' route alone
	Proof       *accountProof `json:"proof"`
}

func (req accountChangeRequest) change(r *http.Request) application.AccountChange {
	return application.AccountChange{Actor: req.ActorUserID, UserID: r.PathValue("user_id"), Revision: req.Revision, Reason: req.Reason, Proof: req.Proof.proof()}
}

type accountCodeResponse struct {
	Account   *accountResponse `json:"account,omitempty"` // of a creation
	Code      string           `json:"activation_code"`
	ExpiresAt time.Time        `json:"activation_code_expires_at"`
}

// POST /auth/v1/internal/accounts/search
func (s *HTTPServer) handleSearchAccounts(w http.ResponseWriter, r *http.Request) {
	var req accountSearchRequest
	if !decodePost(w, r, &req) {
		return
	}
	accounts, total, err := s.svc.SearchAccounts(r.Context(), req.Text, req.State, req.Page)
	if err != nil {
		accountError(w, "search", err)
		return
	}
	out := accountSearchResponse{Page: req.Page, PageSize: application.AccountsPerPage, Total: total, Accounts: make([]accountResponse, 0, len(accounts))}
	for _, a := range accounts {
		out.Accounts = append(out.Accounts, accountBody(a))
	}
	writeUserAdmin(w, out)
}

// GET /auth/v1/internal/accounts/{user_id}
func (s *HTTPServer) handleGetAccount(w http.ResponseWriter, r *http.Request) {
	a, err := s.svc.Account(r.Context(), r.PathValue("user_id"))
	body := accountBody(a)
	if err == nil {
		err = s.withSCIM(r, a, &body)
	}
	if err != nil {
		accountError(w, "read", err)
		return
	}
	writeUserAdmin(w, body)
}

// POST /auth/v1/internal/accounts
func (s *HTTPServer) handleCreateAccount(w http.ResponseWriter, r *http.Request) {
	var req accountCreateRequest
	if !decodePost(w, r, &req) {
		return
	}
	if req.ActorUserID == "" {
		http.Error(w, "actor_user_id is required", http.StatusBadRequest)
		return
	}
	a, code, err := s.svc.CreateAccount(r.Context(), application.NewAccount{Actor: req.ActorUserID, Username: req.Username,
		DisplayName: req.DisplayName, Roles: req.Roles, Reason: req.Reason, Proof: req.Proof.proof()})
	if err != nil {
		accountError(w, "create", err)
		return
	}
	body := accountBody(a)
	writeUserAdmin(w, accountCodeResponse{Account: &body, Code: code.Code, ExpiresAt: code.ExpiresAt})
}

// POST /auth/v1/internal/accounts/{user_id}/roles
func (s *HTTPServer) handleSetAccountRoles(w http.ResponseWriter, r *http.Request) {
	var req accountChangeRequest
	if !decodePost(w, r, &req) {
		return
	}
	if req.Roles == nil {
		http.Error(w, "roles is required; an empty list takes every role away", http.StatusBadRequest)
		return
	}
	a, err := s.svc.SetAccountRoles(r.Context(), req.change(r), *req.Roles)
	writeAccount(w, "set the roles of", a, err)
}

// POST /auth/v1/internal/accounts/{user_id}/disable
func (s *HTTPServer) handleDisableAccount(w http.ResponseWriter, r *http.Request) {
	var req accountChangeRequest
	if !decodePost(w, r, &req) {
		return
	}
	a, err := s.svc.DisableAccount(r.Context(), req.change(r))
	writeAccount(w, "disable", a, err)
}

// POST /auth/v1/internal/accounts/{user_id}/enable
func (s *HTTPServer) handleEnableAccount(w http.ResponseWriter, r *http.Request) {
	var req accountChangeRequest
	if !decodePost(w, r, &req) {
		return
	}
	a, err := s.svc.EnableAccount(r.Context(), req.change(r))
	writeAccount(w, "enable", a, err)
}

// POST /auth/v1/internal/accounts/{user_id}/activation-code
func (s *HTTPServer) handleIssueAccountCode(w http.ResponseWriter, r *http.Request) {
	var req accountChangeRequest
	if !decodePost(w, r, &req) {
		return
	}
	code, err := s.svc.IssueAccountCode(r.Context(), req.change(r))
	if err != nil {
		accountError(w, "give an activation code to", err)
		return
	}
	writeUserAdmin(w, accountCodeResponse{Code: code.Code, ExpiresAt: code.ExpiresAt})
}

type policyProofRequest struct {
	ActorUserID string         `json:"actor_user_id"`
	PolicyID    string         `json:"policy_id"`
	Reason      string         `json:"reason"`
	Creates     *createdPolicy `json:"creates"`
	// CreatesConditional is Creates for a policy with conditions (ADR-0236 §16).
	CreatesConditional *createdPolicy `json:"creates_conditional"`
	Proof              *accountProof  `json:"proof"`
}

// createdPolicy is all a policy says, and what its proof is bound to (ADR-0232).
type createdPolicy struct {
	Name            string `json:"name"`
	Role            string `json:"role"`
	ResourcePattern string `json:"resource_pattern"`
	ActionPattern   string `json:"action_pattern"`
	Effect          string `json:"effect"`
	Conditions      string `json:"conditions"`
}

// POST /auth/v1/internal/policy-proof (ADR-0231, ADR-0232), for the Authorization Service alone: 204
// once actor has proved, by the answer to a 428, that they withdraw this policy for this reason, or
// create exactly this one.
func (s *HTTPServer) handlePolicyProof(w http.ResponseWriter, r *http.Request) {
	var req policyProofRequest
	if !decodePost(w, r, &req) {
		return
	}
	var err error
	c := req.Creates
	if c == nil {
		c = req.CreatesConditional
	}
	switch {
	case req.Creates != nil && req.CreatesConditional != nil, c != nil && (c.Conditions != "") != (req.CreatesConditional != nil):
		http.Error(w, "a policy is either creates, or creates_conditional with its conditions", http.StatusBadRequest)
		return
	case req.ActorUserID != "" && c == nil && req.PolicyID != "" && req.Reason != "":
		err = s.svc.ProvePolicyWithdrawal(r.Context(), req.ActorUserID, req.PolicyID, req.Reason, req.Proof.proof())
	case req.ActorUserID != "" && c != nil && req.PolicyID == "" && req.Reason == "" &&
		c.Name != "" && c.Role != "" && c.ResourcePattern != "" && c.ActionPattern != "" && c.Effect != "":
		err = s.svc.ProvePolicyCreation(r.Context(), req.ActorUserID, application.CreatedPolicy(*c), req.Proof.proof())
	default:
		http.Error(w, "actor_user_id, and either policy_id and reason, or creates or creates_conditional and all its fields, are required", http.StatusBadRequest)
		return
	}
	if err != nil {
		accountError(w, "check the second factor of", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleIssueActivationCode is POST /auth/v1/users/activation-code, for openbastion-cli alone.
func (s *HTTPServer) handleIssueActivationCode(w http.ResponseWriter, r *http.Request) {
	var req userChangeRequest
	if !decodePost(w, r, &req) {
		return
	}
	code, err := s.svc.IssueActivationCode(r.Context(), caller(r), req.Username, req.Reason)
	if err != nil {
		userAdminError(w, "give an activation code to", err)
		return
	}
	writeUserAdmin(w, accountCodeResponse{Code: code.Code, ExpiresAt: code.ExpiresAt})
}

type activateRequest struct {
	Username string `json:"username"`
	Code     string `json:"code"`
	Password string `json:"password"`
}

// handleActivate is POST /auth/v1/activate. Nothing here logs the name, the code nor the password.
func (s *HTTPServer) handleActivate(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var req activateRequest
	if !decodePost(w, r, &req) {
		return
	}
	err := s.svc.Activate(r.Context(), req.Username, req.Code, req.Password)
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case writeLockout(w, err):
	case errors.Is(err, application.ErrInvalidPassword):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, application.ErrActivationRefused):
		http.Error(w, "activation_refused", http.StatusUnauthorized)
	default:
		log.Printf("authentication: an activation was not completed: %v", err)
		http.Error(w, "the activation cannot be completed now", http.StatusServiceUnavailable)
	}
}

func writeAccount(w http.ResponseWriter, what string, a domain.Account, err error) {
	if err != nil {
		accountError(w, what, err)
		return
	}
	writeUserAdmin(w, accountBody(a))
}

func accountError(w http.ResponseWriter, what string, err error) {
	var proof *application.ProofRequiredError
	if errors.As(err, &proof) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusPreconditionRequired)
		c := proof.Challenge
		_ = json.NewEncoder(w).Encode(mfaActionStartResponse{Challenge: c.Challenge, ExpiresIn: int(c.ExpiresIn.Seconds()), Factors: c.Factors, WebAuthn: c.WebAuthn})
		return
	}
	if writeLockout(w, err) {
		return
	}
	for _, known := range []struct {
		err    error
		status int
		word   string
	}{
		{application.ErrInvalidSearch, http.StatusBadRequest, "invalid_search"},
		{application.ErrOwnAccount, http.StatusForbidden, "own_account"},
		{application.ErrNoSecondFactor, http.StatusForbidden, "second_factor_unavailable"},
		{application.ErrMFAActionNotEnrolled, http.StatusForbidden, "second_factor_not_enrolled"},
		{application.ErrMFAActionRejected, http.StatusForbidden, "second_factor_refused"},
		{application.ErrUnknownAccount, http.StatusNotFound, "no_such_account"},
		{application.ErrUserChanged, http.StatusConflict, "account_changed"},
		{application.ErrUsernameTaken, http.StatusConflict, "username_taken"},
		{application.ErrRolesFromProvider, http.StatusConflict, "roles_from_provider"},
		{application.ErrNotLocal, http.StatusConflict, "account_not_local"},
		{application.ErrCodeForDisabled, http.StatusConflict, "account_disabled"},
	} {
		if errors.Is(err, known.err) {
			http.Error(w, known.word, known.status)
			return
		}
	}
	if errors.Is(err, application.ErrInvalidUserChange) {
		http.Error(w, err.Error(), http.StatusBadRequest) // names the rule, never the value
		return
	}
	log.Printf("authentication: could not %s an account: %v", what, err)
	http.Error(w, "the account cannot be changed now", http.StatusServiceUnavailable)
}
