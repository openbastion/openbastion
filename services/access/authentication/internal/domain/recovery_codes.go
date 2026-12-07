package domain

// Recovery codes (ADR-0177): one-time codes that replace the second factor once. Only their
// HMAC is kept, under a key the database does not hold.

import (
	"context"
	"time"
)

// MFARecoveryProof is the kind of the challenge that proves the second factor before codes are
// generated: it never ends a login, and a login's challenge never generates codes.
const MFARecoveryProof = "recovery_codes"

// RecoveryCodeState is what may be said of an account's codes: how many are left, since when.
type RecoveryCodeState struct {
	Remaining int
	CreatedAt time.Time // zero: the account has never had codes, or they were erased
}

// RecoveryCodeRepository keeps the codes' HMACs.
type RecoveryCodeRepository interface {
	// ReplaceRecoveryCodes erases every code of the account, used or not, and keeps hashes: one
	// transaction, so that the old codes never outlive the new ones.
	ReplaceRecoveryCodes(ctx context.Context, userID string, hashes [][]byte, now time.Time) error
	// ConsumeRecoveryCode marks the unused code of hash used, once: false when there is none (a
	// wrong code, a used one, or one taken at the same instant by another login).
	ConsumeRecoveryCode(ctx context.Context, userID string, hash []byte, now time.Time) (bool, error)
	RecoveryCodes(ctx context.Context, userID string) (RecoveryCodeState, error)
	// ResetRecoveryCodes erases them all (the administrator's `mfa reset`, ADR-0177 §8).
	ResetRecoveryCodes(ctx context.Context, userID string) error
}
