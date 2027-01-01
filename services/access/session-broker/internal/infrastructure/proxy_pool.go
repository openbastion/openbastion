package infrastructure

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/sshtunnel"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// MaxProxyInstances bounds SSH_PROXY_URLS (ADR-0046): every termination calls each one.
const MaxProxyInstances = 16

// InstanceClient is what the pool needs of one instance: the shape of application.ProxyClient,
// which ProxyClientHTTPClient implements.
type InstanceClient interface {
	EstablishSession(ctx context.Context, sessionID, protocol, targetHost, targetUser, scopeToken string, ttl time.Duration, breakGlass bool, clipboard domain.ClipboardRights, screen domain.ScreenChoice) (string, string, error)
	RevokeSession(ctx context.Context, sessionID string, remaining time.Duration) error
	InjectVaultSecret(ctx context.Context, sessionID, accountID, scopeToken string) error
	EstablishShadowAttachment(ctx context.Context, sessionID, requestID, leaseID string, ttl, leaseTTL time.Duration, observationExpiresAt time.Time) (string, time.Time, error)
	RenewShadowAttachment(ctx context.Context, sessionID, requestID, leaseID string, leaseTTL time.Duration, observationExpiresAt time.Time) error
	ScreenEndpoint() string
	RevokeShadowAttachment(ctx context.Context, sessionID, requestID string) error
}

type TakeoverProxyInstanceClient interface {
	PrepareTakeover(ctx context.Context, protocol, sessionID, requestID, adminID, requesterID, mode, leaseID string, ticketTTL time.Duration, deadline time.Time) (string, string, time.Time, error)
	ActivateTakeover(ctx context.Context, sessionID, requestID, leaseID string) error
	RevokeTakeover(ctx context.Context, protocol, sessionID, requestID, leaseID string) (bool, error)
}

type ScreenActorInstanceClient interface {
	EstablishScreenSession(ctx context.Context, sessionID, requesterID, accountID, protocol, targetHost, targetUser, site, scopeToken string, ttl time.Duration, clipboard domain.ClipboardRights, screen domain.ScreenChoice) (string, string, error)
}

type BrowserSFTPInstanceClient interface {
	EstablishSessionWithBrowserSFTPPolicy(ctx context.Context, sessionID, protocol, targetHost, targetUser, scopeToken string, ttl time.Duration, breakGlass bool, clipboard domain.ClipboardRights, screen domain.ScreenChoice, policy domain.BrowserSFTPPolicy) (string, string, error)
}
type SSHTunnelInstanceClient interface {
	EstablishSessionWithSSHTunnelPolicy(ctx context.Context, sessionID, protocol, targetHost, targetUser, scopeToken string, ttl time.Duration, breakGlass bool, clipboard domain.ClipboardRights, screen domain.ScreenChoice, browserSFTP domain.BrowserSFTPPolicy, actorID, accountID string, allowed bool, policy sshtunnel.Policy, commands cmdpolicy.Policy, site string) (string, string, error)
}

// ProxyInstance is one proxy, addressed directly. Name is its stable identity within the pool
// (https://host:port or unix:///path), Client is the pinned-mTLS client.
type ProxyInstance struct {
	Name   string
	Client InstanceClient
}

// ProxyPool uses rendezvous hashing on (session ID, instance name). Every Broker replica with
// the same configured pool therefore selects the same proxy for a session, without a mutable
// affinity table. The selected instance is the only one used for establish/inject; no fallback
// is safe because it would make subsequent control operations target a different proxy.
type ProxyPool struct {
	instances []ProxyInstance
}

// NewProxyPool returns a pool of 1 to MaxProxyInstances instances with unique stable names.
func NewProxyPool(instances []ProxyInstance) (*ProxyPool, error) {
	if len(instances) == 0 || len(instances) > MaxProxyInstances {
		return nil, fmt.Errorf("a pool holds 1 to %d proxy instances, got %d", MaxProxyInstances, len(instances))
	}
	seen := make(map[string]struct{}, len(instances))
	for _, in := range instances {
		if in.Name == "" || in.Client == nil {
			return nil, fmt.Errorf("proxy instances require a stable name and client")
		}
		if _, ok := seen[in.Name]; ok {
			return nil, fmt.Errorf("duplicate proxy instance name %q", in.Name)
		}
		seen[in.Name] = struct{}{}
	}
	copyInstances := append([]ProxyInstance(nil), instances...)
	return &ProxyPool{instances: copyInstances}, nil
}

// Size is the number of instances.
func (p *ProxyPool) Size() int { return len(p.instances) }

func (p *ProxyPool) selected(sessionID string) ProxyInstance {
	var chosen ProxyInstance
	var highest uint64
	for i, in := range p.instances {
		sum := sha256.Sum256([]byte(sessionID + "\x00" + in.Name))
		score := binary.BigEndian.Uint64(sum[:8])
		if i == 0 || score > highest {
			chosen, highest = in, score
		}
	}
	return chosen
}

// EstablishSession asks only the deterministic owner of this session. If it is
// unavailable the operation fails closed; another instance cannot own the ticket
// and later receive the session's privileged control commands.
func (p *ProxyPool) EstablishSession(ctx context.Context, sessionID, protocol, targetHost, targetUser, scopeToken string, ttl time.Duration, breakGlass bool, clipboard domain.ClipboardRights, screen domain.ScreenChoice) (string, string, error) {
	in := p.selected(sessionID)
	endpoint, ticket, err := in.Client.EstablishSession(ctx, sessionID, protocol, targetHost, targetUser, scopeToken, ttl, breakGlass, clipboard, screen)
	if err != nil {
		if errors.Is(err, domain.ErrRecordingUnavailable) {
			return "", "", err
		}
		return "", "", fmt.Errorf("%s: %w", in.Name, err)
	}
	return endpoint, ticket, nil
}

// PrepareTakeover uses the same deterministic proxy owner that established the screen session.
func (p *ProxyPool) PrepareTakeover(ctx context.Context, protocol, sessionID, requestID, adminID, requesterID, mode, leaseID string, ticketTTL time.Duration, deadline time.Time) (string, string, time.Time, error) {
	in := p.selected(sessionID)
	client, ok := in.Client.(TakeoverProxyInstanceClient)
	if !ok {
		return "", "", time.Time{}, fmt.Errorf("%s: proxy cannot prepare session takeover", in.Name)
	}
	ticket, endpoint, expires, err := client.PrepareTakeover(ctx, protocol, sessionID, requestID, adminID, requesterID, mode, leaseID, ticketTTL, deadline)
	if err != nil {
		return "", "", time.Time{}, fmt.Errorf("%s: %w", in.Name, err)
	}
	return ticket, endpoint, expires, nil
}
func (p *ProxyPool) ActivateTakeover(ctx context.Context, sessionID, requestID, leaseID string) error {
	in := p.selected(sessionID)
	client, ok := in.Client.(TakeoverProxyInstanceClient)
	if !ok {
		return fmt.Errorf("%s: proxy cannot activate session takeover", in.Name)
	}
	if err := client.ActivateTakeover(ctx, sessionID, requestID, leaseID); err != nil {
		return fmt.Errorf("%s: %w", in.Name, err)
	}
	return nil
}
func (p *ProxyPool) RevokeTakeover(ctx context.Context, protocol, sessionID, requestID, leaseID string) (bool, error) {
	in := p.selected(sessionID)
	client, ok := in.Client.(TakeoverProxyInstanceClient)
	if !ok {
		return false, fmt.Errorf("%s: proxy cannot revoke session takeover", in.Name)
	}
	confirmed, err := client.RevokeTakeover(ctx, protocol, sessionID, requestID, leaseID)
	if err != nil {
		return false, fmt.Errorf("%s: %w", in.Name, err)
	}
	return confirmed, nil
}

// EstablishScreenSession binds the requester identity to the existing deterministic RDP/VNC
// owner before any browser ticket is issued. No fallback to an un-attributed establishment exists.
func (p *ProxyPool) EstablishScreenSession(ctx context.Context, sessionID, requesterID, accountID, protocol, targetHost, targetUser, site, scopeToken string, ttl time.Duration, clipboard domain.ClipboardRights, screen domain.ScreenChoice) (string, string, error) {
	if requesterID == "" || accountID == "" || (protocol != "rdp" && protocol != "vnc") {
		return "", "", fmt.Errorf("invalid screen requester binding")
	}
	in := p.selected(sessionID)
	client, ok := in.Client.(ScreenActorInstanceClient)
	if !ok {
		return "", "", fmt.Errorf("%s: proxy cannot bind screen requester identity", in.Name)
	}
	endpoint, ticket, err := client.EstablishScreenSession(ctx, sessionID, requesterID, accountID, protocol, targetHost, targetUser, site, scopeToken, ttl, clipboard, screen)
	if err != nil {
		return "", "", fmt.Errorf("%s: %w", in.Name, err)
	}
	return endpoint, ticket, nil
}

// EstablishShadowAttachment always targets the same rendezvous owner as the primary screen session.
func (p *ProxyPool) EstablishShadowAttachment(ctx context.Context, sessionID, requestID, leaseID string, ttl, leaseTTL time.Duration, observationExpiresAt time.Time) (string, string, time.Time, error) {
	in := p.selected(sessionID)
	ticket, expires, err := in.Client.EstablishShadowAttachment(ctx, sessionID, requestID, leaseID, ttl, leaseTTL, observationExpiresAt)
	if err != nil {
		return "", "", time.Time{}, fmt.Errorf("%s: %w", in.Name, err)
	}
	endpoint := in.Client.ScreenEndpoint()
	if endpoint == "" {
		return "", "", time.Time{}, fmt.Errorf("%s: missing configured screen endpoint", in.Name)
	}
	return ticket, endpoint, expires, nil
}

// RenewShadowAttachment always targets the deterministic owner; there is no fallback to another Proxy.
func (p *ProxyPool) RenewShadowAttachment(ctx context.Context, sessionID, requestID, leaseID string, leaseTTL time.Duration, observationExpiresAt time.Time) error {
	in := p.selected(sessionID)
	if err := in.Client.RenewShadowAttachment(ctx, sessionID, requestID, leaseID, leaseTTL, observationExpiresAt); err != nil {
		return fmt.Errorf("%s: %w", in.Name, err)
	}
	return nil
}

// RevokeShadowAttachment removes only the observer subscription on the deterministic owner.
func (p *ProxyPool) RevokeShadowAttachment(ctx context.Context, sessionID, requestID string) error {
	in := p.selected(sessionID)
	if err := in.Client.RevokeShadowAttachment(ctx, sessionID, requestID); err != nil {
		return fmt.Errorf("%s: %w", in.Name, err)
	}
	return nil
}

// SupportsBrowserSFTPPolicy reports whether the deterministic owner can enforce direction grants.
func (p *ProxyPool) SupportsBrowserSFTPPolicy(sessionID string) bool {
	in := p.selected(sessionID)
	if in.Client == nil {
		return false
	}
	_, ok := in.Client.(BrowserSFTPInstanceClient)
	return ok
}

// SupportsSSHTunnelPolicy reports whether the deterministic owner can enforce ADR-0204.
func (p *ProxyPool) SupportsSSHTunnelPolicy(sessionID string) bool {
	in := p.selected(sessionID)
	if in.Client == nil {
		return false
	}
	_, ok := in.Client.(SSHTunnelInstanceClient)
	return ok
}

// EstablishSessionWithSSHTunnelPolicy sends the session capability and exact allowlist only to
// the deterministic owner; no fallback is safe because it would change ticket ownership.
func (p *ProxyPool) EstablishSessionWithSSHTunnelPolicy(ctx context.Context, sessionID, protocol, targetHost, targetUser, scopeToken string, ttl time.Duration, breakGlass bool, clipboard domain.ClipboardRights, screen domain.ScreenChoice, browserSFTP domain.BrowserSFTPPolicy, actorID, accountID string, allowed bool, policy sshtunnel.Policy, commands cmdpolicy.Policy, site string) (string, string, error) {
	if protocol != "ssh" || actorID == "" || accountID == "" {
		return "", "", fmt.Errorf("invalid SSH tunnel session metadata")
	}
	normalized, err := policy.Normalized()
	if err != nil {
		return "", "", err
	}
	in := p.selected(sessionID)
	client, ok := in.Client.(SSHTunnelInstanceClient)
	if !ok {
		return "", "", fmt.Errorf("%s: proxy cannot enforce SSH tunnel account policy", in.Name)
	}
	endpoint, ticket, err := client.EstablishSessionWithSSHTunnelPolicy(ctx, sessionID, protocol, targetHost, targetUser, scopeToken, ttl, breakGlass, clipboard, screen, browserSFTP, actorID, accountID, allowed, normalized, commands, site)
	if err != nil {
		if errors.Is(err, domain.ErrRecordingUnavailable) {
			return "", "", err
		}
		return "", "", fmt.Errorf("%s: %w", in.Name, err)
	}
	return endpoint, ticket, nil
}

// EstablishSessionWithBrowserSFTPPolicy sends the account grant only to the deterministic owner.
func (p *ProxyPool) EstablishSessionWithBrowserSFTPPolicy(ctx context.Context, sessionID, protocol, targetHost, targetUser, scopeToken string, ttl time.Duration, breakGlass bool, clipboard domain.ClipboardRights, screen domain.ScreenChoice, policy domain.BrowserSFTPPolicy) (string, string, error) {
	in := p.selected(sessionID)
	client, ok := in.Client.(BrowserSFTPInstanceClient)
	if !ok {
		return "", "", fmt.Errorf("%s: proxy cannot enforce browser SFTP account policy", in.Name)
	}
	endpoint, ticket, err := client.EstablishSessionWithBrowserSFTPPolicy(ctx, sessionID, protocol, targetHost, targetUser, scopeToken, ttl, breakGlass, clipboard, screen, policy)
	if err != nil {
		if errors.Is(err, domain.ErrRecordingUnavailable) {
			return "", "", err
		}
		return "", "", fmt.Errorf("%s: %w", in.Name, err)
	}
	return endpoint, ticket, nil
}

type vaultTargetInstance interface {
	EstablishVaultTargetSession(ctx context.Context, sessionID, holderID, protocol, site, scopeToken string, ttl time.Duration, commands domain.AccountCommands) (string, string, error)
}

// EstablishVaultTargetSession asks the deterministic owner of the session, for each of its connections:
// the bounds a session has are those of one instance (ADR-0237).
func (p *ProxyPool) EstablishVaultTargetSession(ctx context.Context, sessionID, holderID, protocol, site, scopeToken string, ttl time.Duration, commands domain.AccountCommands) (string, string, error) {
	in := p.selected(sessionID)
	client, ok := in.Client.(vaultTargetInstance)
	if !ok {
		return "", "", fmt.Errorf("%s: opens no such session", in.Name)
	}
	endpoint, ticket, err := client.EstablishVaultTargetSession(ctx, sessionID, holderID, protocol, site, scopeToken, ttl, commands)
	if err != nil {
		return "", "", fmt.Errorf("%s: %w", in.Name, err)
	}
	return endpoint, ticket, nil
}

type nativeDatabaseInstance interface {
	EstablishNativeDatabaseSession(ctx context.Context, sessionID, holderID, protocol, site, scopeToken string, ttl time.Duration) (string, string, time.Time, error)
}

// EstablishNativeDatabaseSession asks the same owner: its answer names its own public address.
func (p *ProxyPool) EstablishNativeDatabaseSession(ctx context.Context, sessionID, holderID, protocol, site, scopeToken string, ttl time.Duration) (string, string, time.Time, error) {
	in := p.selected(sessionID)
	client, ok := in.Client.(nativeDatabaseInstance)
	if !ok {
		return "", "", time.Time{}, fmt.Errorf("%s: opens no database", in.Name)
	}
	endpoint, ticket, expiresAt, err := client.EstablishNativeDatabaseSession(ctx, sessionID, holderID, protocol, site, scopeToken, ttl)
	if err != nil {
		return "", "", time.Time{}, fmt.Errorf("%s: %w", in.Name, err)
	}
	return endpoint, ticket, expiresAt, nil
}

// ControlEndpoint returns the HTTP listener of the deterministic owner of
// sessionID: host:port, or the unix:///path of its socket (ADR-0235).
// ProxyInstance.Name is the configured internal address, while EstablishSession's public endpoint is the native
// protocol listener and must never be used for Gateway WebSocket dialing.
func (p *ProxyPool) ControlEndpoint(sessionID string) (string, error) {
	in := p.selected(sessionID)
	if strings.HasPrefix(in.Name, "unix://") {
		return mtls.EndpointAddress(in.Name)
	}
	u, err := url.Parse(in.Name)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("proxy instance %q has no valid internal control endpoint", in.Name)
	}
	host, port, err := net.SplitHostPort(u.Host)
	portNumber, portErr := strconv.Atoi(port)
	if err != nil || host == "" || portErr != nil || portNumber < 1 || portNumber > 65535 {
		return "", fmt.Errorf("proxy instance %q has no valid internal host:port", in.Name)
	}
	return u.Host, nil
}

// InjectVaultSecret sends the scope to the same deterministic instance that owns
// the session's ticket, including when another Broker replica handles the request.
func (p *ProxyPool) InjectVaultSecret(ctx context.Context, sessionID, accountID, scopeToken string) error {
	in := p.selected(sessionID)
	if err := in.Client.InjectVaultSecret(ctx, sessionID, accountID, scopeToken); err != nil {
		return fmt.Errorf("%s: inject vault secret: %w", in.Name, err)
	}
	return nil
}

// pasteInstance is an instance that takes paste tokens (ADR-0133): the screen proxies' client.
type pasteInstance interface {
	AuthorizePaste(ctx context.Context, sessionID, accountID, token string, ttl time.Duration) error
}

// AuthorizePaste sends the paste token to the instance that relays the session, as the Vault scope.
func (p *ProxyPool) AuthorizePaste(ctx context.Context, sessionID, accountID, token string, ttl time.Duration) error {
	in := p.selected(sessionID)
	client, ok := in.Client.(pasteInstance)
	if !ok {
		return fmt.Errorf("%s: takes no paste token", in.Name)
	}
	if err := client.AuthorizePaste(ctx, sessionID, accountID, token, ttl); err != nil {
		return fmt.Errorf("%s: authorize paste: %w", in.Name, err)
	}
	return nil
}

// RevokeSession asks every instance at once and succeeds only if every one confirms: one that
// cannot be reached may still relay the session, and the Broker must not call it ended.
func (p *ProxyPool) RevokeSession(ctx context.Context, sessionID string, remaining time.Duration) error {
	errs := make([]error, len(p.instances))
	var wg sync.WaitGroup
	for i, in := range p.instances {
		wg.Add(1)
		go func(i int, in ProxyInstance) {
			defer wg.Done()
			if err := in.Client.RevokeSession(ctx, sessionID, remaining); err != nil {
				errs[i] = fmt.Errorf("%s: %w", in.Name, err)
			}
		}(i, in)
	}
	wg.Wait()
	var failed []string
	for _, err := range errs {
		if err != nil {
			failed = append(failed, err.Error())
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("%d of %d proxy instance(s) did not confirm the revocation: %s", len(failed), len(p.instances), strings.Join(failed, "; "))
	}
	return nil
}
