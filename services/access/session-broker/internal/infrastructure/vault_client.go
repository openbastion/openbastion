package infrastructure

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// VaultAuthorizationHTTPClient calls ONLY the password-vault's
// /vault/v1/authorize-scope endpoint. It has no method calling
// /vault/v1/fetch-credential — see application.VaultAuthorizer.
type VaultAuthorizationHTTPClient struct {
	BaseURL string

	// Client is the HTTP client to use; nil means http.DefaultClient. Under
	// INTERNAL_TLS it is the mutual-TLS client pinned to this peer (ADR-0010).
	Client *http.Client
}

type authorizeScopeRequestBody struct {
	SessionID           string `json:"session_id"`
	PrivilegedAccountID string `json:"privileged_account_id"`
	ProxyServiceID      string `json:"proxy_service_id"`
	TTLSeconds          int    `json:"ttl_seconds"`
	// Of an account that makes one for each session (ADR-0240).
	OperatorID    string     `json:"operator_id,omitempty"`
	SessionEndsAt *time.Time `json:"session_ends_at,omitempty"`
	// Site the session goes through (ADR-0250).
	Site string `json:"site,omitempty"`
}

type authorizeScopeResponseBody struct {
	ScopeToken string    `json:"scope_token"`
	ExpiresAt  time.Time `json:"expires_at"`
}

func (c *VaultAuthorizationHTTPClient) AuthorizeScope(ctx context.Context, in application.ScopeRequest) (string, time.Time, error) {
	asked := authorizeScopeRequestBody{SessionID: in.SessionID, PrivilegedAccountID: in.AccountID, ProxyServiceID: in.ProxyServiceID, TTLSeconds: int(in.TTL.Seconds()), OperatorID: in.OperatorID, Site: in.Site}
	if !in.SessionEndsAt.IsZero() {
		asked.SessionEndsAt = &in.SessionEndsAt
	}
	body, _ := json.Marshal(asked)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/vault/v1/authorize-scope", bytes.NewReader(body))
	if err != nil {
		return "", time.Time{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return "", time.Time{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// The Vault says why by a stable code (ADR-0042); its text is not read, and never
		// reaches a client.
		var refusal struct {
			Code string `json:"code"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&refusal)
		if resp.StatusCode == http.StatusConflict && refusal.Code == "no_pinned_host_key" {
			return "", time.Time{}, domain.ErrAccountNotPinned
		}
		if resp.StatusCode == http.StatusConflict && refusal.Code == "no_pinned_tls_pin" {
			return "", time.Time{}, domain.ErrAccountTLSNotPinned
		}
		if resp.StatusCode == http.StatusConflict && refusal.Code == "creator_never_given" {
			return "", time.Time{}, domain.ErrAccountCreator
		}
		if resp.StatusCode == http.StatusConflict && refusal.Code == "session_ended" {
			return "", time.Time{}, fmt.Errorf("%w: the session is over", domain.ErrConflict)
		}
		return "", time.Time{}, fmt.Errorf("authorize-scope: status %d (%s)", resp.StatusCode, refusal.Code)
	}
	var out authorizeScopeResponseBody
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", time.Time{}, err
	}
	return out.ScopeToken, out.ExpiresAt, nil
}

// RotateAfterUse tells the Vault that a session on accountID ended (ADR-0037): it rotates the
// secret if the account's policy is post_use.
func (c *VaultAuthorizationHTTPClient) RotateAfterUse(ctx context.Context, accountID, sessionID string, endedAt time.Time) error {
	body, _ := json.Marshal(map[string]any{"accountId": accountID, "sessionId": sessionID, "endedAt": endedAt.UTC()})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/vault/v1/rotate-after-use", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return nil // the Vault has it: recorded there, rotated or to be (ADR-0044)
	case http.StatusNotFound:
		return nil // an account the Vault does not have owes nothing
	default:
		return fmt.Errorf("rotate-after-use: status %d", resp.StatusCode)
	}
}
