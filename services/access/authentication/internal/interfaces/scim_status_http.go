package interfaces

// What an administrator sees of SCIM (ADR-0244 c), for the API Gateway alone.

import (
	"net/http"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

type scimStatusResponse struct {
	Providers []scimProviderResponse `json:"providers"`
}

type scimProviderResponse struct {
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
	SilentReason       string     `json:"silent_reason,omitempty"`
	SilentSince        *time.Time `json:"silent_since,omitempty"`
}

// accountSCIM is what the provider of an account announces of its holder.
type accountSCIM struct {
	State     string     `json:"state"`
	ChangedAt *time.Time `json:"changed_at"`
}

// GET /auth/v1/internal/scim-status: no person is named. Its silence is said when the request asks for
// it: a Gateway of before ADR-0252 would refuse a field it does not know.
func (s *HTTPServer) handleSCIMStatus(w http.ResponseWriter, r *http.Request) {
	found, err := s.svc.SCIMStatus(r.Context())
	if err != nil {
		accountError(w, "read the SCIM of", err)
		return
	}
	out := scimStatusResponse{Providers: make([]scimProviderResponse, 0, len(found))}
	silence := r.URL.Query().Get("silence") == "true"
	for _, p := range found {
		if !silence {
			p.SilentReason, p.SilentSince = "", nil
		}
		out.Providers = append(out.Providers, scimProviderResponse{ID: p.ID, Label: p.Label, Source: p.Source, RequireProvisioned: p.RequireProvisioned,
			LastRequestAt: p.LastRequestAt, ActivePersons: p.Active, InactivePersons: p.Inactive, Groups: p.Groups,
			SecretExpiresAt: p.SecretExpiresAt, HeldSince: p.HeldSince, ConfirmedUntil: p.ConfirmedUntil,
			SilentReason: p.SilentReason, SilentSince: p.SilentSince})
	}
	writeUserAdmin(w, out)
}

// withSCIM adds to body what the provider of a announces, when the request asks for it: a Gateway of
// before ADR-0244 (c) would refuse a field it does not know.
func (s *HTTPServer) withSCIM(r *http.Request, a domain.Account, body *accountResponse) error {
	if r.URL.Query().Get("scim") != "true" {
		return nil
	}
	found, err := s.svc.AnnouncedAccount(r.Context(), a)
	if found != nil {
		body.SCIM = &accountSCIM{State: found.State, ChangedAt: found.ChangedAt}
	}
	return err
}
