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
	Issue(userID, username string, roles []string, expiresAt time.Time) (token string, err error)
	Verify(token string) (userID, username string, roles []string, expiresAt time.Time, err error)
}

var ErrInvalidCredentials = errors.New("invalid username or password")

type AuthenticationService struct {
	users  domain.UserRepository
	hasher PasswordHasher
	tokens TokenIssuer
	ttl    time.Duration

	// Federated login (ADR-0035), one or more providers (ADR-0076); none = off.
	oidcProviders []oidcEntry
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

// CreateUser onboards a local account. Real deployments delegate identity
// to LDAP/AD/Entra ID/OIDC/SAML or SCIM provisioning (docs/architecture/system-overview.md); MVP
// scope is OIDC-or-local (docs/roadmap.md §2) — this covers the local half, which
// this sandbox exercises directly since no external OIDC provider is
// reachable here either.
func (s *AuthenticationService) CreateUser(ctx context.Context, username, displayName, password string, roles []string) (*domain.User, error) {
	hash, err := s.hasher.Hash(password)
	if err != nil {
		return nil, err
	}
	u := &domain.User{ID: randomID("user"), Username: username, DisplayName: displayName, PasswordHash: hash, Roles: roles, IdentitySource: domain.SourceLocal}
	if err := s.users.Create(ctx, u); err != nil {
		return nil, err
	}
	return u, nil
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
	return s.tokenOrChallengeWithTrustedDevice(ctx, u, u.Roles, domain.SourceLocal, u.Username, trustedCookie)
}

// VerifyToken is what the API Gateway calls on every authenticated
// request to resolve the caller's identity — the Gateway trusts only
// this, never anything a client claims about itself in a request body
// (docs/api/grpc/README.md §2, RequestContext.actor_user_id/actor_roles).
func (s *AuthenticationService) VerifyToken(ctx context.Context, token string) (userID, username string, roles []string, err error) {
	userID, username, roles, _, err = s.tokens.Verify(token)
	return userID, username, roles, err
}

func randomID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}
