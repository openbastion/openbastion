package domain

import (
	"context"
	"errors"
	"time"
)

// The reevaluation of a session: the question asked when it was opened, asked again with the facts
// of the moment (ADR-0223).

// ErrAccessRevoked: the right that opened the session is gone. The message is what the operator and
// the approver read: a stable code (ADR-0042), never the policy nor the account.
var ErrAccessRevoked = errors.New("access_revoked: the requester no longer holds the right that opened this session; request a new one")

// UserAuthorization is what Authentication says of a user now (ADR-0138).
type UserAuthorization struct {
	Exists, Active bool
	Roles          []string
}

// Why a session was ended by its reevaluation: the `reason` of its session.terminate event.
const (
	EndAccessRevoked           = "access_revoked"
	EndReevaluationUnavailable = "reevaluation_unavailable"
)

// Which right was gone: the `cause` of an access_revoked.
const (
	CauseUserInactive    = "user_inactive"
	CauseAccountDisabled = "account_disabled"
	CausePolicy          = "policy"
	CauseCapability      = "capability"
)

// DueReevaluation is a session whose reevaluation is due, leased to the caller.
type DueReevaluation struct {
	Session *Session
	// FirstFailedAt is when its first unanswered reevaluation was, since the last answered one;
	// zero: the last one was answered.
	FirstFailedAt time.Time
}

// OwedTermination is the audit event of a session ended by its reevaluation, not yet accepted.
type OwedTermination struct{ SessionID, Protocol, Reason, Cause string }

// ReevaluationRepository keeps when each active session is reevaluated next (ADR-0223 §3). Its rows
// grant nothing and are not under the MAC, like the expiry's bookkeeping (ADR-0034). Whatever they
// say, a session is due within an interval: a date further away than that is due now.
type ReevaluationRepository interface {
	// ClaimReevaluations leases to the caller, until now+lease, at most limit active sessions that
	// are due, the longest due first. A session is leased to one caller, whichever replica it is.
	// A session never reevaluated is due at once. Only rows that verify are returned.
	ClaimReevaluations(ctx context.Context, now time.Time, interval, lease time.Duration, limit int) ([]DueReevaluation, error)

	// ReevaluationAnswered records that session id is still permitted, and due again at next.
	ReevaluationAnswered(ctx context.Context, id string, next time.Time) error

	// PostponeReevaluation makes session id due again at next, and changes nothing else.
	PostponeReevaluation(ctx context.Context, id string, next time.Time) error

	// ReevaluationUnanswered records that a question about session id had no answer at now, and that
	// it is due again at next. The date of the first failure is kept. alert says that no other
	// session was waiting for an answer: an outage starts, and its alert is owed from alertDue on
	// until MarkReevaluationAlerted.
	ReevaluationUnanswered(ctx context.Context, id string, now, next, alertDue time.Time) (alert bool, err error)
	// ClaimReevaluationAlerts returns the sessions whose alert is owed at now, and leaves each owed
	// again from retryAt on.
	ClaimReevaluationAlerts(ctx context.Context, now, retryAt time.Time, limit int) ([]string, error)
	MarkReevaluationAlerted(ctx context.Context, id string) error

	// TerminateReevaluated ends session id if it is still active, with the debt of its rotation
	// (ADR-0044) and that of its audit event, owed from auditDue on, in one write. It returns the
	// session as ended, or nil if something else ended it first. An Audit Service that does not
	// attest the new revision does not undo nor hide the end: the next read finds it (ADR-0116 §5).
	TerminateReevaluated(ctx context.Context, id, reason, cause string, now, auditDue time.Time) (*Session, error)
	// ClaimOwedTerminations returns the events owed at now, and leaves each owed again from retryAt on.
	ClaimOwedTerminations(ctx context.Context, now, retryAt time.Time, limit int) ([]OwedTermination, error)
	MarkTerminationAudited(ctx context.Context, id string) error

	// ReevaluationBacklog is the oldest due date of an active session (zero without any), and how
	// many are waiting for an answer.
	ReevaluationBacklog(ctx context.Context) (oldestDue time.Time, unanswered int, err error)
}
