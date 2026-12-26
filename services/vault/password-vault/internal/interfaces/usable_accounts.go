package interfaces

import (
	"errors"
	"log"
	"net/http"

	"github.com/openbastion/openbastion/pkg/accesscontext"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
)

// usableAccountJSON is all an operator's catalogue says of an account (ADR-0161): built from
// domain.AccountSummary, which holds nothing else.
type usableAccountJSON struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Protocol         string   `json:"protocol"`
	ApprovalRequired bool     `json:"approvalRequired"`
	Unmet            []string `json:"unmet,omitempty"` // the kinds of conditions not met now (ADR-0236)
}

type usableAccountsResponse struct {
	Accounts  []usableAccountJSON `json:"accounts"`
	Truncated bool                `json:"truncated"`
}

// handleUsableAccounts serves GET /vault/v1/usable-accounts?actorRoles=… (ADR-0161): the active
// accounts on which those roles may create a session. The roles are the Gateway's, from the token
// it verified; nothing else is accepted. No partial list: a decision missing is a 503.
func (s *HTTPServer) handleUsableAccounts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	if len(q) > 1 || (len(q) == 1 && len(q["actorRoles"]) != 1) {
		http.Error(w, "only actorRoles is accepted", http.StatusBadRequest)
		return
	}
	var known *accesscontext.Facts
	if r.Header.Get(accesscontext.Header) != "" {
		facts := accesscontext.Read(r.Header)
		known = &facts
	}
	accounts, truncated, err := s.svc.UsableAccounts(r.Context(), known, splitCommaList(q.Get("actorRoles")))
	switch {
	case errors.Is(err, application.ErrTooManyAccounts):
		http.Error(w, "too_many_accounts", http.StatusUnprocessableEntity)
		return
	case err != nil:
		log.Printf("password-vault: usable accounts: %v", err)
		http.Error(w, "the usable accounts could not be decided", http.StatusServiceUnavailable)
		return
	}
	out := usableAccountsResponse{Accounts: make([]usableAccountJSON, 0, len(accounts)), Truncated: truncated}
	for _, a := range accounts {
		out.Accounts = append(out.Accounts, usableAccountJSON{ID: a.ID, Name: a.Name, Protocol: a.Protocol, ApprovalRequired: a.ApprovalRequired, Unmet: a.Unmet})
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, out)
}
