package infrastructure

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

var ErrUserNotFound = domain.ErrUserNotFound
var ErrUsernameTaken = domain.ErrUsernameTaken

type InMemoryStore struct {
	mu         sync.Mutex
	byID       map[string]*domain.User
	byUsername map[string]*domain.User
	attempts   map[string]domain.LoginAttempt
	samlLogins map[string]domain.SAMLLogin // ADR-0243, in saml_login_store.go
	mfa        memoryMFA                   // ADR-0062, in mfa_store.go
	issuers    map[string]string           // ADR-0078, in issuer_binding_store.go
	failures   map[string]loginFailure     // ADR-0181, in login_failure_store.go
	// ADR-0177, in recovery_code_store.go: by user id.
	recoveryCodes map[string][]memoryRecoveryCode
	// ADR-0178: trusted browser profiles, by account.
	trustedDevices map[string][]domain.TrustedDevice
	// ADR-0229, in user_admin_store.go: the audit events owed.
	owed    []memoryOwed
	owedSeq int64
	// ADR-0229, in directory_resync_store.go: by identity provider.
	resyncs map[string]memoryResync
	// ADR-0229, in account_store.go: by user id.
	activations map[string]domain.ActivationCode
	scim        memorySCIM // ADR-0244, in scim_store.go
}

func NewInMemoryStore() *InMemoryStore {
	return &InMemoryStore{byID: map[string]*domain.User{}, byUsername: map[string]*domain.User{}, attempts: map[string]domain.LoginAttempt{}, samlLogins: map[string]domain.SAMLLogin{},
		mfa: memoryMFA{challenges: map[string]domain.MFAChallenge{}, totp: map[string]totpState{}, codes: map[string]enrollmentCode{}, keys: map[string][]domain.WebAuthnCredential{}, actionGrants: map[string]memoryActionGrant{}, actionChallenges: map[string]memoryActionChallenge{}, passkeyChallenges: map[string]domain.PasskeyChallenge{}, loginApprovals: map[string]domain.LoginApproval{}}, trustedDevices: map[string][]domain.TrustedDevice{}, resyncs: map[string]memoryResync{}, activations: map[string]domain.ActivationCode{}, scim: memorySCIM{announced: map[string]string{}, cutAt: map[string]time.Time{}, withheld: map[memoryWithheld]time.Time{}, guards: map[string]memoryGuard{}}}
}

func (s *InMemoryStore) Create(ctx context.Context, u *domain.User) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.byUsername[u.Username]; exists {
		return ErrUsernameTaken
	}
	if u.ExternalSubject != "" {
		for _, other := range s.byID {
			if other.IdentitySource == u.IdentitySource && other.IdentityProvider == u.IdentityProvider && other.ExternalSubject == u.ExternalSubject {
				return ErrUsernameTaken
			}
		}
	}
	stored := copyUser(u)
	s.byID[u.ID] = stored
	s.byUsername[u.Username] = stored
	return nil
}

func (s *InMemoryStore) GetByUsername(ctx context.Context, username string) (*domain.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.byUsername[username]
	if !ok {
		return nil, ErrUserNotFound
	}
	return copyUser(u), nil
}

func (s *InMemoryStore) GetByID(ctx context.Context, id string) (*domain.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.byID[id]
	if !ok {
		return nil, ErrUserNotFound
	}
	return copyUser(u), nil
}

// GetActiveDisplayNames resolves all requested IDs under one lock and returns only active,
// named identities. Unknown, disabled, and nameless users are deliberately indistinguishable.
func (s *InMemoryStore) GetActiveDisplayNames(ctx context.Context, ids []string) ([]domain.UserDisplayName, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]domain.UserDisplayName, 0, len(ids))
	for _, id := range ids {
		u, ok := s.byID[id]
		if !ok || u.DisabledAt != nil || strings.TrimSpace(u.DisplayName) == "" {
			continue
		}
		out = append(out, domain.UserDisplayName{ID: u.ID, DisplayName: u.DisplayName})
	}
	return out, nil
}

// GetByExternalSubject is domain.UserRepository.GetByExternalSubject.
func (s *InMemoryStore) GetByExternalSubject(ctx context.Context, source, provider, subject string) (*domain.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, u := range s.byID {
		if subject != "" && u.IdentitySource == source && u.IdentityProvider == provider && u.ExternalSubject == subject {
			return copyUser(u), nil
		}
	}
	return nil, ErrUserNotFound
}

// CountExternalAccounts is PostgresStore.CountExternalAccounts.
func (s *InMemoryStore) CountExternalAccounts(ctx context.Context, source, provider string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, u := range s.byID {
		if u.IdentitySource == source && u.IdentityProvider == provider && u.ExternalSubject != "" {
			n++
		}
	}
	return n, nil
}

// UpdateIdentity is domain.UserRepository.UpdateIdentity.
func (s *InMemoryStore) UpdateIdentity(ctx context.Context, id, displayName string, roles []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.byID[id]
	if !ok {
		return ErrUserNotFound
	}
	u.DisplayName, u.Roles = displayName, append([]string(nil), roles...)
	return nil
}

// SaveAttempt is domain.LoginAttemptRepository.SaveAttempt.
func (s *InMemoryStore) SaveAttempt(ctx context.Context, a domain.LoginAttempt) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.attempts[a.State] = a
	return nil
}

// TakeAttempt is domain.LoginAttemptRepository.TakeAttempt.
func (s *InMemoryStore) TakeAttempt(ctx context.Context, state string) (domain.LoginAttempt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.attempts[state]
	if !ok {
		return a, domain.ErrAttemptNotFound
	}
	delete(s.attempts, state)
	return a, nil
}

// copyUser: what the store hands out is not what it holds — as with PostgreSQL, changing a
// user read from it changes nothing until it is written back.
func copyUser(u *domain.User) *domain.User {
	cp := *u
	cp.Roles = append([]string(nil), u.Roles...)
	if u.DisabledAt != nil {
		disabledAt := *u.DisabledAt
		cp.DisabledAt = &disabledAt
	}
	return &cp
}
