package domain

import (
	"context"
	"time"
)

type ApprovalStatus string

const (
	ApprovalPending   ApprovalStatus = "pending"
	ApprovalApproved  ApprovalStatus = "approved"
	ApprovalRejected  ApprovalStatus = "rejected"
	ApprovalExpired   ApprovalStatus = "expired"
	ApprovalCancelled ApprovalStatus = "cancelled"
)

type ApprovalRequest struct {
	ID              string
	ResourceType    string
	ResourceID      string
	RequesterUserID string
	// InitiatorUserID is who opened the request for RequesterUserID when that is somebody else
	// (ADR-0207); empty otherwise. Neither of them decides it.
	InitiatorUserID   string
	AccountID         string
	TicketReference   string
	ApproverUserID    string
	HierarchyRevision uint64
	Status            ApprovalStatus
	IdempotencyKey    string
	RequestHash       [32]byte
	DecisionExpiresAt time.Time
	CreatedAt         time.Time
	DecidedAt         *time.Time
	DecidedBy         string
	DecisionReason    string
	Revision          uint64
}

type CreateApprovalInput struct {
	RequestID         string
	ResourceType      string
	ResourceID        string
	RequesterUserID   string
	InitiatorUserID   string
	AccountID         string
	TicketReference   string
	DecisionExpiresAt time.Time
	IdempotencyKey    string
}

// WithParties adds to the details of an event the two people of a request one of them opened for the
// other (ADR-0207 §11). The details of any other request are left as they are.
func WithParties(details map[string]string, initiator, requester string) map[string]string {
	if initiator == "" {
		return details
	}
	out := map[string]string{"requested_by": initiator, "on_behalf_of": requester}
	for k, v := range details {
		out[k] = v
	}
	return out
}

type ApprovalPage struct {
	Items      []ApprovalRequest
	Page       int
	PageSize   int
	TotalItems int
	Truncated  bool
}

type ApprovalRepository interface {
	FindApprovalByIdempotencyKey(ctx context.Context, key string) (*ApprovalRequest, error)
	GetApprovalRequest(ctx context.Context, requestID string) (*ApprovalRequest, error)
	CreateApprovalRequest(ctx context.Context, input CreateApprovalInput, approverUserID string, hierarchyRevision uint64, requestHash [32]byte, now time.Time, event AuditOutboxEvent) (*ApprovalRequest, bool, error)
	ListPendingApprovals(ctx context.Context, approverUserID string, page, pageSize int, now time.Time) (ApprovalPage, error)
	DecideApprovalRequest(ctx context.Context, requestID string, expectedRevision uint64, decision ApprovalStatus, actorUserID, reason string, now time.Time, event AuditOutboxEvent) (*ApprovalRequest, bool, error)
	CancelApprovalRequest(ctx context.Context, requestID string, expectedRevision uint64, reasonCode string, now time.Time, event AuditOutboxEvent) (*ApprovalRequest, bool, error)
	ExpirePendingApprovals(ctx context.Context, now time.Time, limit int) (int, error)
}
