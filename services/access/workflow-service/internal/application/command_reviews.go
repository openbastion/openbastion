package application

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unicode"

	"github.com/openbastion/openbastion/services/access/workflow-service/internal/domain"
)

// The review of a command line (ADR-0228 (c), docs/architecture/command-review-contracts.md).
const (
	// The right to review, apart from session-approve: who approves a line reads it.
	CommandReviewResourcePrefix = "command-review:account:"
	CommandReviewAction         = "command:review"

	// The Broker gives five minutes by its own clock; the sixth is for the difference with this one.
	maxCommandReviewWindow  = 6 * time.Minute
	maxCommandReviewLines   = 64
	maxCommandReviewRules   = 64
	maxCommandReviewProgram = 200 // the bound of a rule
	// maxCommandReviewsListed bounds what one listing looks at. They live five minutes, and a
	// session has one at a time.
	maxCommandReviewsListed = 500
)

func validateCommandReview(input domain.CreateApprovalInput, now time.Time) error {
	c := input.Command
	if c == nil || input.ResourceType != domain.ResourceCommand || !validUserID(input.RequestID) || input.RequestID != input.ResourceID ||
		input.IdempotencyKey != input.RequestID || input.TicketReference != "" || !validUserID(input.RequesterUserID) || !validUserID(input.AccountID) ||
		!validUserID(c.SessionID) {
		return domain.ErrInvalid
	}
	if input.InitiatorUserID != "" && (!validUserID(input.InitiatorUserID) || input.InitiatorUserID == input.RequesterUserID) {
		return domain.ErrInvalid
	}
	if c.Rule < 1 || c.Rule > maxCommandReviewRules || c.FirstSequence < 1 || c.LastSequence < c.FirstSequence ||
		c.LastSequence-c.FirstSequence >= maxCommandReviewLines || c.Program == "" || len(c.Program) > maxCommandReviewProgram {
		return domain.ErrInvalid
	}
	for _, r := range c.Program {
		if !unicode.IsPrint(r) || r == unicode.ReplacementChar {
			return domain.ErrInvalid
		}
	}
	if !input.DecisionExpiresAt.After(now) || input.DecisionExpiresAt.After(now.Add(maxCommandReviewWindow)) {
		return domain.ErrInvalid
	}
	return nil
}

func (s *ApprovalService) createCommandReview(ctx context.Context, input domain.CreateApprovalInput, hash [32]byte, now time.Time) (*domain.ApprovalRequest, error) {
	requester, err := s.users.GetAuthorizationContext(ctx, input.RequesterUserID)
	if err != nil {
		return nil, fmt.Errorf("%w: requester identity unavailable", domain.ErrUnavailable)
	}
	if !requester.Exists || !requester.Active {
		if auditErr := s.recordRequestDenied(ctx, input, "requester_inactive_or_missing"); auditErr != nil {
			return nil, auditErr
		}
		return nil, domain.ErrForbidden
	}
	// The holder typed the line, whoever opened the session for them.
	details := domain.WithParties(input.Command.Details(input.RequestID, input.AccountID), input.InitiatorUserID, input.RequesterUserID)
	if err := s.audit.EmitEvent(ctx, input.RequesterUserID, "workflow.approval_request_authorized", input.ResourceType, input.ResourceID, details, true); err != nil {
		return nil, fmt.Errorf("%w: approval request audit unavailable", domain.ErrUnavailable)
	}
	for retried := false; ; retried = true {
		eventID, err := domain.NewID("workflow_audit")
		if err != nil {
			return nil, fmt.Errorf("%w: audit event identifier unavailable", domain.ErrUnavailable)
		}
		event := domain.AuditOutboxEvent{ID: eventID, ActorID: input.RequesterUserID, Action: "workflow.approval_requested", ResourceType: input.ResourceType, ResourceID: input.ResourceID, Details: details, Success: true}
		request, _, err := s.repository.CreateCommandReview(ctx, input, hash, now, event)
		switch {
		case err == nil:
			return request, nil
		case errors.Is(err, domain.ErrConflict) && !retried:
			// What holds the place may be past its end, and not swept yet.
			if _, err := s.repository.ExpirePendingApprovals(ctx, now, 100); err != nil {
				return nil, fmt.Errorf("%w: approval expiration unavailable", domain.ErrUnavailable)
			}
		case errors.Is(err, domain.ErrConflict), errors.Is(err, domain.ErrIdempotencyConflict):
			return nil, err
		default:
			return nil, fmt.Errorf("%w: approval request persistence unavailable", domain.ErrUnavailable)
		}
	}
}

// ListPendingCommandReviews is what actorID may decide now, by the roles they hold now. A question
// without an answer fails the whole list: a review nobody sees is one nobody answers.
func (s *ApprovalService) ListPendingCommandReviews(ctx context.Context, actorID string, _ []string, page, pageSize int) (domain.ApprovalPage, error) {
	if !validUserID(actorID) || page < 1 || page > 1_000_000 || pageSize < 1 || pageSize > 100 {
		return domain.ApprovalPage{}, domain.ErrInvalid
	}
	identity, err := s.activeUser(ctx, actorID)
	if err != nil {
		return domain.ApprovalPage{}, err
	}
	pending, err := s.repository.ListPendingCommandReviews(ctx, actorID, maxCommandReviewsListed, s.clock())
	if err != nil {
		return domain.ApprovalPage{}, fmt.Errorf("%w: pending approvals unavailable", domain.ErrUnavailable)
	}
	visible := make([]domain.ApprovalRequest, 0, len(pending.Items))
	accounts := map[string]bool{}
	for _, request := range pending.Items {
		allowed, asked := accounts[request.AccountID]
		if !asked {
			if allowed, _, err = s.authorizer.CheckAccess(ctx, actorID, identity.Roles, CommandReviewResourcePrefix+request.AccountID, CommandReviewAction); err != nil {
				return domain.ApprovalPage{}, fmt.Errorf("%w: approval authorization unavailable", domain.ErrUnavailable)
			}
			accounts[request.AccountID] = allowed
		}
		if allowed {
			visible = append(visible, request)
		}
	}
	start := min((page-1)*pageSize, len(visible))
	end := min(start+pageSize, len(visible))
	if err := s.audit.EmitEvent(ctx, actorID, "workflow.approvals.listed", "approval", actorID, map[string]string{"count": fmt.Sprint(len(visible)), "page": fmt.Sprint(page), "kind": domain.ResourceCommand}, true); err != nil {
		return domain.ApprovalPage{}, fmt.Errorf("%w: approval list audit unavailable", domain.ErrUnavailable)
	}
	return domain.ApprovalPage{Items: visible[start:end], Page: page, PageSize: pageSize, TotalItems: len(visible), Truncated: pending.Truncated}, nil
}

// DecidableCommandReview is the review requestID if actorID may decide it now. ErrNotFound: it is not
// theirs to decide, or does not exist, and nothing says which. ErrConflict: it was, and is over.
func (s *ApprovalService) DecidableCommandReview(ctx context.Context, requestID, actorID string) (*domain.ApprovalRequest, error) {
	if !validUserID(requestID) || !validUserID(actorID) {
		return nil, domain.ErrInvalid
	}
	request, err := s.GetApprovalRequest(ctx, requestID)
	if err != nil {
		return nil, err
	}
	if request.Command == nil || request.IsParty(actorID) {
		return nil, domain.ErrNotFound
	}
	identity, err := s.activeUser(ctx, actorID)
	if errors.Is(err, domain.ErrForbidden) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	allowed, _, err := s.authorizer.CheckAccess(ctx, actorID, identity.Roles, CommandReviewResourcePrefix+request.AccountID, CommandReviewAction)
	if err != nil {
		return nil, fmt.Errorf("%w: approval authorization unavailable", domain.ErrUnavailable)
	}
	if !allowed {
		return nil, domain.ErrNotFound
	}
	if request.Status != domain.ApprovalPending || !request.DecisionExpiresAt.After(s.clock()) {
		return nil, domain.ErrConflict
	}
	return request, nil
}

// ConsumeCommandReview uses the approval of a line, before its deadline and once: whoever asks again
// is told it conflicts. It is audited first; without the audit the line does not run.
func (s *ApprovalService) ConsumeCommandReview(ctx context.Context, requestID string) (*domain.ApprovalRequest, error) {
	request, err := s.GetApprovalRequest(ctx, requestID)
	if err != nil {
		return nil, err
	}
	now := s.clock()
	if request.Command == nil || request.Status != domain.ApprovalApproved || request.ConsumedAt != nil {
		return nil, domain.ErrConflict
	}
	if !request.DecisionExpiresAt.After(now) {
		return nil, domain.ErrExpired
	}
	details := requestDetails(request, "decided_by", request.DecidedBy)
	if err := s.audit.EmitEvent(ctx, "", "workflow.approval_consume_authorized", request.ResourceType, request.ResourceID, details, true); err != nil {
		return nil, fmt.Errorf("%w: approval consumption audit unavailable", domain.ErrUnavailable)
	}
	eventID, err := domain.NewID("workflow_audit")
	if err != nil {
		return nil, fmt.Errorf("%w: audit event identifier unavailable", domain.ErrUnavailable)
	}
	consumed, err := s.repository.ConsumeCommandReview(ctx, requestID, now, domain.AuditOutboxEvent{ID: eventID, Action: "workflow.approval_consumed", ResourceType: request.ResourceType, ResourceID: request.ResourceID, Details: details, Success: true})
	if err != nil {
		if errors.Is(err, domain.ErrConflict) || errors.Is(err, domain.ErrExpired) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: approval consumption persistence unavailable", domain.ErrUnavailable)
	}
	return consumed, nil
}

func (s *ApprovalService) activeUser(ctx context.Context, id string) (domain.UserAuthorizationContext, error) {
	identity, err := s.users.GetAuthorizationContext(ctx, id)
	if err != nil {
		return identity, fmt.Errorf("%w: approver identity unavailable", domain.ErrUnavailable)
	}
	if !identity.Exists || !identity.Active {
		return identity, domain.ErrForbidden
	}
	return identity, nil
}

// decisionRight is what a policy must grant to whoever decides request.
func decisionRight(request *domain.ApprovalRequest) (resource, action string) {
	if request.Command != nil {
		return CommandReviewResourcePrefix + request.AccountID, CommandReviewAction
	}
	return SessionApprovalResourcePrefix + request.AccountID, SessionApprovalAction
}

// requestDetails are the details of an event about request, with one more.
func requestDetails(request *domain.ApprovalRequest, key, value string) map[string]string {
	details := map[string]string{"request_id": request.ID}
	if request.Command != nil {
		details = request.Command.Details(request.ID, request.AccountID)
	}
	details[key] = value
	return domain.WithParties(details, request.InitiatorUserID, request.RequesterUserID)
}
