package application

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"

	"github.com/openbastion/openbastion/pkg/sshtunnel"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

// SetSSHTunnelPolicy stores an exact destination allowlist for local SSH forwarding (ADR-0204).
// The authorization decision and audit event precede the change; an empty list disables tunnels.
func (s *VaultService) SetSSHTunnelPolicy(ctx context.Context, actorID string, actorRoles []string, accountID string, policy sshtunnel.Policy) (sshtunnel.Policy, error) {
	normalized, err := policy.Normalized()
	if err != nil {
		return sshtunnel.Policy{}, err
	}
	if err := s.requireAdminAccess(ctx, actorRoles, accountID, "vault:account:ssh-tunnel-policy"); err != nil {
		if errors.Is(err, ErrAccessDenied) {
			if auditErr := s.emitSSHTunnelPolicyAudit(ctx, actorID, accountID, normalized, false); auditErr != nil {
				return sshtunnel.Policy{}, fmt.Errorf("%w: cannot audit the refused SSH tunnel policy change: %w", ErrAuditUnavailable, auditErr)
			}
		}
		return sshtunnel.Policy{}, err
	}
	a, err := s.accounts.Get(ctx, accountID)
	if err != nil {
		return sshtunnel.Policy{}, err
	}
	if a.DisabledAt != nil {
		return sshtunnel.Policy{}, domain.ErrNotFound
	}
	if a.Protocol != "ssh" {
		return sshtunnel.Policy{}, ErrNotSSH
	}
	if err := s.emitSSHTunnelPolicyAudit(ctx, actorID, accountID, normalized, true); err != nil {
		return sshtunnel.Policy{}, fmt.Errorf("%w (the SSH tunnel policy was not changed): %w", ErrAuditUnavailable, err)
	}
	if err := s.accounts.SetSSHTunnelPolicy(ctx, accountID, normalized); err != nil {
		return sshtunnel.Policy{}, err
	}
	log.Printf("password-vault: account %s SSH tunnel policy set by %s (%d destinations)", accountID, actorID, len(normalized.Destinations))
	return normalized, nil
}

func (s *VaultService) emitSSHTunnelPolicyAudit(ctx context.Context, actorID, accountID string, policy sshtunnel.Policy, success bool) error {
	if s.audit == nil {
		return ErrAuditUnavailable
	}
	digest, err := policy.Digest()
	if err != nil {
		return err
	}
	details := map[string]string{
		"destination_count": strconv.Itoa(len(policy.Destinations)),
		"policy_sha256":     digest,
	}
	if detailed, ok := s.audit.(interface {
		EmitEventWithDetails(context.Context, string, string, string, string, map[string]string, bool) error
	}); ok {
		return detailed.EmitEventWithDetails(ctx, actorID, "vault.ssh_tunnel_policy_set", "account", accountID, details, success)
	}
	// Test and legacy emitters may expose only the basic event contract; production AuditHTTPClient
	// implements the detailed path so the policy digest is covered by the signed chain event.
	return s.audit.EmitEvent(ctx, actorID, "vault.ssh_tunnel_policy_set", "account", accountID, success)
}
