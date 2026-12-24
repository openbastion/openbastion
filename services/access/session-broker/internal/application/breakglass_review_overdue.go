package application

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// The alert of a review that is late (ADR-0193 §7).

// DefaultBreakGlassReviewDue is how long after its end a break-glass may wait for its review
// before the alert is raised: BREAKGLASS_REVIEW_DUE_HOURS, from 1 to 720 hours.
const DefaultBreakGlassReviewDue = 72 * time.Hour

// AuditActionReviewOverdue is the alert, a system action (no actor), written once per session.
const AuditActionReviewOverdue = "session.breakglass_review_overdue"

// WithBreakGlassReviewDue sets how long a break-glass may wait for its review once over. A
// non-positive value means the default (reviewDelay): there is no way to switch the alert off.
func (s *SessionBrokerService) WithBreakGlassReviewDue(d time.Duration) *SessionBrokerService {
	s.reviewDue = d
	return s
}

// RaiseOverdueReviews raises the alert of every break-glass over for longer than the review delay
// and still not reviewed: `session.breakglass_review_overdue` on the trail, then the approvers'
// webhook (ADR-0012), once per session whichever replica claims it. It also writes the alerts an
// earlier sweep claimed and could not write. It returns how many it wrote, and stops at the first
// the audit refuses: the claimed alerts wait for the next sweep. A late review blocks nothing
// (ADR-0193 §8).
func (s *SessionBrokerService) RaiseOverdueReviews(ctx context.Context) (written int, err error) {
	ctx, cancel := context.WithTimeout(ctx, ExpirySweepTimeout)
	defer cancel()
	now := s.clock()
	for _, u := range s.unwrittenOverdue.list() {
		if err := s.writeOverdue(ctx, u.id, now); err != nil {
			return written, err
		}
		written++
	}
	for {
		claimed, err := s.sessions.ClaimReviewsOverdue(ctx, now.Add(-s.reviewDelay()), now, ExpirySweepBatch)
		if err != nil {
			return written, err
		}
		for _, sess := range claimed {
			s.unwrittenOverdue.add(sess.ID, sess.Protocol)
		}
		for _, sess := range claimed {
			if err := s.writeOverdue(ctx, sess.ID, now); err != nil {
				return written, err
			}
			written++
		}
		if len(claimed) < ExpirySweepBatch {
			break
		}
	}
	for {
		late, err := s.sessions.ReviewOverduesToAudit(ctx, now.Add(-ExpiryAuditGrace), ExpirySweepBatch)
		if err != nil {
			return written, err
		}
		for _, id := range late {
			if err := s.writeOverdue(ctx, id, now); err != nil {
				return written, err
			}
			written++
		}
		if len(late) < ExpirySweepBatch {
			return written, nil
		}
	}
}

// writeOverdue writes the alert of session id, claimed by this sweep or an earlier one. The session
// is read again: one reviewed since the claim, or whose row no longer verifies, has nothing to
// write. The webhook is told only once the alert is on the trail.
func (s *SessionBrokerService) writeOverdue(ctx context.Context, id string, now time.Time) error {
	sess, err := s.sessions.Get(ctx, id)
	switch {
	case errors.Is(err, domain.ErrNotFound), errors.Is(err, domain.ErrMetadataIntegrity):
		s.logf("session-broker: the late-review alert of session %q is not raised: %v", id, err)
		return s.overdueDone(ctx, id)
	case err != nil:
		return err
	}
	if sess.RequireAttested() != nil || !sess.ReviewDue() {
		return s.overdueDone(ctx, id)
	}
	details := map[string]string{
		"requested_by": sess.RequesterID,
		"due_hours":    strconv.Itoa(int(s.reviewDelay() / time.Hour)),
	}
	if sess.DecidedBy != "" {
		details["approved_by"] = sess.DecidedBy
	}
	if err := s.emitAudit(ctx, "", AuditActionReviewOverdue, "session", id, details, true); err != nil {
		return err
	}
	if err := s.overdueDone(ctx, id); err != nil {
		return err
	}
	s.notify(ctx, domain.ApprovalNotification{
		Event: domain.NotifyBreakGlassReviewOverdue, SessionID: sess.ID, AccountID: sess.PrivilegedAccountID,
		RequestedBy: sess.RequesterID, DecidedBy: sess.DecidedBy, DurationMinutes: sess.DurationMinutes,
		ExpiresAt: sess.ExpiresAt, At: now,
	})
	return nil
}

func (s *SessionBrokerService) reviewDelay() time.Duration {
	if s.reviewDue > 0 {
		return s.reviewDue
	}
	return DefaultBreakGlassReviewDue
}

func (s *SessionBrokerService) overdueDone(ctx context.Context, id string) error {
	if err := s.sessions.MarkReviewOverdueAudited(ctx, id); err != nil {
		return err
	}
	s.unwrittenOverdue.done(id)
	return nil
}
