package application

// An administrator creates, disables and enables an account, and gives a local one its roles
// (ADR-0229). What gives an access is written to the audit first: no audit, nothing is done. What
// takes one away does not wait for the audit: its event is owed, kept with the change, then sent
// until it is taken.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

const (
	ActionUserCreated      = "auth.user_created"
	ActionUserDisabled     = "auth.user_disabled"
	ActionUserEnabled      = "auth.user_enabled"
	ActionUserRolesChanged = "auth.user_roles_changed"
)

const (
	// MinAdminReason and MaxAdminReasonBytes bound the reason of a change, as for a terminated
	// session (ADR-0224): the largest audit detail.
	MinAdminReason      = 10
	MaxAdminReasonBytes = 256

	auditDetailBytes = 256
	// maxRoleDetails is how many details a list of roles may take: 16 fit in an event (ADR-0025).
	maxRoleDetails = 5

	// owedAuditLease is longer than AuditTimeout, so that no replica sends an event another still is.
	owedAuditLease = 15 * time.Second
)

var (
	ErrInvalidUser = errors.New("invalid user")
	// ErrInvalidUserChange: the reason or the roles are out of bounds.
	ErrInvalidUserChange = errors.New("invalid user change")
	// ErrRolesFromProvider: the roles of a federated or directory account are its groups'.
	ErrRolesFromProvider = errors.New("the roles of this account come from its identity provider")
	ErrUserChanged       = domain.ErrUserChanged
)

// UserAdministration is what the administration of the accounts keeps.
type UserAdministration interface {
	domain.UserAdministrationRepository
	domain.AccountRepository
}

// WithUserAdministration turns the administration of the accounts on.
func (s *AuthenticationService) WithUserAdministration(repo UserAdministration) *AuthenticationService {
	s.admin, s.accounts = repo, repo
	return s
}

// CreateUser makes a local account, written to the audit first. The other accounts are made by their
// first login (ADR-0035, ADR-0061).
func (s *AuthenticationService) CreateUser(ctx context.Context, actor, username, displayName, password string, roles []string) (*domain.User, error) {
	if !directoryUsername(username) {
		return nil, fmt.Errorf("%w: a username is 1 to %d bytes, without control characters", ErrInvalidUser, MaxDirectoryUsername)
	}
	details := map[string]string{"identity_source": domain.SourceLocal}
	if err := roleDetails(details, "roles", roles); err != nil {
		return nil, err
	}
	if _, err := s.users.GetByUsername(ctx, username); err == nil {
		return nil, fmt.Errorf("%w: this username is taken", ErrInvalidUser)
	} else if !errors.Is(err, domain.ErrUserNotFound) {
		return nil, err
	}
	hash, err := s.hasher.Hash(password)
	if err != nil {
		return nil, err
	}
	u := &domain.User{ID: randomID("user"), Username: username, DisplayName: displayName, PasswordHash: hash, Roles: roles, IdentitySource: domain.SourceLocal}
	details["user_id"] = u.ID
	if err := s.recordWith(ctx, actor, ActionUserCreated, "account", username, details); err != nil {
		return nil, err
	}
	if err := s.users.Create(ctx, u); err != nil {
		return nil, err
	}
	return u, nil
}

// DisableUser ends every access of an account, whoever vouches for it: its tokens, its logins under
// way, its trusted devices, and its sessions, which the Session Broker is told to cut (ADR-0223). An
// account already disabled is disabled again in full: it may have been so by hand.
func (s *AuthenticationService) DisableUser(ctx context.Context, actor, username, reason string) error {
	reason, err := adminReason(reason)
	if err != nil {
		return err
	}
	u, err := s.accountNamed(ctx, username)
	if err != nil {
		return err
	}
	return s.disable(ctx, actor, u, reason)
}

func (s *AuthenticationService) disable(ctx context.Context, actor string, u *domain.User, reason string) error {
	now := s.clock().UTC()
	return s.admin.DisableUser(ctx, u.ID, now, s.userEvent(actor, ActionUserDisabled, u, map[string]string{
		"reason": reason, "changed_at": now.Format(time.RFC3339)}))
}

// EnableUser lets a disabled account sign in again, with its keys and its second factor. False when
// it was not disabled: nothing is done, nothing is written.
func (s *AuthenticationService) EnableUser(ctx context.Context, actor, username, reason string) (bool, error) {
	reason, err := adminReason(reason)
	if err != nil {
		return false, err
	}
	u, err := s.accountNamed(ctx, username)
	if err != nil || u.DisabledAt == nil {
		return false, err
	}
	return s.enable(ctx, actor, u, reason)
}

func (s *AuthenticationService) enable(ctx context.Context, actor string, u *domain.User, reason string) (bool, error) {
	details := map[string]string{"reason": reason, "disabled_at": u.DisabledAt.UTC().Format(time.RFC3339)}
	if err := roleDetails(details, "roles", u.Roles); err != nil {
		return false, err
	}
	e := s.userEvent(actor, ActionUserEnabled, u, details)
	if err := s.recordWith(ctx, e.ActorID, e.Action, e.ResourceType, e.ResourceID, e.Details); err != nil {
		return false, err
	}
	return true, s.admin.EnableUser(ctx, u.ID, u.Revision())
}

// SetRoles replaces the roles of a local account. A role taken away stops at the next request; one
// given counts from the next login. Both lists are empty when nothing changed, and nothing is written.
func (s *AuthenticationService) SetRoles(ctx context.Context, actor, username string, roles []string, reason string) (added, removed []string, err error) {
	if reason, err = adminReason(reason); err != nil {
		return nil, nil, err
	}
	if roles, err = cleanRoles(roles); err != nil {
		return nil, nil, err
	}
	u, err := s.accountNamed(ctx, username)
	if err != nil {
		return nil, nil, err
	}
	return s.setRoles(ctx, actor, u, roles, reason)
}

// cleanRoles are roles sorted, each once, if every one is a role name.
func cleanRoles(roles []string) ([]string, error) {
	for _, r := range roles {
		if !validRole(r) {
			return nil, fmt.Errorf("%w: a role name is 1 to 64 of a-z, 0-9, - and _", ErrInvalidUserChange)
		}
	}
	return slices.Compact(slices.Sorted(slices.Values(roles))), nil
}

func (s *AuthenticationService) setRoles(ctx context.Context, actor string, u *domain.User, roles []string, reason string) (added, removed []string, err error) {
	if !local(u) {
		return nil, nil, ErrRolesFromProvider
	}
	added, removed = without(roles, u.Roles), without(u.Roles, roles)
	if len(added)+len(removed) == 0 {
		return nil, nil, nil
	}
	details := map[string]string{"reason": reason}
	if err := roleDetails(details, "roles_added", added); err != nil {
		return nil, nil, err
	}
	if err := roleDetails(details, "roles_removed", removed); err != nil {
		return nil, nil, err
	}
	e := s.userEvent(actor, ActionUserRolesChanged, u, details)
	if len(added) == 0 {
		e.Details["changed_at"] = s.clock().UTC().Format(time.RFC3339)
		return added, removed, s.admin.SetRoles(ctx, u.ID, u.Roles, roles, &e)
	}
	if err := s.recordWith(ctx, e.ActorID, e.Action, e.ResourceType, e.ResourceID, e.Details); err != nil {
		return nil, nil, err
	}
	return added, removed, s.admin.SetRoles(ctx, u.ID, u.Roles, roles, nil)
}

// SendOwedAudit sends the audit events that are due, one at a time, and stops at the first the Audit
// Service does not take: that one is tried again later, behind the others. A replica killed between
// the sending and its note sends it twice.
func (s *AuthenticationService) SendOwedAudit(ctx context.Context) (sent int, err error) {
	for {
		e, due, err := s.admin.NextOwedAudit(ctx, owedAuditLease)
		if err != nil || !due {
			return sent, err
		}
		if err := s.recordWith(ctx, e.ActorID, e.Action, e.ResourceType, e.ResourceID, e.Details); err != nil {
			return sent, err
		}
		if err := s.admin.OwedAuditSent(ctx, e.Seq); err != nil {
			return sent, err
		}
		sent++
	}
}

// RunOwedAudit is SendOwedAudit every second until ctx is done. A failure is logged once per episode.
func (s *AuthenticationService) RunOwedAudit(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	failing := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		sent, err := s.SendOwedAudit(ctx)
		switch {
		case err != nil && !failing:
			log.Printf("authentication: an audit event that is owed could not be sent; it is kept and sent again (logged once until one is taken): %v", err)
			failing = true
		case err == nil && sent > 0 && failing:
			log.Printf("authentication: the audit events that were owed are sent again")
			failing = false
		}
	}
}

func (s *AuthenticationService) accountNamed(ctx context.Context, username string) (*domain.User, error) {
	u, err := s.users.GetByUsername(ctx, username)
	if errors.Is(err, domain.ErrUserNotFound) {
		return nil, ErrUnknownAccount
	}
	return u, err
}

func (s *AuthenticationService) userEvent(actor, action string, u *domain.User, details map[string]string) domain.AuditEvent {
	for k, v := range s.loginDetails(u.IdentitySource, u.IdentityProvider) {
		details[k] = v
	}
	details["user_id"] = u.ID
	return domain.AuditEvent{ActorID: actor, Action: action, ResourceType: "account", ResourceID: u.Username, Details: details}
}

func adminReason(reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if utf8.RuneCountInString(reason) < MinAdminReason || len(reason) > MaxAdminReasonBytes ||
		!utf8.ValidString(reason) || strings.IndexFunc(reason, unicode.IsControl) >= 0 {
		return "", fmt.Errorf("%w: the reason must be at least %d characters and at most %d bytes, without control characters",
			ErrInvalidUserChange, MinAdminReason, MaxAdminReasonBytes)
	}
	return reason, nil
}

// roleDetails writes roles under name, then name_2, name_3…: an audit detail holds 256 bytes, and a
// list is never cut short in silence. Too long a list is refused.
func roleDetails(details map[string]string, name string, roles []string) error {
	var parts []string
	for _, r := range roles {
		if !validRole(r) {
			return fmt.Errorf("%w: a role name is 1 to 64 of a-z, 0-9, - and _", ErrInvalidUserChange)
		}
		if n := len(parts); n > 0 && len(parts[n-1])+1+len(r) <= auditDetailBytes {
			parts[n-1] += "," + r
		} else {
			parts = append(parts, r)
		}
	}
	if len(parts) > maxRoleDetails {
		return fmt.Errorf("%w: too many roles for one audit event", ErrInvalidUserChange)
	}
	for i, p := range parts {
		key := name
		if i > 0 {
			key = fmt.Sprintf("%s_%d", name, i+1)
		}
		details[key] = p
	}
	return nil
}

// without are the roles of a that b does not have, each once.
func without(a, b []string) []string {
	var out []string
	for _, r := range a {
		if !slices.Contains(b, r) && !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	return out
}
