package infrastructure

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/sshtunnel"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// AccountLookupHTTPClient implements application.AccountLookup by calling
// password-vault's GET /vault/v1/accounts/{id} — metadata only, the
// response has no field that could carry a secret (docs/api/rest/openapi.yaml).
type AccountLookupHTTPClient struct {
	BaseURL string

	// Client is the HTTP client to use; nil means http.DefaultClient. Under
	// INTERNAL_TLS it is the mutual-TLS client pinned to this peer (ADR-0010).
	Client *http.Client
}

type shadowPolicyResponseBody struct {
	AccountID              string `json:"account_id"`
	Enabled                bool   `json:"enabled"`
	ConsentRequired        bool   `json:"consent_required"`
	DefaultDurationMinutes int    `json:"default_duration_minutes"`
	MaxDurationMinutes     int    `json:"max_duration_minutes"`
	TakeoverMaxMinutes     int    `json:"takeover_max_minutes"`
}

func (c *AccountLookupHTTPClient) GetAccount(ctx context.Context, accountID string) (targetHost, targetUser, site string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/vault/v1/accounts/"+accountID, nil)
	if err != nil {
		return "", "", "", err
	}
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return "", "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return "", "", "", domain.ErrAccountNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return "", "", "", fmt.Errorf("get-account: status %d", resp.StatusCode)
	}
	var out struct {
		TargetHost string `json:"targetHost"`
		Username   string `json:"username"`
		Site       string `json:"site"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", "", "", err
	}
	return out.TargetHost, out.Username, out.Site, nil
}

// GetDatabaseIdentity is application.AccountLookup.GetDatabaseIdentity. An account that makes
// one for each session answers its profile: its own name opens nothing. One without either name
// is an error: the person would be told to connect as nobody.
func (c *AccountLookupHTTPClient) GetDatabaseIdentity(ctx context.Context, accountID string) (role, database string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/vault/v1/accounts/"+url.PathEscape(accountID), nil)
	if err != nil {
		return "", "", err
	}
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("get-account: status %d", resp.StatusCode)
	}
	var out struct {
		Username         string `json:"username"`
		DatabaseName     string `json:"databaseName"`
		DatabaseIdentity string `json:"databaseIdentity"`
		DatabaseProfile  string `json:"databaseProfile"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&out); err != nil {
		return "", "", err
	}
	if out.DatabaseIdentity == "per_session" {
		out.Username = out.DatabaseProfile
	}
	if out.Username == "" || out.DatabaseName == "" {
		return "", "", fmt.Errorf("get-account: a database account without a role or a database")
	}
	return out.Username, out.DatabaseName, nil
}

// GetScreenProfile is application.AccountLookup.GetScreenProfile: the screen profile of the
// account, as the Vault holds it (ADR-0132); nil when the account has none. A profile that does
// not decode is an error, never "everything allowed".
func (c *AccountLookupHTTPClient) GetScreenProfile(ctx context.Context, accountID string) (*domain.ScreenProfile, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/vault/v1/accounts/"+url.PathEscape(accountID), nil)
	if err != nil {
		return nil, err
	}
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("get-account: status %d", resp.StatusCode)
	}
	var out struct {
		ScreenProfile *domain.ScreenProfile `json:"screenProfile"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&out); err != nil {
		return nil, err
	}
	return out.ScreenProfile, nil
}

// GetBrowserSFTPPolicy returns only the account's two browser-transfer grants (ADR-0202).
func (c *AccountLookupHTTPClient) GetBrowserSFTPPolicy(ctx context.Context, accountID string) (domain.BrowserSFTPPolicy, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/vault/v1/accounts/"+url.PathEscape(accountID), nil)
	if err != nil {
		return domain.BrowserSFTPPolicy{}, err
	}
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return domain.BrowserSFTPPolicy{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return domain.BrowserSFTPPolicy{}, fmt.Errorf("get-account: status %d", resp.StatusCode)
	}
	var out struct {
		BrowserSFTPPolicy domain.BrowserSFTPPolicy `json:"browserSftpPolicy"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&out); err != nil {
		return domain.BrowserSFTPPolicy{}, err
	}
	return out.BrowserSFTPPolicy, nil
}

// GetShadowPolicy reads the dedicated Broker-only Vault projection (ADR-0205). It is
// deliberately separate from account metadata and contains no credential material.
func (c *AccountLookupHTTPClient) GetShadowPolicy(ctx context.Context, accountID string) (domain.ShadowPolicy, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/vault/v1/shadow-policy/"+url.PathEscape(accountID), nil)
	if err != nil {
		return domain.ShadowPolicy{}, err
	}
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return domain.ShadowPolicy{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return domain.ShadowPolicy{}, fmt.Errorf("get-shadow-policy: status %d", resp.StatusCode)
	}
	var out shadowPolicyResponseBody
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&out); err != nil {
		return domain.ShadowPolicy{}, err
	}
	if out.AccountID != accountID || out.MaxDurationMinutes != domain.ShadowMaximumMinutes {
		return domain.ShadowPolicy{}, fmt.Errorf("get-shadow-policy: response binding or hard limit mismatch")
	}
	policy := domain.ShadowPolicy{Enabled: out.Enabled, ConsentRequired: out.ConsentRequired, DefaultDurationMinutes: out.DefaultDurationMinutes, TakeoverMaxMinutes: out.TakeoverMaxMinutes}
	if err := policy.Validate(); err != nil {
		return domain.ShadowPolicy{}, err
	}
	return policy, nil
}

// GetSSHTunnelPolicy returns the account's exact SSH local-forwarding allowlist (ADR-0204).
func (c *AccountLookupHTTPClient) GetSSHTunnelPolicy(ctx context.Context, accountID string) (sshtunnel.Policy, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/vault/v1/accounts/"+url.PathEscape(accountID), nil)
	if err != nil {
		return sshtunnel.Policy{}, err
	}
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return sshtunnel.Policy{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return sshtunnel.Policy{}, fmt.Errorf("get-account: status %d", resp.StatusCode)
	}
	var out struct {
		SSHTunnelPolicy sshtunnel.Policy `json:"sshTunnelPolicy"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&out); err != nil {
		return sshtunnel.Policy{}, err
	}
	return out.SSHTunnelPolicy.Normalized()
}

// GetCommandPolicy returns the command policy of an SSH account (ADR-0228). A Vault that does not
// give one, being of an earlier version, is an error: its silence is not "no policy".
func (c *AccountLookupHTTPClient) GetCommandPolicy(ctx context.Context, accountID string) (cmdpolicy.Policy, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/vault/v1/accounts/"+url.PathEscape(accountID), nil)
	if err != nil {
		return cmdpolicy.Policy{}, err
	}
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return cmdpolicy.Policy{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return cmdpolicy.Policy{}, fmt.Errorf("get-account: status %d", resp.StatusCode)
	}
	var out struct {
		CommandPolicy *cmdpolicy.Policy `json:"commandPolicy"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&out); err != nil {
		return cmdpolicy.Policy{}, err
	}
	if out.CommandPolicy == nil || out.CommandPolicy.Rules == nil || out.CommandPolicy.Otherwise == "" {
		return cmdpolicy.Policy{}, fmt.Errorf("get-account: the Vault does not give the command policy of the account")
	}
	return out.CommandPolicy.Normalized()
}

// CheckAccount is application.AccountLookup.CheckAccount: the same read of the account, its
// pinned host key looked at — never the key itself, only whether there is one — and whether
// it requires another person's approval (ADR-0067).
func (c *AccountLookupHTTPClient) CheckAccount(ctx context.Context, accountID string) (approvalRequired bool, accountProtocol string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/vault/v1/accounts/"+url.PathEscape(accountID), nil)
	if err != nil {
		return false, "", err
	}
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return false, "", err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return false, "", domain.ErrAccountNotFound
	default:
		return false, "", fmt.Errorf("get-account: status %d", resp.StatusCode)
	}
	var out struct {
		Protocol             string `json:"protocol"`
		HostKeyFingerprint   string `json:"hostKeyFingerprint"`
		TLSCertificateSHA256 string `json:"tlsCertificateSha256"`
		TargetDomain         string `json:"targetDomain"`
		ApprovalRequired     bool   `json:"approvalRequired"`
		SessionRefusal       string `json:"sessionRefusal"`
		Kubernetes           *struct {
			CertificateAuthority string `json:"certificateAuthority"`
			ServerName           string `json:"serverName"`
		} `json:"kubernetes"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&out); err != nil {
		return false, "", err
	}
	if out.SessionRefusal != "" {
		return false, "", domain.ErrAccountCreator // the only one there is
	}
	switch out.Protocol {
	case "ssh":
		if out.HostKeyFingerprint == "" {
			return false, "", domain.ErrAccountNotPinned
		}
	case "vnc", "rdp", "postgresql", "mysql", "redis", "mongodb", "sqlserver":
		if out.TLSCertificateSHA256 == "" || out.TargetDomain == "" {
			return false, "", domain.ErrAccountTLSNotPinned
		}
	case "kubernetes":
		if out.Kubernetes == nil || out.Kubernetes.CertificateAuthority == "" || out.Kubernetes.ServerName == "" {
			return false, "", domain.ErrAccountTLSNotPinned
		}
	default:
		return false, "", domain.ErrUnsupportedProtocol
	}
	return out.ApprovalRequired, out.Protocol, nil
}
