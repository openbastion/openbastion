package application

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/openbastion/openbastion/pkg/securemem"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

// DatabaseIdentityAction is the right to have a database account make one account for each session.
const DatabaseIdentityAction = "vault:account:database-identity"

var (
	// ErrPerSessionOff: this Vault does not make accounts for sessions (ADR-0240).
	ErrPerSessionOff = errors.New("this Vault does not create database accounts for sessions")
	// ErrPerSessionEngine: only PostgreSQL has been measured.
	ErrPerSessionEngine = errors.New("only a PostgreSQL account can create an account for each session")
	// ErrCreatorNeverGiven: the account creates others. Nobody opens a session with it.
	ErrCreatorNeverGiven = errors.New("this account creates the accounts of sessions: it is never given to one")
	// ErrCreatorUnreached: the target did not say what its accounts may do.
	ErrCreatorUnreached = errors.New("the database could not be asked what the account may do")
)

// CreatorRefused is why a pair of roles cannot serve (ADR-0240 §1, §5).
type CreatorRefused struct {
	Reason string
	// Roles are names this product gives, that the creator administers and this Vault did not write down:
	// another installation's, perhaps. They are said, and left alone (§15).
	Roles []string
}

// The reasons, and what an administrator corrects on the database.
var creatorReasons = map[string]string{
	"version":                  "PostgreSQL 16 or later is required",
	"creator_too_powerful":     "the creator is a superuser, or has CREATEDB, REPLICATION or BYPASSRLS",
	"creator_cannot_create":    "the creator does not have CREATEROLE",
	"creator_other_roles":      "the creator is a member of another role than the profile",
	"profile_missing":          "the profile does not exist",
	"profile_can_log_in":       "the profile can log in: it must be NOLOGIN",
	"profile_not_administered": "the creator does not have ADMIN OPTION on the profile",
	"profile_too_powerful":     "the profile, or a role it belongs to, can administer roles or act on the server itself",
}

func (e *CreatorRefused) Error() string {
	text := creatorReasons[e.Reason]
	if text == "" {
		text = "the database gave an answer that is not understood"
	}
	if len(e.Roles) > 0 {
		text += ": " + strings.Join(e.Roles, ", ") + ", made by something else than this Vault"
	}
	return "the database account was refused (" + e.Reason + "): " + text
}

// CreatorTarget is a creator, the database it opens and the profile it gives.
type CreatorTarget struct {
	Host, TLSCertificateSHA256, ServerName string
	Database, Creator, Profile             string
	// Site whose agents reach Host (ADR-0250), and for the audit of a connection through it, the account,
	// the session it is made for, if any, and who asked.
	Site, AccountID, SessionID, ActorID string
}

// CreatorChecker asks the target whether a creator and its profile may do what they must and no more:
// a *CreatorRefused says what is wrong. Any other error is one of the connection.
type CreatorChecker interface {
	CheckCreator(ctx context.Context, target CreatorTarget, secret []byte) error
}

// WithPerSessionAccounts lets a database account make one account for each session (ADR-0240), kept in
// made while it exists.
func (s *VaultService) WithPerSessionAccounts(creators SessionAccounts, made domain.SessionAccountRepository) *VaultService {
	s.creators, s.made = creators, made
	return s
}

// SetDatabasePerSession makes accountID the creator of an account for each session, with the rights of
// profile (ADR-0240). The target is asked first, then the audit; nothing makes the account shared
// again, since everyone who may open a session would then be given the creator.
func (s *VaultService) SetDatabasePerSession(ctx context.Context, actorID string, actorRoles []string, accountID, profile string) error {
	if s.creators == nil || s.audit == nil {
		return ErrPerSessionOff
	}
	if err := domain.CheckDatabaseProfile(profile); err != nil {
		return err
	}
	emit := func(success bool, reason string) error {
		details := map[string]string{"identity": domain.DatabasePerSession, "profile": profile}
		if reason != "" {
			details["reason"] = reason
		}
		return s.emitWithDetails(ctx, actorID, "vault.database_identity_set", accountID, details, success)
	}
	if err := s.requireAdminAccess(ctx, actorRoles, accountID, DatabaseIdentityAction); err != nil {
		if errors.Is(err, ErrAccessDenied) {
			if auditErr := emit(false, ""); auditErr != nil {
				return fmt.Errorf("%w: cannot audit the refused change of the database identity: %w", ErrAuditUnavailable, auditErr)
			}
		}
		return err
	}
	a, err := s.accounts.Get(ctx, accountID)
	if err != nil {
		return err
	}
	switch {
	case a.DisabledAt != nil:
		return domain.ErrNotFound
	case !domain.IsDatabase(a.Protocol):
		return ErrNotDatabase
	case a.Protocol != domain.ProtocolPostgreSQL:
		return ErrPerSessionEngine
	case a.TLSCertificateSHA256 == "" || a.TargetDomain == "":
		return ErrNoTLSPin
	}
	if err := s.checkCreator(ctx, actorID, a, profile); err != nil {
		var refused *CreatorRefused
		if errors.As(err, &refused) {
			_ = emit(false, refused.Reason) // nothing changes, whatever the trail answers
		}
		return err
	}
	if err := emit(true, ""); err != nil {
		return fmt.Errorf("%w (the database identity was not changed): %w", ErrAuditUnavailable, err)
	}
	if err := s.accounts.SetDatabasePerSession(ctx, accountID, profile); err != nil {
		return err
	}
	log.Printf("password-vault: account %s now creates an account for each session, by %s", accountID, actorID)
	return nil
}

func (s *VaultService) checkCreator(ctx context.Context, actorID string, a *domain.PrivilegedAccount, profile string) error {
	if a.Site != "" && !s.sites {
		return ErrSitesOff
	}
	secret, err := s.currentSecret(ctx, a.ID)
	if err != nil {
		return err
	}
	defer securemem.Zero(secret)
	err = s.creators.CheckCreator(ctx, creatorTarget(a, profile, actorID, ""), secret)
	var refused *CreatorRefused
	if err == nil || errors.As(err, &refused) {
		return err
	}
	s.auditAddressRefusal(ctx, actorID, a.ID, err)
	return fmt.Errorf("%w: %w", ErrCreatorUnreached, err)
}

// OpensNoSession says whether no session can open with a, whoever asks: so that a request is refused
// before anybody approves it. The scope is refused all the same.
func (s *VaultService) OpensNoSession(ctx context.Context, a *domain.PrivilegedAccount) (bool, error) {
	if a.DatabaseIdentity == domain.DatabasePerSession && s.creators != nil {
		return false, nil
	}
	err := s.refuseCreator(ctx, a)
	if errors.Is(err, ErrCreatorNeverGiven) {
		return true, nil
	}
	return false, err
}

// maxListedSessionAccounts bounds what one answer names; the total is said beside.
const maxListedSessionAccounts = 200

// SessionAccountsOf says what accountID made on its database and is still written down, and how many in
// all (ADR-0240 §13). Whoever may make a creator of the account may read it, once it is disabled too:
// what it made may still be there.
func (s *VaultService) SessionAccountsOf(ctx context.Context, actorRoles []string, accountID string) ([]*domain.SessionAccount, int, error) {
	if s.made == nil {
		return nil, 0, ErrPerSessionOff
	}
	if err := s.requireAdminAccess(ctx, actorRoles, accountID, DatabaseIdentityAction); err != nil {
		return nil, 0, err
	}
	if _, err := s.accounts.Get(ctx, accountID); err != nil {
		return nil, 0, err
	}
	return s.made.ListSessionAccounts(ctx, accountID, maxListedSessionAccounts)
}

// StuckRemovals is how many accounts of past sessions could not be removed, for each of accounts that
// has some. The caller was allowed to list them.
func (s *VaultService) StuckRemovals(ctx context.Context, accounts []*domain.PrivilegedAccount) (map[string]int, error) {
	var creators []string
	for _, a := range accounts {
		if a.DatabaseIdentity == domain.DatabasePerSession {
			creators = append(creators, a.ID)
		}
	}
	if s.made == nil || len(creators) == 0 {
		return nil, nil
	}
	return s.made.StuckSessionAccounts(ctx, creators)
}

// refuseCreator is asked before the secret of a goes anywhere: a creator is given to nobody, neither
// under its own record nor under another one of the same user on the same server (ADR-0240 §6).
func (s *VaultService) refuseCreator(ctx context.Context, a *domain.PrivilegedAccount) error {
	if a.Protocol != domain.ProtocolPostgreSQL {
		return nil
	}
	creator, err := s.accounts.IsDatabaseCreator(ctx, a)
	if err != nil {
		return err
	}
	if creator {
		return ErrCreatorNeverGiven
	}
	return nil
}
