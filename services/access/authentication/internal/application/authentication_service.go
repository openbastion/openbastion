// Package application implements the Authentication Service's use cases.
// See docs/api/rest/openapi.yaml (POST /auth/login) and
// docs/api/grpc/README.md's RequestContext (§2),
// whose actor_user_id/actor_roles are resolved from VerifyToken.
package application

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

type PasswordHasher interface {
	Hash(password string) (string, error)
	Verify(encoded, password string) error
}

// TokenIssuer intentionally exchanges only plain values, not a shared
// struct, so this layer stays independent of how infrastructure encodes
// a token on the wire (see infrastructure.TokenIssuer's doc comment).
type TokenIssuer interface {
	Issue(userID, username string, roles []string, epoch int64, secondFactor bool, expiresAt time.Time) (token string, err error)
	Verify(token string) (userID, username string, roles []string, epoch int64, secondFactor bool, expiresAt time.Time, err error)
}

var ErrInvalidCredentials = errors.New("invalid username or password")

type AuthenticationService struct {
	users  domain.UserRepository
	hasher PasswordHasher
	tokens TokenIssuer
	ttl    time.Duration

	// Federated login (ADR-0035), one or more providers (ADR-0076); none = off.
	oidcProviders []oidcEntry
	samlProviders []samlEntry // ADR-0243
	samlLogins    domain.SAMLLoginRepository
	attempts      domain.LoginAttemptRepository
	now           func() time.Time

	// Directory login (ADR-0061), one or more directories (ADR-0076); none = off.
	directories []directoryEntry

	// The second factor (ADR-0062); nil mfa = off.
	mfaRoles map[string]bool
	mfa      domain.MFARepository
	sealer   SecretSealer
	// Recovery codes (ADR-0177); nil = off. recoveryStore is set even when they are off: a reset
	// erases the codes of a time they were on, which would stand again once they are turned back on.
	recovery      domain.RecoveryCodeRepository
	recoveryStore domain.RecoveryCodeRepository
	recoveryKey   []byte
	mfaActions    domain.MFAActionRepository

	// WebAuthn (ADR-0065); nil = TOTP only.
	webauthn WebAuthn
	// passkeys keeps the passkey logins under way (ADR-0176); nil = the passkey login is off.
	passkeys    domain.PasskeyChallengeRepository
	strictRoles map[string]bool

	// Trusted browser profiles (ADR-0178); zero days disables the feature.
	trustedDevices    domain.TrustedDeviceRepository
	trustedDeviceDays int

	// The audit (ADR-0064); nil writes nothing.
	audit    AuditEmitter
	refusals RefusalBudget

	// The lock of a login identifier (ADR-0181); nil = off.
	lockout       domain.LoginFailureRepository
	lockoutKey    []byte
	lockoutPolicy domain.LockoutPolicy

	// ADR-0179: an existing session may approve a number-matched login.
	loginApprovals      domain.LoginApprovalRepository
	pushApprovalEnabled bool

	// ADR-0229: the state and the roles of the accounts, and the audit events owed.
	admin    domain.UserAdministrationRepository
	accounts domain.AccountRepository
	// The directories read again between two logins (ADR-0229 §12, directory_resync.go).
	resyncs     domain.DirectoryResyncRepository
	resyncEvery time.Duration

	// ADR-0244 (scim.go): what the providers announce; no provider = off.
	scim          domain.SCIMRepository
	scimProviders []scimProvider
}

// WithClock replaces the clock; for tests.
func (s *AuthenticationService) WithClock(now func() time.Time) *AuthenticationService {
	s.now = now
	return s
}

func (s *AuthenticationService) clock() time.Time {
	if s.now != nil {
		return s.now().UTC()
	}
	return time.Now().UTC()
}

func NewAuthenticationService(users domain.UserRepository, hasher PasswordHasher, tokens TokenIssuer, ttl time.Duration) *AuthenticationService {
	return &AuthenticationService{users: users, hasher: hasher, tokens: tokens, ttl: ttl}
}

// Login implements POST /auth/login (docs/api/rest/openapi.yaml). It returns the same
// ErrInvalidCredentials whether the username doesn't exist or the
// password is wrong — never revealing which, a basic enumeration
// defense.
func (s *AuthenticationService) Login(ctx context.Context, username, password string) (string, time.Duration, error) {
	return s.LoginWithTrustedDevice(ctx, username, password, "")
}

// LoginWithTrustedDevice checks a browser cookie only after the password has been verified.
func (s *AuthenticationService) LoginWithTrustedDevice(ctx context.Context, username, password, trustedCookie string) (token string, expiresIn time.Duration, err error) {
	// A locked identifier is refused before its account is looked up (ADR-0181 §4): the same answer
	// with or without one, and a right password alone changes nothing. Only a trusted device of the
	// account it names passes the lock, with the right password (§5, lockout_trusted.go).
	if err := s.checkLock(ctx, domain.SourceLocal, username); err != nil {
		var locked *LockedError
		if errors.As(err, &locked) && trustedCookie != "" {
			return s.loginLocalThroughLock(ctx, username, password, trustedCookie, locked) // ADR-0181 §5
		}
		return "", 0, err
	}
	u, err := s.users.GetByUsername(ctx, username)
	if err != nil {
		s.refused(ctx, username, s.loginDetails(domain.SourceLocal, ""))
		return "", 0, s.refuse(ctx, domain.SourceLocal, username, "", ErrInvalidCredentials)
	}
	// An account a provider or a directory vouches for has no password here (ADR-0035, ADR-0061).
	// An empty source is a local account of before ADR-0035.
	if (u.IdentitySource != "" && u.IdentitySource != domain.SourceLocal) || u.PasswordHash == "" {
		s.refused(ctx, username, s.loginDetails(domain.SourceLocal, ""))
		return "", 0, s.refuse(ctx, domain.SourceLocal, username, "", ErrInvalidCredentials)
	}
	if err := s.hasher.Verify(u.PasswordHash, password); err != nil {
		s.refused(ctx, username, s.loginDetails(domain.SourceLocal, ""))
		return "", 0, s.refuse(ctx, domain.SourceLocal, username, u.Username, ErrInvalidCredentials)
	}
	// A role that requires the second factor: a challenge, not a token (ADR-0062).
	token, expiresIn, err = s.tokenOrChallengeWithTrustedDevice(ctx, u, u.Roles, domain.SourceLocal, u.Username, trustedCookie)
	if errors.Is(err, ErrAccountDisabled) { // answered and counted as a wrong password (ADR-0229 §1)
		s.refused(ctx, username, becauseDisabled(s.loginDetails(domain.SourceLocal, "")))
		return "", 0, s.refuse(ctx, domain.SourceLocal, username, u.Username, ErrInvalidCredentials)
	}
	return token, expiresIn, err
}

func randomID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}
