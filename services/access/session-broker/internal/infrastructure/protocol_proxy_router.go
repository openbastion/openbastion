package infrastructure

import (
	"context"
	"fmt"
	"time"

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/sshtunnel"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// ProtocolProxyRouter sends a session only to the pool selected from the stored
// session protocol. A failure never falls back to a different protocol family.
type ProtocolProxyRouter struct{ pools map[string]*ProxyPool }

func NewProtocolProxyRouter(pools map[string]*ProxyPool) (*ProtocolProxyRouter, error) {
	if pools["ssh"] == nil || pools["vnc"] == nil {
		return nil, fmt.Errorf("protocol proxy router requires SSH and VNC pools")
	}
	copyPools := make(map[string]*ProxyPool, len(pools)+1)
	for protocol, pool := range pools {
		if pool == nil {
			return nil, fmt.Errorf("proxy pool for %q is nil", protocol)
		}
		copyPools[protocol] = pool
	}
	copyPools["rdp"] = copyPools["vnc"]
	return &ProtocolProxyRouter{pools: copyPools}, nil
}
func (r *ProtocolProxyRouter) EstablishSession(ctx context.Context, sessionID, protocol, targetHost, targetUser, scopeToken string, ttl time.Duration, breakGlass bool, clipboard domain.ClipboardRights, screen domain.ScreenChoice) (string, string, error) {
	// RDP is served by the screen proxies, VNC's pool (ADR-0088); whether it is open is the
	// Broker's decision (RDP_ENABLED), taken before any scope, and the proxy's own again.
	pool := r.pools[protocol]
	if pool == nil {
		return "", "", fmt.Errorf("no proxy pool for protocol %q", protocol)
	}
	return pool.EstablishSession(ctx, sessionID, protocol, targetHost, targetUser, scopeToken, ttl, breakGlass, clipboard, screen)
}

// PrepareTakeover routes to the RDP/VNC screen pool and its deterministic owner.
func (r *ProtocolProxyRouter) PrepareTakeover(ctx context.Context, protocol, sessionID, requestID, adminID, requesterID, mode, leaseID string, ticketTTL time.Duration, deadline time.Time) (string, string, time.Time, error) {
	if protocol != "rdp" && protocol != "vnc" {
		return "", "", time.Time{}, fmt.Errorf("takeover is only valid for RDP/VNC")
	}
	return r.pools["vnc"].PrepareTakeover(ctx, protocol, sessionID, requestID, adminID, requesterID, mode, leaseID, ticketTTL, deadline)
}
func (r *ProtocolProxyRouter) ActivateTakeover(ctx context.Context, sessionID, requestID, leaseID string) error {
	return r.pools["vnc"].ActivateTakeover(ctx, sessionID, requestID, leaseID)
}
func (r *ProtocolProxyRouter) RevokeTakeover(ctx context.Context, protocol, sessionID, requestID, leaseID string) (bool, error) {
	if protocol != "rdp" && protocol != "vnc" {
		return false, fmt.Errorf("takeover is only valid for RDP/VNC")
	}
	return r.pools["vnc"].RevokeTakeover(ctx, protocol, sessionID, requestID, leaseID)
}

// EstablishScreenSession routes RDP/VNC to the screen pool and requires a proxy client that
// persists the server-resolved requester identity in its one-use screen ticket.
func (r *ProtocolProxyRouter) EstablishScreenSession(ctx context.Context, sessionID, requesterID, accountID, protocol, targetHost, targetUser, site, scopeToken string, ttl time.Duration, clipboard domain.ClipboardRights, screen domain.ScreenChoice) (string, string, error) {
	if protocol != "rdp" && protocol != "vnc" {
		return "", "", fmt.Errorf("screen actor binding is not supported for protocol %q", protocol)
	}
	pool := r.pools["vnc"]
	if pool == nil {
		return "", "", fmt.Errorf("RDP/VNC screen proxy pool unavailable")
	}
	return pool.EstablishScreenSession(ctx, sessionID, requesterID, accountID, protocol, targetHost, targetUser, site, scopeToken, ttl, clipboard, screen)
}

// EstablishVaultTargetSession routes to the pool of the protocol, whose proxy learns the target from the
// Vault, and to no other family.
func (r *ProtocolProxyRouter) EstablishVaultTargetSession(ctx context.Context, sessionID, holderID, protocol, site, scopeToken string, ttl time.Duration, commands domain.AccountCommands) (string, string, error) {
	pool := r.pools[protocol]
	if pool == nil || protocol == "ssh" || protocol == "rdp" || protocol == "vnc" {
		return "", "", fmt.Errorf("no such proxy pool for protocol %q", protocol)
	}
	return pool.EstablishVaultTargetSession(ctx, sessionID, holderID, protocol, site, scopeToken, ttl, commands)
}

// EstablishNativeDatabaseSession routes to the pool of the protocol, whose proxy knows which engines
// have native clients.
func (r *ProtocolProxyRouter) EstablishNativeDatabaseSession(ctx context.Context, sessionID, holderID, protocol, site, scopeToken string, ttl time.Duration) (string, string, time.Time, error) {
	pool := r.pools[protocol]
	if pool == nil {
		return "", "", time.Time{}, fmt.Errorf("no proxy available for protocol %q", protocol)
	}
	return pool.EstablishNativeDatabaseSession(ctx, sessionID, holderID, protocol, site, scopeToken, ttl)
}

// SupportsBrowserSFTPPolicy checks the SSH pool's deterministic owner.
func (r *ProtocolProxyRouter) SupportsBrowserSFTPPolicy(sessionID string) bool {
	pool := r.pools["ssh"]
	return pool != nil && pool.SupportsBrowserSFTPPolicy(sessionID)
}

// SupportsSSHTunnelPolicy checks the SSH pool's deterministic owner.
func (r *ProtocolProxyRouter) SupportsSSHTunnelPolicy(sessionID string) bool {
	pool := r.pools["ssh"]
	return pool != nil && pool.SupportsSSHTunnelPolicy(sessionID)
}

// EstablishSessionWithSSHTunnelPolicy routes session-scoped tunnel rights and account allowlist
// through the SSH pool only (ADR-0204).
func (r *ProtocolProxyRouter) EstablishSessionWithSSHTunnelPolicy(ctx context.Context, sessionID, protocol, targetHost, targetUser, scopeToken string, ttl time.Duration, breakGlass bool, clipboard domain.ClipboardRights, screen domain.ScreenChoice, browserSFTP domain.BrowserSFTPPolicy, actorID, accountID string, allowed bool, policy sshtunnel.Policy, commands cmdpolicy.Policy, site string) (string, string, error) {
	if protocol != "ssh" {
		return "", "", fmt.Errorf("SSH tunnel policy is only valid for SSH")
	}
	pool := r.pools[protocol]
	if pool == nil {
		return "", "", fmt.Errorf("no proxy pool for protocol %q", protocol)
	}
	return pool.EstablishSessionWithSSHTunnelPolicy(ctx, sessionID, protocol, targetHost, targetUser, scopeToken, ttl, breakGlass, clipboard, screen, browserSFTP, actorID, accountID, allowed, policy, commands, site)
}

// EstablishSessionWithBrowserSFTPPolicy routes the direction grant through the SSH pool only.
func (r *ProtocolProxyRouter) EstablishSessionWithBrowserSFTPPolicy(ctx context.Context, sessionID, protocol, targetHost, targetUser, scopeToken string, ttl time.Duration, breakGlass bool, clipboard domain.ClipboardRights, screen domain.ScreenChoice, policy domain.BrowserSFTPPolicy) (string, string, error) {
	if protocol != "ssh" {
		return "", "", fmt.Errorf("browser SFTP policy is only valid for SSH")
	}
	pool := r.pools[protocol]
	if pool == nil {
		return "", "", fmt.Errorf("no proxy pool for protocol %q", protocol)
	}
	return pool.EstablishSessionWithBrowserSFTPPolicy(ctx, sessionID, protocol, targetHost, targetUser, scopeToken, ttl, breakGlass, clipboard, screen, policy)
}

// ProxyControlEndpoint returns the internal HTTP host:port of the exact
// deterministic proxy instance that owns the session ticket.
func (r *ProtocolProxyRouter) ProxyControlEndpoint(protocol, sessionID string) (string, error) {
	if protocol == "rdp" {
		protocol = "vnc"
	}
	pool := r.pools[protocol]
	if pool == nil {
		return "", fmt.Errorf("no proxy pool for protocol %q", protocol)
	}
	return pool.ControlEndpoint(sessionID)
}

func (r *ProtocolProxyRouter) RevokeSession(ctx context.Context, protocol, sessionID string, remaining time.Duration) error {
	if protocol == "rdp" {
		protocol = "vnc"
	}
	pool := r.pools[protocol]
	if pool == nil {
		return fmt.Errorf("no proxy pool for protocol %q", protocol)
	}
	return pool.RevokeSession(ctx, sessionID, remaining)
}

// InjectVaultSecret routes the one-use scope to the proxy pool selected from
// the persisted protocol and the instance affinity established at connect time.
func (r *ProtocolProxyRouter) InjectVaultSecret(ctx context.Context, protocol, sessionID, accountID, scopeToken string) error {
	if protocol == "rdp" {
		protocol = "vnc"
	}
	pool := r.pools[protocol]
	if pool == nil {
		return fmt.Errorf("no proxy pool for protocol %q", protocol)
	}
	return pool.InjectVaultSecret(ctx, sessionID, accountID, scopeToken)
}

// EstablishShadowAttachment routes only to the existing RDP/VNC screen proxy owner.
func (r *ProtocolProxyRouter) EstablishShadowAttachment(ctx context.Context, protocol, sessionID, requestID, leaseID string, ttl, leaseTTL time.Duration, observationExpiresAt time.Time) (string, string, time.Time, error) {
	if protocol != "rdp" && protocol != "vnc" {
		return "", "", time.Time{}, fmt.Errorf("Shadow observation is not supported for protocol %q", protocol)
	}
	pool := r.pools["vnc"]
	if pool == nil {
		return "", "", time.Time{}, fmt.Errorf("RDP/VNC screen proxy pool unavailable")
	}
	return pool.EstablishShadowAttachment(ctx, sessionID, requestID, leaseID, ttl, leaseTTL, observationExpiresAt)
}

// RenewShadowAttachment routes to the same deterministic RDP/VNC Proxy owner as the target session.
func (r *ProtocolProxyRouter) RenewShadowAttachment(ctx context.Context, protocol, sessionID, requestID, leaseID string, leaseTTL time.Duration, observationExpiresAt time.Time) error {
	if protocol != "rdp" && protocol != "vnc" {
		return fmt.Errorf("Shadow observation is not supported for protocol %q", protocol)
	}
	pool := r.pools["vnc"]
	if pool == nil {
		return fmt.Errorf("RDP/VNC screen proxy pool unavailable")
	}
	return pool.RenewShadowAttachment(ctx, sessionID, requestID, leaseID, leaseTTL, observationExpiresAt)
}

// RevokeShadowAttachment revokes the read-only observer only, never the primary target session.
func (r *ProtocolProxyRouter) RevokeShadowAttachment(ctx context.Context, protocol, sessionID, requestID string) error {
	if protocol != "rdp" && protocol != "vnc" {
		return fmt.Errorf("Shadow observation is not supported for protocol %q", protocol)
	}
	pool := r.pools["vnc"]
	if pool == nil {
		return fmt.Errorf("RDP/VNC screen proxy pool unavailable")
	}
	return pool.RevokeShadowAttachment(ctx, sessionID, requestID)
}

// AuthorizePaste sends an operator's paste token to the screen proxies' pool (ADR-0133): RDP and VNC
// only, never SSH.
func (r *ProtocolProxyRouter) AuthorizePaste(ctx context.Context, protocol, sessionID, accountID, token string, ttl time.Duration) error {
	if protocol != "vnc" && protocol != "rdp" {
		return fmt.Errorf("no paste for protocol %q", protocol)
	}
	return r.pools["vnc"].AuthorizePaste(ctx, sessionID, accountID, token, ttl)
}
