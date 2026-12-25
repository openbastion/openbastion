package infrastructure

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
)

type InMemoryStore struct {
	mu       sync.Mutex
	policies []*domain.Policy
	owed     []memoryOwed
	owedSeq  int64
}

// memoryOwed is an owed audit event of the in-memory store: a restart loses it, with the policies.
type memoryOwed struct {
	event domain.AuditEvent
	due   time.Time
}

func NewInMemoryStore() *InMemoryStore { return &InMemoryStore{} }

func (s *InMemoryStore) Create(ctx context.Context, p *domain.Policy, recorded func() error) error {
	if err := recorded(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.policies = append(s.policies, p)
	return nil
}

func (s *InMemoryStore) CreateOwing(ctx context.Context, p *domain.Policy, owed domain.AuditEvent, guard domain.Guard) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if guard != nil {
		if err := guard(slices.Clone(s.policies)); err != nil {
			return err
		}
	}
	s.policies = append(s.policies, p)
	s.owe(owed)
	return nil
}

func (s *InMemoryStore) owe(e domain.AuditEvent) {
	s.owedSeq++
	e.Seq = s.owedSeq
	s.owed = append(s.owed, memoryOwed{event: e})
}

func (s *InMemoryStore) Withdraw(ctx context.Context, w domain.Withdrawal, guard domain.Guard, recorded func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := guard(slices.Clone(s.policies)); err != nil {
		return err
	}
	at := slices.IndexFunc(s.policies, func(p *domain.Policy) bool { return p.ID == w.PolicyID })
	if at < 0 {
		return domain.ErrNoSuchPolicy
	}
	if err := recorded(); err != nil {
		return err
	}
	s.policies = slices.Delete(slices.Clone(s.policies), at, at+1)
	return nil
}

func (s *InMemoryStore) WithdrawOwing(ctx context.Context, w domain.Withdrawal, guard domain.Guard, owed domain.AuditEvent) error {
	return s.Withdraw(ctx, w, guard, func() error { s.owe(owed); return nil })
}

func (s *InMemoryStore) NextOwedAudit(ctx context.Context, lease time.Duration) (domain.AuditEvent, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now, first := time.Now(), -1
	for i, o := range s.owed {
		if !o.due.After(now) && (first < 0 || o.due.Before(s.owed[first].due)) {
			first = i
		}
	}
	if first < 0 {
		return domain.AuditEvent{}, false, nil
	}
	s.owed[first].due = now.Add(lease)
	return s.owed[first].event, true, nil
}

func (s *InMemoryStore) OwedAuditSent(ctx context.Context, seq int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.owed = slices.DeleteFunc(s.owed, func(o memoryOwed) bool { return o.event.Seq == seq })
	return nil
}

func (s *InMemoryStore) Count(ctx context.Context) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.policies), nil
}

func (s *InMemoryStore) ForRoles(ctx context.Context, roles []string) ([]*domain.Policy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	roleSet := make(map[string]bool, len(roles))
	for _, r := range roles {
		roleSet[r] = true
	}
	var out []*domain.Policy
	for _, p := range s.policies {
		if roleSet[p.Role] {
			out = append(out, p)
		}
	}
	return out, nil
}

func (s *InMemoryStore) All(ctx context.Context) ([]*domain.Policy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.policies), nil
}

func (s *InMemoryStore) List(ctx context.Context, filter domain.PolicyFilter, limit, offset int) ([]*domain.Policy, int, error) {
	all, _ := s.All(ctx)
	kept := slices.DeleteFunc(all, func(p *domain.Policy) bool {
		return filter.Role != "" && p.Role != filter.Role || filter.Effect != "" && p.Effect != filter.Effect
	})
	domain.SortPolicies(kept)
	from := min(offset, len(kept))
	return kept[from:min(from+limit, len(kept))], len(kept), nil
}

func (s *InMemoryStore) WildcardAllows(ctx context.Context) ([]*domain.Policy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*domain.Policy
	for _, p := range s.policies {
		if p.Effect == domain.EffectAllow && strings.HasSuffix(p.ResourcePattern, "*") {
			out = append(out, p)
		}
	}
	return out, nil
}
