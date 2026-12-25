package application

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"

	"github.com/openbastion/openbastion/pkg/commandpolicy"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

// SetCommandPolicy stores what the SSH Proxy does with the commands typed on an account
// (ADR-0228). The authorization decision and the audit event precede the change, which applies to
// the connections opened after it.
func (s *VaultService) SetCommandPolicy(ctx context.Context, actorID string, actorRoles []string, accountID string, policy commandpolicy.Policy) (commandpolicy.Policy, error) {
	normalized, err := policy.Normalized()
	if err != nil {
		return commandpolicy.Policy{}, err
	}
	if err := s.requireAdminAccess(ctx, actorRoles, accountID, "vault:account:command-policy"); err != nil {
		if errors.Is(err, ErrAccessDenied) {
			if auditErr := s.emitCommandPolicyAudit(ctx, actorID, accountID, normalized, false); auditErr != nil {
				return commandpolicy.Policy{}, fmt.Errorf("%w: cannot audit the refused command policy change: %w", ErrAuditUnavailable, auditErr)
			}
		}
		return commandpolicy.Policy{}, err
	}
	a, err := s.accounts.Get(ctx, accountID)
	if err != nil {
		return commandpolicy.Policy{}, err
	}
	if a.DisabledAt != nil {
		return commandpolicy.Policy{}, domain.ErrNotFound
	}
	if a.Protocol != "ssh" {
		return commandpolicy.Policy{}, ErrNotSSH
	}
	if err := s.emitCommandPolicyAudit(ctx, actorID, accountID, normalized, true); err != nil {
		return commandpolicy.Policy{}, fmt.Errorf("%w (the command policy was not changed): %w", ErrAuditUnavailable, err)
	}
	if err := s.accounts.SetCommandPolicy(ctx, accountID, normalized); err != nil {
		return commandpolicy.Policy{}, err
	}
	log.Printf("password-vault: account %s command policy set by %s (%d rules, %s by default)", accountID, actorID, len(normalized.Rules), normalized.Default)
	return normalized, nil
}

func (s *VaultService) emitCommandPolicyAudit(ctx context.Context, actorID, accountID string, policy commandpolicy.Policy, success bool) error {
	if s.audit == nil {
		return ErrAuditUnavailable
	}
	digest, err := policy.Digest()
	if err != nil {
		return err
	}
	const action = "vault.command_policy_set"
	if detailed, ok := s.audit.(interface {
		EmitEventWithDetails(context.Context, string, string, string, string, map[string]string, bool) error
	}); ok {
		return detailed.EmitEventWithDetails(ctx, actorID, action, "account", accountID, map[string]string{
			"rule_count":      strconv.Itoa(len(policy.Rules)),
			"default_outcome": string(policy.Default),
			"policy_sha256":   digest,
		}, success)
	}
	return s.audit.EmitEvent(ctx, actorID, action, "account", accountID, success)
}
