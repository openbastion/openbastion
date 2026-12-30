package interfaces

// The administration of the users (ADR-0229 §3 to §5): who acts comes from the token, and each
// gesture asks for its own right on directory:user-admin. Giving or taking a role asks, for that
// role, for directory:role:assign on directory:role:{role}; so does enabling an account, or giving
// it an activation code, for every role it holds. The rights are checked against the account at the
// revision the client read, which the Authentication Service checks again when it writes.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	userAdminResource  = "directory:user-admin"
	userAdminRead      = "directory:user:read"
	userAdminCreate    = "directory:user:create"
	roleAssignResource = "directory:role:"
	roleAssignAction   = "directory:role:assign"

	usersPerPage        = 50
	maxUsersPage        = 100_000
	maxUserSearchBytes  = 128
	maxUserAdminBody    = 12 << 10 // a WebAuthn assertion, and the rest
	maxUserAdminAnswer  = 1 << 20
	userAdminTimeout    = 10 * time.Second
	rightsPerQuestion   = 100 // the Authorization Service's bound (ADR-0131)
	userAdminRefused    = "directory.user_change_refused"
	userAdminAccountsRd = "directory.user_accounts.read"
)

var userAccountIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// userGesture is one of the changes of /directory/users/{id}/….
type userGesture struct {
	method, action, upstream string
	takesRoles               bool // the body has the list of roles
	givesAccount             bool // whoever holds the account holds its roles: each one is asked
	givesCode                bool
}

var userGestures = map[string]userGesture{
	"roles":           {method: http.MethodPut, action: "directory:user:update", upstream: "/roles", takesRoles: true},
	"disable":         {method: http.MethodPost, action: "directory:user:disable", upstream: "/disable"},
	"enable":          {method: http.MethodPost, action: "directory:user:enable", upstream: "/enable", givesAccount: true},
	"activation-code": {method: http.MethodPost, action: "directory:user:reset", upstream: "/activation-code", givesAccount: true, givesCode: true},
}

// userAdminWords are the refusals of the Authentication Service that a client may act on. Any other
// answer is a 503: a 401 above all, which would read as a refusal of the token.
var userAdminWords = map[string]int{
	"invalid_search": http.StatusBadRequest, "own_account": http.StatusForbidden,
	"second_factor_unavailable": http.StatusForbidden, "second_factor_not_enrolled": http.StatusForbidden, "second_factor_refused": http.StatusForbidden,
	"no_such_account": http.StatusNotFound, "account_changed": http.StatusConflict, "username_taken": http.StatusConflict,
	"roles_from_provider": http.StatusConflict, "account_not_local": http.StatusConflict, "account_disabled": http.StatusConflict,
}

type userAccountUpstream struct {
	ID               string               `json:"id"`
	Username         string               `json:"username"`
	DisplayName      string               `json:"display_name"`
	IdentitySource   string               `json:"identity_source"`
	IdentityProvider string               `json:"identity_provider"`
	Roles            []string             `json:"roles"`
	State            string               `json:"state"`
	DisabledAt       *time.Time           `json:"disabled_at"`
	Revision         string               `json:"revision"`
	SCIM             *accountSCIMUpstream `json:"scim"` // when asked for
}

// UserAccountJSON is a user as its administrators see it.
type UserAccountJSON struct {
	ID               string     `json:"id"`
	Username         string     `json:"username"`
	DisplayName      string     `json:"displayName"`
	IdentitySource   string     `json:"identitySource"`
	IdentityProvider string     `json:"identityProvider,omitempty"`
	Roles            []string   `json:"roles"`
	State            string     `json:"state"`
	DisabledAt       *time.Time `json:"disabledAt,omitempty"`
	Revision         string     `json:"revision"`
	// SCIM is of GET /directory/users/{id} alone, and of a provider that declares it (ADR-0244).
	SCIM *AccountSCIMJSON `json:"scim,omitempty"`
}

// UserAccountsPageJSON is the body of GET /directory/users/search.
type UserAccountsPageJSON struct {
	Page       int               `json:"page"`
	PageSize   int               `json:"pageSize"`
	TotalItems int               `json:"totalItems"`
	Items      []UserAccountJSON `json:"items"`
}

// UserActivationJSON is the one answer that has an activation code; User is that of a creation.
type UserActivationJSON struct {
	User           *UserAccountJSON `json:"user,omitempty"`
	ActivationCode string           `json:"activationCode"`
	ExpiresAt      time.Time        `json:"expiresAt"`
}

type userActivationUpstream struct {
	Account   *userAccountUpstream `json:"account"`
	Code      string               `json:"activation_code"`
	ExpiresAt time.Time            `json:"activation_code_expires_at"`
}

// The bodies of the Authentication Service's routes (docs/api/grpc/README.md §27).
type accountsPageUpstream struct {
	Page     int                   `json:"page"`
	PageSize int                   `json:"page_size"`
	Total    int                   `json:"total"`
	Accounts []userAccountUpstream `json:"accounts"`
}

type accountCreationUpstream struct {
	ActorUserID string         `json:"actor_user_id"`
	Username    string         `json:"username"`
	DisplayName string         `json:"display_name"`
	Roles       []string       `json:"roles"`
	Reason      string         `json:"reason"`
	Proof       *userProofJSON `json:"proof"`
}

type accountChangeUpstream struct {
	ActorUserID string         `json:"actor_user_id"`
	Revision    string         `json:"revision"`
	Reason      string         `json:"reason"`
	Roles       *[]string      `json:"roles,omitempty"`
	Proof       *userProofJSON `json:"proof"`
}

type accountChallengeUpstream struct {
	Challenge string          `json:"challenge"`
	ExpiresIn int             `json:"expires_in"`
	Factors   []string        `json:"factors"`
	WebAuthn  json.RawMessage `json:"webauthn"`
}

// userProofJSON answers a 428, which is a userChallengeJSON.
type userProofJSON struct {
	Challenge string          `json:"challenge"`
	Factor    string          `json:"factor"`
	Code      string          `json:"code,omitempty"`
	WebAuthn  json.RawMessage `json:"webauthn,omitempty"`
}

type userChallengeJSON struct {
	Challenge string          `json:"challenge"`
	ExpiresIn int             `json:"expiresIn"`
	Factors   []string        `json:"factors"`
	WebAuthn  json.RawMessage `json:"webauthn,omitempty"`
}

func userAccountOf(a userAccountUpstream) (UserAccountJSON, bool) {
	ok := userAccountIDPattern.MatchString(a.ID) && a.Username != "" && a.Revision != "" && a.Roles != nil &&
		slices.Contains([]string{"local", "oidc", "saml", "ldap"}, a.IdentitySource) &&
		slices.Contains([]string{"active", "pending", "disabled"}, a.State) && (a.State == "disabled") == (a.DisabledAt != nil) && a.SCIM.valid()
	return UserAccountJSON{ID: a.ID, Username: a.Username, DisplayName: a.DisplayName, IdentitySource: a.IdentitySource,
		IdentityProvider: a.IdentityProvider, Roles: a.Roles, State: a.State, DisabledAt: a.DisabledAt, Revision: a.Revision, SCIM: a.SCIM.json()}, ok
}

// handleUserAccounts serves /directory/users/search, /directory/users/{id} and its gestures.
func (g *GatewayServer) handleUserAccounts(w http.ResponseWriter, r *http.Request, id identity) {
	w.Header().Set("Cache-Control", "no-store")
	target, name, nested := strings.Cut(strings.TrimPrefix(r.URL.Path, "/directory/users/"), "/")
	gesture, known := userGestures[name]
	switch {
	case !userAccountIDPattern.MatchString(target) || nested && !known:
		http.NotFound(w, r)
	case nested && r.Method != gesture.method, !nested && r.Method != http.MethodGet:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	case nested:
		g.changeUser(w, r, id, target, gesture)
	case target == "search":
		g.searchUsers(w, r, id)
	default:
		g.readUser(w, r, id, target)
	}
}

func (g *GatewayServer) searchUsers(w http.ResponseWriter, r *http.Request, id identity) {
	ask := struct {
		Text  string `json:"text"`
		State string `json:"state"`
		Page  int    `json:"page"`
	}{Page: 1}
	query, err := url.ParseQuery(r.URL.RawQuery)
	for name, values := range query {
		ok := len(values) == 1 && values[0] != ""
		switch {
		case !ok:
		case name == "page":
			ask.Page, err = strconv.Atoi(values[0])
			ok = err == nil && ask.Page >= 1 && ask.Page <= maxUsersPage
		case name == "q":
			ask.Text = values[0]
			ok = len(ask.Text) <= maxUserSearchBytes && boundedAuditText(ask.Text)
		case name == "state":
			ask.State = values[0]
			ok = slices.Contains([]string{"active", "pending", "disabled"}, ask.State)
		default:
			ok = false
		}
		if !ok {
			http.Error(w, "only q, state and page are accepted, each at most once and within its bounds", http.StatusBadRequest)
			return
		}
	}
	if err != nil {
		http.Error(w, "the query cannot be read", http.StatusBadRequest)
		return
	}
	if !g.mayAdministerUsers(w, r, id, "", userAdminRead) {
		return
	}
	var in accountsPageUpstream
	if !g.askAccounts(w, r, http.MethodPost, "/search", ask, &in) {
		return
	}
	out := UserAccountsPageJSON{Page: in.Page, PageSize: in.PageSize, TotalItems: in.Total, Items: make([]UserAccountJSON, 0, len(in.Accounts))}
	valid := in.Page == ask.Page && in.PageSize == usersPerPage && len(in.Accounts) <= usersPerPage && in.Total >= len(in.Accounts)
	for _, a := range in.Accounts {
		account, ok := userAccountOf(a)
		valid = valid && ok
		out.Items = append(out.Items, account)
	}
	if !valid {
		usersUnavailable(w)
		return
	}
	g.noteUserAdmin(r.Context(), gatewayAuditEventRequest{ActorID: id.UserID, Action: userAdminAccountsRd, ResourceType: "directory", ResourceID: "accounts",
		Details: map[string]string{"returned_count": strconv.Itoa(len(out.Items)), "page": strconv.Itoa(out.Page)}, Success: true})
	writeUserAdminJSON(w, http.StatusOK, out)
}

func (g *GatewayServer) readUser(w http.ResponseWriter, r *http.Request, id identity, target string) {
	if r.URL.RawQuery != "" {
		http.Error(w, "unsupported query parameter", http.StatusBadRequest)
		return
	}
	if !g.mayAdministerUsers(w, r, id, "", userAdminRead) {
		return
	}
	account, ok := g.userAccount(w, r, target, "?scim=true")
	if !ok {
		return
	}
	g.noteUserAdmin(r.Context(), gatewayAuditEventRequest{ActorID: id.UserID, Action: userAdminAccountsRd, ResourceType: "account", ResourceID: target, Success: true})
	writeUserAdminJSON(w, http.StatusOK, account)
}

// handleCreateUser serves POST /directory/users.
func (g *GatewayServer) handleCreateUser(w http.ResponseWriter, r *http.Request, id identity) {
	if !g.admitSessionAction(w, id) {
		return
	}
	var req struct {
		Username    string         `json:"username"`
		DisplayName string         `json:"displayName"`
		Roles       *[]string      `json:"roles"`
		Reason      string         `json:"reason"`
		Proof       *userProofJSON `json:"proof"`
	}
	if !readUserAdminBody(w, r, &req) {
		return
	}
	if req.Roles == nil || !boundedAuditText(req.Username) || req.Username == "" {
		http.Error(w, "username, displayName, roles (may be empty) and reason are required", http.StatusBadRequest)
		return
	}
	if !g.mayAdministerUsers(w, r, id, req.Username, userAdminCreate) || !g.mayAssign(w, r, id, req.Username, userAdminCreate, *req.Roles) {
		return
	}
	var in userActivationUpstream
	if !g.askAccounts(w, r, http.MethodPost, "", accountCreationUpstream{ActorUserID: id.UserID, Username: req.Username,
		DisplayName: req.DisplayName, Roles: *req.Roles, Reason: req.Reason, Proof: req.Proof}, &in) {
		return
	}
	if in.Account == nil || in.Code == "" || in.ExpiresAt.IsZero() {
		usersUnavailable(w)
		return
	}
	account, ok := userAccountOf(*in.Account)
	if !ok {
		usersUnavailable(w)
		return
	}
	writeUserAdminJSON(w, http.StatusCreated, UserActivationJSON{User: &account, ActivationCode: in.Code, ExpiresAt: in.ExpiresAt.UTC()})
}

func (g *GatewayServer) changeUser(w http.ResponseWriter, r *http.Request, id identity, target string, gesture userGesture) {
	if !g.admitSessionAction(w, id) {
		return
	}
	var req struct {
		Revision string         `json:"revision"`
		Reason   string         `json:"reason"`
		Roles    *[]string      `json:"roles"`
		Proof    *userProofJSON `json:"proof"`
	}
	if !readUserAdminBody(w, r, &req) {
		return
	}
	if req.Revision == "" || (req.Roles != nil) != gesture.takesRoles {
		http.Error(w, "revision and reason are required, and roles to replace them only", http.StatusBadRequest)
		return
	}
	if !g.mayAdministerUsers(w, r, id, target, gesture.action) {
		return
	}
	if target == id.UserID { // the Authentication Service refuses it too
		g.refuseUserChange(w, r, id, target, gesture.action, "own_account")
		return
	}
	account, ok := g.userAccount(w, r, target, "")
	if !ok {
		return
	}
	if account.Revision != req.Revision {
		http.Error(w, "account_changed", http.StatusConflict)
		return
	}
	body := accountChangeUpstream{ActorUserID: id.UserID, Revision: req.Revision, Reason: req.Reason, Roles: req.Roles, Proof: req.Proof}
	var roles []string
	switch {
	case gesture.takesRoles:
		roles = append(rolesNotIn(*req.Roles, account.Roles), rolesNotIn(account.Roles, *req.Roles)...)
	case gesture.givesAccount:
		roles = account.Roles
	}
	if !g.mayAssign(w, r, id, target, gesture.action, roles) {
		return
	}
	path := "/" + target + gesture.upstream
	if gesture.givesCode {
		var in userActivationUpstream
		if !g.askAccounts(w, r, http.MethodPost, path, body, &in) {
			return
		}
		if in.Code == "" || in.ExpiresAt.IsZero() {
			usersUnavailable(w)
			return
		}
		writeUserAdminJSON(w, http.StatusOK, UserActivationJSON{ActivationCode: in.Code, ExpiresAt: in.ExpiresAt.UTC()})
		return
	}
	var in userAccountUpstream
	if !g.askAccounts(w, r, http.MethodPost, path, body, &in) {
		return
	}
	changed, ok := userAccountOf(in)
	if !ok || changed.ID != target {
		usersUnavailable(w)
		return
	}
	writeUserAdminJSON(w, http.StatusOK, changed)
}

func rolesNotIn(a, b []string) (out []string) {
	for _, role := range a {
		if !slices.Contains(b, role) {
			out = append(out, role)
		}
	}
	return out
}

// mayAdministerUsers asks for the right of one gesture. It is asked before the account is read: who
// does not have it learns nothing of who exists.
func (g *GatewayServer) mayAdministerUsers(w http.ResponseWriter, r *http.Request, id identity, target, action string) bool {
	allowed, err := g.askCapabilities(r.Context(), id.Roles, []capabilityQueryJSON{{Resource: userAdminResource, Action: action}})
	if err != nil {
		http.Error(w, "authorization unavailable", http.StatusServiceUnavailable)
		return false
	}
	if !allowed[0] {
		if action != userAdminRead {
			g.noteUserAdmin(r.Context(), refusedUserChange(id, target, action, "right_missing"))
		}
		http.Error(w, "forbidden", http.StatusForbidden)
		return false
	}
	return true
}

// mayAssign asks for directory:role:assign on each of roles.
func (g *GatewayServer) mayAssign(w http.ResponseWriter, r *http.Request, id identity, target, action string, roles []string) bool {
	for some := range slices.Chunk(roles, rightsPerQuestion) {
		queries := make([]capabilityQueryJSON, len(some))
		for i, role := range some {
			if role == "" || len(role) > 64 {
				http.Error(w, "a role name is 1 to 64 characters", http.StatusBadRequest)
				return false
			}
			queries[i] = capabilityQueryJSON{Resource: roleAssignResource + role, Action: roleAssignAction}
		}
		allowed, err := g.askCapabilities(r.Context(), id.Roles, queries)
		if err != nil {
			http.Error(w, "authorization unavailable", http.StatusServiceUnavailable)
			return false
		}
		if slices.Contains(allowed, false) {
			g.refuseUserChange(w, r, id, target, action, "role_not_assignable")
			return false
		}
	}
	return true
}

func (g *GatewayServer) refuseUserChange(w http.ResponseWriter, r *http.Request, id identity, target, action, reason string) {
	g.noteUserAdmin(r.Context(), refusedUserChange(id, target, action, reason))
	http.Error(w, reason, http.StatusForbidden)
}

func refusedUserChange(id identity, target, action, reason string) gatewayAuditEventRequest {
	return gatewayAuditEventRequest{ActorID: id.UserID, Action: userAdminRefused, ResourceType: "account", ResourceID: target,
		Details: map[string]string{"action": action, "reason": reason}}
}

// noteUserAdmin writes a read or a refusal, at best: to cut an access, an administrator must read the
// account first, and the audit down must not prevent it (ADR-0229 §10).
func (g *GatewayServer) noteUserAdmin(ctx context.Context, e gatewayAuditEventRequest) {
	if err := g.emitAuditEvent(ctx, e); err != nil {
		log.Printf("api-gateway: %s could not be written to the audit: %v", e.Action, err)
	}
}

func (g *GatewayServer) userAccount(w http.ResponseWriter, r *http.Request, target, query string) (UserAccountJSON, bool) {
	var in userAccountUpstream
	if !g.askAccounts(w, r, http.MethodGet, "/"+target+query, nil, &in) {
		return UserAccountJSON{}, false
	}
	account, ok := userAccountOf(in)
	if !ok || account.ID != target {
		usersUnavailable(w)
		return UserAccountJSON{}, false
	}
	return account, true
}

func (g *GatewayServer) askAccounts(w http.ResponseWriter, r *http.Request, method, path string, body, into any) bool {
	return g.askAuthentication(w, r, method, "/accounts"+path, body, into)
}

// askAuthentication calls an internal route of the Authentication Service and reads its answer
// strictly into into; it has answered the client otherwise.
func (g *GatewayServer) askAuthentication(w http.ResponseWriter, r *http.Request, method, path string, body, into any) bool {
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	// A change under way is finished even if the client goes away: it may be in the audit already.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), userAdminTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, g.authenticationURL+"/auth/v1/internal"+path, bytes.NewReader(raw))
	if err != nil {
		usersUnavailable(w)
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.doInternalRequest(req)
	if err != nil {
		usersUnavailable(w)
		return false
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxUserAdminAnswer+1))
	if err != nil || len(data) > maxUserAdminAnswer {
		usersUnavailable(w)
		return false
	}
	word := strings.TrimSpace(string(data))
	switch {
	case resp.StatusCode == http.StatusOK && resp.Header.Get("Cache-Control") == "no-store":
		if decodeStrict(data, into) {
			return true
		}
	case resp.StatusCode == http.StatusPreconditionRequired:
		var c accountChallengeUpstream
		if decodeStrict(data, &c) && c.Challenge != "" && c.ExpiresIn > 0 && len(c.Factors) > 0 {
			writeUserAdminJSON(w, http.StatusPreconditionRequired, userChallengeJSON{Challenge: c.Challenge, ExpiresIn: c.ExpiresIn, Factors: c.Factors, WebAuthn: c.WebAuthn})
			return false
		}
	case resp.StatusCode == http.StatusTooManyRequests: // the actor's proofs are locked (ADR-0181)
		if n, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && n > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(n))
			http.Error(w, "second_factor_locked", http.StatusTooManyRequests)
			return false
		}
	case userAdminWords[word] == resp.StatusCode:
		http.Error(w, word, resp.StatusCode)
		return false
	case resp.StatusCode == http.StatusBadRequest && len(word) <= 256: // names the rule, never a value
		http.Error(w, word, http.StatusBadRequest)
		return false
	}
	log.Printf("api-gateway: the Authentication Service did not answer for an account: status %d", resp.StatusCode)
	usersUnavailable(w)
	return false
}

func decodeStrict(data []byte, into any) bool {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec.Decode(into) == nil && dec.Decode(new(any)) == io.EOF
}

// readUserAdminBody refuses a field it does not know: who acts, and with which roles, is the token's.
func readUserAdminBody(w http.ResponseWriter, r *http.Request, into any) bool {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxUserAdminBody))
	if err != nil || !decodeStrict(data, into) {
		http.Error(w, "the body cannot be read, or has a field that is not of this route", http.StatusBadRequest)
		return false
	}
	return true
}

func usersUnavailable(w http.ResponseWriter) {
	http.Error(w, "users unavailable", http.StatusServiceUnavailable)
}

func writeUserAdminJSON(w http.ResponseWriter, status int, out any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(out)
}
