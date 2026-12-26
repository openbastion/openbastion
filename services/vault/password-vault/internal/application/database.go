package application

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

// ErrNotDatabase: a database setting on an account that opens none (ADR-0237).
var ErrNotDatabase = errors.New("the account does not open a database")

// DatabaseModeAction is the right to say whether the sessions of a database account may write.
const DatabaseModeAction = "vault:account:database-mode"

// SetDatabaseMode says whether the sessions of a database account may write (ADR-0237 §13). The
// decision and the audit event precede the change, which holds for the next connections.
func (s *VaultService) SetDatabaseMode(ctx context.Context, actorID string, actorRoles []string, accountID, mode string) error {
	if !domain.ValidDatabaseMode(mode) {
		return domain.ErrInvalidDatabaseMode
	}
	if err := s.requireAdminAccess(ctx, actorRoles, accountID, DatabaseModeAction); err != nil {
		if errors.Is(err, ErrAccessDenied) {
			if auditErr := s.emitDatabaseMode(ctx, actorID, accountID, mode, false); auditErr != nil {
				return fmt.Errorf("%w: cannot audit the refused change of the database mode: %w", ErrAuditUnavailable, auditErr)
			}
		}
		return err
	}
	a, err := s.accounts.Get(ctx, accountID)
	if err != nil {
		return err
	}
	if a.DisabledAt != nil {
		return domain.ErrNotFound
	}
	if !domain.IsDatabase(a.Protocol) {
		return ErrNotDatabase
	}
	if err := s.emitDatabaseMode(ctx, actorID, accountID, mode, true); err != nil {
		return fmt.Errorf("%w (the database mode was not changed): %w", ErrAuditUnavailable, err)
	}
	if err := s.accounts.SetDatabaseMode(ctx, accountID, mode); err != nil {
		return err
	}
	log.Printf("password-vault: account %s database mode set to %s by %s", accountID, mode, actorID)
	return nil
}

func (s *VaultService) emitDatabaseMode(ctx context.Context, actorID, accountID, mode string, success bool) error {
	if s.audit == nil {
		return ErrAuditUnavailable
	}
	const action = "vault.database_mode_set"
	if detailed, ok := s.audit.(interface {
		EmitEventWithDetails(context.Context, string, string, string, string, map[string]string, bool) error
	}); ok {
		return detailed.EmitEventWithDetails(ctx, actorID, action, "account", accountID, map[string]string{"mode": mode}, success)
	}
	return s.audit.EmitEvent(ctx, actorID, action, "account", accountID, success)
}
