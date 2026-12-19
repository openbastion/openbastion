package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

// GetShadowPolicy is intentionally a narrow runtime read for the Session Broker.
// The caller identity is enforced by the mTLS route policy, not by user-supplied roles.
func (s *VaultService) GetShadowPolicy(ctx context.Context, accountID string) (domain.ShadowPolicy, error) {
	return s.accounts.GetShadowPolicy(ctx, accountID)
}

// GetShadowPolicyForAdmin serves the account administrator UI. Unlike the runtime read,
// it requires an explicit Authorization decision on the account-admin resource.
func (s *VaultService) GetShadowPolicyForAdmin(ctx context.Context, actorRoles []string, accountID string) (domain.ShadowPolicy, error) {
	if err := s.requireAdminAccess(ctx, actorRoles, accountID, "vault:account:shadow-policy"); err != nil {
		return domain.ShadowPolicy{}, err
	}
	return s.accounts.GetShadowPolicy(ctx, accountID)
}

// SetShadowPolicy changes the policy only after an explicit Authorization decision and a
// signed Audit acknowledgement. Audit failure leaves the stored policy unchanged.
func (s *VaultService) SetShadowPolicy(ctx context.Context, actorID string, actorRoles []string, accountID string, policy domain.ShadowPolicy) error {
	if err := policy.Validate(); err != nil {
		return err
	}
	if err := s.requireAdminAccess(ctx, actorRoles, accountID, "vault:account:shadow-policy"); err != nil {
		if errors.Is(err, ErrAccessDenied) {
			if auditErr := s.emitShadowPolicyAudit(ctx, actorID, accountID, policy, false); auditErr != nil {
				return fmt.Errorf("%w: cannot audit the refused Shadow policy change: %w", ErrAuditUnavailable, auditErr)
			}
		}
		return err
	}
	account, err := s.accounts.Get(ctx, accountID)
	if err != nil {
		return err
	}
	if account.DisabledAt != nil || (account.Protocol != "rdp" && account.Protocol != "vnc") {
		return domain.ErrNotFound
	}
	if err := s.emitShadowPolicyAudit(ctx, actorID, accountID, policy, true); err != nil {
		return fmt.Errorf("%w (the Shadow policy was not changed): %w", ErrAuditUnavailable, err)
	}
	return s.accounts.SetShadowPolicy(ctx, accountID, policy)
}

func (s *VaultService) emitShadowPolicyAudit(ctx context.Context, actorID, accountID string, policy domain.ShadowPolicy, success bool) error {
	if s.audit == nil {
		return ErrAuditUnavailable
	}
	raw, err := json.Marshal(policy)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(raw)
	details := map[string]string{"policy_sha256": hex.EncodeToString(digest[:]), "enabled": fmt.Sprint(policy.Enabled), "consent_required": fmt.Sprint(policy.ConsentRequired), "default_duration_minutes": fmt.Sprint(policy.DefaultDurationMinutes)}
	if detailed, ok := s.audit.(interface {
		EmitEventWithDetails(context.Context, string, string, string, string, map[string]string, bool) error
	}); ok {
		return detailed.EmitEventWithDetails(ctx, actorID, "vault.shadow_policy_set", "account", accountID, details, success)
	}
	return s.audit.EmitEvent(ctx, actorID, "vault.shadow_policy_set", "account", accountID, success)
}
