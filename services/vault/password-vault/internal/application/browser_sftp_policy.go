package application

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

// ErrNotSSH: browser SFTP policy is only meaningful for SSH accounts.
var ErrNotSSH = errors.New("browser SFTP policy is for SSH accounts only")

// SetBrowserSFTPPolicy independently enables browser upload and download for an SSH account.
// Both directions default to false. The administrator's change is audited before persistence.
func (s *VaultService) SetBrowserSFTPPolicy(ctx context.Context, actorID string, actorRoles []string, accountID string, policy domain.BrowserSFTPPolicy) error {
	if err := s.requireAdminAccess(ctx, actorRoles, accountID, "vault:account:browser-sftp-policy"); err != nil {
		if errors.Is(err, ErrAccessDenied) {
			if s.audit == nil {
				return fmt.Errorf("%w: cannot audit the refused browser SFTP policy change", ErrAuditUnavailable)
			}
			if auditErr := s.audit.EmitEvent(ctx, actorID, "vault.browser_sftp_policy_set", "account", accountID, false); auditErr != nil {
				return fmt.Errorf("%w: cannot audit the refused browser SFTP policy change: %w", ErrAuditUnavailable, auditErr)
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
	if a.Protocol != "ssh" {
		return ErrNotSSH
	}
	if s.audit == nil {
		return ErrAuditUnavailable
	}
	if err := s.audit.EmitEvent(ctx, actorID, "vault.browser_sftp_policy_set", "account", accountID, true); err != nil {
		return fmt.Errorf("%w (the browser SFTP policy was not changed): %w", ErrAuditUnavailable, err)
	}
	if err := s.accounts.SetBrowserSFTPPolicy(ctx, accountID, policy); err != nil {
		return err
	}
	log.Printf("password-vault: account %s browser SFTP policy set by %s (upload=%t download=%t)", accountID, actorID, policy.UploadEnabled, policy.DownloadEnabled)
	return nil
}
