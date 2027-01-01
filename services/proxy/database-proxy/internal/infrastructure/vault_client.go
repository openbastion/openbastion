// Package infrastructure holds the Database Proxy's clients of the other services.
package infrastructure

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/securemem"
)

// VaultClient obtains a credential for a one-use scope. It cannot authorise one.
type VaultClient struct {
	BaseURL string
	Client  *http.Client
}

const maxCredentialResponse = 1 << 20

type fetchCredentialRequestBody struct {
	ScopeToken     string `json:"scope_token"`
	CallingProxyID string `json:"calling_proxy_id"`
}

type fetchCredentialResponseBody struct {
	CredentialType       string `json:"credential_type"`
	CredentialMaterial   []byte `json:"credential_material"`
	TargetHost           string `json:"target_host"`
	Site                 string `json:"site"`
	TargetUser           string `json:"target_user"`
	ClientUser           string `json:"client_user"`
	TLSCertificateSHA256 string `json:"tls_certificate_sha256"`
	TargetDomain         string `json:"target_domain"`
	DatabaseName         string `json:"database_name"`
	DatabaseMode         string `json:"database_mode"`
}

func (c *VaultClient) FetchCredential(ctx context.Context, scopeToken, callingProxyID string) (proxycore.Fetched, error) {
	body, err := json.Marshal(fetchCredentialRequestBody{ScopeToken: scopeToken, CallingProxyID: callingProxyID})
	if err != nil {
		return proxycore.Fetched{}, err
	}
	defer securemem.Zero(body)
	resp, err := post(ctx, c.Client, c.BaseURL+"/vault/v1/fetch-credential", body)
	if err != nil {
		return proxycore.Fetched{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return proxycore.Fetched{}, refused(resp)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCredentialResponse+1))
	defer securemem.Zero(data)
	if err != nil {
		return proxycore.Fetched{}, err
	}
	if len(data) > maxCredentialResponse {
		return proxycore.Fetched{}, fmt.Errorf("fetch-credential: response exceeds limit")
	}
	var out fetchCredentialResponseBody
	if err := json.Unmarshal(data, &out); err != nil {
		securemem.Zero(out.CredentialMaterial)
		return proxycore.Fetched{}, fmt.Errorf("fetch-credential: unreadable response")
	}
	if len(out.CredentialMaterial) == 0 {
		return proxycore.Fetched{}, fmt.Errorf("fetch-credential: empty credential material")
	}
	return proxycore.Fetched{Type: out.CredentialType, Material: out.CredentialMaterial, TargetHost: out.TargetHost, Site: out.Site, TargetUser: out.TargetUser, ClientUser: out.ClientUser,
		TLSCertificateSHA256: out.TLSCertificateSHA256, TargetDomain: out.TargetDomain, TargetDatabase: out.DatabaseName, DatabaseMode: out.DatabaseMode}, nil
}

// The refusals of the Vault that a person can act upon (ADR-0240): the account of the session could not be
// made, or no more may be. Any other stays "unavailable".
var sessionAccountRefusals = []string{"session_account_failed", "session_accounts_pending", "session_accounts_limit"}

// refused reads the code of the Vault, never its text.
func refused(resp *http.Response) error {
	err := fmt.Errorf("fetch-credential: status %d", resp.StatusCode)
	if resp.StatusCode != http.StatusConflict {
		return err
	}
	var refusal struct {
		Code string `json:"code"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&refusal)
	switch {
	case slices.Contains(sessionAccountRefusals, refusal.Code):
		return &proxycore.ScreenFailure{Code: refusal.Code, Err: err}
	case refusal.Code == "session_ended":
		return fmt.Errorf("%w (%w)", proxycore.ErrSessionRevoked, err)
	}
	return err
}

func post(ctx context.Context, client *http.Client, url string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	if client == nil {
		client = http.DefaultClient
	}
	return client.Do(req)
}
