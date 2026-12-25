package domain

import (
	"context"
	"strconv"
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

// The two kinds of request.
const (
	ResourceSession = "session"
	ResourceCommand = "command" // ADR-0228 (c)
)

// CommandReview is what a request says of the command line it is for (ADR-0228 § 8): which session,
// which rule of the policy, and where the recording holds the line. Never the line itself.
type CommandReview struct {
	SessionID     string
	Rule          int    // its rank in the policy, from 1
	Program       string // the program that the rule names
	FirstSequence int64
	LastSequence  int64
}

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
	// Command is set for the review of a command line, and for it only: anybody who holds the right
	// on the account decides it, so ApproverUserID is empty. ConsumedAt is when the approval was used.
	Command    *CommandReview
	ConsumedAt *time.Time
}

// IsParty says whether userID has the session, or opened it for who has it: neither decides.
func (r *ApprovalRequest) IsParty(userID string) bool {
	return userID == r.RequesterUserID || userID == r.InitiatorUserID
}

// Details are what the events of a review say.
func (c *CommandReview) Details(requestID, accountID string) map[string]string {
	return map[string]string{"request_id": requestID, "account_id": accountID, "session_id": c.SessionID, "rule": strconv.Itoa(c.Rule), "program": c.Program}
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
	Command           *CommandReview // ADR-0228 (c); nil for a session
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
	// CreateCommandReview stores a review, or returns the one stored with the same key and hash.
	// ErrConflict: another one waits for the same session.
	CreateCommandReview(ctx context.Context, input CreateApprovalInput, requestHash [32]byte, now time.Time, event AuditOutboxEvent) (*ApprovalRequest, bool, error)
	// ListPendingCommandReviews is every review that waits, but those userID is a party to.
	ListPendingCommandReviews(ctx context.Context, userID string, limit int, now time.Time) (ApprovalPage, error)
	// ConsumeCommandReview uses an approval, once: ErrConflict when it is not approved or was used.
	ConsumeCommandReview(ctx context.Context, requestID string, now time.Time, event AuditOutboxEvent) (*ApprovalRequest, error)
	ExpirePendingApprovals(ctx context.Context, now time.Time, limit int) (int, error)
}
