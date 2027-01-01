package application

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/openbastion/openbastion/pkg/securemem"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

// An account made on a database for one session, then removed (ADR-0240): written down and audited
// before it exists, removed at the end of the session, and said removed only once the target confirms.

const (
	// RemovalAlertAfter is how long an account may resist its removal before the administrators are
	// told, and RemovalAlertEvery how often they are told again.
	RemovalAlertAfter = 15 * time.Minute
	RemovalAlertEvery = 24 * time.Hour

	// Making one, or an attempt to remove it, ends well before domain.SessionAccountLease does.
	createTimeout = 20 * time.Second
	removeTimeout = 45 * time.Second

	firstRemovalRetry = 10 * time.Second
	maxRemovalRetry   = 5 * time.Minute

	removalsPerSweep   = 200
	removalsAtOnce     = 8
	auditSessionMade   = "vault.database_account_created"
	auditSessionGone   = "vault.database_account_removed"
	auditSessionStuck  = "vault.database_account_stuck" // an alert of the Audit Service (ADR-0045)
	auditSessionWanted = "vault.database_account_requested"
)

// ErrSessionAccount: the account of the session could not be made. The session does not open: it is
// never given the creator instead.
var ErrSessionAccount = errors.New("the account of the session could not be created on the database")

// ErrNotCreated says that a failed creation left nothing on the target. Without it, nobody knows.
var ErrNotCreated = errors.New("nothing was created")

// RemovalReason is why an account is still there, as the administrators read it.
type RemovalReason string

const (
	RemovalUnreachable      RemovalReason = "unreachable"       // or it stopped answering
	RemovalRefused          RemovalReason = "refused"           // the target refused a step
	RemovalSessionsRemain   RemovalReason = "sessions_remain"   // connections that do not end
	RemovalObjectsElsewhere RemovalReason = "objects_elsewhere" // it owns something, or has rights, in another database
)

// RemovalFailed is an error of SessionAccounts.RemoveAccount that says why.
type RemovalFailed struct {
	Reason RemovalReason
	Err    error
}

func (e *RemovalFailed) Error() string { return string(e.Reason) + ": " + e.Err.Error() }
func (e *RemovalFailed) Unwrap() error { return e.Err }

// NewSessionAccount is what is made on the target.
type NewSessionAccount struct {
	Role     string
	Password []byte
	// ValidFor is how long the target takes the password, by its own clock.
	ValidFor time.Duration
}

// SessionAccounts makes and removes them, as the creator.
type SessionAccounts interface {
	CreatorChecker
	// CreateAccount checks the pair of target again, then makes the account with the rights of its
	// profile, in one step. A *CreatorRefused, or an error that wraps ErrNotCreated, left nothing.
	CreateAccount(ctx context.Context, target CreatorTarget, secret []byte, account NewSessionAccount) error
	// RemoveAccount cuts its sessions, gives what it owns to the profile of target, and removes role.
	// Nil only once the target says that it does not exist.
	RemoveAccount(ctx context.Context, target CreatorTarget, secret []byte, role string) error
}

func newSessionRole() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "ob_" + hex.EncodeToString(b), nil
}

func sessionAccountDetails(role, sessionID string) map[string]string {
	return map[string]string{"role": role, "session": sessionID}
}

// deliverSessionAccount makes the account of the session of grant, and returns it. creator is the
// record its scope names.
func (s *VaultService) deliverSessionAccount(ctx context.Context, creator *domain.PrivilegedAccount, grant *domain.ScopeGrant) (Delivered, error) {
	left := grant.SessionEndsAt.Sub(s.now())
	if s.creators == nil || grant.OperatorID == "" || grant.SessionEndsAt.IsZero() {
		return Delivered{}, ErrCreatorNeverGiven
	}
	if left <= 0 {
		return Delivered{}, domain.ErrSessionEnded
	}
	role, err := newSessionRole()
	if err != nil {
		return Delivered{}, err
	}
	password, err := generateRandomSecret(32)
	if err != nil {
		return Delivered{}, err
	}
	delivered := false
	defer func() {
		if !delivered {
			securemem.Zero(password)
		}
	}()
	secret, err := s.currentSecret(ctx, creator.ID)
	if err != nil {
		return Delivered{}, err
	}
	defer securemem.Zero(secret)

	if err := s.made.ReserveSessionAccount(ctx, grant.Token, &domain.SessionAccount{Role: role, AccountID: creator.ID, SessionID: grant.SessionID,
		OperatorID: grant.OperatorID, Profile: creator.DatabaseProfile, EndsAt: grant.SessionEndsAt}); err != nil {
		return Delivered{}, err
	}
	// From here on, whoever asked may leave: what is begun is finished, or taken back.
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), createTimeout)
	defer cancel()
	details := sessionAccountDetails(role, grant.SessionID)
	if err := s.emitWithDetails(work, grant.OperatorID, auditSessionWanted, creator.ID, details, true); err != nil {
		s.forgetSessionAccount(ctx, role)
		return Delivered{}, fmt.Errorf("%w (no account was created): %w", ErrAuditUnavailable, err)
	}
	err = s.creators.CreateAccount(work, creatorTarget(creator, creator.DatabaseProfile, grant.OperatorID, grant.SessionID), secret, NewSessionAccount{Role: role, Password: password, ValidFor: left + passwordOutlives})
	if err == nil {
		// The session may have ended while its account was being made, or whoever asked have left.
		var kept bool
		if kept, err = s.made.ActivateSessionAccount(work, role); err == nil && (!kept || ctx.Err() != nil) {
			err = domain.ErrSessionEnded
		}
	}
	if err != nil {
		var refused *CreatorRefused
		if errors.As(err, &refused) {
			details["reason"] = refused.Reason
			if len(refused.Roles) > 0 {
				details["unknown_role"] = refused.Roles[0]
			}
		}
		if refused != nil || errors.Is(err, ErrNotCreated) {
			s.forgetSessionAccount(ctx, role)
		} else if removeErr := s.made.RemoveSessionAccountNow(context.WithoutCancel(ctx), role); removeErr != nil {
			log.Printf("password-vault: the account %s of session %s may exist; it is removed when its lease ends: %v", role, grant.SessionID, removeErr)
		}
		s.auditAddressRefusal(work, grant.OperatorID, creator.ID, err)
		_ = s.emitWithDetails(work, grant.OperatorID, auditSessionMade, creator.ID, details, false) // the session does not open, whatever the trail answers
		if errors.Is(err, domain.ErrSessionEnded) {
			return Delivered{}, err
		}
		return Delivered{}, fmt.Errorf("%w: %w", ErrSessionAccount, err)
	}
	// Best effort: that it was asked for is written already.
	_ = s.emitWithDetails(work, grant.OperatorID, auditSessionMade, creator.ID, details, true)
	delivered = true
	return Delivered{Type: "password", Material: password, TargetHost: creator.TargetHost, Site: creator.Site, TargetUser: role, ClientUser: creator.DatabaseProfile, TLSCertificateSHA256: creator.TLSCertificateSHA256,
		TargetDomain: creator.TargetDomain, DatabaseName: creator.DatabaseName, DatabaseMode: creator.DatabaseMode}, nil
}

// passwordOutlives is how long the target takes the password after the session: its end is the Vault's
// to enforce, and this holds when the Vault cannot.
const passwordOutlives = 2 * time.Minute

func creatorTarget(a *domain.PrivilegedAccount, profile, actorID, sessionID string) CreatorTarget {
	return CreatorTarget{Host: a.TargetHost, TLSCertificateSHA256: a.TLSCertificateSHA256, ServerName: a.TargetDomain,
		Database: a.DatabaseName, Creator: a.Username, Profile: profile,
		Site: a.Site, AccountID: a.ID, SessionID: sessionID, ActorID: actorID}
}

func (s *VaultService) forgetSessionAccount(ctx context.Context, role string) {
	if err := s.made.ForgetSessionAccount(context.WithoutCancel(ctx), role); err != nil {
		log.Printf("password-vault: the account %s was not created, and is still written down; the sweep asks the database: %v", role, err)
	}
}

// EndDatabaseSession is told that sessionID is over: nothing is made for it any more, and what was is
// removed. Once this returns without error it is written down, and the sweep sees it through.
func (s *VaultService) EndDatabaseSession(ctx context.Context, sessionID string) error {
	if s.made == nil || sessionID == "" {
		return nil
	}
	roles, err := s.made.EndSession(ctx, sessionID)
	if err != nil {
		return err
	}
	s.removeAll(ctx, roles)
	return nil
}

// RemoveDueSessionAccounts takes up what is left to remove: sessions whose end nobody told, creations
// nobody finished, removals that failed. It says how many of them are still there.
func (s *VaultService) RemoveDueSessionAccounts(ctx context.Context) (removed, failed int, err error) {
	if s.made == nil {
		return 0, 0, nil
	}
	roles, err := s.made.DueSessionAccounts(ctx, removalsPerSweep)
	if err != nil {
		return 0, 0, err
	}
	removed, failed = s.removeAll(ctx, roles)
	return removed, failed, nil
}

// removeAll removes several at once: a target that is silent does not hold the others.
func (s *VaultService) removeAll(ctx context.Context, roles []string) (removed, failed int) {
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, removalsAtOnce)
	for _, role := range roles {
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-slots; wg.Done() }()
			taken, err := s.removeSessionAccount(ctx, role)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				failed++
				log.Printf("password-vault: the session account %s is still to be removed: %v", role, err)
			} else if taken {
				removed++
			}
		}()
	}
	wg.Wait()
	return removed, failed
}

func (s *VaultService) removeSessionAccount(ctx context.Context, role string) (taken bool, err error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), removeTimeout)
	defer cancel()
	a, err := s.made.ClaimSessionAccount(ctx, role)
	if err != nil || a == nil {
		return false, err
	}
	if a.State != domain.SessionAccountRemoved {
		if err := s.removeFromTarget(ctx, a); err != nil {
			s.removalFailed(ctx, a, err)
			return true, err
		}
		// Written before it is told: the audit may be down, and this is over all the same.
		if err := s.made.MarkSessionAccountRemoved(ctx, role, removalRetry(a.Attempts)); err != nil {
			return true, err
		}
	}
	if err := s.emitWithDetails(ctx, "", auditSessionGone, a.AccountID, sessionAccountDetails(role, a.SessionID), true); err != nil {
		return true, fmt.Errorf("it is gone, and the audit does not have it yet: %w", err)
	}
	return true, s.made.ForgetSessionAccount(ctx, role)
}

func (s *VaultService) removeFromTarget(ctx context.Context, a *domain.SessionAccount) error {
	creator, err := s.accounts.Get(ctx, a.AccountID) // disabled or not: what it made must go
	if err != nil {
		return err
	}
	secret, err := s.currentSecret(ctx, a.AccountID)
	if err != nil {
		return err
	}
	defer securemem.Zero(secret)
	return s.creators.RemoveAccount(ctx, creatorTarget(creator, a.Profile, "", a.SessionID), secret, a.Role)
}

// removalFailed keeps why, and tells the administrators when it lasts.
func (s *VaultService) removalFailed(ctx context.Context, a *domain.SessionAccount, err error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), removeTimeout)
	defer cancel()
	reason := RemovalUnreachable
	var failed *RemovalFailed
	if errors.As(err, &failed) {
		reason = failed.Reason
	}
	now := s.now()
	alert := now.Sub(*a.RemovingSince) >= RemovalAlertAfter && (a.AlertedAt == nil || now.Sub(*a.AlertedAt) >= RemovalAlertEvery)
	if alert {
		details := sessionAccountDetails(a.Role, a.SessionID)
		details["reason"] = string(reason)
		log.Printf("password-vault: ALERT the account %s of session %s cannot be removed from the database of account %s since %s (%s)", a.Role, a.SessionID, a.AccountID, a.RemovingSince.UTC().Format(time.RFC3339), reason)
		if err := s.emitWithDetails(ctx, "", auditSessionStuck, a.AccountID, details, false); err != nil {
			alert = false // told again at the next failure
		}
	}
	if err := s.made.RemovalFailed(ctx, a.Role, string(reason), removalRetry(a.Attempts), alert); err != nil {
		log.Printf("password-vault: why the account %s could not be removed is not kept; it is tried again when its lease ends: %v", a.Role, err)
	}
}

// removalRetry doubles from firstRemovalRetry, up to maxRemovalRetry.
func removalRetry(attempts int) time.Duration {
	wait := firstRemovalRetry
	for i := 1; i < attempts && wait < maxRemovalRetry; i++ {
		wait *= 2
	}
	return min(wait, maxRemovalRetry)
}

// PendingSessionAccounts is how many accounts of sessions are written down.
func (s *VaultService) PendingSessionAccounts(ctx context.Context) (int, error) {
	if s.made == nil {
		return 0, nil
	}
	return s.made.CountSessionAccounts(ctx)
}
