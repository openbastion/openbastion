package infrastructure

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// memoryReevaluation is a row of session_reevaluations; a zero date is a NULL.
type memoryReevaluation struct {
	due, lease, firstFailed, alertDue, auditDue time.Time
	reason, cause, change                       string
}

// ClaimReevaluations is domain.ReevaluationRepository.ClaimReevaluations, under the store's lock.
func (s *InMemoryStore) ClaimReevaluations(_ context.Context, now time.Time, interval, lease time.Duration, limit int) ([]domain.DueReevaluation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, r := range s.reevaluations {
		if sess := s.sessions[id]; (sess == nil || sess.Status != domain.StatusActive) && r.auditDue.IsZero() && r.alertDue.IsZero() {
			delete(s.reevaluations, id)
		}
	}
	var ids []string
	for id, sess := range s.sessions {
		if sess.Status != domain.StatusActive || sess.ExpiresAt.Before(now) {
			continue
		}
		r := s.reevaluations[id]
		if r == nil {
			r = &memoryReevaluation{due: now}
			s.reevaluations[id] = r
		}
		due := !r.due.After(now) || r.due.After(now.Add(interval))
		leased := r.lease.After(now) && !r.lease.After(now.Add(lease))
		if due && !leased {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := s.reevaluations[ids[i]].due, s.reevaluations[ids[j]].due
		if !a.Equal(b) {
			return a.Before(b)
		}
		return ids[i] < ids[j]
	})
	var out []domain.DueReevaluation
	for _, id := range ids[:min(limit, len(ids))] {
		r := s.reevaluations[id]
		r.lease = now.Add(lease)
		cp := *s.sessions[id]
		out = append(out, domain.DueReevaluation{Session: &cp, FirstFailedAt: r.firstFailed, Change: r.change})
	}
	return out, nil
}

func (s *InMemoryStore) reevaluation(id string, change func(*memoryReevaluation)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.reevaluations[id]; r != nil {
		change(r)
	}
	return nil
}

func (s *InMemoryStore) RequestReevaluation(_ context.Context, now time.Time, c domain.AccessChange) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reevaluationRequests[c.Ref()] {
		return false, nil
	}
	s.reevaluationRequests[c.Ref()] = true
	for id, r := range s.reevaluations {
		sess := s.sessions[id]
		if sess == nil || sess.Status != domain.StatusActive ||
			c.Kind == domain.ChangeUser && sess.RequestedBy != c.Subject || c.Kind == domain.ChangeAccount && sess.PrivilegedAccountID != c.Subject {
			continue
		}
		if !r.due.After(now) && !r.lease.After(now) && strings.HasPrefix(r.change, c.Kind+":") {
			continue
		}
		if r.due.After(now) {
			r.due = now
		}
		r.change = c.Ref()
	}
	return true, nil
}

func (s *InMemoryStore) ReevaluationAnswered(_ context.Context, id, change string, now, next time.Time) error {
	return s.reevaluation(id, func(r *memoryReevaluation) {
		r.lease, r.firstFailed = time.Time{}, time.Time{}
		if r.change == change {
			r.due, r.change = next, ""
		} else if r.due.Before(now) {
			r.due = now
		}
	})
}

func (s *InMemoryStore) PostponeReevaluation(_ context.Context, id string, next time.Time) error {
	return s.reevaluation(id, func(r *memoryReevaluation) { r.due, r.lease = next, time.Time{} })
}

func (s *InMemoryStore) ReevaluationUnanswered(_ context.Context, id string, now, next, alertDue time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.reevaluations[id]
	if r == nil {
		return false, nil
	}
	alert := true
	for other, o := range s.reevaluations {
		if sess := s.sessions[other]; !o.firstFailed.IsZero() && sess != nil && sess.Status == domain.StatusActive {
			alert = false
		}
	}
	if r.firstFailed.IsZero() || r.firstFailed.After(now) {
		r.firstFailed = now
	}
	r.due, r.lease = next, time.Time{}
	if alert {
		r.alertDue = alertDue
	}
	return alert, nil
}

func (s *InMemoryStore) ClaimReevaluationAlerts(_ context.Context, now, retryAt time.Time, limit int) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ids []string
	for id, r := range s.reevaluations {
		if !r.alertDue.IsZero() && !r.alertDue.After(now) && len(ids) < limit {
			r.alertDue = retryAt
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids, nil
}

func (s *InMemoryStore) MarkReevaluationAlerted(_ context.Context, id string) error {
	return s.reevaluation(id, func(r *memoryReevaluation) { r.alertDue = time.Time{} })
}

func (s *InMemoryStore) TerminateReevaluated(_ context.Context, id, reason, cause, change string, now, auditDue time.Time) (*domain.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stored := s.sessions[id]
	if stored == nil || stored.Status != domain.StatusActive {
		return nil, nil
	}
	cp := *stored
	cp.Status, cp.TerminatedAt, cp.AfterUseOwed = domain.StatusTerminated, &now, true
	s.attest(&cp)
	s.sessions[id] = &cp
	r := s.reevaluations[id]
	if r == nil {
		r = &memoryReevaluation{}
		s.reevaluations[id] = r
	}
	r.reason, r.cause, r.change, r.auditDue = reason, cause, change, auditDue
	out := cp
	return &out, nil
}

func (s *InMemoryStore) ClaimOwedTerminations(_ context.Context, now, retryAt time.Time, limit int) ([]domain.OwedTermination, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.OwedTermination
	for id, r := range s.reevaluations {
		if !r.auditDue.IsZero() && !r.auditDue.After(now) && len(out) < limit {
			r.auditDue = retryAt
			out = append(out, domain.OwedTermination{SessionID: id, Protocol: s.sessions[id].Protocol, Reason: r.reason, Cause: r.cause, Change: r.change})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SessionID < out[j].SessionID })
	return out, nil
}

func (s *InMemoryStore) MarkTerminationAudited(_ context.Context, id string) error {
	return s.reevaluation(id, func(r *memoryReevaluation) { r.auditDue = time.Time{} })
}

func (s *InMemoryStore) ReevaluationBacklog(context.Context) (oldest time.Time, unanswered int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, r := range s.reevaluations {
		if sess := s.sessions[id]; sess == nil || sess.Status != domain.StatusActive {
			continue
		}
		if oldest.IsZero() || r.due.Before(oldest) {
			oldest = r.due
		}
		if !r.firstFailed.IsZero() {
			unanswered++
		}
	}
	return oldest, unanswered, nil
}
