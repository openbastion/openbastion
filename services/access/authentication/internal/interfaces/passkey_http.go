package interfaces

// The passkey login (ADR-0176): two steps, forwarded by the Gateway within its login budget per
// address. Every refusal is the same 401: it says nothing of which accounts or keys exist.

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

type passkeyStartResponse struct {
	Challenge string          `json:"challenge"`
	ExpiresIn int             `json:"expiresIn"`
	WebAuthn  json.RawMessage `json:"webauthn"` // the options of navigator.credentials.get
}

// handlePasskeyInfo says whether a passkey signs in, so that the login page offers it only then
// (GET /auth/passkey through the Gateway). Nothing else: no relying party, no origin.
func (s *HTTPServer) handlePasskeyInfo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Enabled bool `json:"enabled"`
	}{s.svc.PasskeyLoginEnabled()})
}

func (s *HTTPServer) handlePasskeyStart(w http.ResponseWriter, r *http.Request) {
	var req struct{}
	if !decodePasskey(w, r, &req) {
		return
	}
	start, err := s.svc.StartPasskeyLogin(r.Context())
	if err != nil {
		passkeyError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(passkeyStartResponse{Challenge: start.Challenge, ExpiresIn: int(start.ExpiresIn.Seconds()), WebAuthn: start.WebAuthn})
}

func (s *HTTPServer) handlePasskeyVerify(w http.ResponseWriter, r *http.Request) {
	var req webauthnRequest
	if !decodePasskey(w, r, &req) {
		return
	}
	token, ttl, err := s.svc.VerifyPasskeyLogin(r.Context(), req.Challenge, req.Credential)
	if err != nil {
		passkeyError(w, err)
		return
	}
	writeToken(w, token, ttl)
}

// decodePasskey reads exactly the fields of the step: no account, no role, nothing else rides along
// — the Gateway rebuilds the body already; this holds without it.
func decodePasskey(w http.ResponseWriter, r *http.Request, into any) bool {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return false
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil || dec.More() {
		http.Error(w, "the body cannot be read", http.StatusBadRequest)
		return false
	}
	return true
}

// passkeyError says as little as is useful; no challenge, assertion or credential identifier is
// ever logged (ADR-0176 §8).
func passkeyError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, application.ErrPasskeyOff):
		http.Error(w, "passkey login is not configured", http.StatusNotFound)
	case errors.Is(err, application.ErrPasskeyRejected):
		http.Error(w, "the passkey was refused", http.StatusUnauthorized)
	case errors.Is(err, domain.ErrPasskeyChallengesFull):
		w.Header().Set("Retry-After", "60")
		http.Error(w, "too many passkey logins are under way", http.StatusServiceUnavailable)
	case errors.Is(err, application.ErrAuditUnavailable):
		log.Printf("authentication: a passkey login could not be written to the audit: no token")
		http.Error(w, "the login cannot be completed now", http.StatusServiceUnavailable)
	default:
		log.Printf("authentication: a passkey login could not be checked: %v", err)
		http.Error(w, "the passkey cannot be checked now", http.StatusServiceUnavailable)
	}
}
