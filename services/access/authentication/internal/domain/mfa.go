package domain

// The second factor of ADR-0062: TOTP secrets, the challenges of a login in two steps, and the
// enrollment codes an administrator issues.

import (
	"context"
	"errors"
	"time"
)

// The kinds of challenge, as the client reads them.
const (
	MFAVerify = "required"            // the account has a secret: a code is asked
	MFAEnroll = "enrollment_required" // it has none: an administrator's enrollment code, then a code
)

// ErrChallengeNotFound: no challenge has this hash — never made, used, exhausted, or forged.
var ErrChallengeNotFound = errors.New("no such challenge")

// MFAChallenge is the second step of a login whose password was right. Its value is never kept:
// only its SHA-256.
type MFAChallenge struct {
	Hash                   []byte
	UserID                 string
	Roles                  []string // computed when the password was checked; the token gets them
	Kind                   string   // MFAVerify or MFAEnroll
	LoginSource, LoginName string   // what an enrollment code is issued for (ADR-0062 §4)
	PendingSecret          []byte   // enrollment: the secret given out, sealed, until a code confirms it
	EnrollmentCodeHash     []byte   // enrollment: the code that was shown, burned at the confirmation
	// WebAuthnSession is the ceremony under way (ADR-0065): the login's assertion options when the
	// challenge is made, or the registration's once an enrollment code started one.
	WebAuthnSession []byte
	Attempts        int
	PushRequests    int // ADR-0179: at most three approval requests per login challenge
	ExpiresAt       time.Time
}

// MFARepository keeps what the second factor needs.
type MFARepository interface {
	SaveChallenge(ctx context.Context, c MFAChallenge) error
	GetChallenge(ctx context.Context, hash []byte) (MFAChallenge, error)
	// FailChallenge counts one failed attempt; at max the challenge is deleted (gone is true).
	FailChallenge(ctx context.Context, hash []byte, max int) (gone bool, err error)
	// SetPendingSecret records the secret given out and the enrollment code shown, once: a
	// challenge that already has a pending secret is left as it is (false).
	SetPendingSecret(ctx context.Context, hash, sealed, codeHash []byte) (bool, error)
	DeleteChallenge(ctx context.Context, hash []byte) error

	// TOTP returns the account's sealed secret (nil if none) and the last step accepted.
	TOTP(ctx context.Context, userID string) (sealed []byte, lastStep int64, err error)
	// SetTOTP gives the account its secret, step being the one of the code that confirmed it.
	SetTOTP(ctx context.Context, userID string, sealed []byte, step int64) error
	// AdvanceTOTPStep takes step if it is after the last one accepted (compare-and-swap): a code
	// is used once, even by two logins at the same instant.
	AdvanceTOTPStep(ctx context.Context, userID string, step int64) (bool, error)
	ResetTOTP(ctx context.Context, userID string) error

	// SetPendingWebAuthn records the registration ceremony started and the enrollment code shown,
	// once: a challenge with a pending secret or ceremony is left as it is (false).
	SetPendingWebAuthn(ctx context.Context, hash, session, codeHash []byte) (bool, error)
	// WebAuthnCredentials are the account's security keys (ADR-0065).
	WebAuthnCredentials(ctx context.Context, userID string) ([]WebAuthnCredential, error)
	// AddWebAuthnCredential keeps a new key; false when the account holds max already, or the key
	// is known.
	AddWebAuthnCredential(ctx context.Context, userID string, c WebAuthnCredential, max int) (bool, error)
	// UpdateWebAuthnCredential keeps what a login changed (its counter, its flags).
	UpdateWebAuthnCredential(ctx context.Context, userID string, c WebAuthnCredential) error
	// ResetWebAuthn forgets the account's keys.
	ResetWebAuthn(ctx context.Context, userID string) error
	// ToRegistration turns a verify challenge into the registration of one more key (ADR-0066),
	// once: false when the challenge is not a verify challenge any more.
	ToRegistration(ctx context.Context, hash, session, codeHash []byte) (bool, error)
	// RevokeWebAuthnCredential forgets one key of the account; false when it has no such key.
	RevokeWebAuthnCredential(ctx context.Context, userID string, id []byte) (bool, error)
	// RenameWebAuthnCredential gives one key of the account its name (ADR-0175); false when it has
	// no such key. The name is not checked here: the application normalizes and bounds it.
	RenameWebAuthnCredential(ctx context.Context, userID string, id []byte, name string) (bool, error)
	// WebAuthnCredentialByID is the key of this credential identifier, and the account that holds
	// it (ADR-0176: a passkey names no account); ErrCredentialNotFound when none does.
	WebAuthnCredentialByID(ctx context.Context, id []byte) (userID string, c WebAuthnCredential, err error)

	// PutEnrollmentCode keeps the code for source/name, replacing any earlier one.
	PutEnrollmentCode(ctx context.Context, source, name string, hash []byte, expiresAt time.Time) error
	// EnrollmentCodeMatches says whether hash is source/name's code, still valid.
	EnrollmentCodeMatches(ctx context.Context, source, name string, hash []byte, now time.Time) (bool, error)
	// TakeEnrollmentCode removes source/name's code if it is hash and still valid; false otherwise.
	TakeEnrollmentCode(ctx context.Context, source, name string, hash []byte, now time.Time) (bool, error)
}

// ErrCredentialNotFound: no account holds a key of this credential identifier.
var ErrCredentialNotFound = errors.New("no such credential")

// The kinds of WebAuthn key (ADR-0176).
const (
	// KeySecurityKey is a second factor, after a password (ADR-0065).
	KeySecurityKey = "security-key"
	// KeyPasskey is a discoverable credential enrolled with user verification required: it signs
	// in alone, and is a second factor too.
	KeyPasskey = "passkey"
)

// WebAuthnCredential is one security key of an account (ADR-0065): a public key, not a secret.
type WebAuthnCredential struct {
	ID         []byte // the credential ID the authenticator chose
	Data       []byte // the verifier's record of it (public key, flags, AAGUID), as it keeps it
	SignCount  uint32
	CreatedAt  time.Time
	LastUsedAt time.Time // the last login it signed (ADR-0066); zero if none yet
	// Name is what its holder calls it (ADR-0175): empty when none was given. It decides nothing.
	Name string
	// Kind is KeySecurityKey or KeyPasskey (ADR-0176); empty is read as KeySecurityKey.
	Kind string
	// BackupEligible and BackedUp are the authenticator's BE and BS flags: a key that may be, or
	// is, copied by its provider to other devices (a synced passkey). Shown, never decisive.
	BackupEligible, BackedUp bool
}

// PasskeyChallenge is the start of a passkey login (ADR-0176 §3): bound to no account, it serves
// once, and only its SHA-256 is kept.
type PasskeyChallenge struct {
	Hash      []byte
	Session   []byte // the assertion ceremony, as the verifier keeps it
	ExpiresAt time.Time
}

// ErrPasskeyChallengesFull: too many passkey logins are under way to start one more.
var ErrPasskeyChallengesFull = errors.New("too many passkey logins under way")

// PasskeyChallengeRepository keeps the passkey logins under way, each until its answer, once.
type PasskeyChallengeRepository interface {
	// SavePasskeyChallenge keeps c, unless max live challenges are kept already
	// (ErrPasskeyChallengesFull); expired ones are forgotten first.
	SavePasskeyChallenge(ctx context.Context, c PasskeyChallenge, now time.Time, max int) error
	// TakePasskeyChallenge removes and returns the live challenge of hash; ErrChallengeNotFound
	// when there is none, it expired, or it was taken.
	TakePasskeyChallenge(ctx context.Context, hash []byte, now time.Time) (PasskeyChallenge, error)
}
