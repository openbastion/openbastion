package interfaces

// The lock of a login identifier (ADR-0181): how a refusal is said, and the administrator's unlock.

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
)

// lockedResponse is the body of a 429 for a locked identifier: the form of the Gateway's budget
// per address (ADR-0014), so that the client shows one countdown for both (ADR-0181 §4, §8).
type lockedResponse struct {
	Error      string `json:"error"`
	RetryAfter int    `json:"retryAfter"`
}

// writeLockout answers a locked identifier (429, Retry-After) and a count that cannot be read or
// written (503); false for any other error. The answer is the same whether an account holds the
// identifier or not.
func writeLockout(w http.ResponseWriter, err error) bool {
	var locked *application.LockedError
	switch {
	case errors.As(err, &locked):
		seconds := locked.RetryAfterSeconds()
		w.Header().Set("Retry-After", strconv.Itoa(seconds))
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusTooManyRequests)
		_ = json.NewEncoder(w).Encode(lockedResponse{Error: "locked", RetryAfter: seconds})
		return true
	case errors.Is(err, application.ErrLockoutUnavailable):
		log.Printf("authentication: login refused: %v", err)
		http.Error(w, "the login cannot be checked now", http.StatusServiceUnavailable)
		return true
	}
	return false
}

type unlockRequest struct {
	Source    string `json:"source"`
	LoginName string `json:"loginName"`
}

type unlockResponse struct {
	Cleared bool `json:"cleared"`
}

// handleUnlock is POST /auth/v1/lockout/clear, for openbastion-cli alone (callers.go).
func (s *HTTPServer) handleUnlock(w http.ResponseWriter, r *http.Request) {
	var req unlockRequest
	if !decodePost(w, r, &req) {
		return
	}
	cleared, err := s.svc.Unlock(r.Context(), caller(r), req.Source, req.LoginName)
	switch {
	case err == nil:
	case errors.Is(err, application.ErrLockoutOff):
		http.Error(w, "the login lockout is off", http.StatusNotFound)
		return
	case errors.Is(err, application.ErrUnknownSource):
		http.Error(w, "no such identity source, or no login name", http.StatusBadRequest)
		return
	case errors.Is(err, application.ErrAuditUnavailable):
		log.Printf("authentication: unlock not done: %v", err)
		http.Error(w, "the unlock cannot be recorded now", http.StatusServiceUnavailable)
		return
	default:
		log.Printf("authentication: unlock failed: %v", err)
		http.Error(w, "the lockout cannot be changed now", http.StatusServiceUnavailable)
		return
	}
	log.Printf("authentication: the login lockout of a %s identifier was cleared by an administrator (cleared=%t)", req.Source, cleared)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(unlockResponse{Cleared: cleared})
}
