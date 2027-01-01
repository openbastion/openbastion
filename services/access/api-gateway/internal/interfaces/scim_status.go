package interfaces

// Where the SCIM of each identity provider stands (ADR-0244 c), for who may read the users. It names
// no person.

import (
	"net/http"
	"slices"
	"time"
)

type scimStatusUpstream struct {
	Providers []scimProviderUpstream `json:"providers"`
}

type scimProviderUpstream struct {
	ID                 string     `json:"id"`
	Label              string     `json:"label"`
	Source             string     `json:"source"`
	RequireProvisioned bool       `json:"require_provisioned"`
	LastRequestAt      *time.Time `json:"last_request_at"`
	ActivePersons      int        `json:"active_persons"`
	InactivePersons    int        `json:"inactive_persons"`
	Groups             int        `json:"groups"`
	SecretExpiresAt    *time.Time `json:"secret_expires_at"`
	HeldSince          *time.Time `json:"held_since"`
	ConfirmedUntil     *time.Time `json:"confirmed_until"`
	SilentReason       string     `json:"silent_reason"`
	SilentSince        *time.Time `json:"silent_since"`
}

// SCIMStatusJSON is the body of GET /directory/scim.
type SCIMStatusJSON struct {
	Providers []SCIMProviderJSON `json:"providers"`
}

// SCIMProviderJSON is a provider that declares SCIM.
type SCIMProviderJSON struct {
	ID                 string     `json:"id"`
	Label              string     `json:"label"`
	Source             string     `json:"source"`
	RequireProvisioned bool       `json:"requireProvisioned"`
	LastRequestAt      *time.Time `json:"lastRequestAt,omitempty"`
	ActivePersons      int        `json:"activePersons"`
	InactivePersons    int        `json:"inactivePersons"`
	Groups             int        `json:"groups"`
	SecretExpiresAt    *time.Time `json:"secretExpiresAt,omitempty"`
	HeldSince          *time.Time `json:"heldSince,omitempty"`
	ConfirmedUntil     *time.Time `json:"confirmedUntil,omitempty"`
	SilentReason       string     `json:"silentReason,omitempty"`
	SilentSince        *time.Time `json:"silentSince,omitempty"`
}

func (g *GatewayServer) handleSCIMStatus(w http.ResponseWriter, r *http.Request, id identity) {
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.RawQuery != "" {
		http.Error(w, "unsupported query parameter", http.StatusBadRequest)
		return
	}
	if !g.mayAdministerUsers(w, r, id, "", userAdminRead) {
		return
	}
	var in scimStatusUpstream
	if !g.askAuthentication(w, r, http.MethodGet, "/scim-status?silence=true", nil, &in) {
		return
	}
	out := SCIMStatusJSON{Providers: make([]SCIMProviderJSON, 0, len(in.Providers))}
	for _, p := range in.Providers {
		if p.ID == "" || !slices.Contains([]string{"oidc", "saml"}, p.Source) || min(p.ActivePersons, p.InactivePersons, p.Groups) < 0 ||
			!slices.Contains([]string{"", "no_request", "secret_refused", "no_secret"}, p.SilentReason) {
			usersUnavailable(w)
			return
		}
		out.Providers = append(out.Providers, SCIMProviderJSON(p))
	}
	writeUserAdminJSON(w, http.StatusOK, out)
}

// accountSCIMUpstream is what the provider of an account announces of its holder.
type accountSCIMUpstream struct {
	State     string     `json:"state"`
	ChangedAt *time.Time `json:"changed_at"`
}

// AccountSCIMJSON is the same, for the client.
type AccountSCIMJSON struct {
	State     string     `json:"state"`
	ChangedAt *time.Time `json:"changedAt,omitempty"`
}

func (a *accountSCIMUpstream) valid() bool {
	return a == nil || slices.Contains([]string{"active", "inactive", "removed", "not_announced"}, a.State)
}

func (a *accountSCIMUpstream) json() *AccountSCIMJSON {
	if a == nil {
		return nil
	}
	return &AccountSCIMJSON{State: a.State, ChangedAt: a.ChangedAt}
}
