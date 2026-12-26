package infrastructure

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

type InMemoryStore struct {
	mu       sync.Mutex
	sessions map[string]*domain.Session
	// expiredAt holds, for each session the sweep expired, when; toAudit those whose
	// expiry is not yet in the trail (ADR-0034).
	expiredAt      map[string]time.Time
	toAudit        map[string]bool
	workflowOutbox map[string]domain.WorkflowDispatch
	// overdueAt holds, for each session whose late-review alert was claimed, when;
	// overdueToAudit those whose alert is not yet in the trail (ADR-0193 §7).
	overdueAt            map[string]time.Time
	overdueToAudit       map[string]bool
	reevaluations        map[string]*memoryReevaluation // ADR-0223
	reevaluationRequests map[string]bool
}

func NewInMemoryStore() *InMemoryStore {
	return &InMemoryStore{sessions: map[string]*domain.Session{}, expiredAt: map[string]time.Time{}, toAudit: map[string]bool{}, workflowOutbox: map[string]domain.WorkflowDispatch{},
		overdueAt: map[string]time.Time{}, overdueToAudit: map[string]bool{},
		reevaluations: map[string]*memoryReevaluation{}, reevaluationRequests: map[string]bool{}}
}

// ExpireDue is domain.SessionRepository.ExpireDue, under the store's lock.
func (s *InMemoryStore) ExpireDue(ctx context.Context, now time.Time, limit int) ([]*domain.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var due []*domain.Session
	for _, sess := range s.sessions {
		if (sess.Status == domain.StatusActive || sess.Status == domain.StatusPendingApproval) && sess.ExpiresAt.Before(now) {
			due = append(due, sess)
		}
	}
	sort.Slice(due, func(i, j int) bool {
		if !due[i].ExpiresAt.Equal(due[j].ExpiresAt) {
			return due[i].ExpiresAt.Before(due[j].ExpiresAt)
		}
		return due[i].ID < due[j].ID
	})
	if len(due) > limit {
		due = due[:limit]
	}
	out := make([]*domain.Session, 0, len(due))
	for _, sess := range due {
		sess.AfterUseOwed = sess.Status == domain.StatusActive // ADR-0044
		sess.Status = domain.StatusExpired
		s.expiredAt[sess.ID] = now
		s.toAudit[sess.ID] = true
		cp := *sess
		out = append(out, &cp)
	}
	return out, nil
}

// ExpiriesToAudit is domain.SessionRepository.ExpiriesToAudit.
func (s *InMemoryStore) ExpiriesToAudit(ctx context.Context, before time.Time, limit int) ([]*domain.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*domain.Session
	for id := range s.toAudit {
		if s.expiredAt[id].Before(before) {
			cp := *s.sessions[id]
			out = append(out, &cp)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if a, b := s.expiredAt[out[i].ID], s.expiredAt[out[j].ID]; !a.Equal(b) {
			return a.Before(b)
		}
		return out[i].ID < out[j].ID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// MarkExpiryAudited is domain.SessionRepository.MarkExpiryAudited.
func (s *InMemoryStore) MarkExpiryAudited(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.toAudit, id)
	return nil
}

func (s *InMemoryStore) Save(ctx context.Context, sess *domain.Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *sess
	s.keepReview(&cp)
	s.attest(&cp)
	s.sessions[sess.ID] = &cp
	return nil
}

func (s *InMemoryStore) Get(ctx context.Context, id string) (*domain.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	cp := *sess
	return &cp, nil
}

// SessionParties implements domain.SessionRepository.
func (s *InMemoryStore) SessionParties(ctx context.Context, id string) (requestedBy, onBehalfOf string, err error) {
	sess, err := s.Get(ctx, id)
	if err != nil {
		return "", "", err
	}
	return sess.RequesterID, sess.OnBehalfOf, nil
}

// SaveIfStatus is the compare-and-swap of domain.SessionRepository, under the
// store's lock.
func (s *InMemoryStore) SaveIfStatus(ctx context.Context, sess *domain.Session, expected domain.SessionStatus) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, ok := s.sessions[sess.ID]
	if !ok || current.Status != expected {
		return false, nil
	}
	cp := *sess
	if expected == domain.StatusActive && current.ExpiresAt.Before(cp.ExpiresAt) {
		cp.ExpiresAt = current.ExpiresAt
	}
	s.keepReview(&cp)
	s.attest(&cp)
	s.sessions[sess.ID] = &cp
	return true, nil
}

// keepReview carries the stored review onto a write (ADR-0193): the debt is never dropped, and a
// review is written by SaveReviewIfDue only. The caller holds the lock.
func (s *InMemoryStore) keepReview(cp *domain.Session) {
	prev, ok := s.sessions[cp.ID]
	if !ok {
		return
	}
	cp.ReviewOwed = prev.ReviewOwed || cp.ReviewOwed
	cp.ReviewedBy, cp.ReviewedAt, cp.ReviewOutcome = prev.ReviewedBy, prev.ReviewedAt, prev.ReviewOutcome
}

// SaveReviewIfDue is domain.SessionRepository.SaveReviewIfDue, under the store's lock.
func (s *InMemoryStore) SaveReviewIfDue(ctx context.Context, sess *domain.Session) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, ok := s.sessions[sess.ID]
	if !ok || !current.ReviewDue() || sess.ReviewedAt == nil {
		return false, nil
	}
	cp := *current
	at := *sess.ReviewedAt
	cp.ReviewedBy, cp.ReviewedAt, cp.ReviewOutcome = sess.ReviewedBy, &at, sess.ReviewOutcome
	s.attest(&cp)
	s.sessions[sess.ID] = &cp
	sess.MetadataRevision, sess.Integrity = cp.MetadataRevision, cp.Integrity
	return true, nil
}

// endedAt is when sess ended: terminated, expired by the sweep, or its granted end. The caller
// holds the lock.
func (s *InMemoryStore) endedAt(sess *domain.Session) time.Time {
	if sess.TerminatedAt != nil {
		return *sess.TerminatedAt
	}
	if at, ok := s.expiredAt[sess.ID]; ok {
		return at
	}
	return sess.ExpiresAt
}

// ClaimReviewsOverdue is domain.SessionRepository.ClaimReviewsOverdue, under the store's lock.
func (s *InMemoryStore) ClaimReviewsOverdue(ctx context.Context, endedBefore, now time.Time, limit int) ([]*domain.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var due []*domain.Session
	for _, sess := range s.sessions {
		if _, claimed := s.overdueAt[sess.ID]; claimed {
			continue
		}
		if sess.Status != domain.StatusTerminated && sess.Status != domain.StatusExpired {
			continue
		}
		if sess.ReviewDue() && s.endedAt(sess).Before(endedBefore) {
			due = append(due, sess)
		}
	}
	sort.Slice(due, func(i, j int) bool {
		if a, b := s.endedAt(due[i]), s.endedAt(due[j]); !a.Equal(b) {
			return a.Before(b)
		}
		return due[i].ID < due[j].ID
	})
	if len(due) > limit {
		due = due[:limit]
	}
	out := make([]*domain.Session, 0, len(due))
	for _, sess := range due {
		s.overdueAt[sess.ID] = now
		s.overdueToAudit[sess.ID] = true
		cp := *sess
		out = append(out, &cp)
	}
	return out, nil
}

// ReviewOverduesToAudit is domain.SessionRepository.ReviewOverduesToAudit.
func (s *InMemoryStore) ReviewOverduesToAudit(ctx context.Context, before time.Time, limit int) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for id := range s.overdueToAudit {
		if s.overdueAt[id].Before(before) {
			out = append(out, id)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if a, b := s.overdueAt[out[i]], s.overdueAt[out[j]]; !a.Equal(b) {
			return a.Before(b)
		}
		return out[i] < out[j]
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// MarkReviewOverdueAudited is domain.SessionRepository.MarkReviewOverdueAudited.
func (s *InMemoryStore) MarkReviewOverdueAudited(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.overdueToAudit, id)
	return nil
}

// ListReviewsDue is domain.SessionRepository.ListReviewsDue over the map.
func (s *InMemoryStore) ListReviewsDue(ctx context.Context, now time.Time, limit int) ([]*domain.Session, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	type due struct {
		sess  *domain.Session
		ended time.Time
	}
	var all []due
	for _, sess := range s.sessions {
		if !sess.CanBeReviewed(now) {
			continue
		}
		cp := *sess
		all = append(all, due{&cp, s.endedAt(sess)})
	}
	sort.Slice(all, func(i, j int) bool {
		if !all[i].ended.Equal(all[j].ended) {
			return all[i].ended.Before(all[j].ended)
		}
		return all[i].sess.ID < all[j].sess.ID
	})
	more := false
	if limit >= 0 && len(all) > limit {
		all, more = all[:limit], true
	}
	out := make([]*domain.Session, 0, len(all))
	for _, d := range all {
		out = append(out, d.sess)
	}
	return out, more, nil
}

// pendingOf counts the requests of requestedBy waiting at now. The caller holds the lock.
func (s *InMemoryStore) pendingOf(requestedBy string, now time.Time) int {
	n := 0
	for _, sess := range s.sessions {
		if sess.Status == domain.StatusPendingApproval && sess.RequesterID == requestedBy && !sess.ExpiresAt.Before(now) {
			n++
		}
	}
	return n
}

// CountPending is domain.SessionRepository.CountPending over the map.
func (s *InMemoryStore) CountPending(ctx context.Context, requestedBy string, now time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pendingOf(requestedBy, now), nil
}

// SaveIfUnderPendingLimit counts and stores under one hold of the store's lock: that
// is what makes the limit exact under concurrency.
func (s *InMemoryStore) SaveIfUnderPendingLimit(ctx context.Context, sess *domain.Session, limit int, now time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pendingOf(sess.RequesterID, now) >= limit {
		return false, nil
	}
	cp := *sess
	s.attest(&cp)
	s.sessions[sess.ID] = &cp
	return true, nil
}

// SavePendingWithWorkflowOutbox stores an ordinary pending session and its dispatch row under one lock.
func (s *InMemoryStore) SavePendingWithWorkflowOutbox(_ context.Context, sess *domain.Session, limit int, now time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess.BreakGlass {
		return false, fmt.Errorf("workflow outbox cannot dispatch break-glass sessions")
	}
	if s.pendingOf(sess.RequesterID, now) >= limit {
		return false, nil
	}
	cp := *sess
	s.attest(&cp)
	s.sessions[sess.ID] = &cp
	s.workflowOutbox[sess.ID] = domain.WorkflowDispatch{SessionID: sess.ID, DueAt: now, CreatedAt: now}
	return true, nil
}

func (s *InMemoryStore) ClaimWorkflowDispatches(_ context.Context, now time.Time, lease time.Duration, limit int) ([]domain.WorkflowDispatch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	items := make([]domain.WorkflowDispatch, 0)
	for _, item := range s.workflowOutbox {
		if !item.DueAt.After(now) && (item.LeaseUntil == nil || !item.LeaseUntil.After(now)) {
			items = append(items, item)
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if !items[i].DueAt.Equal(items[j].DueAt) {
			return items[i].DueAt.Before(items[j].DueAt)
		}
		return items[i].SessionID < items[j].SessionID
	})
	if len(items) > limit {
		items = items[:limit]
	}
	for i := range items {
		var raw [16]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return nil, err
		}
		token := "lease_" + hex.EncodeToString(raw[:])
		until := now.Add(lease)
		items[i].LeaseToken, items[i].LeaseUntil, items[i].Attempts = token, &until, items[i].Attempts+1
		s.workflowOutbox[items[i].SessionID] = items[i]
	}
	return items, nil
}

func (s *InMemoryStore) CompleteWorkflowDispatch(_ context.Context, sessionID, leaseToken string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.workflowOutbox[sessionID]
	if !ok || item.LeaseToken != leaseToken {
		return domain.ErrConflict
	}
	delete(s.workflowOutbox, sessionID)
	return nil
}

func (s *InMemoryStore) RetryWorkflowDispatch(_ context.Context, sessionID, leaseToken, errorCode string, dueAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.workflowOutbox[sessionID]
	if !ok || item.LeaseToken != leaseToken {
		return domain.ErrConflict
	}
	item.DueAt, item.LeaseUntil, item.LeaseToken, item.LastErrorCode = dueAt, nil, "", errorCode
	s.workflowOutbox[sessionID] = item
	return nil
}

func (s *InMemoryStore) HasPendingWorkflowDispatches(_ context.Context) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.workflowOutbox) != 0, nil
}

// ListPending is domain.SessionRepository.ListPending over the map.
func (s *InMemoryStore) ListPending(ctx context.Context, now time.Time, limit int) ([]*domain.Session, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var pending []*domain.Session
	for _, sess := range s.sessions {
		if sess.Status == domain.StatusPendingApproval && sess.BreakGlass && !sess.ExpiresAt.Before(now) {
			cp := *sess
			pending = append(pending, &cp)
		}
	}
	sort.Slice(pending, func(i, j int) bool {
		if !pending[i].ExpiresAt.Equal(pending[j].ExpiresAt) {
			return pending[i].ExpiresAt.Before(pending[j].ExpiresAt)
		}
		return pending[i].ID < pending[j].ID
	})
	if limit >= 0 && len(pending) > limit {
		return pending[:limit], true, nil
	}
	return pending, false, nil
}

// AfterUseOwed is domain.SessionRepository.AfterUseOwed.
func (s *InMemoryStore) AfterUseOwed(ctx context.Context, endedBefore time.Time, limit int) ([]domain.AfterUseNotice, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.AfterUseNotice
	for _, sess := range s.sessions {
		if !sess.AfterUseOwed {
			continue
		}
		ended := sess.ExpiresAt
		if at, ok := s.expiredAt[sess.ID]; ok {
			ended = at
		}
		if sess.TerminatedAt != nil {
			ended = *sess.TerminatedAt
		}
		if ended.Before(endedBefore) {
			out = append(out, domain.AfterUseNotice{SessionID: sess.ID, AccountID: sess.PrivilegedAccountID, EndedAt: ended})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].EndedAt.Equal(out[j].EndedAt) {
			return out[i].EndedAt.Before(out[j].EndedAt)
		}
		return out[i].SessionID < out[j].SessionID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// MarkAfterUseDelivered is domain.SessionRepository.MarkAfterUseDelivered.
func (s *InMemoryStore) MarkAfterUseDelivered(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess, ok := s.sessions[id]; ok {
		sess.AfterUseOwed = false
	}
	return nil
}

// SearchSessions is domain.SessionRepository.SearchSessions.
func (s *InMemoryStore) SearchSessions(ctx context.Context, q domain.SessionSearch, limit int) ([]*domain.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	text := strings.ToLower(q.Text)
	var out []*domain.Session
	for _, sess := range s.sessions {
		if sess.CreatedAt.Before(q.From) || !sess.CreatedAt.Before(q.To) {
			continue
		}
		if text != "" && !strings.Contains(strings.ToLower(sess.RequesterID), text) && !strings.Contains(strings.ToLower(sess.OnBehalfOf), text) && !strings.Contains(strings.ToLower(sess.PrivilegedAccountID), text) &&
			!strings.Contains(strings.ToLower(sess.Justification), text) && !strings.Contains(strings.ToLower(sess.Ticket), text) {
			continue
		}
		if q.Protocol != "" && sess.Protocol != q.Protocol || q.RequestedBy != "" && sess.RequesterID != q.RequestedBy || q.Holder != "" && sess.Holder() != q.Holder ||
			q.PrivilegedAccountID != "" && sess.PrivilegedAccountID != q.PrivilegedAccountID || q.BreakGlass != nil && sess.BreakGlass != *q.BreakGlass {
			continue
		}
		if q.After != nil && !(sess.CreatedAt.Before(q.After.CreatedAt) || sess.CreatedAt.Equal(q.After.CreatedAt) && sess.ID < q.After.ID) {
			continue
		}
		cp := *sess
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID > out[j].ID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// attest marks a kept copy as the store's own (ADR-0116): memory nothing else can write, so every
// session it returns is attested, one revision further than the one it replaces.
func (s *InMemoryStore) attest(cp *domain.Session) {
	cp.MetadataRevision = 1
	if prev, ok := s.sessions[cp.ID]; ok {
		cp.MetadataRevision = prev.MetadataRevision + 1
	}
	cp.Integrity = domain.IntegrityAttested
}
