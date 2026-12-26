package interfaces

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// maxUsableAccountsBytes bounds what the Gateway relays: at most 500 accounts of four short
	// fields (ADR-0161).
	maxUsableAccountsBytes = 1 << 20
	usableAccountsTimeout  = 30 * time.Second
)

// usableAccountsBody is what the Gateway checks of the Vault's answer before relaying it: the
// fields of the catalogue, and nothing else (ADR-0161 § 1). An answer with another field — a
// target, a username — is not relayed.
type usableAccountsBody struct {
	Accounts []struct {
		ID               string `json:"id"`
		Name             string `json:"name"`
		Protocol         string `json:"protocol"`
		ApprovalRequired bool   `json:"approvalRequired"`
		// Unmet: the kinds of conditions that close the account for now (ADR-0236 §14); absent, it is open.
		Unmet []string `json:"unmet,omitempty"`
	} `json:"accounts"`
	Truncated bool `json:"truncated"`
}

// handleMeAccounts serves GET /me/accounts (ADR-0161): the accounts the caller may open a session
// on. The roles are the verified token's; the client sends nothing. The Vault filters its accounts
// with the Authorization Service's own session:create decision.
func (g *GatewayServer) handleMeAccounts(w http.ResponseWriter, r *http.Request, id identity) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "this route takes no parameter: the caller is the token's", http.StatusBadRequest)
		return
	}
	if g.vaultURL == "" {
		http.Error(w, "accounts unavailable", http.StatusServiceUnavailable)
		return
	}
	q := url.Values{"actorRoles": {strings.Join(id.Roles, ",")}}
	ctx, cancel := context.WithTimeout(r.Context(), usableAccountsTimeout)
	defer cancel()
	upstream, err := http.NewRequestWithContext(ctx, http.MethodGet, g.vaultURL+"/vault/v1/usable-accounts?"+q.Encode(), nil)
	if err != nil {
		http.Error(w, "accounts unavailable", http.StatusServiceUnavailable)
		return
	}
	id.Access.Write(upstream.Header)
	resp, err := g.httpClient.Do(upstream)
	if err != nil {
		http.Error(w, "accounts unavailable", http.StatusServiceUnavailable)
		return
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnprocessableEntity:
		http.Error(w, "too_many_accounts", http.StatusUnprocessableEntity)
		return
	default:
		// The Vault's words are not relayed: they may name a dependency.
		http.Error(w, "accounts unavailable", http.StatusServiceUnavailable)
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxUsableAccountsBytes+1))
	if err != nil || len(data) > maxUsableAccountsBytes {
		http.Error(w, "accounts unavailable", http.StatusServiceUnavailable)
		return
	}
	var body usableAccountsBody
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || body.Accounts == nil {
		http.Error(w, "accounts unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}
