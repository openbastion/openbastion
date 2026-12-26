package application

// The accounts an operator can open a session on (ADR-0161): the Vault's active accounts,
// filtered by the Authorization Service's own decision on session:create — the decision the
// Session Broker asks when the session is requested. Nothing here evaluates a policy.

import (
	"context"
	"errors"
	"fmt"

	"github.com/openbastion/openbastion/pkg/accesscontext"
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

// UsableAccount is an account of the catalogue. Unmet is the kinds of conditions that close it for now
// (ADR-0236 §14); empty, it is open.
type UsableAccount struct {
	domain.AccountSummary
	Unmet []string
}

// UsableAccounts returns the active accounts on which actorRoles may create a session, in id
// order, at most MaxUsableAccounts of them; truncated says some were left out. An account that only the
// conditions of access close is returned with them, judged on known; without known, a Gateway of before
// ADR-0236 asks, that would refuse the list: it is left out.
func (s *VaultService) UsableAccounts(ctx context.Context, known *accesscontext.Facts, actorRoles []string) (accounts []UsableAccount, truncated bool, err error) {
	active, err := s.accounts.ActiveSummaries(ctx, MaxUsableScan+1)
	if err != nil {
		return nil, false, fmt.Errorf("reading the accounts: %w", err)
	}
	if len(active) > MaxUsableScan {
		return nil, false, ErrTooManyAccounts
	}
	accounts = []UsableAccount{}
	for start := 0; start < len(active); start += UsableBatch {
		batch := active[start:min(start+UsableBatch, len(active))]
		resources := make([]string, len(batch))
		for i, a := range batch {
			resources[i] = SessionResourcePrefix + a.ID
		}
		allowed, unmet, err := s.authz.AllowedExact(ctx, known, actorRoles, SessionCreateAction, resources)
		if err != nil {
			return nil, false, fmt.Errorf("%w: %v", ErrAuthorizationUnavailable, err)
		}
		if len(allowed) != len(batch) || unmet != nil && len(unmet) != len(batch) {
			return nil, false, fmt.Errorf("%w: %d decisions for %d accounts", ErrAuthorizationUnavailable, len(allowed), len(batch))
		}
		for i, ok := range allowed {
			a := UsableAccount{AccountSummary: batch[i]}
			if !ok {
				if known == nil || unmet == nil || len(unmet[i]) == 0 {
					continue
				}
				a.Unmet = unmet[i]
			}
			if len(accounts) == MaxUsableAccounts {
				return accounts, true, nil
			}
			accounts = append(accounts, a)
		}
	}
	return accounts, false, nil
}
