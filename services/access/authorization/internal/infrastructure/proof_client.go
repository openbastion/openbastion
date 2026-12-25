package infrastructure

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openbastion/openbastion/services/access/authorization/internal/application"
	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
)

const (
	proofTimeout   = 5 * time.Second
	maxProofAnswer = 64 << 10 // the options of a WebAuthn ceremony, and the rest
)

// ProofHTTPClient asks the Authentication Service for the second factor of a withdrawal, under this
// service's certificate (ADR-0231 §7).
type ProofHTTPClient struct {
	BaseURL string
	Client  *http.Client
}

type policyProofRequest struct {
	ActorUserID string          `json:"actor_user_id"`
	PolicyID    string          `json:"policy_id"`
	Reason      string          `json:"reason"`
	Proof       json.RawMessage `json:"proof,omitempty"`
}

type policyProofChallenge struct {
	Challenge string          `json:"challenge"`
	ExpiresIn int             `json:"expires_in"`
	Factors   []string        `json:"factors"`
	WebAuthn  json.RawMessage `json:"webauthn"`
}

var proofRefusals = []string{"second_factor_unavailable", "second_factor_not_enrolled", "second_factor_refused"}

// Prove is application.ProofVerifier: only a 204 is a proof.
func (c *ProofHTTPClient) Prove(ctx context.Context, w domain.Withdrawal, proof []byte) error {
	ctx, cancel := context.WithTimeout(ctx, proofTimeout)
	defer cancel()
	body, err := json.Marshal(policyProofRequest{ActorUserID: w.By, PolicyID: w.PolicyID, Reason: w.Reason, Proof: proof})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/auth/v1/internal/policy-proof", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxProofAnswer+1))
	if err != nil {
		return err
	}
	if len(data) > maxProofAnswer {
		return errors.New("policy-proof: the answer is too long")
	}
	switch resp.StatusCode {
	case http.StatusNoContent:
		return nil
	case http.StatusPreconditionRequired:
		var asked policyProofChallenge
		if json.Unmarshal(data, &asked) == nil && asked.Challenge != "" && asked.ExpiresIn > 0 && len(asked.Factors) > 0 {
			return &application.ProofRequiredError{Challenge: asked.Challenge, ExpiresIn: asked.ExpiresIn, Factors: asked.Factors, WebAuthn: asked.WebAuthn}
		}
	case http.StatusForbidden:
		if word := strings.TrimSpace(string(data)); slices.Contains(proofRefusals, word) {
			return &application.ProofRefusedError{Word: word}
		}
	case http.StatusTooManyRequests:
		if n, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && n > 0 {
			return &application.ProofLockedError{RetryAfter: time.Duration(n) * time.Second}
		}
	}
	return fmt.Errorf("policy-proof: status %d", resp.StatusCode)
}
