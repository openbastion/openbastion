package application_test

import (
	"context"
	"sync"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

type fakeWorkflowClient struct {
	mu        sync.Mutex
	allow     bool
	createErr error
	requests  map[string]domain.WorkflowApprovalRequest
	creates   []domain.WorkflowApprovalInput
	now       func() time.Time
	// managers are who approves for each person; one not in it has none. approverErr: no answer.
	managers    map[string]string
	approverErr error
	forgets     bool // the answer to a decision has no initiator
	// down: no answer about a command review. alter changes what is answered about one.
	down  error
	alter func(*domain.WorkflowApprovalRequest)
}

func newFakeWorkflowClient() *fakeWorkflowClient {
	return &fakeWorkflowClient{allow: true, requests: make(map[string]domain.WorkflowApprovalRequest), now: time.Now}
}

func (f *fakeWorkflowClient) CreateApprovalRequest(_ context.Context, input domain.WorkflowApprovalInput) (*domain.WorkflowApprovalRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.creates = append(f.creates, input)
	if f.createErr != nil {
		return nil, f.createErr
	}
	if !f.allow {
		return nil, domain.ErrWorkflowPermanent
	}
	if existing, ok := f.requests[input.RequestID]; ok {
		copy := existing
		return &copy, nil
	}
	request := domain.WorkflowApprovalRequest{RequestID: input.RequestID, ResourceType: input.ResourceType, ResourceID: input.ResourceID, RequesterUserID: input.RequesterUserID, InitiatorUserID: input.InitiatorUserID, AccountID: input.AccountID, TicketReference: input.TicketReference, ApproverUserID: approver, HierarchyRevision: 1, Status: domain.WorkflowApprovalPending, DecisionExpiresAt: input.DecisionExpiresAt, CreatedAt: f.now().UTC(), Revision: 1}
	if input.Command != nil {
		for _, r := range f.requests {
			if r.Command != nil && r.Command.SessionID == input.Command.SessionID && r.Status == domain.WorkflowApprovalPending {
				return nil, domain.ErrConflict
			}
		}
		request.Command, request.ApproverUserID, request.HierarchyRevision = input.Command, "", 0
	}
	f.requests[input.RequestID] = request
	return f.about(request), nil
}

func (f *fakeWorkflowClient) GetApprovalRequest(_ context.Context, id string) (*domain.WorkflowApprovalRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	request, ok := f.requests[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	if request.Command != nil && f.down != nil {
		return nil, f.down
	}
	return f.about(request), nil
}

// about is the answer about a request, which nobody else changes.
func (f *fakeWorkflowClient) about(request domain.WorkflowApprovalRequest) *domain.WorkflowApprovalRequest {
	if request.Command != nil {
		command := *request.Command
		request.Command = &command
		if f.alter != nil {
			f.alter(&request)
		}
	}
	return &request
}

func (f *fakeWorkflowClient) ListPendingCommandReviews(_ context.Context, actorID string, page, pageSize int) (domain.WorkflowApprovalPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := domain.WorkflowApprovalPage{Page: page, PageSize: pageSize}
	for _, r := range f.requests {
		if r.Command != nil && r.Status == domain.WorkflowApprovalPending && f.allow && actorID != r.RequesterUserID && actorID != r.InitiatorUserID {
			out.Items = append(out.Items, *f.about(r))
		}
	}
	out.TotalItems = len(out.Items)
	return out, f.down
}

func (f *fakeWorkflowClient) DecidableCommandReview(_ context.Context, id, actorID string) (*domain.WorkflowApprovalRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.requests[id]
	switch {
	case f.down != nil:
		return nil, f.down
	case !ok || r.Command == nil || !f.allow:
		return nil, domain.ErrNotFound
	case r.Status != domain.WorkflowApprovalPending:
		return nil, domain.ErrConflict
	}
	return f.about(r), nil
}

func (f *fakeWorkflowClient) ConsumeCommandReview(_ context.Context, id string) (*domain.WorkflowApprovalRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.requests[id]
	if !ok || r.Command == nil || r.Status != domain.WorkflowApprovalApproved || r.ConsumedAt != nil {
		return nil, domain.ErrConflict
	}
	now := f.now().UTC()
	r.ConsumedAt = &now
	f.requests[id] = r
	return f.about(r), nil
}

func (f *fakeWorkflowClient) ListPendingApprovals(_ context.Context, actorID string, _ []string, page, pageSize int) (domain.WorkflowApprovalPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	items := make([]domain.WorkflowApprovalRequest, 0)
	if f.allow {
		for _, request := range f.requests {
			if request.ApproverUserID == actorID && request.Status == domain.WorkflowApprovalPending {
				items = append(items, request)
			}
		}
	}
	if len(items) > pageSize {
		items = items[:pageSize]
	}
	return domain.WorkflowApprovalPage{Items: items, Page: page, PageSize: pageSize, TotalItems: len(items)}, nil
}

func (f *fakeWorkflowClient) DecideApprovalRequest(_ context.Context, id, actorID string, _ []string, expected uint64, decision domain.WorkflowApprovalStatus, reason string) (*domain.WorkflowApprovalRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	request, ok := f.requests[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	if !f.allow {
		return nil, domain.ErrForbidden
	}
	if request.Status == decision && request.DecidedBy == actorID && request.DecisionReason == reason {
		copy := request
		return &copy, nil
	}
	if request.Status != domain.WorkflowApprovalPending || request.Revision != expected {
		return nil, domain.ErrConflict
	}
	if request.Command == nil && actorID != request.ApproverUserID || actorID == request.RequesterUserID {
		return nil, domain.ErrForbidden
	}
	now := f.now().UTC()
	request.Status, request.DecidedBy, request.DecidedAt, request.DecisionReason = decision, actorID, &now, reason
	request.Revision++
	f.requests[id] = request
	copy := f.about(request)
	if f.forgets {
		copy.InitiatorUserID = ""
	}
	return copy, nil
}

func (f *fakeWorkflowClient) CancelApprovalRequest(_ context.Context, id string, expected uint64, reason string) (*domain.WorkflowApprovalRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	request, ok := f.requests[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	if request.Status == domain.WorkflowApprovalCancelled && request.DecisionReason == reason {
		copy := request
		return &copy, nil
	}
	if request.Status != domain.WorkflowApprovalPending || request.Revision != expected {
		return nil, domain.ErrConflict
	}
	request.Status, request.DecisionReason = domain.WorkflowApprovalCancelled, reason
	request.Revision++
	f.requests[id] = request
	copy := request
	return &copy, nil
}

func (f *fakeWorkflowClient) ResolveApprover(_ context.Context, userID string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.approverErr != nil {
		return "", f.approverErr
	}
	if manager := f.managers[userID]; manager != "" {
		return manager, nil
	}
	return "", domain.ErrNotFound
}

var _ application.WorkflowApprovalClient = (*fakeWorkflowClient)(nil)
