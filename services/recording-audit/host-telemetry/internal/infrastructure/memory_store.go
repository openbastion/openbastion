package infrastructure

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
	"github.com/openbastion/openbastion/services/recording-audit/host-telemetry/internal/domain"
)

// MemoryStore implements domain.Store for development and tests: what it holds dies with the process.
type MemoryStore struct {
	mu     sync.Mutex
	hosts  []*memoryHost
	events []memoryEvent
	alerts []*memoryAlert
}

type memoryHost struct {
	domain.Host
	sha      string
	lastAt   time.Time
	budget   float64
	budgetAt time.Time
}

type memoryEvent struct {
	hostID string
	domain.Seen
	asked time.Time
}

type memoryAlert struct {
	domain.Alert
	raised time.Time
	told   bool
	toldAt time.Time
	count  int
}

func NewMemoryStore() *MemoryStore { return &MemoryStore{} }

func (s *MemoryStore) find(is func(*memoryHost) bool) (*memoryHost, error) {
	for _, h := range s.hosts {
		if h.RevokedAt == nil && is(h) {
			return h, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (s *MemoryStore) get(is func(*memoryHost) bool) (domain.Host, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, err := s.find(is)
	if err != nil {
		return domain.Host{}, err
	}
	return h.Host, nil
}

func (s *MemoryStore) Declare(_ context.Context, h domain.Host) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.find(func(o *memoryHost) bool { return o.Name == h.Name }); err == nil {
		return domain.ErrAlreadyExists
	}
	if _, err := s.find(func(o *memoryHost) bool {
		return o.Site == h.Site && slices.ContainsFunc(h.Addresses, func(a string) bool { return slices.Contains(o.Addresses, a) })
	}); err == nil {
		return domain.ErrAddressTaken
	}
	s.hosts = append(s.hosts, &memoryHost{Host: h, budget: domain.BudgetBurst, budgetAt: time.Now()})
	return nil
}

func (s *MemoryStore) Host(_ context.Context, name string) (domain.Host, error) {
	return s.get(func(h *memoryHost) bool { return h.Name == name })
}

func (s *MemoryStore) HostByToken(_ context.Context, token string) (domain.Host, error) {
	return s.get(func(h *memoryHost) bool { return token != "" && h.TokenSHA256 == token })
}

func (s *MemoryStore) HostByKey(_ context.Context, key string) (domain.Host, error) {
	return s.get(func(h *memoryHost) bool { return key != "" && h.KeySHA256 == key })
}

func (s *MemoryStore) Hosts(context.Context) ([]domain.Host, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.Host
	for _, h := range s.hosts {
		out = append(out, h.Host)
	}
	slices.SortFunc(out, func(a, b domain.Host) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), a.CreatedAt.Compare(b.CreatedAt))
	})
	return out, nil
}

func (s *MemoryStore) ReplaceToken(_ context.Context, id, token string, expiresAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, err := s.find(func(h *memoryHost) bool { return h.ID == id && h.KeySHA256 == "" })
	if err != nil {
		return domain.ErrAlreadyIn
	}
	h.TokenSHA256, h.TokenExpiresAt = token, expiresAt
	return nil
}

func (s *MemoryStore) Enrol(_ context.Context, id, token, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	h, err := s.find(func(h *memoryHost) bool {
		return h.ID == id && token != "" && h.TokenSHA256 == token && h.TokenExpiresAt.After(now) && h.KeySHA256 == ""
	})
	if err != nil {
		return domain.ErrBadToken
	}
	if slices.ContainsFunc(s.hosts, func(o *memoryHost) bool { return o.KeySHA256 == key }) {
		return domain.ErrKeyTaken
	}
	h.KeySHA256, h.TokenSHA256, h.EnrolledAt = key, "", &now
	return nil
}

func (s *MemoryStore) Revoke(_ context.Context, id, by string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, err := s.find(func(h *memoryHost) bool { return h.ID == id })
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	h.RevokedAt, h.RevokedBy, h.TokenSHA256 = &now, by, ""
	return nil
}

func (s *MemoryStore) Take(_ context.Context, id string, b hostevents.Batch, sha string, origin func(hostevents.Event) string) (domain.Taken, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, err := s.find(func(h *memoryHost) bool { return h.ID == id })
	if err != nil {
		return domain.Taken{}, err
	}
	now := time.Now().UTC()
	h.budget = min(domain.BudgetBurst, h.budget+domain.BudgetPerSecond*now.Sub(h.budgetAt).Seconds())
	h.budgetAt = now
	cost := float64(max(1, len(b.Events)))
	if h.budget < cost {
		return domain.Taken{Wait: time.Duration((cost - h.budget) / domain.BudgetPerSecond * float64(time.Second))}, nil
	}
	h.budget -= cost
	h.Version, h.Arch, h.Behind = b.Version, b.Arch, b.Behind
	alert, again := judge(b, sha, h.LastEvent, h.sha)
	if len(alert) > 0 {
		s.raise(h, domain.AlertConflict, alert, domain.AlertAgain)
	}
	if alert != nil {
		return domain.Taken{Last: h.LastEvent, SHA256: h.sha, LastAt: h.lastAt}, nil
	}
	if !again && len(b.Events) > 0 {
		placed := place(b.Events, origin)
		if n, last := outside(placed); n > 0 {
			s.raiseOutside(h, n, outsideDetails(last, ""))
		}
		for _, p := range placed {
			e := p.Event
			s.events = append(s.events, memoryEvent{id, domain.Seen{ID: int64(len(s.events) + 1), Host: h.Name, ReceivedAt: now, Event: e, Origin: p.Origin}, time.Time{}})
			if e.Kind == hostevents.KindLost {
				s.raise(h, domain.AlertLost, lossDetails(e), domain.AlertAgain)
			}
		}
		h.LastEvent, h.sha, h.lastAt = h.LastEvent+int64(len(b.Events)), sha, now
	}
	if h.Silent {
		since := h.EnrolledAt
		if h.LastSeenAt != nil {
			since = h.LastSeenAt
		}
		s.raise(h, domain.AlertBack, map[string]string{"silent_since": since.Format(time.RFC3339)}, 0)
	}
	h.LastSeenAt, h.Silent = &now, false
	return domain.Taken{Kept: true, Last: h.LastEvent, SHA256: h.sha, LastAt: h.lastAt}, nil
}

func (s *MemoryStore) raise(h *memoryHost, action string, details map[string]string, after time.Duration) {
	now := time.Now()
	i := slices.IndexFunc(s.alerts, func(a *memoryAlert) bool { return a.HostID == h.ID && a.Action == action })
	if i >= 0 {
		if after != 0 && (!s.alerts[i].told || now.Sub(s.alerts[i].raised) < after) {
			return
		}
		s.alerts = slices.Delete(s.alerts, i, i+1)
	}
	s.alerts = append(s.alerts, &memoryAlert{Alert: domain.Alert{HostID: h.ID, Host: h.Name, Action: action, Details: details}, raised: now})
}

func (s *MemoryStore) raiseOutside(h *memoryHost, n int, details map[string]string) {
	i := slices.IndexFunc(s.alerts, func(a *memoryAlert) bool { return a.HostID == h.ID && a.Action == domain.AlertOutside })
	if i < 0 {
		s.alerts = append(s.alerts, &memoryAlert{Alert: domain.Alert{HostID: h.ID, Host: h.Name, Action: domain.AlertOutside}, raised: time.Now()})
		i = len(s.alerts) - 1
	}
	s.alerts[i].Details = details
	s.alerts[i].count += n
}

func (s *MemoryStore) Claims(_ context.Context, perHost int) ([]domain.Claim, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var pending []memoryEvent
	for _, e := range s.events {
		if e.Origin == domain.OriginPending {
			pending = append(pending, e)
		}
	}
	slices.SortStableFunc(pending, func(a, b memoryEvent) int { return a.asked.Compare(b.asked) })
	of, out := map[string]int{}, []domain.Claim(nil)
	for _, e := range pending {
		if of[e.hostID]++; of[e.hostID] <= perHost {
			h := s.hosts[slices.IndexFunc(s.hosts, func(h *memoryHost) bool { return h.ID == e.hostID })]
			out = append(out, domain.Claim{EventID: e.ID, ReceivedAt: e.ReceivedAt, HostID: h.ID, Site: h.Site, Addresses: h.Addresses, Event: e.Event})
		}
	}
	return out, nil
}

// pending does what is asked to a login that still waits.
func (s *MemoryStore) pending(c domain.Claim, do func(*memoryEvent)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := slices.IndexFunc(s.events, func(e memoryEvent) bool { return e.ID == c.EventID && e.Origin == domain.OriginPending }); i >= 0 {
		do(&s.events[i])
	}
}

func (s *MemoryStore) Settle(_ context.Context, c domain.Claim, origin, reason string) error {
	s.pending(c, func(e *memoryEvent) {
		e.Origin, e.OriginReason = origin, reason
		if origin == domain.OriginOutside {
			s.raiseOutside(s.hosts[slices.IndexFunc(s.hosts, func(h *memoryHost) bool { return h.ID == e.hostID })], 1, outsideDetails(e.Event, reason))
		}
	})
	return nil
}

func (s *MemoryStore) Postpone(_ context.Context, c domain.Claim) error {
	s.pending(c, func(e *memoryEvent) { e.asked = time.Now() })
	return nil
}

func (s *MemoryStore) NoteSilent(_ context.Context, after time.Duration, heard time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, h := range s.hosts {
		if h.RevokedAt != nil || h.EnrolledAt == nil || h.Silent {
			continue
		}
		since := *h.EnrolledAt
		if h.LastSeenAt != nil {
			since = *h.LastSeenAt
		}
		if time.Since(since) > after && time.Since(heard) > after {
			h.Silent = true
			s.raise(h, domain.AlertSilent, map[string]string{"last_seen_at": since.Format(time.RFC3339)}, 0)
		}
	}
	return nil
}

func (s *MemoryStore) Tell(_ context.Context, tell func(domain.Alert) error) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range s.alerts {
		if !a.told || a.count > 0 && time.Since(a.toldAt) >= domain.OutsideAgain {
			if a.count > 0 {
				a.Details["count"] = strconv.Itoa(a.count)
			}
			if err := tell(a.Alert); err != nil {
				return false, err
			}
			a.told, a.toldAt, a.count = true, time.Now(), 0
			return true, nil
		}
	}
	return false, nil
}

func (s *MemoryStore) Search(_ context.Context, f domain.Filter) ([]domain.Seen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.Seen
	for _, e := range s.events {
		if e.At.Before(f.From) || !e.At.Before(f.To) || f.Host != "" && e.Host != f.Host || f.Kind != "" && e.Kind != f.Kind ||
			f.Account != "" && e.Account != f.Account && e.Target != f.Account || f.Address != "" && e.Address != f.Address || f.Origin != "" && e.Origin != f.Origin ||
			f.BeforeID != 0 && cmp.Or(e.At.Compare(f.BeforeAt), cmp.Compare(e.ID, f.BeforeID)) >= 0 {
			continue
		}
		out = append(out, e.Seen)
	}
	slices.SortFunc(out, func(a, b domain.Seen) int { return cmp.Or(b.At.Compare(a.At), cmp.Compare(b.ID, a.ID)) })
	return out[:min(len(out), f.Limit)], nil
}

// Prepare keeps the term, event by event.
func (s *MemoryStore) Prepare(_ context.Context, days int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	term := time.Now().AddDate(0, 0, -days-1)
	s.events = slices.DeleteFunc(s.events, func(e memoryEvent) bool { return e.ReceivedAt.Before(term) })
	return nil
}
