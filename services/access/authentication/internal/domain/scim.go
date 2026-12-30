package domain

import (
	"context"
	"errors"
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

	ErrTooManySCIMTokens = errors.New("this provider already has its secrets")
	ErrSCIMTokenNotFound = errors.New("no such SCIM secret")
)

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

// SCIMFilter keeps the persons with these values; "" is any. UserName and DisplayName are compared
// without case.
type SCIMFilter struct{ ExternalID, UserName, DisplayName string }

// SCIMToken is the secret of a provider, by its digest alone.
type SCIMToken struct {
	ID, Provider         string
	Hash                 []byte
	CreatedAt, ExpiresAt time.Time
	RevokedAt            *time.Time
}

// SCIMRepository keeps the persons and the secrets. A change of a person and a login of theirs never
// overlap: whichever comes second sees the other.
type SCIMRepository interface {
	// CreateSCIMPerson keeps p, announced anew if its ExternalID was that of a person removed. One
	// that comes inactive has the effect of ChangeSCIMPerson.
	CreateSCIMPerson(ctx context.Context, realm SCIMRealm, p SCIMPerson, owed func(User) AuditEvent) (SCIMPerson, error)
	SCIMPerson(ctx context.Context, provider, id string) (SCIMPerson, error)
	// SCIMPersons are those of filter from offset, limit at most, and how many there are in all.
	SCIMPersons(ctx context.Context, provider string, filter SCIMFilter, offset, limit int) ([]SCIMPerson, int, error)
	// ChangeSCIMPerson changes id. If it is then inactive, each account of the person that has a role
	// loses every one, in the same transaction, with what DisableUser ends, and what owed gives for it
	// is kept; the account is not disabled.
	ChangeSCIMPerson(ctx context.Context, realm SCIMRealm, id string, c SCIMPersonChange, owed func(User) AuditEvent) (SCIMPerson, error)
	// DeleteSCIMPerson removes id, with the same effect on its accounts, and keeps a mark: they may
	// not sign in until they are announced again.
	DeleteSCIMPerson(ctx context.Context, realm SCIMRealm, id string, owed func(User) AuditEvent) error

	// SignInAnnounced gives the account of u its display name, its roles and its link with the person
	// externalID, or makes it. ErrPersonInactive, ErrPersonDeleted, or ErrPersonNotAnnounced when
	// required, and nothing is done; nor is it to an account that is disabled, which is returned so.
	SignInAnnounced(ctx context.Context, realm SCIMRealm, externalID string, required bool, u User) (*User, error)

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
