package application

// The lock of a login identifier after too many failures (ADR-0181), held by the server. The
// identifier typed is counted whether an account holds it or not, so that a lock never says which
// accounts exist; it is kept only as an HMAC under a key of the service. While it is locked,
// everything is refused, a right password included; a successful login starts the count again.

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"math"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

// The bounds of LOGIN_LOCKOUT_* (ADR-0181 §3).
const (
	DefaultLockoutThreshold = 10
	MinLockoutThreshold     = 3
	MaxLockoutThreshold     = 100
	DefaultLockoutWindow    = 15 * time.Minute
	MinLockoutWindow        = time.Minute
	MaxLockoutWindow        = 24 * time.Hour
	DefaultLockoutDuration  = 15 * time.Minute
	MinLockoutDuration      = time.Minute
	MaxLockoutDuration      = 24 * time.Hour
)

const (
	// ActionIdentifierLocked is written once, when a lock starts (ADR-0181 §6).
	ActionIdentifierLocked = "auth.identifier_locked"
	// ActionIdentifierUnlocked is written before an administrator lifts a lock (ADR-0181 §7).
	ActionIdentifierUnlocked = "auth.identifier_unlocked"
)

// ErrLockoutUnavailable: the count of failures cannot be read or written; the login is refused
// (503), never let through unchecked.
var ErrLockoutUnavailable = errors.New("the login lockout cannot be checked now")

// LockedError: the identifier is locked; RetryAfter is what remains of the lock.
type LockedError struct{ RetryAfter time.Duration }

func (e *LockedError) Error() string { return "the login identifier is locked" }

// RetryAfterSeconds is the remaining lock, rounded up: never 0 while it holds.
func (e *LockedError) RetryAfterSeconds() int {
	return int(math.Ceil(e.RetryAfter.Seconds()))
}

// ValidateLockoutPolicy checks ADR-0181 §3's bounds; a threshold of 0 is the lock off, and is not
// a policy to validate.
func ValidateLockoutPolicy(p domain.LockoutPolicy) error {
	switch {
	case p.Threshold < MinLockoutThreshold || p.Threshold > MaxLockoutThreshold:
		return fmt.Errorf("LOGIN_LOCKOUT_THRESHOLD must be 0 (off) or from %d to %d, not %d", MinLockoutThreshold, MaxLockoutThreshold, p.Threshold)
	case p.Window < MinLockoutWindow || p.Window > MaxLockoutWindow:
		return fmt.Errorf("LOGIN_LOCKOUT_WINDOW must be from %s to %s, not %s", MinLockoutWindow, MaxLockoutWindow, p.Window)
	case p.Duration < MinLockoutDuration || p.Duration > MaxLockoutDuration:
		return fmt.Errorf("LOGIN_LOCKOUT_DURATION must be from %s to %s, not %s", MinLockoutDuration, MaxLockoutDuration, p.Duration)
	}
	return nil
}

// WithLockout turns the lock on: failures kept in repo, identifiers MACed under key, p's bounds.
func (s *AuthenticationService) WithLockout(repo domain.LoginFailureRepository, key []byte, p domain.LockoutPolicy) *AuthenticationService {
	s.lockout, s.lockoutKey, s.lockoutPolicy = repo, append([]byte(nil), key...), p
	return s
}

// LockoutPolicy is the policy in force; a zero Threshold is the lock off.
func (s *AuthenticationService) LockoutPolicy() domain.LockoutPolicy {
	if s.lockout == nil {
		return domain.LockoutPolicy{}
	}
	return s.lockoutPolicy
}

// NormalizeLoginIdentifier is the identifier as it is counted (ADR-0181 §1): spaces at both ends
// removed, NFC, lower case — "Alice", " alice" and "alice" are one identifier.
func NormalizeLoginIdentifier(name string) string {
	return strings.ToLower(norm.NFC.String(strings.TrimSpace(name)))
}

// identifierMAC is what the repository keeps of an identifier: an HMAC-SHA256 of its source (the
// local accounts, or one directory) and its normalized name. Never the name: a password typed in
// the identifier's field is never written.
func (s *AuthenticationService) identifierMAC(source, name string) []byte {
	m := hmac.New(sha256.New, s.lockoutKey)
	m.Write([]byte("openbastion login identifier v1\x00" + source + "\x00" + NormalizeLoginIdentifier(name)))
	return m.Sum(nil)
}

// checkLock refuses an identifier that is locked, before anything else is checked: a right
// password changes nothing. A repository failure refuses too.
func (s *AuthenticationService) checkLock(ctx context.Context, source, name string) error {
	if s.lockout == nil {
		return nil
	}
	now := s.clock()
	until, err := s.lockout.LockedUntil(ctx, s.identifierMAC(source, name), now)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrLockoutUnavailable, err)
	}
	if until.IsZero() {
		return nil
	}
	return &LockedError{RetryAfter: until.Sub(now)}
}

// countFailure counts one failure of an identifier (ADR-0181 §2). The failure that starts a lock
// writes it to the audit (§6), at best: the lock holds whether it is written or not. account is
// the account the identifier names, when one does; else the event names the identifier as a
// refused login does.
func (s *AuthenticationService) countFailure(ctx context.Context, source, name, account string) error {
	if s.lockout == nil {
		return nil
	}
	until, err := s.lockout.RecordFailure(ctx, s.identifierMAC(source, name), s.clock(), s.lockoutPolicy)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrLockoutUnavailable, err)
	}
	if until.IsZero() || s.audit == nil {
		return nil
	}
	resourceType, resource := "login", source+":"+auditedName(name)
	if account != "" {
		resourceType, resource = "account", account
	}
	details := map[string]string{"identity_source": source, "locked_until": until.Format(time.RFC3339),
		"threshold": fmt.Sprint(s.lockoutPolicy.Threshold), "window": s.lockoutPolicy.Window.String()}
	if err := s.emit(ctx, "", ActionIdentifierLocked, resourceType, resource, details, false); err != nil {
		log.Printf("authentication: a login identifier is locked, but the lock could not be written to the audit: %v", err)
	}
	return nil
}

// clearFailures forgets an identifier's failures after a successful login (ADR-0181 §3). Not
// forgetting them only keeps the count stricter: a failure is logged, the login stands.
func (s *AuthenticationService) clearFailures(ctx context.Context, source, name string) {
	if s.lockout == nil {
		return
	}
	if _, err := s.lockout.ClearFailures(ctx, s.identifierMAC(source, name)); err != nil {
		log.Printf("authentication: the failures of a login identifier could not be cleared after its login: %v", err)
	}
}

// refuse counts the failure and returns refusal; the count's own failure wins (503).
func (s *AuthenticationService) refuse(ctx context.Context, source, name, account string, refusal error) error {
	if err := s.countFailure(ctx, source, name, account); err != nil {
		return err
	}
	return refusal
}

// ErrUnknownSource: an unlock names neither the local accounts nor a configured directory.
var ErrUnknownSource = errors.New("no such identity source")

// Unlock implements the administrator's `auth unlock` (ADR-0181 §7): the identifier's lock and
// count are forgotten, whether an account holds it or not. Written to the audit first: no audit,
// nothing is lifted. False when the identifier had nothing to forget.
func (s *AuthenticationService) Unlock(ctx context.Context, actor, source, loginName string) (bool, error) {
	if s.lockout == nil {
		return false, ErrLockoutOff
	}
	if source != domain.SourceLocal && source != domain.SourceLDAP && !(strings.HasPrefix(source, domain.SourceLDAP+":") && s.directoryBySource(source)) {
		return false, ErrUnknownSource
	}
	if strings.TrimSpace(loginName) == "" || !directoryUsername(loginName) {
		return false, ErrUnknownSource
	}
	if err := s.recordWith(ctx, actor, ActionIdentifierUnlocked, "login", source+":"+auditedName(loginName), map[string]string{"identity_source": source}); err != nil {
		return false, err
	}
	cleared, err := s.lockout.ClearFailures(ctx, s.identifierMAC(source, loginName))
	if err != nil {
		return false, fmt.Errorf("%w: %v", ErrLockoutUnavailable, err)
	}
	return cleared, nil
}

// ErrLockoutOff: LOGIN_LOCKOUT_THRESHOLD=0, there is nothing to unlock.
var ErrLockoutOff = errors.New("the login lockout is off")

// PurgeLoginFailures removes the identifiers whose window is past and that are not locked.
func (s *AuthenticationService) PurgeLoginFailures(ctx context.Context) (int64, error) {
	if s.lockout == nil {
		return 0, nil
	}
	return s.lockout.PurgeFailures(ctx, s.clock(), s.lockoutPolicy.Window)
}

// ParseLockoutConfig reads LOGIN_LOCKOUT_THRESHOLD, LOGIN_LOCKOUT_WINDOW and LOGIN_LOCKOUT_DURATION
// (ADR-0181 §3): unset, the defaults — the lock is on; a threshold of 0 is the lock off (a zero
// Threshold, and the others are then not read); a value out of its bounds, or unreadable, is an
// error, and the service refuses to start.
func ParseLockoutConfig(lookup func(string) (string, bool)) (domain.LockoutPolicy, error) {
	p := domain.LockoutPolicy{Threshold: DefaultLockoutThreshold, Window: DefaultLockoutWindow, Duration: DefaultLockoutDuration}
	if v, ok := lookup("LOGIN_LOCKOUT_THRESHOLD"); ok {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return domain.LockoutPolicy{}, fmt.Errorf("LOGIN_LOCKOUT_THRESHOLD is not a number: %q", v)
		}
		if n == 0 {
			return domain.LockoutPolicy{}, nil
		}
		p.Threshold = n
	}
	for _, d := range []struct {
		name string
		into *time.Duration
	}{{"LOGIN_LOCKOUT_WINDOW", &p.Window}, {"LOGIN_LOCKOUT_DURATION", &p.Duration}} {
		if v, ok := lookup(d.name); ok {
			parsed, err := time.ParseDuration(strings.TrimSpace(v))
			if err != nil {
				return domain.LockoutPolicy{}, fmt.Errorf("%s is not a duration (15m, 1h): %q", d.name, v)
			}
			*d.into = parsed
		}
	}
	return p, ValidateLockoutPolicy(p)
}

// LockoutKey derives the key of the identifiers' MAC from the service's signing key, under its own
// label: no other secret to deploy, and neither use can stand for the other. A new signing key
// forgets the counts, which only loosens nothing for long: they start again at zero.
func LockoutKey(signingKey []byte) []byte {
	m := hmac.New(sha256.New, signingKey)
	m.Write([]byte("openbastion login lockout key v1"))
	return m.Sum(nil)
}
