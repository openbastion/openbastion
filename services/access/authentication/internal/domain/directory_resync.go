package domain

import (
	"context"
	"time"
)

// DirectoryResyncRepository is what reading a directory again between two logins needs (ADR-0229
// §12). provider is the User.IdentityProvider of the directory's accounts.
type DirectoryResyncRepository interface {
	// DirectoryAccounts are the accounts provider vouches for, disabled ones included.
	DirectoryAccounts(ctx context.Context, provider string) ([]User, error)
	// SetRoles is UserAdministrationRepository.SetRoles.
	SetRoles(ctx context.Context, id string, expected, roles []string, owed *AuditEvent) error
	// RevokeDirectoryAccount takes every role of id away if they are still expected, or
	// ErrUserChanged. In the same transaction it ends what DisableUser ends, tells the Session
	// Broker and keeps owed; the account is not disabled.
	RevokeDirectoryAccount(ctx context.Context, id string, expected []string, owed AuditEvent) error

	// ClaimDirectoryResync is true for one caller only when a pass over provider is due; the next is
	// due every later.
	ClaimDirectoryResync(ctx context.Context, provider string, every time.Duration) (bool, error)
	// DirectoryResyncFailed makes the next pass due in retry. alert says why nothing was applied, ""
	// when that is nobody's business yet; tell is true when it was not said (DirectoryResyncAlerted),
	// or not since repeat.
	DirectoryResyncFailed(ctx context.Context, provider, alert string, retry, repeat time.Duration) (tell bool, err error)
	DirectoryResyncAlerted(ctx context.Context, provider, alert string) error
	// DirectoryResyncDone ends the alert; true when there was one.
	DirectoryResyncDone(ctx context.Context, provider string) (bool, error)
}
