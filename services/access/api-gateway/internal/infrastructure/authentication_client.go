package infrastructure

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/openbastion/openbastion/services/access/api-gateway/internal/application"
)

// AuthenticationHTTPClient implements application.TokenVerifier by
// calling the Authentication Service's /auth/v1/verify.
type AuthenticationHTTPClient struct {
	BaseURL string

	// Client is the HTTP client to use; nil means http.DefaultClient. Under
	// INTERNAL_TLS it is the mutual-TLS client pinned to this peer (ADR-0010).
	Client *http.Client
}

func (c *AuthenticationHTTPClient) VerifyToken(ctx context.Context, token string) (userID, username string, roles []string, secondFactor bool, err error) {
	body, _ := json.Marshal(map[string]string{"token": token})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/auth/v1/verify", bytes.NewReader(body))
	if err != nil {
		return "", "", nil, false, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return "", "", nil, false, fmt.Errorf("%w: %v", application.ErrVerifierUnavailable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized { // the only refusal of a token (ADR-0229 §2)
		return "", "", nil, false, errors.New("the token was refused")
	}
	if resp.StatusCode != http.StatusOK {
		return "", "", nil, false, fmt.Errorf("%w: status %d", application.ErrVerifierUnavailable, resp.StatusCode)
	}
	var out struct {
		UserID   string   `json:"userId"`
		Username string   `json:"username"`
		Roles    []string `json:"roles"`
		// Whether a second factor was given at this login (ADR-0236 §6); absent, it was not.
		SecondFactor bool `json:"secondFactor"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", "", nil, false, fmt.Errorf("%w: %v", application.ErrVerifierUnavailable, err)
	}
	return out.UserID, out.Username, out.Roles, out.SecondFactor, nil
}
