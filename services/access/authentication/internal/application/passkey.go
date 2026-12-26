package application

// A passkey signs in without a password (ADR-0176): a discoverable WebAuthn credential, enrolled
// with the user's verification required, whose assertion proves two factors that resist phishing —
// the authenticator held, and the PIN or biometric that unlocked it. Off by default.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

const (
	// PasskeyChallengeTTL bounds a passkey login, from its start to its answer.
	PasskeyChallengeTTL = 5 * time.Minute
	// MaxPasskeyChallenges bounds the passkey logins under way: a start names no account, so
	// beyond the Gateway's budget per address, this bounds what many addresses could keep.
	MaxPasskeyChallenges = 10000
	// ActionLoginPasskey: a token after a passkey, alone (ADR-0176 §6).
	ActionLoginPasskey = "auth.login_passkey"
	// KindPasskey and KindSecurityKey are what an enrollment asks for (ADR-0176 §2).
	KindPasskey     = domain.KeyPasskey
	KindSecurityKey = domain.KeySecurityKey
)

var (
	// ErrPasskeyOff: WEBAUTHN_PASSKEY_LOGIN is not on.
	ErrPasskeyOff = errors.New("passkey login is not configured")
	// ErrPasskeyRejected: the passkey login cannot be trusted. One refusal for every cause, so
	// that it says nothing of which accounts or keys exist.
	ErrPasskeyRejected = errors.New("the passkey was refused")
	// ErrKind: an enrollment asked for a kind of key that is not one.
	ErrKind = errors.New("unknown kind of key")
)

// PasskeyLookup is the account of a credential, as a passkey's assertion names it: its
// identifier, and the user handle the authenticator kept.
type PasskeyLookup func(credentialID, userHandle []byte) (WebAuthnUser, error)

// DirectoryLookup is a directory that can read an account again without its password, with the
// directory's own service account (ADR-0176 §4): ErrDirectoryRejected when the entry is gone or
// disabled.
type DirectoryLookup interface {
	Lookup(ctx context.Context, stableID string) (DirectoryIdentity, error)
}

// WithPasskeyLogin turns the passkey login on (ADR-0176 §1). It needs WebAuthn and the second
// factor's repository; cmd/authentication refuses to start without them.
func (s *AuthenticationService) WithPasskeyLogin(repo domain.PasskeyChallengeRepository) *AuthenticationService {
	s.passkeys = repo
	return s
}

// PasskeyLoginEnabled says whether a passkey signs in.
func (s *AuthenticationService) PasskeyLoginEnabled() bool {
	return s.passkeys != nil && s.webauthn != nil && s.mfa != nil
}

// enrollmentKind reads the kind an enrollment asks for: "" is a security key; a passkey only when
// the passkey login is on, since it would sign in nowhere else.
func (s *AuthenticationService) enrollmentKind(kind string) (string, error) {
	switch kind {
	case "", KindSecurityKey:
		return KindSecurityKey, nil
	case KindPasskey:
		if !s.PasskeyLoginEnabled() {
			return "", ErrPasskeyOff
		}
		return KindPasskey, nil
	default:
		return "", ErrKind
	}
}

// PasskeyStart is what POST /auth/passkey/start gives out.
type PasskeyStart struct {
	Challenge string
	ExpiresIn time.Duration
	WebAuthn  json.RawMessage // the options of navigator.credentials.get
}

// StartPasskeyLogin implements POST /auth/passkey/start: a challenge bound to no account, valid
// PasskeyChallengeTTL, used once; the options carry no allowCredentials.
func (s *AuthenticationService) StartPasskeyLogin(ctx context.Context) (PasskeyStart, error) {
	if !s.PasskeyLoginEnabled() {
		return PasskeyStart{}, ErrPasskeyOff
	}
	options, session, err := s.webauthn.BeginPasskeyLogin()
	if err != nil {
		return PasskeyStart{}, err
	}
	challenge, err := random32()
	if err != nil {
		return PasskeyStart{}, err
	}
	now := s.clock()
	c := domain.PasskeyChallenge{Hash: digest(challenge), Session: session, ExpiresAt: now.Add(PasskeyChallengeTTL)}
	if err := s.passkeys.SavePasskeyChallenge(ctx, c, now, MaxPasskeyChallenges); err != nil {
		return PasskeyStart{}, err
	}
	return PasskeyStart{Challenge: challenge, ExpiresIn: PasskeyChallengeTTL, WebAuthn: options}, nil
}

// VerifyPasskeyLogin implements POST /auth/passkey/verify (ADR-0176 §4): the assertion of a
// passkey, for this challenge, signs its account in — with the roles of a local account, or those
// its directory gives it now. The login is written to the audit before the token exists.
func (s *AuthenticationService) VerifyPasskeyLogin(ctx context.Context, challenge string, response []byte) (string, time.Duration, error) {
	if !s.PasskeyLoginEnabled() {
		return "", 0, ErrPasskeyOff
	}
	if challenge == "" || len(challenge) > 128 {
		return "", 0, s.passkeyRefused(ctx, nil)
	}
	c, err := s.passkeys.TakePasskeyChallenge(ctx, digest(challenge), s.clock())
	if errors.Is(err, domain.ErrChallengeNotFound) {
		return "", 0, s.passkeyRefused(ctx, nil)
	}
	if err != nil {
		return "", 0, err
	}

	// The lookup runs inside the verification: what it finds is kept here, and a repository that
	// fails is told apart from a key that is not a passkey.
	var (
		owner     *domain.User
		held      domain.WebAuthnCredential
		lookupErr error
	)
	lookup := func(credentialID, userHandle []byte) (WebAuthnUser, error) {
		userID, key, err := s.mfa.WebAuthnCredentialByID(ctx, credentialID)
		if errors.Is(err, domain.ErrCredentialNotFound) {
			return WebAuthnUser{}, ErrPasskeyRejected
		}
		if err != nil {
			lookupErr = err
			return WebAuthnUser{}, err
		}
		u, err := s.users.GetByID(ctx, userID)
		if errors.Is(err, domain.ErrUserNotFound) {
			return WebAuthnUser{}, ErrPasskeyRejected
		}
		if err != nil {
			lookupErr = err
			return WebAuthnUser{}, err
		}
		owner = u
		// A security key is a second factor only; and the handle the authenticator kept must be
		// the account that holds the key (go-webauthn checks it too).
		if key.Kind != domain.KeyPasskey || !bytes.Equal(userHandle, []byte(userID)) {
			return WebAuthnUser{}, ErrPasskeyRejected
		}
		held = key
		return WebAuthnUser{Handle: []byte(u.ID), Name: u.Username, Display: u.DisplayName, Keys: []domain.WebAuthnCredential{key}}, nil
	}
	key, cloned, err := s.webauthn.FinishPasskeyLogin(c.Session, response, lookup)
	if lookupErr != nil {
		return "", 0, lookupErr
	}
	if err != nil || held.ID == nil {
		return "", 0, s.passkeyRefused(ctx, owner)
	}
	if cloned {
		return "", 0, s.passkeyRefused(ctx, owner)
	}
	if owner.DisabledAt != nil {
		return "", 0, s.passkeyRefusedWith(ctx, owner, reasonAccountDisabled)
	}
	roles, err := s.passkeyRoles(ctx, owner)
	if errors.Is(err, ErrPasskeyRejected) {
		return "", 0, s.passkeyRefused(ctx, owner)
	}
	if err != nil {
		return "", 0, err
	}
	key.LastUsedAt = s.clock()
	if err := s.mfa.UpdateWebAuthnCredential(ctx, owner.ID, key); err != nil {
		return "", 0, err
	}
	token, ttl, err := s.issueWith(ctx, owner, roles, ActionLoginPasskey, true,
		map[string]string{"device": deviceID(held.ID), "device_name": held.Name})
	if errors.Is(err, ErrAccountDisabled) {
		return "", 0, s.passkeyRefusedWith(ctx, owner, reasonAccountDisabled)
	}
	return token, ttl, err
}

// passkeyRoles are the roles a passkey signs u in with (ADR-0176 §4): a local account's own; a
// directory account's, read again from its directory with the service account, which also says
// whether the entry still exists and is not disabled; an OIDC account is refused, so that its
// provider keeps the power to disable it.
func (s *AuthenticationService) passkeyRoles(ctx context.Context, u *domain.User) ([]string, error) {
	switch u.IdentitySource {
	case "", domain.SourceLocal:
		return u.Roles, nil
	case domain.SourceLDAP:
	default:
		return nil, ErrPasskeyRejected
	}
	var d *directoryEntry
	for i := range s.directories {
		if s.directories[i].accounts == u.IdentityProvider {
			d = &s.directories[i]
			break
		}
	}
	if d == nil { // its directory is no longer configured: nobody vouches for it
		return nil, ErrPasskeyRejected
	}
	lookup, ok := d.directory.(DirectoryLookup)
	if !ok {
		return nil, ErrPasskeyRejected
	}
	id, err := lookup.Lookup(ctx, u.ExternalSubject)
	if errors.Is(err, ErrDirectoryRejected) {
		return nil, ErrPasskeyRejected
	}
	if err != nil {
		return nil, fmt.Errorf("the directory cannot vouch for a passkey's account now: %w", err)
	}
	if id.ID != u.ExternalSubject {
		return nil, ErrPasskeyRejected
	}
	roles := d.roles.Roles(id.Groups)
	if len(roles) == 0 {
		return nil, ErrPasskeyRejected
	}
	display := id.Name
	if display == "" {
		display = u.DisplayName
	}
	if err := s.users.UpdateIdentity(ctx, u.ID, display, roles); err != nil {
		return nil, err
	}
	u.DisplayName, u.Roles = display, roles
	return roles, nil
}

// passkeyRefused writes the refusal at best — naming the account when the assertion named a known
// one — and refuses, always alike.
func (s *AuthenticationService) passkeyRefused(ctx context.Context, owner *domain.User) error {
	return s.passkeyRefusedWith(ctx, owner, "")
}

func (s *AuthenticationService) passkeyRefusedWith(ctx context.Context, owner *domain.User, reason string) error {
	details := map[string]string{"method": "passkey"}
	if reason != "" {
		details["reason"] = reason
	}
	name := ""
	if owner != nil {
		for k, v := range s.loginDetails(owner.IdentitySource, owner.IdentityProvider) {
			details[k] = v
		}
		name = owner.Username
	}
	s.refused(ctx, name, details)
	return ErrPasskeyRejected
}
