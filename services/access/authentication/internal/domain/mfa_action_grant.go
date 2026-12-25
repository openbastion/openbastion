package domain

import (
	"context"
	"encoding/hex"
	"errors"
	"time"
)

var (
	ErrInvalidMFAActionGrant = errors.New("invalid MFA action grant")
	ErrMFAActionGrantExists  = errors.New("MFA action grant already exists")
)

// MFAActionGrant is a one-time proof that a user completed a fresh second factor
// for one exact privileged-session action. Hash contains SHA-256 of the opaque
// random grant, never the grant itself.
type MFAActionGrant struct {
	Hash      []byte
	UserID    string
	SessionID string
	AccountID string
	Protocol  string
	Action    string
	ExpiresAt time.Time
}

// MFAActionGrantBinding is the expected context supplied when a grant is consumed.
// It deliberately has no expiry field: expiry is authoritative in the store.
type MFAActionGrantBinding struct {
	UserID    string
	SessionID string
	AccountID string
	Protocol  string
	Action    string

	// Target and RequestDigest bind an action on an account (ADR-0229 §9) or on a policy (ADR-0231)
	// instead of a session: what it is done to — a user id, the name of the account to create, or a
	// policy id — and the SHA-256, in hexadecimal, of everything that is asked.
	Target        string
	RequestDigest string
}

// The actions on an account that a second factor must prove again (ADR-0229 §9).
const (
	ActionUserCreate = "directory:user:create"
	ActionUserUpdate = "directory:user:update"
	ActionUserEnable = "directory:user:enable"
	ActionUserReset  = "directory:user:reset"
)

// ActionPolicyWithdraw gives an access back, when the policy is a deny (ADR-0231 §6).
const ActionPolicyWithdraw = "authz:policy:withdraw"

// ActionPolicyCreate gives an access, when the policy is an allow (ADR-0232).
const ActionPolicyCreate = "authz:policy:create"

// OnPolicy: the action is on an access policy.
func (b MFAActionGrantBinding) OnPolicy() bool {
	return b.Action == ActionPolicyWithdraw || b.Action == ActionPolicyCreate
}

// OnAccount: the action is on an account, not in a session.
func (b MFAActionGrantBinding) OnAccount() bool {
	switch b.Action {
	case ActionUserCreate, ActionUserUpdate, ActionUserEnable, ActionUserReset:
		return true
	}
	return false
}

// Validate admits the action of a session, or an action on an account or a policy, and never a mix: what the
// Session Broker may ask cannot stand for the other, and no grant is ever kept for it.
func (b MFAActionGrantBinding) Validate() error {
	if b.OnAccount() || b.OnPolicy() {
		digest, err := hex.DecodeString(b.RequestDigest)
		if err != nil || len(digest) != 32 || !validGrantField(b.UserID) || !validGrantField(b.Target) ||
			b.SessionID != "" || b.AccountID != "" || b.Protocol != "" {
			return ErrInvalidMFAActionGrant
		}
		return nil
	}
	if b.Target != "" || b.RequestDigest != "" {
		return ErrInvalidMFAActionGrant
	}
	if !validGrantField(b.UserID) || !validGrantField(b.SessionID) || !validGrantField(b.AccountID) {
		return ErrInvalidMFAActionGrant
	}
	switch b.Protocol {
	case "ssh", "vnc", "rdp":
	default:
		return ErrInvalidMFAActionGrant
	}
	switch b.Action {
	case "secret:inject", "secret:paste", "session:observe", "session:takeover":
	default:
		return ErrInvalidMFAActionGrant
	}
	return nil
}

// Validate checks the stored grant, including the SHA-256 digest and expiration.
func (g MFAActionGrant) Validate() error {
	if len(g.Hash) != 32 || g.ExpiresAt.IsZero() {
		return ErrInvalidMFAActionGrant
	}
	return (MFAActionGrantBinding{
		UserID: g.UserID, SessionID: g.SessionID, AccountID: g.AccountID,
		Protocol: g.Protocol, Action: g.Action,
	}).Validate()
}

func validGrantField(value string) bool {
	return value != "" && len(value) <= 256
}

// MFAActionGrantRepository stores only grant hashes. ConsumeActionGrant must be
// atomic across all service replicas and must return true for at most one caller.
type MFAActionGrantRepository interface {
	SaveActionGrant(ctx context.Context, grant MFAActionGrant) error
	ConsumeActionGrant(ctx context.Context, hash []byte, expected MFAActionGrantBinding, now time.Time) (bool, error)
}
