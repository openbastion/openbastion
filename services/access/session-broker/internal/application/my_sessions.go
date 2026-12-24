package application

// The sessions a caller requested (ADR-0161 § 2): the requester's own reads, as GetSession serves
// them to the requester — no policy, no audit event, nothing new disclosed — one page at a time.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

const (
	// MySessionsDefaultLimit and MySessionsMaxLimit bound one page (ADR-0161 § 2).
	MySessionsDefaultLimit = 50
	MySessionsMaxLimit     = 100
	// MySessionsMaxScanned bounds what one page looks at when a status is asked: past it, the page
	// ends and says where the next one starts.
	MySessionsMaxScanned = 500
)

// ErrInvalidMySessions: a limit or a status outside the bounds.
var ErrInvalidMySessions = errors.New("invalid request for one's sessions")

// MySessionsRequest is a page of one's sessions as the Gateway relays it; the requester is the
// verified token's user, never the client's.
type MySessionsRequest struct {
	Limit  int                  // 0: MySessionsDefaultLimit
	Status domain.SessionStatus // the effective status; empty: any
	After  *domain.SearchCursor // where the previous page stopped
}

var knownStatuses = map[domain.SessionStatus]bool{
	domain.StatusPendingApproval: true, domain.StatusActive: true, domain.StatusExpired: true,
	domain.StatusTerminated: true, domain.StatusDenied: true,
}

// MySessions returns a page of the sessions callerID holds (the ones they asked
// for, and the ones opened for them, ADR-0207), newest first, each with its
// effective status. A row that is not attested (ADR-0116 § 8) makes the page fail: a page never
// leaves a session out without saying so.
func (s *SessionBrokerService) MySessions(ctx context.Context, callerID string, req MySessionsRequest) (SessionSearchResult, error) {
	if callerID == "" {
		return SessionSearchResult{}, fmt.Errorf("%w: reading one's sessions needs an authenticated user", domain.ErrForbidden)
	}
	limit := req.Limit
	if limit == 0 {
		limit = MySessionsDefaultLimit
	}
	if limit < 1 || limit > MySessionsMaxLimit {
		return SessionSearchResult{}, fmt.Errorf("%w: limit is 1 to %d", ErrInvalidMySessions, MySessionsMaxLimit)
	}
	if req.Status != "" && !knownStatuses[req.Status] {
		return SessionSearchResult{}, fmt.Errorf("%w: unknown status", ErrInvalidMySessions)
	}
	now := s.clock()
	q := domain.SessionSearch{From: time.Unix(0, 0).UTC(), To: now.Add(time.Second), Holder: callerID, After: req.After}
	var served []*domain.Session
	var last *domain.SearchCursor
	scanned := 0
	more := true
	for len(served) < limit && scanned < MySessionsMaxScanned && more {
		batch, err := s.sessions.SearchSessions(ctx, q, sessionSearchBatch)
		if err != nil {
			if errors.Is(err, domain.ErrMetadataIntegrity) {
				return SessionSearchResult{}, err
			}
			return SessionSearchResult{}, fmt.Errorf("%w (reading the sessions: %v)", domain.ErrUnavailable, err)
		}
		more = len(batch) == sessionSearchBatch
		for i, sess := range batch {
			// The store filtered on the holder; this holds it whatever the store does.
			if sess.Holder() != callerID {
				return SessionSearchResult{}, fmt.Errorf("%w: the store returned another person's session", domain.ErrUnavailable)
			}
			if err := sess.RequireAttested(); err != nil {
				return SessionSearchResult{}, err
			}
			scanned++
			last = &domain.SearchCursor{CreatedAt: sess.CreatedAt, ID: sess.ID}
			reflected := *sess
			reflected.Status = sess.EffectiveStatus(now)
			if req.Status == "" || reflected.Status == req.Status {
				served = append(served, &reflected)
			}
			if len(served) == limit || scanned >= MySessionsMaxScanned {
				more = more || i < len(batch)-1
				break
			}
		}
		q.After = last
	}
	result := SessionSearchResult{Sessions: served}
	if more && last != nil {
		result.Next = last
	}
	return result, nil
}
