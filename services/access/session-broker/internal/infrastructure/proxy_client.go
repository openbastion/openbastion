package infrastructure

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/sshtunnel"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// ProxyClientHTTPClient implements application.ProxyClient by calling a
// proxy's /internal/v1/establish-session — the HTTP stand-in for
// ProxyControl.EstablishSession (proto/proxy/v1/proxy_control.proto,
// docs/api/grpc/README.md §4). MVP has exactly one proxy family (SSH), so one BaseURL is
// enough; a registry keyed by proxyServiceID is a v0.0.1 concern.
type establishShadowRequestBody struct {
	SessionID            string    `json:"session_id"`
	RequestID            string    `json:"request_id"`
	TTLSeconds           int       `json:"ttl_seconds"`
	LeaseID              string    `json:"lease_id"`
	LeaseTTLSeconds      int       `json:"lease_ttl_seconds"`
	ObservationExpiresAt time.Time `json:"observation_expires_at"`
}
type establishShadowResponseBody struct {
	ProxyTicket string    `json:"proxy_ticket"`
	ExpiresAt   time.Time `json:"expires_at"`
}
type revokeShadowRequestBody struct {
	SessionID string `json:"session_id"`
	RequestID string `json:"request_id"`
}
type renewShadowRequestBody struct {
	SessionID            string    `json:"session_id"`
	RequestID            string    `json:"request_id"`
	LeaseID              string    `json:"lease_id"`
	LeaseTTLSeconds      int       `json:"lease_ttl_seconds"`
	ObservationExpiresAt time.Time `json:"observation_expires_at"`
}
type renewShadowResponseBody struct {
	LeaseExpiresAt time.Time `json:"lease_expires_at"`
}

type secretInjectionOutcomeUnknownBody struct {
	Status      string `json:"status"`
	InjectionID string `json:"injection_id"`
}

type ProxyClientHTTPClient struct {
	BaseURL string

	// Client is the HTTP client to use; nil means http.DefaultClient. Under
	// INTERNAL_TLS it is the mutual-TLS client pinned to this peer (ADR-0010).
	Client *http.Client
}

func (c *ProxyClientHTTPClient) EstablishSession(ctx context.Context, sessionID, protocol, targetHost, targetUser, scopeToken string, ttl time.Duration, breakGlass bool, clipboard domain.ClipboardRights, screen domain.ScreenChoice) (string, string, error) {
	return c.establishSessionWithPolicies(ctx, sessionID, protocol, targetHost, targetUser, scopeToken, ttl, breakGlass, clipboard, screen, domain.BrowserSFTPPolicy{}, "", "", false, sshtunnel.Policy{})
}

// EstablishScreenSession binds the requester and account identities to the RDP/VNC admission
// ticket. Those identities are resolved by the Broker and become the provenance of requester input.
func (c *ProxyClientHTTPClient) EstablishScreenSession(ctx context.Context, sessionID, requesterID, accountID, protocol, targetHost, targetUser, scopeToken string, ttl time.Duration, clipboard domain.ClipboardRights, screen domain.ScreenChoice) (string, string, error) {
	if requesterID == "" || accountID == "" || (protocol != "rdp" && protocol != "vnc") {
		return "", "", fmt.Errorf("invalid screen requester identity")
	}
	return c.establishSessionWithPolicies(ctx, sessionID, protocol, targetHost, targetUser, scopeToken, ttl, false, clipboard, screen, domain.BrowserSFTPPolicy{}, requesterID, accountID, false, sshtunnel.Policy{})
}

func (c *ProxyClientHTTPClient) EstablishSessionWithBrowserSFTPPolicy(ctx context.Context, sessionID, protocol, targetHost, targetUser, scopeToken string, ttl time.Duration, breakGlass bool, clipboard domain.ClipboardRights, screen domain.ScreenChoice, policy domain.BrowserSFTPPolicy) (string, string, error) {
	if protocol != "ssh" || (!policy.UploadEnabled && !policy.DownloadEnabled) {
		return "", "", fmt.Errorf("invalid browser SFTP policy for proxy establishment")
	}
	return c.establishSessionWithPolicies(ctx, sessionID, protocol, targetHost, targetUser, scopeToken, ttl, breakGlass, clipboard, screen, policy, "", "", false, sshtunnel.Policy{})
}

// EstablishSessionWithSSHTunnelPolicy sends the signed session capability and account allowlist
// to the deterministic SSH proxy owner. Actor and account identities are supplied by the Broker,
// never by the client connecting to the SSH listener.
func (c *ProxyClientHTTPClient) EstablishSessionWithSSHTunnelPolicy(ctx context.Context, sessionID, protocol, targetHost, targetUser, scopeToken string, ttl time.Duration, breakGlass bool, clipboard domain.ClipboardRights, screen domain.ScreenChoice, browserSFTP domain.BrowserSFTPPolicy, actorID, accountID string, allowed bool, policy sshtunnel.Policy) (string, string, error) {
	if protocol != "ssh" || actorID == "" || accountID == "" {
		return "", "", fmt.Errorf("invalid SSH tunnel session metadata for proxy establishment")
	}
	normalized, err := policy.Normalized()
	if err != nil {
		return "", "", err
	}
	return c.establishSessionWithPolicies(ctx, sessionID, protocol, targetHost, targetUser, scopeToken, ttl, breakGlass, clipboard, screen, browserSFTP, actorID, accountID, allowed, normalized)
}

func (c *ProxyClientHTTPClient) establishSessionWithPolicies(ctx context.Context, sessionID, protocol, targetHost, targetUser, scopeToken string, ttl time.Duration, breakGlass bool, clipboard domain.ClipboardRights, screen domain.ScreenChoice, browserSFTP domain.BrowserSFTPPolicy, actorID, accountID string, tunnelAllowed bool, tunnelPolicy sshtunnel.Policy) (string, string, error) {
	body, _ := json.Marshal(establishSessionRequestBody{
		SessionID: sessionID, Protocol: protocol, TargetHost: targetHost, TargetUser: targetUser,
		VaultScopeToken: scopeToken, TTLSeconds: int(ttl.Seconds()), BreakGlass: breakGlass,
		ClipboardToTarget: clipboard.ToTarget, ClipboardFromTarget: clipboard.FromTarget,
		ScreenChannel: screen.Channel, ColorDepth: screen.ColorDepth,
		BrowserSFTPUploadEnabled: browserSFTP.UploadEnabled, BrowserSFTPDownloadEnabled: browserSFTP.DownloadEnabled,
		ActorID: actorID, AccountID: accountID, SSHTunnelAllowed: tunnelAllowed, SSHTunnelPolicy: tunnelPolicy,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/internal/v1/establish-session", bytes.NewReader(body))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// The proxy answers 503 "recording unavailable" when its recording
		// policy refuses the session (ADR-0008). Key on the body as well as the
		// status: a bare 503 (a load balancer with no backend, say) is not that.
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		if resp.StatusCode == http.StatusServiceUnavailable && strings.HasPrefix(string(body), "recording unavailable") {
			return "", "", fmt.Errorf("%w: establish-session refused by the proxy", domain.ErrRecordingUnavailable)
		}
		return "", "", fmt.Errorf("establish-session: status %d", resp.StatusCode)
	}
	var out establishSessionResponseBody
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", "", err
	}
	return out.ProxyEndpoint, out.ConnectionTicket, nil
}

// ScreenEndpoint returns only the configured RDP/VNC proxy host:port for Gateway's mTLS
// WebSocket dialer. It never derives an endpoint from user-controlled input.
func (c *ProxyClientHTTPClient) ScreenEndpoint() string {
	u, err := url.Parse(c.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.User != nil || u.Fragment != "" {
		return ""
	}
	return u.Host
}

// EstablishShadowAttachment arms the existing screen stream on its deterministic owner. It
// returns a proxy-only one-use capability; the caller must keep it server-side.
func (c *ProxyClientHTTPClient) EstablishShadowAttachment(ctx context.Context, sessionID, requestID, leaseID string, ttl, leaseTTL time.Duration, observationExpiresAt time.Time) (string, time.Time, error) {
	seconds := int(ttl.Seconds())
	leaseSeconds := int(leaseTTL.Seconds())
	if sessionID == "" || requestID == "" || leaseID == "" || seconds < 1 || seconds > 3600 || leaseSeconds < 1 || leaseSeconds > 60 || observationExpiresAt.IsZero() {
		return "", time.Time{}, fmt.Errorf("invalid Shadow attachment request")
	}
	body, _ := json.Marshal(establishShadowRequestBody{SessionID: sessionID, RequestID: requestID, TTLSeconds: seconds, LeaseID: leaseID, LeaseTTLSeconds: leaseSeconds, ObservationExpiresAt: observationExpiresAt.UTC()})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/internal/v1/establish-shadow", bytes.NewReader(body))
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
		return "", time.Time{}, fmt.Errorf("establish-shadow: status %d", resp.StatusCode)
	}
	var out establishShadowResponseBody
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&out); err != nil {
		return "", time.Time{}, err
	}
	if out.ProxyTicket == "" || out.ExpiresAt.IsZero() {
		return "", time.Time{}, fmt.Errorf("establish-shadow: malformed capability response")
	}
	return out.ProxyTicket, out.ExpiresAt, nil
}

// RenewShadowAttachment renews only the opaque lease for the existing deterministic Proxy owner.
func (c *ProxyClientHTTPClient) RenewShadowAttachment(ctx context.Context, sessionID, requestID, leaseID string, leaseTTL time.Duration, observationExpiresAt time.Time) error {
	seconds := int(leaseTTL.Seconds())
	if sessionID == "" || requestID == "" || leaseID == "" || seconds < 1 || seconds > 60 || observationExpiresAt.IsZero() {
		return fmt.Errorf("invalid Shadow lease renewal")
	}
	body, _ := json.Marshal(renewShadowRequestBody{SessionID: sessionID, RequestID: requestID, LeaseID: leaseID, LeaseTTLSeconds: seconds, ObservationExpiresAt: observationExpiresAt.UTC()})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/internal/v1/renew-shadow", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("renew-shadow: status %d: %s", resp.StatusCode, strings.TrimSpace(string(detail)))
	}
	var out renewShadowResponseBody
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&out); err != nil {
		return err
	}
	if out.LeaseExpiresAt.IsZero() || out.LeaseExpiresAt.After(observationExpiresAt) {
		return fmt.Errorf("renew-shadow: invalid lease expiry response")
	}
	return nil
}

// RevokeShadowAttachment closes only the observer attachment; it never revokes the target session.
func (c *ProxyClientHTTPClient) RevokeShadowAttachment(ctx context.Context, sessionID, requestID string) error {
	if sessionID == "" || requestID == "" {
		return fmt.Errorf("invalid Shadow revocation")
	}
	body, _ := json.Marshal(revokeShadowRequestBody{SessionID: sessionID, RequestID: requestID})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/internal/v1/revoke-shadow", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// Proxy error bodies contain bounded, static diagnostics (never credentials or
		// capabilities); retain them to distinguish an unavailable Shadow handler from
		// a transport or ownership problem without weakening the fail-closed behavior.
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("revoke-shadow: status %d: %s", resp.StatusCode, strings.TrimSpace(string(detail)))
	}
	return nil
}

// InjectVaultSecret sends a one-use Vault scope to the proxy over its pinned mTLS
// connection. The credential itself is fetched directly by the proxy from Vault.
func (c *ProxyClientHTTPClient) InjectVaultSecret(ctx context.Context, sessionID, accountID, scopeToken string) error {
	body, err := json.Marshal(injectVaultSecretRequestBody{SessionID: sessionID, AccountID: accountID, VaultScopeToken: scopeToken})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/internal/v1/inject-vault-secret", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusConflict {
		var outcome secretInjectionOutcomeUnknownBody
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1024)).Decode(&outcome); err == nil &&
			outcome.Status == "outcome_unknown" && len(outcome.InjectionID) == 32 {
			if _, err := hex.DecodeString(outcome.InjectionID); err == nil {
				return &domain.SecretInjectionOutcomeUnknownError{InjectionID: outcome.InjectionID}
			}
		}
		return fmt.Errorf("inject-vault-secret: status %d", resp.StatusCode)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("inject-vault-secret: status %d", resp.StatusCode)
	}
	return nil
}

// RevokeSession implements application.ProxyClient by calling the proxy's
// /internal/v1/revoke-session (ADR-0018). Only a 200 is a revocation: the proxy
// answers 200 once the session's connections are closed, and nothing else when
// they are not (or when it does not know the route, as an older proxy would), so
// the Broker never calls a session ended that may still be open.
func (c *ProxyClientHTTPClient) RevokeSession(ctx context.Context, sessionID string, remaining time.Duration) error {
	seconds := int(remaining.Seconds()) + 1 // rounded up: never a memory shorter than asked
	if seconds < 1 {
		seconds = 1
	}
	body, _ := json.Marshal(revokeSessionRequestBody{SessionID: sessionID, TTLSeconds: seconds})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/internal/v1/revoke-session", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("revoke-session: status %d", resp.StatusCode)
	}
	return nil
}

// The bodies of the proxy's internal routes, with the field names of ProxyControl's messages
// (test/integration/contract_test.go holds them to it, ADR-0050).
type establishSessionRequestBody struct {
	SessionID       string `json:"session_id"`
	Protocol        string `json:"protocol"`
	TargetHost      string `json:"target_host"`
	TargetUser      string `json:"target_user"`
	VaultScopeToken string `json:"vault_scope_token"`
	TTLSeconds      int    `json:"ttl_seconds"`
	BreakGlass      bool   `json:"break_glass"`
	// The clipboard's rights of an RDP session (ADR-0096), as the Broker granted them.
	ClipboardToTarget   bool `json:"clipboard_to_target"`
	ClipboardFromTarget bool `json:"clipboard_from_target"`
	// The screen of an RDP session (ADR-0132), as the Broker resolved it; empty for any other.
	ScreenChannel              string           `json:"screen_channel,omitempty"`
	ColorDepth                 int              `json:"color_depth,omitempty"`
	BrowserSFTPUploadEnabled   bool             `json:"browser_sftp_upload_enabled"`
	BrowserSFTPDownloadEnabled bool             `json:"browser_sftp_download_enabled"`
	ActorID                    string           `json:"actor_id,omitempty"`
	AccountID                  string           `json:"account_id,omitempty"`
	SSHTunnelAllowed           bool             `json:"ssh_tunnel_allowed"`
	SSHTunnelPolicy            sshtunnel.Policy `json:"ssh_tunnel_policy"`
}

type establishSessionResponseBody struct {
	ProxyEndpoint    string `json:"proxy_endpoint"`
	ConnectionTicket string `json:"connection_ticket"`
}

type revokeSessionRequestBody struct {
	SessionID  string `json:"session_id"`
	TTLSeconds int    `json:"ttl_seconds"`
}

// authorizePasteRequestBody is the Broker's grant of one operator paste (ADR-0133): no text.
type authorizePasteRequestBody struct {
	SessionID  string `json:"session_id"`
	AccountID  string `json:"account_id"`
	PasteToken string `json:"paste_token"`
	TTLSeconds int    `json:"ttl_seconds"`
}

// AuthorizePaste hands a one-use paste token to the proxy that relays the session (ADR-0133).
func (c *ProxyClientHTTPClient) AuthorizePaste(ctx context.Context, sessionID, accountID, token string, ttl time.Duration) error {
	body, err := json.Marshal(authorizePasteRequestBody{SessionID: sessionID, AccountID: accountID, PasteToken: token, TTLSeconds: int(ttl / time.Second)})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/internal/v1/authorize-paste", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("authorize-paste: status %d", resp.StatusCode)
	}
	return nil
}

type injectVaultSecretRequestBody struct {
	SessionID       string `json:"session_id"`
	AccountID       string `json:"account_id"`
	VaultScopeToken string `json:"vault_scope_token"`
}
