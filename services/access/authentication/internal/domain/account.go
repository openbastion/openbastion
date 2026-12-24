package domain

// An account as its administrators see it, and the code with which its holder chooses a password
// (ADR-0229 §3 and §8).

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"time"
)

// Account is what an administrator reads of a user. Never a password hash.
type Account struct {
	ID               string
	Username         string
	DisplayName      string
	IdentitySource   string
	IdentityProvider string
	Roles            []string
	DisabledAt       *time.Time
	// Pending: a local account that has no password yet; it waits for its activation code.
	Pending  bool
	Revision string
}

// The states an account is found by.
const (
	AccountActive   = "active"
	AccountPending  = "pending"
	AccountDisabled = "disabled"
)

// State is one of the above.
func (a Account) State() string {
	switch {
	case a.DisabledAt != nil:
		return AccountDisabled
	case a.Pending:
		return AccountPending
	}
	return AccountActive
}

// AccountOf is u without what an administrator does not read.
func AccountOf(u *User) Account {
	source := u.IdentitySource
	if source == "" {
		source = SourceLocal
	}
	return Account{ID: u.ID, Username: u.Username, DisplayName: u.DisplayName, IdentitySource: source, IdentityProvider: u.IdentityProvider,
		Roles: append([]string{}, u.Roles...), DisabledAt: u.DisabledAt, Pending: source == SourceLocal && u.PasswordHash == "", Revision: u.Revision()}
}

// Revision names the state a decision about u rests on: its roles, whether it is disabled, and
// everything that ended its tokens. It is computed, not kept: no write can forget to move it. The
// same state has the same revision, and the decision still stands.
func (u *User) Revision() string {
	roles := slices.Compact(slices.Sorted(slices.Values(u.Roles)))
	state, _ := json.Marshal([]any{u.ID, roles, u.DisabledAt != nil, u.TokenEpoch})
	sum := sha256.Sum256(state)
	return hex.EncodeToString(sum[:16])
}

// AccountSearch: Text is looked for in the name and the display name, whatever the case; State is
// one of the states, or "" for all.
type AccountSearch struct {
	Text          string
	State         string
	Offset, Limit int
}

// ActivationCode is what is kept of a code: its SHA-256.
type ActivationCode struct {
	Hash      []byte
	ExpiresAt time.Time
}

// AccountRepository reads the accounts, and keeps their activation codes.
type AccountRepository interface {
	// SearchAccounts gives one page in the order of the names, and how many accounts match in all.
	SearchAccounts(ctx context.Context, q AccountSearch) (page []Account, total int, err error)
	// CreateWithActivation makes u, which has no password, and its code, or neither.
	CreateWithActivation(ctx context.Context, u *User, code ActivationCode) error
	// PutActivationCode replaces the code of id if the account is still at revision, or ErrUserChanged.
	PutActivationCode(ctx context.Context, id, revision string, code ActivationCode) error
	// HasActivationCode: hash is the code of id, and it is in time.
	HasActivationCode(ctx context.Context, id string, hash []byte, now time.Time) (bool, error)
	// Activate takes the code once and, in the same transaction, sets the password, ends every token
	// issued so far and drops the logins under way and the trusted devices: they were let in under the
	// password of before. The second factor stays. False: no such code, too late, or account disabled.
	Activate(ctx context.Context, id string, hash []byte, passwordHash string, now time.Time) (bool, error)
}
