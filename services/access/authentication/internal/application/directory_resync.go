package application

// A directory is read again between two logins (ADR-0229 §12): a group taken away, or an entry that
// is gone or disabled there, takes effect here within an interval. A directory that does not answer
// changes nothing: a failure is not a departure.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

const (
	ActionDirectoryRevoked      = "auth.user_directory_revoked"
	ActionDirectoryResyncFailed = "auth.directory_resync_failed" // pushed as an alert (ADR-0045)

	DefaultDirectoryResyncInterval = 15 * time.Minute
	minDirectoryResyncInterval     = 5 * time.Minute
	maxDirectoryResyncInterval     = 24 * time.Hour

	directoryResyncTick   = 5 * time.Second
	directoryResyncRetry  = time.Minute // after a pass that did not apply everything
	directoryResyncRepeat = 24 * time.Hour

	// massRevocation: a pass that would take every role from this many accounts, and from more than
	// half of the directory's, is a mistake until somebody says otherwise.
	massRevocation = 10
)

// Why a pass applied nothing, in the alert.
const (
	alertDirectoryUnavailable = "directory_unavailable"
	alertMassRevocation       = "mass_revocation"
)

// DirectoryReader is a directory whose accounts can be read again, many at once, with its service
// account alone.
type DirectoryReader interface {
	// ReadAccounts gives, by stable identifier, those of ids the directory still holds and has not
	// disabled. An error: it could not say for one of them, and nothing is known of any.
	ReadAccounts(ctx context.Context, ids []string) (map[string]DirectoryIdentity, error)
}

// ParseDirectoryResyncInterval reads DIRECTORY_RESYNC_INTERVAL; "" is the default.
func ParseDirectoryResyncInterval(v string) (time.Duration, error) {
	if v == "" {
		return DefaultDirectoryResyncInterval, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < minDirectoryResyncInterval || d > maxDirectoryResyncInterval {
		return 0, fmt.Errorf("DIRECTORY_RESYNC_INTERVAL must be a duration from 5m to 24h, such as 15m")
	}
	return d, nil
}

// WithDirectoryResync turns the reading of the directories again on, each one every interval.
func (s *AuthenticationService) WithDirectoryResync(repo domain.DirectoryResyncRepository, every time.Duration) *AuthenticationService {
	s.resyncs, s.resyncEvery = repo, every
	return s
}

// RunDirectoryResync reads each directory again when it is due, until ctx is done. A directory that
// is slow or silent does not hold the others back.
func (s *AuthenticationService) RunDirectoryResync(ctx context.Context) {
	for i := range s.directories {
		go func(d *directoryEntry) {
			ticker := time.NewTicker(directoryResyncTick)
			defer ticker.Stop()
			for {
				if _, err := s.resyncDirectory(ctx, d); err != nil && ctx.Err() == nil {
					log.Printf("authentication: directory %s: %v", s.directoryName(d), err)
				}
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		}(&s.directories[i])
	}
}

// ResyncDirectories reads again, once, every directory that is due. It gives how many were.
func (s *AuthenticationService) ResyncDirectories(ctx context.Context) (passes int, err error) {
	for i := range s.directories {
		due, e := s.resyncDirectory(ctx, &s.directories[i])
		if due {
			passes++
		}
		err = errors.Join(err, e)
	}
	return passes, err
}

func (s *AuthenticationService) directoryName(d *directoryEntry) string {
	return s.loginDetails(domain.SourceLDAP, d.accounts)["identity_provider"]
}

// alertError is why a pass applied nothing, when somebody must know.
type alertError struct {
	alert   string
	details map[string]string
	err     error
}

func (e *alertError) Error() string { return e.err.Error() }
func (e *alertError) Unwrap() error { return e.err }

// resyncDirectory is one pass over d, if it is due and no other replica has it.
func (s *AuthenticationService) resyncDirectory(ctx context.Context, d *directoryEntry) (due bool, err error) {
	due, err = s.resyncs.ClaimDirectoryResync(ctx, d.accounts, s.resyncEvery)
	if err != nil || !due {
		return due, err
	}
	// Over before the next one is due: two replicas never read the same directory at once.
	pass, cancel := context.WithTimeout(ctx, s.resyncEvery*9/10)
	defer cancel()
	err = s.applyDirectory(pass, d)
	if err == nil {
		was, err := s.resyncs.DirectoryResyncDone(ctx, d.accounts)
		if was {
			log.Printf("authentication: directory %s: its accounts are read again", s.directoryName(d))
		}
		return true, err
	}
	var a *alertError
	if !errors.As(err, &a) {
		_, e := s.resyncs.DirectoryResyncFailed(ctx, d.accounts, "", directoryResyncRetry, directoryResyncRepeat)
		return true, errors.Join(err, e)
	}
	tell, e := s.resyncs.DirectoryResyncFailed(ctx, d.accounts, a.alert, directoryResyncRetry, directoryResyncRepeat)
	if e != nil || !tell {
		return true, e
	}
	if s.audit != nil {
		a.details["reason"] = a.alert
		if e := s.emit(ctx, "", ActionDirectoryResyncFailed, "directory", s.directoryName(d), a.details, false); e != nil {
			return true, errors.Join(err, fmt.Errorf("the alert could not be written to the audit, it is tried again: %w", e))
		}
	}
	return true, errors.Join(err, s.resyncs.DirectoryResyncAlerted(ctx, d.accounts, a.alert))
}

// applyDirectory reads every account of d, then applies what changed. Nothing is applied before
// everything is read.
func (s *AuthenticationService) applyDirectory(ctx context.Context, d *directoryEntry) error {
	reader, ok := d.directory.(DirectoryReader)
	if !ok {
		return errors.New("its accounts cannot be read again")
	}
	accounts, err := s.resyncs.DirectoryAccounts(ctx, d.accounts)
	if err != nil || len(accounts) == 0 {
		return err
	}
	ids := make([]string, len(accounts))
	for i, u := range accounts {
		ids[i] = u.ExternalSubject
	}
	entries, err := reader.ReadAccounts(ctx, ids)
	if err != nil {
		return &alertError{alertDirectoryUnavailable, map[string]string{"accounts": strconv.Itoa(len(accounts))},
			fmt.Errorf("its accounts cannot be read again, and keep their roles until they are: %w", err)}
	}

	roles := make([][]string, len(accounts))
	inUse, lost := 0, 0
	for i, u := range accounts {
		roles[i] = d.roles.Roles(entries[u.ExternalSubject].Groups)
		// A disabled account loses nothing: disabling the accounts that really left is how somebody
		// confirms them.
		if u.DisabledAt == nil && len(u.Roles) > 0 {
			inUse++
			if len(roles[i]) == 0 {
				lost++
			}
		}
	}
	if lost >= massRevocation && lost*2 > inUse {
		return &alertError{alertMassRevocation, map[string]string{"accounts": strconv.Itoa(inUse), "would_revoke": strconv.Itoa(lost)},
			fmt.Errorf("this pass would take every role from %d of its %d accounts: nothing is applied; check the search bases, the service account's rights and the role map, or disable the accounts that really left (openbastion-cli user disable)", lost, inUse)}
	}

	// What takes an access away goes first: it does not wait for the audit, what gives one does.
	var failed error
	revoked, changed := 0, 0
	moved := map[string]bool{} // not taken: they are no longer as they were read
	for i, u := range accounts {
		if len(without(u.Roles, roles[i])) == 0 {
			continue
		}
		_, present := entries[u.ExternalSubject]
		done, err := s.takeDirectoryRoles(ctx, u, roles[i], present)
		failed = errors.Join(failed, err)
		switch {
		case !done:
			moved[u.ID] = true
		case len(roles[i]) == 0:
			revoked++
		default:
			changed++
		}
	}
	for i, u := range accounts {
		if moved[u.ID] {
			continue
		}
		done, err := s.giveDirectoryRoles(ctx, u, roles[i])
		failed = errors.Join(failed, err)
		if done {
			changed++
		}
	}
	if revoked+changed > 0 {
		log.Printf("authentication: directory %s: %d account(s) read again, %d with no role any more, %d change(s) of roles", s.directoryName(d), len(accounts), revoked, changed)
	}
	return failed
}

// takeDirectoryRoles takes from u what its directory no longer gives it, some role at least. With nothing left, its
// tokens are worth nothing any more either.
func (s *AuthenticationService) takeDirectoryRoles(ctx context.Context, u domain.User, now []string, present bool) (bool, error) {
	removed := without(u.Roles, now)
	details := map[string]string{"changed_at": s.clock().UTC().Format(time.RFC3339)}
	directoryRoleDetails(details, "roles_removed", removed)
	if len(now) > 0 {
		e := s.userEvent("", ActionUserRolesChanged, &u, details)
		return applied(s.resyncs.SetRoles(ctx, u.ID, u.Roles, without(u.Roles, removed), &e))
	}
	details["reason"] = "no_mapped_group"
	if !present {
		details["reason"] = "absent_or_disabled"
	}
	return applied(s.resyncs.RevokeDirectoryAccount(ctx, u.ID, u.Roles, s.userEvent("", ActionDirectoryRevoked, &u, details)))
}

// giveDirectoryRoles gives u what its directory gives it now, once written to the audit.
func (s *AuthenticationService) giveDirectoryRoles(ctx context.Context, u domain.User, now []string) (bool, error) {
	added := without(now, u.Roles)
	if len(added) == 0 {
		return false, nil
	}
	details := map[string]string{}
	directoryRoleDetails(details, "roles_added", added)
	e := s.userEvent("", ActionUserRolesChanged, &u, details)
	if err := s.recordWith(ctx, e.ActorID, e.Action, e.ResourceType, e.ResourceID, e.Details); err != nil {
		return false, err
	}
	return applied(s.resyncs.SetRoles(ctx, u.ID, without(u.Roles, without(u.Roles, now)), now, nil))
}

// applied: an account that changed meanwhile has just logged in, or was changed by somebody; the
// next pass reads it again.
func applied(err error) (bool, error) {
	if errors.Is(err, domain.ErrUserChanged) {
		return false, nil
	}
	return err == nil, err
}

// directoryRoleDetails is roleDetails, and a count when the list does not fit: a revocation is not
// refused for the length of its event.
func directoryRoleDetails(details map[string]string, name string, roles []string) {
	if roleDetails(details, name, roles) != nil {
		details[name] = strconv.Itoa(len(roles)) + " roles"
	}
}
