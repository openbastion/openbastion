package application

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// The review of a command line (ADR-0228 (c), docs/architecture/command-review-contracts.md). The
// SSH proxy holds the line and says where the recording has it; somebody else decides; the proxy
// claims the answer, once. Nothing here ever has the line, or answers with something to run.

// CommandReviewWindow is how long a line waits for its decision, at most.
const CommandReviewWindow = 5 * time.Minute

// What a claim answers. Only Granted lets the line go.
const (
	ReviewPending   = "pending"
	ReviewGranted   = "granted"
	ReviewRejected  = "rejected"
	ReviewExpired   = "expired" // past its end, or used already
	ReviewCancelled = "cancelled"
)

// Why the proxy gives a review up.
const (
	ReviewAbandoned    = "operator_abandoned"
	ReviewSessionEnded = "session_ended"
	ReviewAnswerLost   = "answer_lost" // the proxy does not know whether the review was opened
)

// ErrInvalidCommandReview is a request that no proxy makes.
var ErrInvalidCommandReview = errors.New("invalid command review")

// CommandReviewRequest is what the proxy says. It names neither the holder nor the account: those
// are read in the session.
type CommandReviewRequest struct {
	ReviewID     string // 128 bits drawn by the proxy, in hexadecimal
	PolicySHA256 string
	domain.CommandReview
}

var (
	reviewIDRE     = regexp.MustCompile(`^[0-9a-f]{32}$`)
	policyDigestRE = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// RequestCommandReview opens the review of a line, and says until when it waits.
func (s *SessionBrokerService) RequestCommandReview(ctx context.Context, in CommandReviewRequest) (time.Time, error) {
	if !reviewIDRE.MatchString(in.ReviewID) || !policyDigestRE.MatchString(in.PolicySHA256) || in.SessionID == "" {
		return time.Time{}, ErrInvalidCommandReview
	}
	if s.workflow == nil {
		return time.Time{}, domain.ErrUnavailable
	}
	sess, err := s.reviewedSession(ctx, in.SessionID)
	if err != nil {
		return time.Time{}, err
	}
	now := s.clock()
	if sess.EffectiveStatus(now) != domain.StatusActive || sess.Protocol != "ssh" && sess.Protocol != "kubernetes" {
		return time.Time{}, fmt.Errorf("%w: the session is not an active session of a shell", domain.ErrConflict)
	}
	deadline := now.Add(CommandReviewWindow)
	if sess.ExpiresAt.Before(deadline) {
		deadline = sess.ExpiresAt
	}
	deadline = deadline.Truncate(time.Microsecond) // as the Workflow Service keeps it
	details := reviewDetails(in.ReviewID, sess, in.CommandReview)
	details["policy_sha256"] = in.PolicySHA256
	details["first_sequence"], details["last_sequence"] = strconv.FormatInt(in.FirstSequence, 10), strconv.FormatInt(in.LastSequence, 10)
	audit := func(success bool) error {
		if err := s.emitAudit(ctx, sess.Holder(), "session.command_review_requested", "session", sess.ID, details, success); err != nil {
			return fmt.Errorf("%w (auditing the request of a command review: %v)", domain.ErrUnavailable, err)
		}
		return nil
	}
	if err := audit(true); err != nil {
		return time.Time{}, err
	}
	command := in.CommandReview
	request, err := s.workflow.CreateApprovalRequest(ctx, domain.WorkflowApprovalInput{
		RequestID: in.ReviewID, ResourceType: domain.WorkflowCommand, ResourceID: in.ReviewID, IdempotencyKey: in.ReviewID,
		RequesterUserID: sess.Holder(), InitiatorUserID: sess.Initiator(), AccountID: sess.PrivilegedAccountID,
		DecisionExpiresAt: deadline, Command: &command,
	})
	if err == nil && (!reviewMatches(request, in.ReviewID, sess) || *request.Command != command || request.Status != domain.WorkflowApprovalPending || !request.DecisionExpiresAt.Equal(deadline)) {
		err = errors.New("the Workflow Service answered about something else")
	}
	if err != nil {
		if auditErr := audit(false); auditErr != nil {
			return time.Time{}, auditErr
		}
		return time.Time{}, reviewError("creating a command review", err)
	}
	s.notify(ctx, domain.ApprovalNotification{Event: domain.NotifyCommandReviewRequested, SessionID: sess.ID, AccountID: sess.PrivilegedAccountID,
		RequestedBy: sess.Holder(), Program: in.Program, ExpiresAt: deadline, At: now})
	return deadline, nil
}

// ClaimCommandReview says where the review stands, and uses its approval: Granted is answered once.
// An answer that is lost loses the approval; one that could be used twice would be worse.
func (s *SessionBrokerService) ClaimCommandReview(ctx context.Context, reviewID, sessionID string) (string, error) {
	sess, request, err := s.reviewOf(ctx, reviewID, sessionID)
	if err != nil {
		return "", err
	}
	end := func(status, reason string) (string, error) {
		details := reviewDetails(reviewID, sess, *request.Command)
		details["reason_code"] = reason
		if err := s.emitAudit(ctx, sess.Holder(), "session.command_review_"+status, "session", sess.ID, details, true); err != nil {
			return "", fmt.Errorf("%w (auditing the end of a command review: %v)", domain.ErrUnavailable, err)
		}
		return status, nil
	}
	now := s.clock()
	open := request.Status == domain.WorkflowApprovalPending || request.Status == domain.WorkflowApprovalApproved && request.ConsumedAt == nil
	if open && sess.EffectiveStatus(now) != domain.StatusActive {
		return ReviewCancelled, s.cancelReview(ctx, sess, request, ReviewSessionEnded)
	}
	switch {
	case request.Status == domain.WorkflowApprovalRejected:
		return ReviewRejected, nil
	case request.Status == domain.WorkflowApprovalCancelled:
		return ReviewCancelled, nil
	case request.ConsumedAt != nil:
		return end(ReviewExpired, "already_used")
	case !open, !request.DecisionExpiresAt.After(now):
		return end(ReviewExpired, "no_answer_in_time")
	case request.Status == domain.WorkflowApprovalPending:
		return ReviewPending, nil
	}
	// Approved. The holder's right is asked for again first (ADR-0223): it may have gone meanwhile.
	if _, err := s.requireRight(ctx, sess, sess.Access, sess.Holder(), "session.command_review_granted"); err != nil {
		if errors.Is(err, domain.ErrAccessRevoked) {
			return ReviewCancelled, nil
		}
		return "", err
	}
	used, err := s.workflow.ConsumeCommandReview(ctx, reviewID)
	if errors.Is(err, domain.ErrConflict) {
		return end(ReviewExpired, "already_used")
	}
	if err == nil && (!reviewMatches(used, reviewID, sess) || used.Status != domain.WorkflowApprovalApproved || used.ConsumedAt == nil || sess.IsParty(used.DecidedBy) || used.DecidedBy == "") {
		err = errors.New("the Workflow Service answered about something else")
	}
	if err != nil {
		return "", reviewError("using the approval of a command", err)
	}
	// Used before it is written, so that two claims never write it twice. Without this event the
	// answer is not given, and the approval is lost.
	details := reviewDetails(reviewID, sess, *used.Command)
	details["approved_by"] = used.DecidedBy
	if err := s.emitAudit(ctx, sess.Holder(), "session.command_review_granted", "session", sess.ID, details, true); err != nil {
		return "", fmt.Errorf("%w (auditing the use of an approval: %v)", domain.ErrUnavailable, err)
	}
	return ReviewGranted, nil
}

// CancelCommandReview gives a review up. One that is over already is left as it is.
func (s *SessionBrokerService) CancelCommandReview(ctx context.Context, reviewID, sessionID, reason string) error {
	if reason != ReviewAbandoned && reason != ReviewSessionEnded && reason != ReviewAnswerLost {
		return ErrInvalidCommandReview
	}
	sess, request, err := s.reviewOf(ctx, reviewID, sessionID)
	if err != nil {
		return err
	}
	if request.Status == domain.WorkflowApprovalPending || request.Status == domain.WorkflowApprovalApproved && request.ConsumedAt == nil {
		return s.cancelReview(ctx, sess, request, reason)
	}
	return nil
}

func (s *SessionBrokerService) cancelReview(ctx context.Context, sess *domain.Session, request *domain.WorkflowApprovalRequest, reason string) error {
	details := reviewDetails(request.RequestID, sess, *request.Command)
	details["reason_code"] = reason
	if err := s.emitAudit(ctx, sess.Holder(), "session.command_review_cancelled", "session", sess.ID, details, true); err != nil {
		return fmt.Errorf("%w (auditing the end of a command review: %v)", domain.ErrUnavailable, err)
	}
	if request.Status != domain.WorkflowApprovalPending {
		return nil // an approval that nobody claims is never used
	}
	if _, err := s.workflow.CancelApprovalRequest(ctx, request.RequestID, request.Revision, reason); err != nil && !errors.Is(err, domain.ErrConflict) {
		return reviewError("cancelling a command review", err)
	}
	return nil
}

// ListCommandReviews is what actorID may decide now.
func (s *SessionBrokerService) ListCommandReviews(ctx context.Context, actorID string, page, pageSize int) (domain.WorkflowApprovalPage, error) {
	if actorID == "" {
		return domain.WorkflowApprovalPage{}, domain.ErrForbidden
	}
	if s.workflow == nil {
		return domain.WorkflowApprovalPage{}, domain.ErrUnavailable
	}
	page, pageSize = ClampPage(page, pageSize)
	out, err := s.workflow.ListPendingCommandReviews(ctx, actorID, page, pageSize)
	if err != nil {
		return domain.WorkflowApprovalPage{}, reviewError("listing the command reviews", err)
	}
	for i := range out.Items {
		if item := &out.Items[i]; item.Command == nil || actorID == item.RequesterUserID || actorID == item.InitiatorUserID {
			return domain.WorkflowApprovalPage{}, fmt.Errorf("%w: the Workflow Service listed what this person does not decide", domain.ErrUnavailable)
		}
	}
	return out, nil
}

// CommandReview is the review reviewID, for somebody who may decide it now.
func (s *SessionBrokerService) CommandReview(ctx context.Context, reviewID, actorID string) (*domain.WorkflowApprovalRequest, error) {
	_, request, err := s.decidableReview(ctx, reviewID, actorID)
	return request, err
}

// DecideCommandReview takes the decision of actorID on the review as they read it, at revision.
func (s *SessionBrokerService) DecideCommandReview(ctx context.Context, reviewID, actorID string, revision uint64, approve bool) (*domain.WorkflowApprovalRequest, error) {
	sess, request, err := s.decidableReview(ctx, reviewID, actorID)
	if err != nil {
		return nil, err
	}
	if approve && sess.EffectiveStatus(s.clock()) != domain.StatusActive {
		return nil, fmt.Errorf("%w: the session is over", domain.ErrConflict)
	}
	action, decision := "session.command_review_rejected", domain.WorkflowApprovalRejected
	if approve {
		action, decision = "session.command_review_approved", domain.WorkflowApprovalApproved
	}
	details := reviewDetails(reviewID, sess, *request.Command)
	audit := func(success bool) error {
		if err := s.emitAudit(ctx, actorID, action, "session", sess.ID, details, success); err != nil {
			return fmt.Errorf("%w (auditing the decision on a command review: %v)", domain.ErrUnavailable, err)
		}
		return nil
	}
	decided, err := s.workflow.DecideApprovalRequest(ctx, reviewID, actorID, nil, revision, decision, "")
	if errors.Is(err, domain.ErrForbidden) || errors.Is(err, domain.ErrWorkflowPermanent) {
		if err := audit(false); err != nil {
			return nil, err
		}
		return nil, domain.ErrForbidden
	}
	if err == nil && (!reviewMatches(decided, reviewID, sess) || decided.Status != decision || decided.DecidedBy != actorID) {
		err = errors.New("the Workflow Service answered about something else")
	}
	if err != nil {
		return nil, reviewError("deciding a command review", err)
	}
	// The Workflow Service wrote its own event before deciding. This one names the session; without
	// it whoever decided is told so, and the use of the approval still needs an event of its own.
	if err := audit(true); err != nil {
		return nil, err
	}
	return decided, nil
}

func (s *SessionBrokerService) decidableReview(ctx context.Context, reviewID, actorID string) (*domain.Session, *domain.WorkflowApprovalRequest, error) {
	if !reviewIDRE.MatchString(reviewID) || actorID == "" {
		return nil, nil, domain.ErrNotFound
	}
	if s.workflow == nil {
		return nil, nil, domain.ErrUnavailable
	}
	request, err := s.workflow.DecidableCommandReview(ctx, reviewID, actorID)
	if err != nil {
		return nil, nil, reviewError("reading a command review", err)
	}
	if request.Command == nil {
		return nil, nil, domain.ErrNotFound
	}
	sess, err := s.reviewedSession(ctx, request.Command.SessionID)
	if err != nil {
		return nil, nil, err
	}
	if !reviewMatches(request, reviewID, sess) {
		return nil, nil, fmt.Errorf("%w: a command review does not match its session", domain.ErrUnavailable)
	}
	if sess.IsParty(actorID) {
		return nil, nil, domain.ErrNotFound
	}
	return sess, request, nil
}

// reviewOf is the review and its session, for the proxy that holds the line. A review of another
// session is not found.
func (s *SessionBrokerService) reviewOf(ctx context.Context, reviewID, sessionID string) (*domain.Session, *domain.WorkflowApprovalRequest, error) {
	if !reviewIDRE.MatchString(reviewID) || sessionID == "" {
		return nil, nil, ErrInvalidCommandReview
	}
	if s.workflow == nil {
		return nil, nil, domain.ErrUnavailable
	}
	request, err := s.workflow.GetApprovalRequest(ctx, reviewID)
	if err != nil {
		return nil, nil, reviewError("reading a command review", err)
	}
	if request.Command == nil || request.Command.SessionID != sessionID {
		return nil, nil, domain.ErrNotFound
	}
	sess, err := s.reviewedSession(ctx, sessionID)
	if err != nil {
		return nil, nil, err
	}
	if !reviewMatches(request, reviewID, sess) {
		return nil, nil, fmt.Errorf("%w: a command review does not match its session", domain.ErrUnavailable)
	}
	return sess, request, nil
}

// ProxyOf names the service that relays a session: it alone holds its lines, and asks for their review.
func (s *SessionBrokerService) ProxyOf(ctx context.Context, sessionID string) (string, error) {
	sess, err := s.reviewedSession(ctx, sessionID)
	if err != nil {
		return "", err
	}
	return s.proxies.Select(sess.Protocol)
}

func (s *SessionBrokerService) reviewedSession(ctx context.Context, id string) (*domain.Session, error) {
	sess, err := s.sessions.Get(ctx, id)
	if err != nil && !errors.Is(err, domain.ErrNotFound) && !errors.Is(err, domain.ErrMetadataIntegrity) {
		return nil, fmt.Errorf("%w (reading the session of a command review: %v)", domain.ErrUnavailable, err)
	}
	return sess, err
}

// reviewMatches: what the Workflow Service says is about this review, of the people and the account
// of this session.
func reviewMatches(r *domain.WorkflowApprovalRequest, reviewID string, sess *domain.Session) bool {
	return r != nil && r.Command != nil && r.RequestID == reviewID && r.ResourceType == domain.WorkflowCommand && r.Command.SessionID == sess.ID &&
		r.RequesterUserID == sess.Holder() && r.InitiatorUserID == sess.Initiator() && r.AccountID == sess.PrivilegedAccountID
}

func reviewDetails(reviewID string, sess *domain.Session, c domain.CommandReview) map[string]string {
	details := protocolDetail(sess.Protocol)
	details["review_id"], details["account_id"], details["rule"], details["program"] = reviewID, sess.PrivilegedAccountID, strconv.Itoa(c.Rule), c.Program
	return details
}

// reviewError keeps the answers of the Workflow Service that say something of the review, and makes
// anything else an outage.
func reviewError(doing string, err error) error {
	switch {
	case errors.Is(err, domain.ErrNotFound), errors.Is(err, domain.ErrConflict), errors.Is(err, domain.ErrForbidden):
		return err
	case errors.Is(err, domain.ErrWorkflowPermanent):
		return fmt.Errorf("%w: %v", domain.ErrForbidden, err)
	}
	return fmt.Errorf("%w (%s: %v)", domain.ErrUnavailable, doing, err)
}
