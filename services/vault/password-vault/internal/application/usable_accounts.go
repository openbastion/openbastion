package application

// The accounts an operator can open a session on (ADR-0161): the Vault's active accounts,
// filtered by the Authorization Service's own decision on session:create — the decision the
// Session Broker asks when the session is requested. Nothing here evaluates a policy.

import (
	"context"
	"errors"
	"fmt"

	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

const (
	// MaxUsableScan is how many active accounts one catalogue reads at most; MaxUsableAccounts how
	// many it returns at most. Starting values (ADR-0161 § 1), measured in the ADR.
	MaxUsableScan     = 5000
	MaxUsableAccounts = 500
	// UsableBatch is how many decisions one call to the Authorization Service asks.
	UsableBatch = 100

	// SessionCreateAction on SessionResourcePrefix+id is the decision a session request is
	// granted on (ADR-0114), asked here for the catalogue.
	SessionCreateAction   = "session:create"
	SessionResourcePrefix = "vault:account:"
)

// ErrTooManyAccounts: more active accounts than one catalogue reads. ErrAuthorizationUnavailable:
// the decisions could not all be had; nothing is returned rather than part of the list.
var (
	ErrTooManyAccounts          = errors.New("too_many_accounts")
	ErrAuthorizationUnavailable = errors.New("the Authorization Service could not decide")
)

// UsableAccounts returns the active accounts on which actorRoles may create a session, in id
// order, at most MaxUsableAccounts of them; truncated says some were left out.
func (s *VaultService) UsableAccounts(ctx context.Context, actorRoles []string) (accounts []domain.AccountSummary, truncated bool, err error) {
	active, err := s.accounts.ActiveSummaries(ctx, MaxUsableScan+1)
	if err != nil {
		return nil, false, fmt.Errorf("reading the accounts: %w", err)
	}
	if len(active) > MaxUsableScan {
		return nil, false, ErrTooManyAccounts
	}
	accounts = []domain.AccountSummary{}
	for start := 0; start < len(active); start += UsableBatch {
		batch := active[start:min(start+UsableBatch, len(active))]
		resources := make([]string, len(batch))
		for i, a := range batch {
			resources[i] = SessionResourcePrefix + a.ID
		}
		allowed, err := s.authz.AllowedExact(ctx, actorRoles, SessionCreateAction, resources)
		if err != nil {
			return nil, false, fmt.Errorf("%w: %v", ErrAuthorizationUnavailable, err)
		}
		if len(allowed) != len(batch) {
			return nil, false, fmt.Errorf("%w: %d decisions for %d accounts", ErrAuthorizationUnavailable, len(allowed), len(batch))
		}
		for i, ok := range allowed {
			if !ok {
				continue
			}
			if len(accounts) == MaxUsableAccounts {
				return accounts, true, nil
			}
			accounts = append(accounts, batch[i])
		}
	}
	return accounts, false, nil
}
