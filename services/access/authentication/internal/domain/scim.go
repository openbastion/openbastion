package domain

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
)

// What an identity provider announces by SCIM (ADR-0244). A person announced is not an account, and
// nothing here gives one a role.

var (
	ErrPersonNotFound = errors.New("no such person")
	// ErrPersonExists: another person of this provider has this userName or this externalId.
	ErrPersonExists = errors.New("a person with this userName or externalId exists")
	// Why a person may not sign in.
	ErrPersonInactive     = errors.New("the provider says this person is inactive")
	ErrPersonDeleted      = errors.New("the provider removed this person")
	ErrPersonNotAnnounced = errors.New("the provider has not announced this person")

	ErrGroupNotFound = errors.New("no such group")
	// ErrGroupExists: another group of this provider has this externalId, or this displayName and no
	// externalId either.
	ErrGroupExists = errors.New("this group exists")
	ErrGroupTooBig = fmt.Errorf("a group has %d members at most", MaxSCIMMembers)
	// ErrRolesWithheld: every role of a login is one its person has just lost.
	ErrRolesWithheld = errors.New("the provider has just taken away the groups of this person")

	ErrTooManySCIMTokens = errors.New("this provider already has its secrets")
	ErrSCIMTokenNotFound = errors.New("no such SCIM secret")
)

const (
	// MaxSCIMMembers bounds a group, so that it still fits in an answer.
	MaxSCIMMembers = 20_000
	// SCIMWithheld is how long a login begun before a role was lost could still bring it back: more
	// than the life of an attempt and of what ends it.
	SCIMWithheld = 15 * time.Minute

	// The guard of ADR-0244 §7: within SCIMGuardWindow, SCIM takes every role from half of a
	// provider's accounts at most, or from SCIMGuardLeast. Once it has refused a cut, the window no
	// longer moves until an administrator has looked: the provider tries again, and would pass bit by bit.
	SCIMGuardWindow = time.Hour
	SCIMGuardLeast  = 10
)

// SCIMHeldError refuses a cut that would take too many accounts out. Nothing of the request is done.
type SCIMHeldError struct {
	Accounts int // in use, or cut
	Cut      int // of these, already cut
	Would    int // more, that this one would cut
}

func (e *SCIMHeldError) Error() string {
	return fmt.Sprintf("%d of %d accounts were cut already, this would cut %d more: it waits for an administrator", e.Cut, e.Accounts, e.Would)
}

// SCIMGuard is a SCIMHeldError when cutting that many more accounts passes the bound.
func SCIMGuard(accounts, cut, would int) error {
	if would > 0 && cut+would > max(SCIMGuardLeast, (accounts+1)/2) {
		return &SCIMHeldError{Accounts: accounts, Cut: cut, Would: would}
	}
	return nil
}

// SCIMRealm is what the secret of a provider reaches: the persons it announced, and the accounts it
// vouches for.
type SCIMRealm struct {
	Provider string // its id in IDENTITY_PROVIDERS_FILE
	Source   string // the User.IdentitySource and…
	Accounts string // …the User.IdentityProvider of its accounts
}

// SCIMPerson is a person a provider announced.
type SCIMPerson struct {
	ID string
	// ExternalID is what the provider signs of this person when they sign in: the only link with an
	// account.
	ExternalID            string
	UserName, DisplayName string
	Active                bool
	CreatedAt, UpdatedAt  time.Time
}

// SCIMPersonChange is what changes of a person; nil stays as it is.
type SCIMPersonChange struct {
	ExternalID, UserName, DisplayName *string
	Active                            *bool
}

// Of is p once changed.
func (c SCIMPersonChange) Of(p SCIMPerson) SCIMPerson {
	for _, f := range []struct{ to, from *string }{{&p.ExternalID, c.ExternalID}, {&p.UserName, c.UserName}, {&p.DisplayName, c.DisplayName}} {
		if f.from != nil {
			*f.to = *f.from
		}
	}
	if c.Active != nil {
		p.Active = *c.Active
	}
	return p
}

// SCIMGroup is a group a provider announced. It gives nothing: it says what is lost with it.
type SCIMGroup struct {
	ID                      string
	ExternalID, DisplayName string   // either may be its name in the role map; ExternalID may be ""
	Members                 []string // ids of persons, sorted; nil when they were not asked for
	CreatedAt, UpdatedAt    time.Time
}

// SCIMGroupChange is what changes of a group; nil stays as it is.
type SCIMGroupChange struct {
	ExternalID, DisplayName *string
	Members                 *SCIMMembersChange
}

// SCIMMembersChange says who is a member afterwards, and who is not. An id that is no person of the
// provider is passed over: refusing it would hold back the departures said with it.
type SCIMMembersChange struct {
	Only   bool            // nobody else is
	Member map[string]bool // by id of person
}

// Of is the names of g once changed.
func (c SCIMGroupChange) Of(g SCIMGroup) SCIMGroup {
	if c.ExternalID != nil {
		g.ExternalID = *c.ExternalID
	}
	if c.DisplayName != nil {
		g.DisplayName = *c.DisplayName
	}
	return g
}

// SCIMWorth is the roles that groups of these names give together, by the role map.
type SCIMWorth func(names ...string) []string

// SCIMMembership is a person whose place in a group, or whose group, changes.
type SCIMMembership struct {
	ExternalID string
	Was, Is    bool     // a member of it, before and after
	Others     []string // the names of the other groups they are in
}

// Lost is what m no longer gives when the names of its group go from before to after, and Gives what
// it gives afterwards.
func (m SCIMMembership) Lost(worth SCIMWorth, before, after []string) (lost, gives []string) {
	if m.Is {
		gives = worth(after...)
	}
	if !m.Was {
		return nil, gives
	}
	names := slices.Clone(m.Others)
	if m.Is {
		names = append(names, after...)
	}
	still := worth(names...)
	for _, r := range worth(before...) {
		if !slices.Contains(still, r) {
			lost = append(lost, r)
		}
	}
	return lost, gives
}

// SCIMOwed is the audit event of an account that SCIM leaves with these roles; u is as it was.
type SCIMOwed func(u User, left []string) AuditEvent

// SCIMFilter keeps the persons with these values; "" is any. UserName and DisplayName are compared
// without case.
type SCIMFilter struct{ ExternalID, UserName, DisplayName string }

// SCIMToken is the secret of a provider, by its digest alone.
type SCIMToken struct {
	ID, Provider         string
	Hash                 []byte
	CreatedAt, ExpiresAt time.Time
	RevokedAt            *time.Time
	LastUsedAt           *time.Time // about: NoteSCIMTokenUsed
	RefusedAt            *time.Time // about: NoteSCIMTokenRefused
}

// SCIMStatus is where a provider stands: a time that is nil never was, or is over.
type SCIMStatus struct {
	LastRequestAt            *time.Time // with a secret in force then
	Active, Inactive, Groups int        // persons, those removed left out
	SecretExpiresAt          *time.Time // of the last of its secrets in force
	HeldSince                *time.Time // departures wait for an administrator
	ConfirmedUntil           *time.Time // an administrator lets them all through
	SilentReason             string     // one of SCIMNoRequest and the like, once told; "" otherwise
	SilentSince              *time.Time // nil too for one that never called
}

// What a provider that declares SCIM says of the holder of an account.
const (
	SCIMActive       = "active"
	SCIMInactive     = "inactive"
	SCIMRemoved      = "removed"
	SCIMNotAnnounced = "not_announced" // or under another identifier: their departure would not be seen
)

// SCIMAnnounced is one of these, and since when; nil when nobody was announced.
type SCIMAnnounced struct {
	State     string
	ChangedAt *time.Time
}

// SCIMRepository keeps the persons and the secrets. A change of a person and a login of theirs never
// overlap: whichever comes second sees the other.
type SCIMRepository interface {
	// CreateSCIMPerson keeps p, announced anew if its ExternalID was that of a person removed. One
	// that comes inactive has the effect of ChangeSCIMPerson.
	CreateSCIMPerson(ctx context.Context, realm SCIMRealm, p SCIMPerson, owed SCIMOwed) (SCIMPerson, error)
	SCIMPerson(ctx context.Context, provider, id string) (SCIMPerson, error)
	// SCIMPersons are those of filter from offset, limit at most, and how many there are in all.
	SCIMPersons(ctx context.Context, provider string, filter SCIMFilter, offset, limit int) ([]SCIMPerson, int, error)
	// ChangeSCIMPerson changes id. If it is then inactive, each account of the person that has a role
	// loses every one, in the same transaction, with what DisableUser ends, and what owed gives for it
	// is kept; the account is not disabled. Too many accounts at once are a SCIMHeldError, here and in
	// all that takes roles below.
	ChangeSCIMPerson(ctx context.Context, realm SCIMRealm, id string, c SCIMPersonChange, owed SCIMOwed) (SCIMPerson, error)
	// DeleteSCIMPerson removes id, with the same effect on its accounts, and keeps a mark: they may
	// not sign in until they are announced again.
	DeleteSCIMPerson(ctx context.Context, realm SCIMRealm, id string, owed SCIMOwed) error

	// CreateSCIMGroup keeps g with those of members who are persons of the provider.
	CreateSCIMGroup(ctx context.Context, provider string, g SCIMGroup, worth SCIMWorth) (SCIMGroup, error)
	// SCIMGroup is a group, with its members if asked.
	SCIMGroup(ctx context.Context, provider, id string, members bool) (SCIMGroup, error)
	// SCIMGroups are those of filter, without their members.
	SCIMGroups(ctx context.Context, provider string, filter SCIMFilter, offset, limit int) ([]SCIMGroup, int, error)
	// ChangeSCIMGroup changes id, and takes from the accounts of its persons each role that they no
	// longer have by a group announced; one left with none loses what ChangeSCIMPerson ends. No
	// account gains a role. It gives the group without its members.
	ChangeSCIMGroup(ctx context.Context, realm SCIMRealm, id string, c SCIMGroupChange, worth SCIMWorth, owed SCIMOwed) (SCIMGroup, error)
	// DeleteSCIMGroup removes id, with the effect of all its members leaving it.
	DeleteSCIMGroup(ctx context.Context, realm SCIMRealm, id string, worth SCIMWorth, owed SCIMOwed) error

	// TellSCIMHeld keeps that a cut of provider was refused, until ConfirmSCIMDepartures; e is owed the
	// first time, then every repeat.
	TellSCIMHeld(ctx context.Context, provider string, repeat time.Duration, e AuditEvent) error
	// ConfirmSCIMDepartures lifts the guard of provider until then, and forgets the cuts of before.
	ConfirmSCIMDepartures(ctx context.Context, provider string, until time.Time) error

	// SignInAnnounced gives the account of u its display name, its roles and its link with the person
	// externalID, or makes it. It leaves out the roles this person has just lost by a group.
	// ErrPersonInactive, ErrPersonDeleted, ErrPersonNotAnnounced when required, or ErrRolesWithheld when
	// no role is left, and nothing is done; nor is it to an account that is disabled, which is returned so.
	SignInAnnounced(ctx context.Context, realm SCIMRealm, externalID string, required bool, u User) (*User, error)

	// SCIMStatuses is where each of providers stands.
	SCIMStatuses(ctx context.Context, providers []string) (map[string]SCIMStatus, error)
	// SCIMAnnounced is what provider announces of the holder of userID, an account of its own.
	SCIMAnnounced(ctx context.Context, provider, userID string) (SCIMAnnounced, error)
	// NoteSCIMTokenUsed keeps that the secret id was used now, unless that was kept less than every ago.
	NoteSCIMTokenUsed(ctx context.Context, id string, every time.Duration) error
	// NoteSCIMTokenRefused is the same of a secret that is no longer in force.
	NoteSCIMTokenRefused(ctx context.Context, id string, every time.Duration) error
	// TellSCIMSilence keeps what SCIMCalls.Silence says of the provider of rule, and what owed gives
	// when it is news: once, however many instances ask.
	TellSCIMSilence(ctx context.Context, rule SCIMSilenceRule, owed func(SCIMSilence) AuditEvent) error

	// SaveSCIMToken keeps t unless its provider has max in force already: ErrTooManySCIMTokens.
	SaveSCIMToken(ctx context.Context, t SCIMToken, max int) error
	SCIMTokenByHash(ctx context.Context, hash []byte) (SCIMToken, error)
	SCIMTokens(ctx context.Context) ([]SCIMToken, error)
	// RevokeSCIMToken revokes a secret in force and keeps what owed gives, or ErrSCIMTokenNotFound.
	RevokeSCIMToken(ctx context.Context, id string, owed func(SCIMToken) AuditEvent) error
	// TellSCIMTokensEnding keeps what owed gives for each secret in force of providers that ends
	// before, once in its life.
	TellSCIMTokensEnding(ctx context.Context, providers []string, before time.Time, owed func(SCIMToken) AuditEvent) error
}
