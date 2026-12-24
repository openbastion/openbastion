package domain

import (
	"context"
	"errors"
	"time"
)

// ErrUserChanged: the account is no longer as it was read; nothing was changed.
var ErrUserChanged = errors.New("the user changed meanwhile")

// AuditEvent is an audit event that is owed (ADR-0229 §10): kept with the change it tells, then sent
// until the Audit Service takes it.
type AuditEvent struct {
	Seq          int64 // set by the store
	ActorID      string
	Action       string
	ResourceType string
	ResourceID   string
	Details      map[string]string
}

// UserAdministrationRepository changes the state and the roles of an account (ADR-0229).
type UserAdministrationRepository interface {
	// DisableUser, in one transaction: disables id (an account already disabled keeps its first
	// date), ends every token issued so far, drops its login and action challenges, its action
	// grants, its login approvals, its trusted devices and its activation code, tells the
	// Session Broker (ADR-0223), and keeps owed. Its keys, its TOTP and its recovery codes stay.
	DisableUser(ctx context.Context, id string, at time.Time, owed AuditEvent) error
	// EnableUser lets id sign in again. The tokens of before stay refused, those of an account that
	// was disabled by hand in the database included. ErrUserChanged if the account is no longer at
	// revision; "" is any.
	EnableUser(ctx context.Context, id, revision string) error
	// SetRoles replaces the roles of id if they are still expected (as a set), or ErrUserChanged.
	// It tells the Session Broker, and keeps owed when there is one, in the same transaction. A role
	// added drops the activation code that waits: whoever gave it may not have been allowed to give
	// that role.
	SetRoles(ctx context.Context, id string, expected, roles []string, owed *AuditEvent) error

	// NextOwedAudit gives the owed event due first, and gives it to nobody else for lease. False:
	// none is due.
	NextOwedAudit(ctx context.Context, lease time.Duration) (AuditEvent, bool, error)
	// OwedAuditSent forgets an event the Audit Service took.
	OwedAuditSent(ctx context.Context, seq int64) error
}
