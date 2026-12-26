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

// ProofHTTPClient asks the Authentication Service for the second factor of a withdrawal (ADR-0231 §7) or
// of a creation (ADR-0232 §4), under this service's certificate.
type ProofHTTPClient struct {
	BaseURL string
	Client  *http.Client
}

type policyProofRequest struct {
	ActorUserID string         `json:"actor_user_id"`
	PolicyID    string         `json:"policy_id,omitempty"`
	Reason      string         `json:"reason,omitempty"`
	Creates     *createdPolicy `json:"creates,omitempty"`
	// CreatesConditional is Creates for a policy with conditions. An Authentication Service that does not
	// know the field answers 400; it would ignore conditions in Creates, and prove less than is created.
	CreatesConditional *createdPolicy  `json:"creates_conditional,omitempty"`
	Proof              json.RawMessage `json:"proof,omitempty"`
}

type createdPolicy struct {
	Name            string `json:"name"`
	Role            string `json:"role"`
	ResourcePattern string `json:"resource_pattern"`
	ActionPattern   string `json:"action_pattern"`
	Effect          string `json:"effect"`
	Conditions      string `json:"conditions,omitempty"` // canonical (ADR-0236)
}

type policyProofChallenge struct {
	Challenge string          `json:"challenge"`
	ExpiresIn int             `json:"expires_in"`
	Factors   []string        `json:"factors"`
	WebAuthn  json.RawMessage `json:"webauthn"`
}

var proofRefusals = []string{"second_factor_unavailable", "second_factor_not_enrolled", "second_factor_refused"}

// Prove is application.ProofVerifier.Prove.
func (c *ProofHTTPClient) Prove(ctx context.Context, w domain.Withdrawal, proof []byte) error {
	return c.ask(ctx, policyProofRequest{ActorUserID: w.By, PolicyID: w.PolicyID, Reason: w.Reason, Proof: proof})
}

// ProveCreation is application.ProofVerifier.ProveCreation. An Authentication Service of before
// ADR-0232 answers 400: nothing is created.
func (c *ProofHTTPClient) ProveCreation(ctx context.Context, actorID string, p domain.Policy, proof []byte) error {
	created := &createdPolicy{Name: p.Name, Role: p.Role, ResourcePattern: p.ResourcePattern, ActionPattern: p.ActionPattern,
		Effect: string(p.Effect), Conditions: p.Conditions.Canonical()}
	asked := policyProofRequest{ActorUserID: actorID, Proof: proof}
	if p.Conditions == nil {
		asked.Creates = created
	} else {
		asked.CreatesConditional = created
	}
	return c.ask(ctx, asked)
}

// ask: only a 204 is a proof.
func (c *ProofHTTPClient) ask(ctx context.Context, asked policyProofRequest) error {
	ctx, cancel := context.WithTimeout(ctx, proofTimeout)
	defer cancel()
	body, err := json.Marshal(asked)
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
		var c policyProofChallenge
		if json.Unmarshal(data, &c) == nil && c.Challenge != "" && c.ExpiresIn > 0 && len(c.Factors) > 0 {
			return &application.ProofRequiredError{Challenge: c.Challenge, ExpiresIn: c.ExpiresIn, Factors: c.Factors, WebAuthn: c.WebAuthn}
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
