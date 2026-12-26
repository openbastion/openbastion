package application

// ADR-0181 §5: a locked identifier is passed by a right password together with a trusted device
// (ADR-0178) of the account it names — the holder keeps a way in while someone locks them out.
//
// The order is what keeps the lock a lock. The cookie is looked up first, by its hash, whatever
// account holds it; the password is checked only when the cookie is a live device of the local
// account the identifier names, and the directory asked only when it is a live device of one of
// that directory's accounts — which account the directory then names is settled when the device
// is used, bound to it. Every other case — no cookie, an unknown,
// expired or revoked one, another account's, a strict role's, a wrong password, a directory that
// refuses — gets the lock's own answer, the same one: the lock still tells nothing about the
// password nor about which accounts exist, and a made-up cookie cannot make the service ask the
// directory. A wrong password behind a live cookie still counts as a failure (ADR-0181 §2).
//
// A login through the lock does not clear the identifier's failures (unlike ADR-0181 §3 for an
// ordinary login): whoever is failing on purpose stays locked out while the holder signs in.

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

// lockedTrustedOwner returns the active account that holds cookie as a live trusted device, or
// nil. Only a well-formed cookie is looked up, and a strict role never has one that counts.
func (s *AuthenticationService) lockedTrustedOwner(ctx context.Context, cookie string) (*domain.User, error) {
	if s.trustedDevices == nil || s.trustedDeviceDays == 0 || cookie == "" || len(cookie) > 64 {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(cookie)
	if err != nil || len(raw) != 32 {
		return nil, nil
	}
	hash := sha256.Sum256(raw)
	device, ok, err := s.trustedDevices.TrustedDeviceOwner(ctx, hash[:], s.clock())
	if err != nil || !ok {
		return nil, err
	}
	u, err := s.activeUser(ctx, device.UserID)
	if err != nil || u == nil || s.strict(u.Roles) {
		return nil, err
	}
	return u, nil
}

// throughLock issues the token of a login that passed a lock with its trusted device. The device
// is used (and its last use written) only now, bound to the account, like any trusted login.
func (s *AuthenticationService) throughLock(ctx context.Context, u *domain.User, roles []string, username, cookie string, locked *LockedError) (string, time.Duration, error) {
	if s.strict(roles) {
		return "", 0, locked
	}
	device, ok, err := s.trustedDevices.UseTrustedDevice(ctx, u.ID, trustedCookieHash(cookie), s.clock())
	if err != nil {
		return "", 0, err
	}
	if !ok {
		return "", 0, locked
	}
	token, ttl, err := s.issueWith(ctx, u, roles, ActionLogin, false, map[string]string{
		"second_factor": "trusted_device", "device": trustedDeviceID(device.ID), "identifier_locked": "true"})
	if errors.Is(err, ErrAccountDisabled) { // disabled since its cookie was looked up (ADR-0229 §1)
		s.refused(ctx, username, becauseDisabled(s.loginDetails(u.IdentitySource, u.IdentityProvider)))
		return "", 0, locked
	}
	return token, ttl, err
}

func trustedCookieHash(cookie string) []byte {
	raw, _ := base64.RawURLEncoding.DecodeString(cookie)
	hash := sha256.Sum256(raw)
	return hash[:]
}

// loginLocalThroughLock is LoginWithTrustedDevice for a locked identifier.
func (s *AuthenticationService) loginLocalThroughLock(ctx context.Context, username, password, cookie string, locked *LockedError) (string, time.Duration, error) {
	owner, err := s.lockedTrustedOwner(ctx, cookie)
	if err != nil || owner == nil {
		return "", 0, errOr(err, locked)
	}
	if (owner.IdentitySource != "" && owner.IdentitySource != domain.SourceLocal) || owner.PasswordHash == "" {
		return "", 0, locked
	}
	u, err := s.users.GetByUsername(ctx, username)
	if err != nil || u.ID != owner.ID {
		return "", 0, locked
	}
	if err := s.hasher.Verify(u.PasswordHash, password); err != nil {
		s.refused(ctx, username, s.loginDetails(domain.SourceLocal, ""))
		return "", 0, errOr(s.countFailure(ctx, domain.SourceLocal, username, u.Username), locked)
	}
	return s.throughLock(ctx, u, u.Roles, username, cookie, locked)
}

// loginLDAPThroughLock is LoginLDAPWithTrustedDevice for a locked identifier: the directory is
// asked only for a live device of one of its own accounts, and must name that account.
func (s *AuthenticationService) loginLDAPThroughLock(ctx context.Context, d *directoryEntry, username, password, cookie string, locked *LockedError) (string, time.Duration, error) {
	owner, err := s.lockedTrustedOwner(ctx, cookie)
	if err != nil || owner == nil {
		return "", 0, errOr(err, locked)
	}
	if owner.IdentitySource != domain.SourceLDAP || owner.IdentityProvider != d.accounts || !directoryUsername(username) || password == "" {
		return "", 0, locked
	}
	id, err := d.directory.Authenticate(ctx, username, password)
	if errors.Is(err, ErrDirectoryRejected) {
		s.refused(ctx, username, s.loginDetails(domain.SourceLDAP, d.accounts))
		return "", 0, errOr(s.countFailure(ctx, d.source(), username, ""), locked)
	}
	if err != nil {
		return "", 0, err
	}
	// Whether the directory named the cookie's holder is settled by throughLock: the device is
	// used bound to the account the directory named, and another account's is not found.
	if id.ID == "" {
		return "", 0, locked
	}
	roles := d.roles.Roles(id.Groups)
	if len(roles) == 0 {
		return "", 0, locked
	}
	display := id.Name
	if strings.TrimSpace(display) == "" {
		display = username
	}
	u, err := s.externalUser(ctx, domain.SourceLDAP, d.accounts, id.ID, display, roles)
	if errors.Is(err, ErrAccountDisabled) {
		return "", 0, locked
	}
	if err != nil {
		return "", 0, err
	}
	return s.throughLock(ctx, u, roles, username, cookie, locked)
}

// errOr is err when there is one (a repository that cannot answer is a 503), else refusal.
func errOr(err error, refusal error) error {
	if err != nil {
		return err
	}
	return refusal
}
