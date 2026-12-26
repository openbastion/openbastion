package domain

import "time"

// The events of an ApprovalNotification.
const (
	NotifyBreakGlassRequested = "breakglass.requested"
	NotifyBreakGlassApproved  = "breakglass.approved"
	NotifyBreakGlassRejected  = "breakglass.rejected"
	// A break-glass over and still not reviewed after BREAKGLASS_REVIEW_DUE_HOURS (ADR-0193 §7).
	// DecidedBy is its approver, empty when it was granted without approval; ExpiresAt the end
	// it was granted.
	NotifyBreakGlassReviewOverdue = "breakglass.review_overdue"

	// The events of an ordinary session on an account that requires approval (ADR-0067).
	NotifyApprovalRequested = "approval.requested"
	NotifyApprovalApproved  = "approval.approved"
	NotifyApprovalRejected  = "approval.rejected"

	// A command line of a session waits for another person (ADR-0228 § 8). Never the line.
	NotifyCommandReviewRequested = "command_review.requested"
)

// ApprovalNotification is what a notification may say. It names the request and the
// people; it deliberately has no field for the justification or for anything about
// the target — a notification travels to a channel whose readers may not be allowed
// to read those, and the detail is for whoever authenticates and holds the authority
// (GET /sessions?status=pending_approval). That is enforced by the shape of this
// struct, not by a promise in the adapters.
type ApprovalNotification struct {
	Event           string
	SessionID       string
	AccountID       string
	RequestedBy     string
	OnBehalfOf      string // for whom RequestedBy asked, when it is somebody else (ADR-0207)
	DecidedBy       string // empty for a request
	DurationMinutes int
	// Ticket is the reference the requester gave (ADR-0067), in the format the platform
	// declared: shown to the approver, never checked against the ticketing system.
	Ticket string
	// Program is the program that the rule of the command policy names, for a command review; it is
	// not what the operator typed.
	Program string
	// ExpiresAt is the deadline for a decision while the request is pending, and the
	// end of the session once it has been approved.
	ExpiresAt time.Time
	At        time.Time
}
