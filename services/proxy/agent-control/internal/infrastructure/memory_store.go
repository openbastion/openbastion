package infrastructure

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/openbastion/openbastion/services/proxy/agent-control/internal/domain"
)

// MemoryStore implements domain.Store in memory, for one instance: development and tests.
type MemoryStore struct {
	mu       sync.Mutex
	sites    map[string]domain.Site
	agents   map[string]*domain.Agent
	presence map[string][]domain.Presence // by instance
	outages  map[string]*outage
}

type outage struct {
	since time.Time
	told  bool
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{sites: map[string]domain.Site{}, agents: map[string]*domain.Agent{}, presence: map[string][]domain.Presence{}, outages: map[string]*outage{}}
}

func (s *MemoryStore) CreateSite(_ context.Context, site domain.Site) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sites[site.Name]; ok {
		return domain.ErrAlreadyExists
	}
	s.sites[site.Name] = site
	return nil
}

func (s *MemoryStore) Site(_ context.Context, name string) (domain.Site, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	site, ok := s.sites[name]
	if !ok {
		return domain.Site{}, domain.ErrNotFound
	}
	return site, nil
}

func (s *MemoryStore) Sites(context.Context) ([]domain.Site, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]domain.Site, 0, len(s.sites))
	for _, site := range s.sites {
		out = append(out, site)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (s *MemoryStore) DeclareAgent(_ context.Context, a domain.Agent, limit int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sites[a.Site]; !ok {
		return domain.ErrNotFound
	}
	n := 0
	for _, other := range s.agents {
		if other.Site == a.Site && other.RevokedAt == nil {
			n++
			if other.Name == a.Name {
				return domain.ErrAlreadyExists
			}
		}
	}
	if n >= limit {
		return domain.ErrTooManyAgents
	}
	s.agents[a.ID] = &a
	return nil
}

func (s *MemoryStore) find(match func(*domain.Agent) bool) (domain.Agent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range s.agents {
		if a.RevokedAt == nil && match(a) {
			return *a, nil
		}
	}
	return domain.Agent{}, domain.ErrNotFound
}

func (s *MemoryStore) Agent(_ context.Context, site, name string) (domain.Agent, error) {
	return s.find(func(a *domain.Agent) bool { return a.Site == site && a.Name == name })
}

func (s *MemoryStore) AgentByToken(_ context.Context, token string) (domain.Agent, error) {
	return s.find(func(a *domain.Agent) bool { return token != "" && a.TokenSHA256 == token })
}

func (s *MemoryStore) Agents(context.Context) ([]domain.Agent, error) {
	return s.list(func(*domain.Agent) bool { return true }), nil
}

func (s *MemoryStore) Enrolled(context.Context) ([]domain.Agent, error) {
	return s.list(func(a *domain.Agent) bool { return a.KeySHA256 != "" && a.RevokedAt == nil }), nil
}

func (s *MemoryStore) list(match func(*domain.Agent) bool) []domain.Agent {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.Agent
	for _, a := range s.agents {
		if match(a) {
			out = append(out, *a)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Site != out[j].Site {
			return out[i].Site < out[j].Site
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out
}

func (s *MemoryStore) ReplaceToken(_ context.Context, id, token string, expiresAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.agents[id]
	if a == nil || a.RevokedAt != nil || a.KeySHA256 != "" {
		return domain.ErrAlreadyIn
	}
	a.TokenSHA256, a.TokenExpiresAt = token, expiresAt
	return nil
}

func (s *MemoryStore) Enrol(_ context.Context, id, token, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.agents[id]
	if a == nil || token == "" || a.TokenSHA256 != token || a.RevokedAt != nil || !time.Now().Before(a.TokenExpiresAt) {
		return domain.ErrBadToken
	}
	for _, other := range s.agents {
		if other.KeySHA256 == key {
			return domain.ErrKeyTaken
		}
	}
	now := time.Now().UTC()
	a.KeySHA256, a.TokenSHA256, a.EnrolledAt = key, "", &now
	return nil
}

func (s *MemoryStore) Revoke(_ context.Context, id, by string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.agents[id]
	if a == nil || a.RevokedAt != nil {
		return domain.ErrNotFound
	}
	now := time.Now().UTC()
	a.RevokedAt, a.RevokedBy, a.TokenSHA256 = &now, by, ""
	return nil
}

func (s *MemoryStore) MayConnect(_ context.Context, id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.agents[id]
	return a != nil && a.RevokedAt == nil && a.KeySHA256 != "", nil
}

func (s *MemoryStore) Beat(_ context.Context, instance string, connected []domain.Presence) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.presence[instance] = append([]domain.Presence(nil), connected...)
	return len(s.presence), nil
}

func (s *MemoryStore) Leave(_ context.Context, instance string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.presence, instance)
	return nil
}

func (s *MemoryStore) Connected(context.Context) ([]domain.Presence, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.Presence
	for _, p := range s.presence {
		out = append(out, p...)
	}
	return out, nil
}

// watched are the sites with an enrolled agent: true if one of them is connected. s.mu is held.
func (s *MemoryStore) watched() map[string]bool {
	connected := map[string]bool{}
	for _, list := range s.presence {
		for _, p := range list {
			connected[p.AgentID] = true
		}
	}
	out := map[string]bool{}
	for _, a := range s.agents {
		if a.KeySHA256 != "" && a.RevokedAt == nil {
			out[a.Site] = out[a.Site] || connected[a.ID]
		}
	}
	return out
}

func (s *MemoryStore) WatchSites(_ context.Context, after time.Duration, tell func(domain.Outage) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sites := s.watched()
	for site, reached := range sites {
		if !reached && s.outages[site] == nil {
			s.outages[site] = &outage{since: time.Now()}
		}
	}
	for site, o := range s.outages {
		reached, inUse := sites[site]
		switch {
		case !inUse, reached && !o.told:
			delete(s.outages, site)
		case reached:
			if err := tell(domain.Outage{Site: site, Since: o.since, Over: true}); err != nil {
				return err
			}
			delete(s.outages, site)
		case !o.told && after > 0 && time.Since(o.since) >= after:
			if err := tell(domain.Outage{Site: site, Since: o.since}); err != nil {
				return err
			}
			o.told = true
		}
	}
	return nil
}

func (s *MemoryStore) Down(context.Context) (map[string]time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out, sites := map[string]time.Time{}, s.watched()
	for site, o := range s.outages {
		if reached, inUse := sites[site]; inUse && !reached {
			out[site] = o.since
		}
	}
	return out, nil
}
