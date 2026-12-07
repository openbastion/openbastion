package interfaces

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
)

// -- POST /auth/v1/discover (ADR-0180) ----

type discoverRequest struct {
	Identifier string `json:"identifier"`
	// Application the login is for (ADR-0169); empty, the Admin UI. A provider that has no return
	// URL for it is not proposed.
	Application string `json:"application"`
}

// discoverResponse: Provider is present with "oidc" only, even empty (the provider of the
// OIDC_* variables has the ID "", as GET /auth/v1/oidc says).
type discoverResponse struct {
	Method   string  `json:"method"`
	Provider *string `json:"provider,omitempty"`
}

// handleDiscover says where an identifier should log in. Nothing is logged, not even a refusal:
// the identifier may be a password typed in the wrong field (ADR-0180 §6).
func (s *HTTPServer) handleDiscover(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req discoverRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&req); err != nil {
		http.Error(w, "the body is not a discovery", http.StatusBadRequest)
		return
	}
	d, err := s.svc.Discover(req.Identifier, applicationOf(req.Application))
	switch {
	case errors.Is(err, application.ErrIdentifierTooLong), errors.Is(err, application.ErrUnknownApplication):
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	case err != nil:
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	out := discoverResponse{Method: d.Method}
	if d.Method == application.MethodOIDC {
		out.Provider = &d.Provider
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(out)
}
