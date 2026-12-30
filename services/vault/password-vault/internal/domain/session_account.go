package domain

import (
	"context"
	"errors"
	"regexp"
	"time"
)

// SessionAccount is an account the Vault makes on a database for one session (ADR-0240). It holds no
// password: that one is known to the target, as a verifier, and to the proxy.
type SessionAccount struct {
	Role       string // its name on the target
	AccountID  string // the creator
	SessionID  string
	OperatorID string
	// Profile is the role whose rights it was given, and that inherits what it owns: the one of the
	// day it was made, whatever the account names since.
	Profile string
	State   SessionAccountState
	EndsAt  time.Time
	// RemovingSince is when it was first to be removed; nil: it is not.
	RemovingSince *time.Time
	Attempts      int
	LastError     string // of the last removal that failed: a RemovalReason
	AlertedAt     *time.Time
}

// Stuck: its removal was tried, and failed.
func (a *SessionAccount) Stuck() bool { return a.State == SessionAccountRemoving && a.LastError != "" }

type SessionAccountState string

const (
	// SessionAccountCreating: it may exist or not. Whoever makes it has until the lease ends.
	SessionAccountCreating SessionAccountState = "creating"
	SessionAccountActive   SessionAccountState = "active"
	// SessionAccountRemoving: it may exist, and must not.
	SessionAccountRemoving SessionAccountState = "removing"
	// SessionAccountRemoved: the target confirmed it; the audit has not taken it yet.
	SessionAccountRemoved SessionAccountState = "removed"
)

const (
	// SessionAccountLease is how long the creation of one, or an attempt to remove it, keeps others off.
	SessionAccountLease = 2 * time.Minute
	// MaxPendingRemovals of an account: with as many removals that failed, it opens no session.
	MaxPendingRemovals = 10
	// MaxAccountsPerSession: each connection to the database has its own, kept until the session ends.
	MaxAccountsPerSession = 50
)

var sessionRole = regexp.MustCompile(`^ob_[0-9a-f]{32}$`)

// IsSessionRole says whether name is one this product gives.
func IsSessionRole(name string) bool { return sessionRole.MatchString(name) }

var (
	// ErrSessionEnded: the session of the scope is over. Nothing is made for it.
	ErrSessionEnded = errors.New("the session is over")
	// ErrTooManySessionAccounts: this session opened MaxAccountsPerSession connections already.
	ErrTooManySessionAccounts = errors.New("the session has opened as many connections to the database as one session may")
	// ErrTooManyRemovals: too many accounts of past sessions could not be removed from the target.
	ErrTooManyRemovals = errors.New("too many accounts of past sessions could not be removed from the database: no session opens until they are")
)

// SessionAccountRepository keeps what was made on the targets. A role is reserved before it is made, and
// forgotten once it is known not to exist.
type SessionAccountRepository interface {
	// ReserveSessionAccount writes a, creating, for the scope that asks for it. ErrSessionEnded when
	// EndSession was told of its session; ErrTooManyRemovals; ErrTooManySessionAccounts. The four are one step: a session that
	// ends meanwhile finds the role, or prevents it.
	ReserveSessionAccount(ctx context.Context, scopeToken string, a *SessionAccount) error
	// ActivateSessionAccount says that role exists; false when it is to be removed already.
	ActivateSessionAccount(ctx context.Context, role string) (bool, error)
	// RemoveSessionAccountNow makes the removal of role due at once.
	RemoveSessionAccountNow(ctx context.Context, role string) error
	// ForgetSessionAccount: role does not exist, and nothing is left to say of it.
	ForgetSessionAccount(ctx context.Context, role string) error
	// EndSession closes the scopes of the session and makes the removal of its accounts due; those it
	// returns can be removed now. One being created is left to whoever creates it, until its lease ends.
	EndSession(ctx context.Context, sessionID string) (roles []string, err error)
	// DueSessionAccounts are at most limit roles to look at, the longest waiting first.
	DueSessionAccounts(ctx context.Context, limit int) ([]string, error)
	// ClaimSessionAccount takes role, if it is due, for SessionAccountLease, and counts an attempt:
	// what is returned is to be removed, or was. Nil: it is not due, or another Vault has it.
	ClaimSessionAccount(ctx context.Context, role string) (*SessionAccount, error)
	// RemovalFailed keeps why, and when to try again. alerted: the administrators were just told.
	RemovalFailed(ctx context.Context, role, reason string, retryIn time.Duration, alerted bool) error
	// MarkSessionAccountRemoved: the target confirmed it. The audit is still to be told, at retryIn if
	// not by then.
	MarkSessionAccountRemoved(ctx context.Context, role string, retryIn time.Duration) error
	// UnknownSessionRoles are those of roles that are not kept here.
	UnknownSessionRoles(ctx context.Context, roles []string) ([]string, error)
	// ListSessionAccounts are at most limit of those accountID made, and how many there are: first those
	// that could not be removed, then by the end of their session.
	ListSessionAccounts(ctx context.Context, accountID string, limit int) ([]*SessionAccount, int, error)
	// StuckSessionAccounts is, for each of accountIDs that has some, how many could not be removed.
	StuckSessionAccounts(ctx context.Context, accountIDs []string) (map[string]int, error)
	// CountSessionAccounts is how many are kept, whatever their state.
	CountSessionAccounts(ctx context.Context) (int, error)
}
