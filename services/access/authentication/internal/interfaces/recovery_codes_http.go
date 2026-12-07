package interfaces

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
)

// Recovery codes (ADR-0177): the login's route, and the holder's two for the Gateway alone
// (callers.go), the account always the verified token's sub that the Gateway puts in the path.
// Nothing here logs a code, a challenge or an HMAC (§9).

// recoveryError maps the codes' refusals; the others are mfaError's.
func recoveryError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, application.ErrRecoveryOff):
		http.Error(w, "recovery codes are not enabled", http.StatusNotFound)
	case errors.Is(err, application.ErrRecoveryNotOffered):
		http.Error(w, "recovery codes are not offered to this account", http.StatusConflict)
	case errors.Is(err, application.ErrUnknownAccount):
		http.Error(w, "the account is unknown or disabled", http.StatusUnauthorized)
	default:
		mfaError(w, err)
	}
}

// POST /auth/v1/mfa/recovery/verify {challenge, code}: the login's token.
func (s *HTTPServer) handleRecoveryVerify(w http.ResponseWriter, r *http.Request) {
	var req mfaCodeRequest
	if !decodePost(w, r, &req) {
		return
	}
	token, ttl, err := s.svc.VerifyRecoveryCode(r.Context(), req.Challenge, req.Code)
	if err != nil {
		recoveryError(w, err)
		return
	}
	writeToken(w, token, ttl)
}

// recoveryProofResponse is the challenge of POST /auth/v1/internal/users/{user_id}/recovery-codes/start.
type recoveryProofResponse struct {
	Challenge string          `json:"challenge"`
	ExpiresIn int             `json:"expires_in"`
	Factors   []string        `json:"factors"`
	WebAuthn  json.RawMessage `json:"webauthn,omitempty"`
}

// recoveryGenerateRequest is POST /auth/v1/internal/users/{user_id}/recovery-codes: a TOTP code or
// an assertion, never both read — the assertion wins when present.
type recoveryGenerateRequest struct {
	Challenge  string          `json:"challenge"`
	Code       string          `json:"code"`
	Credential json.RawMessage `json:"credential"`
}

type recoveryCodesResponse struct {
	Codes []string `json:"codes"`
}

// internalUser is the path's account, and no query: false has answered.
func internalUser(w http.ResponseWriter, r *http.Request) (string, bool) {
	w.Header().Set("Cache-Control", "no-store")
	userID := r.PathValue("user_id")
	if !validInternalUserID(userID) {
		http.Error(w, "invalid user identifier", http.StatusBadRequest)
		return "", false
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "no query is accepted", http.StatusBadRequest)
		return "", false
	}
	return userID, true
}

func (s *HTTPServer) handleRecoveryStart(w http.ResponseWriter, r *http.Request) {
	userID, ok := internalUser(w, r)
	if !ok {
		return
	}
	p, err := s.svc.StartRecoveryCodes(r.Context(), userID)
	if err != nil {
		recoveryError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(recoveryProofResponse{Challenge: p.Challenge, ExpiresIn: int(p.ExpiresIn.Seconds()), Factors: p.Factors, WebAuthn: p.WebAuthn})
}

func (s *HTTPServer) handleRecoveryGenerate(w http.ResponseWriter, r *http.Request) {
	userID, ok := internalUser(w, r)
	if !ok {
		return
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 64<<10))
	dec.DisallowUnknownFields()
	var req recoveryGenerateRequest
	if err := dec.Decode(&req); err != nil || dec.More() || req.Challenge == "" {
		http.Error(w, "the body must be {\"challenge\", \"code\" or \"credential\"}", http.StatusBadRequest)
		return
	}
	var credential []byte
	if len(req.Credential) > 0 && string(req.Credential) != "null" {
		credential = req.Credential
	}
	codes, err := s.svc.GenerateRecoveryCodes(r.Context(), userID, req.Challenge, req.Code, credential)
	if err != nil {
		if !errors.Is(err, application.ErrMFARejected) {
			log.Printf("authentication: recovery codes not generated: %v", err)
		}
		recoveryError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(recoveryCodesResponse{Codes: codes})
}
