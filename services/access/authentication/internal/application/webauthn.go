package application

// WebAuthn, the second factor that resists phishing (ADR-0065): each signature is bound to the
// origin the browser saw. A second factor beside TOTP; for the roles declared strict, the only one
// that counts.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

// MaxWebAuthnKeys bounds the security keys of one account.
const MaxWebAuthnKeys = 5

// The factors, as the challenge names them.
const (
	FactorTOTP     = "totp"
	FactorWebAuthn = "webauthn"
	FactorPush     = "push" // ADR-0179: approval from an already authenticated session
)

// WebAuthnUser is what a ceremony needs of an account.
type WebAuthnUser struct {
	Handle        []byte // the user handle: the account's id, never its name
	Name, Display string
	Keys          []domain.WebAuthnCredential
}

// WebAuthn is the port to the ceremonies' verifier. Options are what the browser is given;
// session is what must come back with the answer; response is the browser's answer as it sent it.
type WebAuthn interface {
	BeginLogin(u WebAuthnUser) (options json.RawMessage, session []byte, err error)
	// FinishLogin verifies the assertion — origin, rpId, user presence, challenge, signature by a key
	// of u — and returns the key as it is after it; cloned is true when its counter went back.
	FinishLogin(u WebAuthnUser, session, response []byte) (key domain.WebAuthnCredential, cloned bool, err error)
	// BeginRegistration asks for a key of kind (ADR-0176 §2): a passkey requires a discoverable
	// credential and the user's verification. FinishRegistration returns the key with its kind,
	// and refuses a passkey whose authenticator did not say its user was present and verified.
	BeginRegistration(u WebAuthnUser, kind string) (options json.RawMessage, session []byte, err error)
	FinishRegistration(u WebAuthnUser, session, response []byte) (domain.WebAuthnCredential, error)
	// BeginPasskeyLogin and FinishPasskeyLogin are the login that names no account (ADR-0176 §3):
	// the user's presence and verification required, the account found by lookup.
	BeginPasskeyLogin() (options json.RawMessage, session []byte, err error)
	FinishPasskeyLogin(session, response []byte, lookup PasskeyLookup) (key domain.WebAuthnCredential, cloned bool, err error)
}

// WithWebAuthn adds WebAuthn as a second factor; for strict roles, the only one that counts.
func (s *AuthenticationService) WithWebAuthn(w WebAuthn, strictRoles []string) *AuthenticationService {
	s.webauthn = w
	s.strictRoles = map[string]bool{}
	for _, r := range strictRoles {
		s.strictRoles[r] = true
	}
	return s
}

// strict says whether roles hold one for which only WebAuthn counts.
func (s *AuthenticationService) strict(roles []string) bool {
	for _, r := range roles {
		if s.strictRoles[r] {
			return true
		}
	}
	return false
}

func (s *AuthenticationService) webauthnUser(ctx context.Context, userID string) (WebAuthnUser, *domain.User, error) {
	u, err := s.users.GetByID(ctx, userID)
	if err != nil {
		return WebAuthnUser{}, nil, err
	}
	keys, err := s.mfa.WebAuthnCredentials(ctx, userID)
	if err != nil {
		return WebAuthnUser{}, nil, err
	}
	return WebAuthnUser{Handle: []byte(u.ID), Name: u.Username, Display: u.DisplayName, Keys: keys}, u, nil
}

// VerifyWebAuthn implements POST /auth/mfa/webauthn/verify: an assertion by a key of the account,
// for this challenge's ceremony, ends the login. A key whose counter went back is refused (a clone).
func (s *AuthenticationService) VerifyWebAuthn(ctx context.Context, challenge string, response []byte) (string, time.Duration, error) {
	c, err := s.liveChallenge(ctx, challenge, domain.MFAVerify)
	if err != nil {
		return "", 0, err
	}
	if s.webauthn == nil || c.WebAuthnSession == nil {
		return "", 0, s.fail(ctx, c)
	}
	wu, _, err := s.webauthnUser(ctx, c.UserID)
	if err != nil {
		return "", 0, err
	}
	key, cloned, err := s.webauthn.FinishLogin(wu, c.WebAuthnSession, response)
	if err != nil {
		return "", 0, s.fail(ctx, c)
	}
	if cloned {
		log.Printf("authentication: a security key of %q answered with a counter that went back: refused, as a clone would be", c.LoginName)
		return "", 0, s.fail(ctx, c)
	}
	key.LastUsedAt = s.clock()
	if err := s.mfa.UpdateWebAuthnCredential(ctx, c.UserID, key); err != nil {
		return "", 0, err
	}
	return s.finish(ctx, c, ActionLoginWebAuthn)
}

// AddWebAuthnKey implements POST /auth/mfa/webauthn/keys/add (ADR-0066): with both the signature of
// a key the account holds, on this challenge, and an administrator's enrollment code for it, the
// challenge becomes the registration of one more key — once, and it no longer logs in. It returns
// the creation options; ConfirmWebAuthnEnrollment ends it. Either proof alone is refused.
func (s *AuthenticationService) AddWebAuthnKey(ctx context.Context, challenge string, response []byte, enrollmentCode, kind string) (json.RawMessage, error) {
	kind, err := s.enrollmentKind(kind)
	if err != nil {
		return nil, err
	}
	c, err := s.liveChallenge(ctx, challenge, domain.MFAVerify)
	if err != nil {
		return nil, err
	}
	if s.webauthn == nil || c.WebAuthnSession == nil {
		return nil, s.fail(ctx, c)
	}
	codeHash := digest(normalizeEnrollmentCode(enrollmentCode))
	ok, err := s.mfa.EnrollmentCodeMatches(ctx, c.LoginSource, c.LoginName, codeHash, s.clock())
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, s.fail(ctx, c)
	}
	wu, _, err := s.webauthnUser(ctx, c.UserID)
	if err != nil {
		return nil, err
	}
	key, cloned, err := s.webauthn.FinishLogin(wu, c.WebAuthnSession, response)
	if err != nil || cloned {
		return nil, s.fail(ctx, c)
	}
	key.LastUsedAt = s.clock()
	if err := s.mfa.UpdateWebAuthnCredential(ctx, c.UserID, key); err != nil {
		return nil, err
	}
	if len(wu.Keys) >= MaxWebAuthnKeys {
		return nil, s.fail(ctx, c)
	}
	options, session, err := s.webauthn.BeginRegistration(wu, kind)
	if err != nil {
		return nil, err
	}
	converted, err := s.mfa.ToRegistration(ctx, c.Hash, session, codeHash)
	if err != nil {
		return nil, err
	}
	if !converted { // used meanwhile, by a login or another addition
		return nil, ErrMFARejected
	}
	return options, nil
}

// KeyInfo is what an administrator sees of a security key (ADR-0066).
type KeyInfo struct {
	ID         []byte
	Name       string // ADR-0175
	Kind       string // ADR-0176: security-key or passkey
	CreatedAt  time.Time
	LastUsedAt time.Time
}

// keyKind is the kind of k as shown: a key enrolled before ADR-0176 is a security key.
func keyKind(kind string) string {
	if kind == "" {
		return domain.KeySecurityKey
	}
	return kind
}

// ErrUnknownKey: the account has no such key.
var ErrUnknownKey = errors.New("no such security key")

// WebAuthnKeys lists the security keys of an account, for the administrator's `mfa keys`.
func (s *AuthenticationService) WebAuthnKeys(ctx context.Context, username string) ([]KeyInfo, error) {
	if s.mfa == nil {
		return nil, ErrMFAOff
	}
	u, err := s.users.GetByUsername(ctx, username)
	if err != nil {
		return nil, ErrUnknownAccount
	}
	keys, err := s.mfa.WebAuthnCredentials(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	out := make([]KeyInfo, 0, len(keys))
	for _, k := range keys {
		out = append(out, KeyInfo{ID: k.ID, Name: k.Name, Kind: keyKind(k.Kind), CreatedAt: k.CreatedAt, LastUsedAt: k.LastUsedAt})
	}
	return out, nil
}

// RevokeWebAuthnKey implements the administrator's `mfa revoke-key`: written to the audit first
// (no audit, no revocation), then one key is forgotten; the others stay.
func (s *AuthenticationService) RevokeWebAuthnKey(ctx context.Context, actor, username string, id []byte) error {
	if s.mfa == nil {
		return ErrMFAOff
	}
	u, err := s.users.GetByUsername(ctx, username)
	if err != nil {
		return ErrUnknownAccount
	}
	keys, err := s.mfa.WebAuthnCredentials(ctx, u.ID)
	if err != nil {
		return err
	}
	held := false
	for _, k := range keys {
		held = held || bytes.Equal(k.ID, id)
	}
	if !held {
		return ErrUnknownKey
	}
	if err := s.record(ctx, actor, ActionMFAWebAuthnRevoked, "account", u.Username+"/"+base64.RawURLEncoding.EncodeToString(id)); err != nil {
		return err
	}
	if _, err := s.mfa.RevokeWebAuthnCredential(ctx, u.ID, id); err != nil {
		return err
	}
	return nil
}

// ConfirmWebAuthnEnrollment implements POST /auth/mfa/webauthn/enroll/confirm: the browser's new key,
// for the registration this challenge started, becomes the account's; the enrollment code is
// burned, the registration written to the audit first, and the login ends. deviceName, optional,
// is the key's name (ADR-0175): out of bounds, it is refused before anything is used.
func (s *AuthenticationService) ConfirmWebAuthnEnrollment(ctx context.Context, challenge string, response []byte, deviceName string) (string, time.Duration, error) {
	name, err := NormalizeDeviceName(deviceName)
	if err != nil {
		return "", 0, err
	}
	c, err := s.liveChallenge(ctx, challenge, domain.MFAEnroll)
	if err != nil {
		return "", 0, err
	}
	if s.webauthn == nil || c.WebAuthnSession == nil {
		return "", 0, s.fail(ctx, c)
	}
	wu, u, err := s.webauthnUser(ctx, c.UserID)
	if err != nil {
		return "", 0, err
	}
	key, err := s.webauthn.FinishRegistration(wu, c.WebAuthnSession, response)
	if err != nil {
		return "", 0, s.fail(ctx, c)
	}
	key.CreatedAt, key.Name = s.clock(), name
	took, err := s.mfa.TakeEnrollmentCode(ctx, c.LoginSource, c.LoginName, c.EnrollmentCodeHash, s.clock())
	if err != nil {
		return "", 0, err
	}
	if !took {
		_ = s.mfa.DeleteChallenge(ctx, c.Hash)
		return "", 0, ErrMFARejected
	}
	if err := s.record(ctx, u.ID, ActionMFAWebAuthnRegistered, "account", u.Username); err != nil {
		return "", 0, err
	}
	added, err := s.mfa.AddWebAuthnCredential(ctx, c.UserID, key, MaxWebAuthnKeys)
	if err != nil {
		return "", 0, err
	}
	if !added { // the account holds MaxWebAuthnKeys already, or the key is known
		_ = s.mfa.DeleteChallenge(ctx, c.Hash)
		return "", 0, ErrMFARejected
	}
	return s.finish(ctx, c, ActionLoginWebAuthn)
}
