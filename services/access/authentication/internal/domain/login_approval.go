package domain

import (
	"context"
	"errors"
	"time"
)

var (
	ErrLoginApprovalLimit              = errors.New("login approval request limit reached")
	ErrLoginApprovalPoll               = errors.New("login approval poll is too frequent")
	ErrLoginApprovalGone               = errors.New("login approval is no longer pending")
	ErrLoginApprovalDecisionInProgress = errors.New("a login approval decision is in progress")
)

// LoginApproval is a short-lived second-factor request. The number is never stored, only its
// digest; decision claims serialize concurrent approvals while audit is written.
type LoginApproval struct {
	ID, UserID, Application, SourceAddress   string
	ChallengeHash, NumberHash, DecisionClaim []byte
	RequestedAt, ExpiresAt, LastPolledAt     time.Time
	Status, ApprovedBy                       string
}

type LoginApprovalRepository interface {
	// Create atomically enforces the per-challenge request cap and replaces the account's old pending request.
	CreateLoginApproval(context.Context, LoginApproval, int) error
	// Poll is throttled to one poll per challenge per second.
	PollLoginApproval(context.Context, []byte, time.Time) (LoginApproval, error)
	// TakeApproved removes the approved request, ensuring only one token can be issued.
	TakeApprovedLoginApproval(context.Context, []byte, time.Time) (LoginApproval, error)
	PendingLoginApproval(context.Context, string, time.Time) (LoginApproval, bool, error)
	ClaimLoginApprovalDecision(context.Context, string, string, []byte, time.Time) (LoginApproval, error)
	CompleteLoginApprovalDecision(context.Context, string, []byte, string, string) error
	ReleaseLoginApprovalDecision(context.Context, string, []byte) error
}
