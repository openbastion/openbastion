package application

import (
	"context"
	"errors"
	"fmt"
	"unicode"
	"unicode/utf8"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// The review a granted break-glass owes (ADR-0193).

// BreakGlassReviewResourcePrefix prefixes the RBAC resource that lets somebody review a break-glass
// on an account: "breakglass-review:account:{accountId}", with the action ActionBreakGlassReview.
// It is neither breakglass: nor breakglass-approve:, so that holding the policy to ask for or to
// approve an emergency does not let one review it, and the reverse; and an allow grants it only if
// it names it (ADR-0191, extended by ADR-0193 §4).
const BreakGlassReviewResourcePrefix = "breakglass-review:account:"

// ActionBreakGlassReview is the action of a review.
const ActionBreakGlassReview = "session:review"

// AuditActionReviewed is the event of a review, written BEFORE it is recorded (ADR-0193 §5); a
// refusal that says something about the caller is the same event, failed, under the caller's name.
const AuditActionReviewed = "session.breakglass_reviewed"

// MaxReviewNoteBytes bounds the reviewer's note: what the audit trail takes as one detail's value
// (ADR-0025). The note is kept there, not in the session's row.
const MaxReviewNoteBytes = 256

// ErrInvalidReview is a review whose outcome is not one of the two, or whose note is missing, too
// long, not UTF-8 or holds a control character. The HTTP layer reports it as 400.
var ErrInvalidReview = errors.New(`a review needs an outcome ("justified" or "unjustified") and a note of 1 to 256 bytes of UTF-8 without control characters`)

func validReview(outcome, note string) bool {
	if outcome != domain.ReviewJustified && outcome != domain.ReviewUnjustified {
		return false
	}
	if note == "" || len(note) > MaxReviewNoteBytes || !utf8.ValidString(note) {
		return false
	}
	for _, c := range note {
		if unicode.IsControl(c) {
			return false
		}
	}
	return true
}

// ReviewBreakGlass records a third person's review of a break-glass that is over (ADR-0193 §3–5).
//
// reviewedBy and actorRoles are the Gateway's — the verified user, never the request body's. The
// order is decide's: who the caller is comes before the state of the session, so that a caller with
// no authority is told "forbidden" whatever the session is. The review is on the audit trail before
// it is recorded, and recorded once.
func (s *SessionBrokerService) ReviewBreakGlass(ctx context.Context, sessionID, reviewedBy string, actorRoles []string, outcome, note string) (*domain.Session, error) {
	if reviewedBy == "" {
		return nil, fmt.Errorf("%w: a review needs an authenticated user", domain.ErrForbidden)
	}
	if !validReview(outcome, note) {
		return nil, ErrInvalidReview
	}
	sess, err := s.sessions.Get(ctx, sessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrMetadataIntegrity) {
			return nil, err
		}
		return nil, fmt.Errorf("%w (reading the session: %v)", domain.ErrUnavailable, err)
	}
	// ADR-0116 §8: a row nobody attested is never acted on.
	if err := sess.RequireAttested(); err != nil {
		return nil, err
	}
	details := map[string]string{"outcome": outcome, "note": note}
	refuse := func(reason string) error {
		if err := s.emitAudit(ctx, reviewedBy, AuditActionReviewed, "session", sess.ID, details, false); err != nil {
			return fmt.Errorf("%w (auditing the refused review: %v)", domain.ErrUnavailable, err)
		}
		return fmt.Errorf("%w: %s", domain.ErrForbidden, reason)
	}
	if reviewedBy == sess.RequestedBy {
		return nil, refuse("a break-glass cannot be reviewed by the person who asked for it")
	}
	if sess.DecidedBy != "" && reviewedBy == sess.DecidedBy {
		return nil, refuse("a break-glass cannot be reviewed by the person who approved it")
	}
	allowed, reason, err := s.authz.CheckAccess(ctx, actorRoles, BreakGlassReviewResourcePrefix+sess.PrivilegedAccountID, ActionBreakGlassReview)
	if err != nil {
		// Fail closed: a review nobody could authorise is not recorded.
		return nil, fmt.Errorf("%w (asking the Authorization Service: %v)", domain.ErrUnavailable, err)
	}
	if !allowed {
		return nil, refuse("no review policy allows this: " + reason)
	}

	now := s.clock()
	switch {
	case !sess.BreakGlass || !sess.ReviewOwed:
		return nil, fmt.Errorf("%w: this session owes no review: it is not a granted break-glass", domain.ErrConflict)
	case sess.ReviewedAt != nil:
		return nil, fmt.Errorf("%w: this break-glass has already been reviewed", domain.ErrConflict)
	case !sess.CanBeReviewed(now):
		return nil, fmt.Errorf("%w: the session is not over: a break-glass is reviewed once it has ended", domain.ErrConflict)
	}

	// Audited BEFORE it takes effect, fail-closed: a review nobody could record leaves the debt.
	if err := s.emitAudit(ctx, reviewedBy, AuditActionReviewed, "session", sess.ID, details, true); err != nil {
		return nil, fmt.Errorf("%w (audit: %v)", domain.ErrUnavailable, err)
	}
	reviewed := *sess
	reviewed.ReviewedBy, reviewed.ReviewedAt, reviewed.ReviewOutcome = reviewedBy, &now, outcome
	saved, err := s.sessions.SaveReviewIfDue(ctx, &reviewed)
	if err != nil {
		return nil, fmt.Errorf("%w (saving the review: %v)", domain.ErrUnavailable, err)
	}
	if !saved {
		return nil, fmt.Errorf("%w: another review was recorded first", domain.ErrConflict)
	}
	return &reviewed, nil
}

// MaxReviewsScanned bounds how many due reviews one listing reads: each distinct account among
// them costs a question to the Authorization Service.
const MaxReviewsScanned = 100

// ListReviewsDue is the queue of a reviewer (ADR-0193 §6): the break-glass sessions that are over,
// whose review is due, and that ReviewBreakGlass would not refuse for a reason that is the caller's
// — not their own request, not their own approval, and an account whose review policy their roles
// hold. Whoever holds no authority sees an empty list, not a refusal. Oldest end first.
//
// Like the queue of pending requests (ADR-0023), every session in the page served is an event,
// AuditActionListed, under the caller's name, written BEFORE the page is served; a page whose
// events could not all be written is not served. truncated says the store held more due reviews
// than MaxReviewsScanned.
func (s *SessionBrokerService) ListReviewsDue(ctx context.Context, callerID string, actorRoles []string, page, pageSize int) (items []*domain.Session, totalItems int, truncated bool, err error) {
	if callerID == "" {
		return nil, 0, false, fmt.Errorf("%w: a listing needs an authenticated user", domain.ErrForbidden)
	}
	page, pageSize = ClampPage(page, pageSize)
	due, more, err := s.sessions.ListReviewsDue(ctx, s.clock(), MaxReviewsScanned)
	if err != nil {
		return nil, 0, false, fmt.Errorf("%w (listing the reviews due: %v)", domain.ErrUnavailable, err)
	}
	authority := map[string]bool{}
	visible := make([]*domain.Session, 0, len(due))
	for _, sess := range due {
		if sess.RequestedBy == callerID || sess.DecidedBy != "" && sess.DecidedBy == callerID {
			continue
		}
		resource := BreakGlassReviewResourcePrefix + sess.PrivilegedAccountID
		allowed, known := authority[resource]
		if !known {
			allowed, _, err = s.authz.CheckAccess(ctx, actorRoles, resource, ActionBreakGlassReview)
			if err != nil {
				return nil, 0, false, fmt.Errorf("%w (asking Authorization for a review: %v)", domain.ErrUnavailable, err)
			}
			authority[resource] = allowed
		}
		if allowed {
			visible = append(visible, sess)
		}
	}
	items = []*domain.Session{}
	totalItems = len(visible)
	start := (page - 1) * pageSize
	if start >= len(visible) {
		return items, totalItems, more, nil
	}
	end := min(start+pageSize, len(visible))
	served := visible[start:end]
	for _, sess := range served {
		if err := s.audit.EmitEvent(ctx, callerID, AuditActionListed, "session", sess.ID, true); err != nil {
			return nil, 0, false, fmt.Errorf("%w (recording the listing of %s: %v)", domain.ErrUnavailable, sess.ID, err)
		}
	}
	return served, totalItems, more, nil
}
