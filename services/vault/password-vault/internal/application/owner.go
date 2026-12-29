package application

import (
	"context"
	"errors"
	"fmt"

	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

// SetOwner writes who answers for accountID (ADR-0127), for an administrator of the account; the
// change is in the audit before it is made. Empty: nobody is named.
func (s *VaultService) SetOwner(ctx context.Context, actorID string, actorRoles []string, accountID, owner string) error {
	if s.audit == nil {
		return ErrRotationOff
	}
	if err := s.requireAdminAccess(ctx, actorRoles, accountID, "vault:account:owner"); err != nil {
		if errors.Is(err, ErrAccessDenied) {
			if auditErr := s.audit.EmitEvent(ctx, actorID, "vault.owner_set", "account", accountID, false); auditErr != nil {
				return fmt.Errorf("%w: cannot audit the refused change of owner: %w", ErrAuditUnavailable, auditErr)
			}
		}
		return err
	}
	if err := domain.CheckOwner(owner); err != nil {
		return err
	}
	a, err := s.accounts.Get(ctx, accountID)
	if err != nil {
		return err
	}
	if a.DisabledAt != nil {
		return domain.ErrNotFound
	}
	if err := s.audit.EmitEvent(ctx, actorID, "vault.owner_set", "account", accountID, true); err != nil {
		return fmt.Errorf("%w (the owner was not changed): %w", ErrAuditUnavailable, err)
	}
	return s.accounts.SetOwner(ctx, accountID, owner)
}
