package interfaces

import (
	"encoding/json"
	"errors"
	"log"
	"math"
	"net/http"
	"strconv"

	"github.com/openbastion/openbastion/services/access/authorization/internal/application"
	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
)

// POST /authz/v1/policies/{policy_id}/withdraw (ADR-0231), for the Gateway alone, whose
// POST /policies/{policyId}/withdraw relays the answer: a refusal the client may act on is one word.

type withdrawRequest struct {
	actorJSON
	Reason string          `json:"reason"`
	Proof  json.RawMessage `json:"proof"` // the Authentication Service's to read
}

type proofChallengeJSON struct {
	Challenge string          `json:"challenge"`
	ExpiresIn int             `json:"expiresIn"`
	Factors   []string        `json:"factors"`
	WebAuthn  json.RawMessage `json:"webauthn,omitempty"`
}

// given is the proof of a request, nil when there is none.
func given(proof json.RawMessage) []byte {
	if string(proof) == "null" {
		return nil
	}
	return proof
}

// writeProofError answers for the second factor, if err is about it: what is asked for, or a refusal.
func writeProofError(w http.ResponseWriter, err error) bool {
	var asked *application.ProofRequiredError
	var refused *application.ProofRefusedError
	var locked *application.ProofLockedError
	switch {
	case errors.As(err, &asked):
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusPreconditionRequired)
		_ = json.NewEncoder(w).Encode(proofChallengeJSON{Challenge: asked.Challenge, ExpiresIn: asked.ExpiresIn, Factors: asked.Factors, WebAuthn: asked.WebAuthn})
	case errors.As(err, &refused):
		http.Error(w, refused.Word, http.StatusForbidden)
	case errors.As(err, &locked):
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(locked.RetryAfter.Seconds()))))
		http.Error(w, "second_factor_locked", http.StatusTooManyRequests)
	default:
		return false
	}
	return true
}

func (s *HTTPServer) handleWithdraw(w http.ResponseWriter, r *http.Request) {
	var req withdrawRequest
	if !readReading(w, r, &req) {
		return
	}
	p, err := s.svc.WithdrawPolicy(r.Context(), req.actor(), r.PathValue("policy_id"), req.Reason, given(req.Proof))
	switch {
	case err == nil:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(policyOf(p))
	case writeProofError(w, err):
	case errors.Is(err, application.ErrInvalidReason):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, application.ErrAccessDenied):
		http.Error(w, "forbidden", http.StatusForbidden)
	case errors.Is(err, domain.ErrNoSuchPolicy):
		http.Error(w, "no_such_policy", http.StatusNotFound)
	case errors.Is(err, application.ErrWithdrawalLocksOut):
		http.Error(w, "locks_author_out", http.StatusConflict)
	default:
		log.Printf("authorization: withdrawing a policy failed: %v", err)
		http.Error(w, "the policy was not withdrawn: a dependency is unavailable, try again shortly", http.StatusServiceUnavailable)
	}
}
