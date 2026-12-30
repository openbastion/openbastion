package infrastructure

import (
	"context"
	"slices"
	"sort"
	"time"

	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

// InMemoryStore as domain.SessionAccountRepository (ADR-0240): PostgresStore's rules, on this process's clock.

type sessionAccount struct {
	domain.SessionAccount
	next time.Time
}

// ReserveSessionAccount is domain.SessionAccountRepository.ReserveSessionAccount.
func (s *InMemoryStore) ReserveSessionAccount(_ context.Context, scopeToken string, a *domain.SessionAccount) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok := s.scopes[scopeToken]
	if !ok {
		return domain.ErrNotFound
	}
	if g.SessionEnded {
		return domain.ErrSessionEnded
	}
	failing, made := 0, 0
	for _, other := range s.made {
		if other.SessionID == a.SessionID {
			made++
		}
		if other.AccountID == a.AccountID && other.State == domain.SessionAccountRemoving && other.LastError != "" {
			failing++
		}
	}
	if failing >= domain.MaxPendingRemovals {
		return domain.ErrTooManyRemovals
	}
	if made >= domain.MaxAccountsPerSession {
		return domain.ErrTooManySessionAccounts
	}
	kept := &sessionAccount{SessionAccount: *a, next: time.Now().Add(domain.SessionAccountLease)}
	kept.State = domain.SessionAccountCreating
	s.made[a.Role] = kept
	return nil
}

// ActivateSessionAccount is domain.SessionAccountRepository.ActivateSessionAccount.
func (s *InMemoryStore) ActivateSessionAccount(_ context.Context, role string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.made[role]
	if !ok || a.State != domain.SessionAccountCreating {
		return false, nil
	}
	a.State, a.next = domain.SessionAccountActive, a.EndsAt
	return true, nil
}

func (a *sessionAccount) remove() {
	a.State = domain.SessionAccountRemoving
	if a.RemovingSince == nil {
		now := time.Now()
		a.RemovingSince = &now
	}
}

// RemoveSessionAccountNow is domain.SessionAccountRepository.RemoveSessionAccountNow.
func (s *InMemoryStore) RemoveSessionAccountNow(_ context.Context, role string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a, ok := s.made[role]; ok && a.State != domain.SessionAccountRemoved {
		a.remove()
		a.next = time.Now()
	}
	return nil
}

// ForgetSessionAccount is domain.SessionAccountRepository.ForgetSessionAccount.
func (s *InMemoryStore) ForgetSessionAccount(_ context.Context, role string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.made, role)
	return nil
}

// EndSession is domain.SessionAccountRepository.EndSession.
func (s *InMemoryStore) EndSession(_ context.Context, sessionID string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, g := range s.scopes {
		if g.SessionID == sessionID && !g.SessionEndsAt.IsZero() {
			g.SessionEnded = true
		}
	}
	var roles []string
	for role, a := range s.made {
		if a.SessionID != sessionID {
			continue
		}
		switch a.State {
		case domain.SessionAccountActive:
			a.next = time.Now()
			roles = append(roles, role)
			a.remove()
		case domain.SessionAccountCreating:
			a.remove()
		}
	}
	return roles, nil
}

// DueSessionAccounts is domain.SessionAccountRepository.DueSessionAccounts.
func (s *InMemoryStore) DueSessionAccounts(_ context.Context, limit int) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var due []*sessionAccount
	for _, a := range s.made {
		if !a.next.After(time.Now()) {
			due = append(due, a)
		}
	}
	sort.Slice(due, func(i, j int) bool { return due[i].next.Before(due[j].next) })
	var roles []string
	for _, a := range due[:min(limit, len(due))] {
		roles = append(roles, a.Role)
	}
	return roles, nil
}

// ClaimSessionAccount is domain.SessionAccountRepository.ClaimSessionAccount.
func (s *InMemoryStore) ClaimSessionAccount(_ context.Context, role string) (*domain.SessionAccount, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.made[role]
	if !ok || a.next.After(time.Now()) {
		return nil, nil
	}
	if a.State != domain.SessionAccountRemoved {
		a.remove()
	}
	a.Attempts++
	a.next = time.Now().Add(domain.SessionAccountLease)
	taken := a.SessionAccount
	return &taken, nil
}

// RemovalFailed is domain.SessionAccountRepository.RemovalFailed.
func (s *InMemoryStore) RemovalFailed(_ context.Context, role, reason string, retryIn time.Duration, alerted bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a, ok := s.made[role]; ok && a.State == domain.SessionAccountRemoving {
		now := time.Now()
		a.LastError, a.next = reason, now.Add(retryIn)
		if alerted {
			a.AlertedAt = &now
		}
	}
	return nil
}

// MarkSessionAccountRemoved is domain.SessionAccountRepository.MarkSessionAccountRemoved.
func (s *InMemoryStore) MarkSessionAccountRemoved(_ context.Context, role string, retryIn time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a, ok := s.made[role]; ok {
		a.State, a.LastError, a.next = domain.SessionAccountRemoved, "", time.Now().Add(retryIn)
	}
	return nil
}

// UnknownSessionRoles is domain.SessionAccountRepository.UnknownSessionRoles.
func (s *InMemoryStore) UnknownSessionRoles(_ context.Context, roles []string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var unknown []string
	for _, role := range roles {
		if _, ok := s.made[role]; !ok {
			unknown = append(unknown, role)
		}
	}
	return unknown, nil
}

// ListSessionAccounts is domain.SessionAccountRepository.ListSessionAccounts.
func (s *InMemoryStore) ListSessionAccounts(_ context.Context, accountID string, limit int) ([]*domain.SessionAccount, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var made []*domain.SessionAccount
	for _, a := range s.made {
		if a.AccountID == accountID {
			one := a.SessionAccount
			made = append(made, &one)
		}
	}
	sort.Slice(made, func(i, j int) bool {
		a, b := made[i], made[j]
		if a.Stuck() != b.Stuck() {
			return a.Stuck()
		}
		if !a.EndsAt.Equal(b.EndsAt) {
			return a.EndsAt.Before(b.EndsAt)
		}
		return a.Role < b.Role
	})
	return made[:min(limit, len(made))], len(made), nil
}

// StuckSessionAccounts is domain.SessionAccountRepository.StuckSessionAccounts.
func (s *InMemoryStore) StuckSessionAccounts(_ context.Context, accountIDs []string) (map[string]int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stuck := map[string]int{}
	for _, a := range s.made {
		if a.Stuck() && slices.Contains(accountIDs, a.AccountID) {
			stuck[a.AccountID]++
		}
	}
	return stuck, nil
}

// CountSessionAccounts is domain.SessionAccountRepository.CountSessionAccounts.
func (s *InMemoryStore) CountSessionAccounts(context.Context) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.made), nil
}
