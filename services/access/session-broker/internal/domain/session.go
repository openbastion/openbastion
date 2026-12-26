// Package domain holds the Session Broker's entities. See
// docs/architecture/data-architecture.md §3 (sessions) and
// docs/api/grpc/README.md §3 (SessionOrchestration).
package domain

import "time"

type SessionStatus string

const (
	// StatusPendingApproval is a break-glass request waiting for a second person
	// (ADR-0011). It is not a session yet: nothing can connect to it.
	StatusPendingApproval SessionStatus = "pending_approval"
	StatusActive          SessionStatus = "active"
	StatusExpired         SessionStatus = "expired"
	StatusTerminated      SessionStatus = "terminated"
	StatusDenied          SessionStatus = "denied"
)

// The length of an ordinary session, in minutes: the bounds and the default of the public contract
// (docs/api/rest/openapi.yaml, SessionRequest.durationMinutes). A break-glass session has its own
// limit, the platform's (ADR-0009), and no default.
const (
	MinSessionMinutes     = 1
	MaxSessionMinutes     = 480
	DefaultSessionMinutes = 60
)

// ValidSessionMinutes says whether an ordinary session may last that long.
func ValidSessionMinutes(minutes int) bool {
	return minutes >= MinSessionMinutes && minutes <= MaxSessionMinutes
}

// Session mirrors the sessions table.
type Session struct {
	ID       string
	Status   SessionStatus
	Protocol string
	// RequesterID is who asked for the session, OnBehalfOf the person it was opened for when that is
	// somebody else (ADR-0207); empty for every ordinary session. Both are fixed at creation. Neither
	// is compared alone to know who may use the session: that is Holder, or IsParty.
	RequesterID         string
	OnBehalfOf          string
	PrivilegedAccountID string
	Justification       string
	CreatedAt           time.Time
	// ExpiresAt is the end of the session once it is active. While the request is
	// pending_approval it is instead the deadline for a decision (ADR-0011): a
	// pending request is not a session, and nothing reads it as one — connect
	// needs status active — so the one field serves both, and approval resets it
	// to decision time + DurationMinutes.
	ExpiresAt    time.Time
	TerminatedAt *time.Time

	// DurationMinutes is the length asked for. It is kept because a break-glass
	// session's clock starts at approval, not at the request (ADR-0011); zero on
	// rows that predate it.
	DurationMinutes int

	// ClipboardToTarget and ClipboardFromTarget are the clipboard's rights of an RDP session
	// (ADR-0096): pasting on the target, copying from it. The Authorization Service grants them at
	// the session's creation, from the requester's roles; false, refused, by default and for any
	// other protocol.
	ClipboardToTarget, ClipboardFromTarget bool

	// SSHTunnelAllowed is the session-scoped capability granted by Authorization at creation (ADR-0204).
	SSHTunnelAllowed bool

	// DecidedBy is the user who approved or rejected a break-glass request, and
	// DecidedAt when. Empty for every session that did not go through a decision —
	// which is how the Broker tells an approved break-glass from one granted under
	// the earlier, one-person regime (ADR-0011, rule 7).
	DecidedBy string
	DecidedAt *time.Time

	// ApprovalRequired: an ordinary session on an account that requires another person's
	// approval (ADR-0067) — pending until decided, like a break-glass, under its own rules.
	// Ticket is the reference it was asked with; empty for a session that needed none.
	ApprovalRequired bool
	Ticket           string

	// AfterUseOwed: the session ended while active, and the Vault has not yet been told
	// (ADR-0044) — written with the end, cleared once the Vault has it.
	AfterUseOwed bool

	// BreakGlass marks a session that was authorised to run without the
	// recording guarantee if the recorder is down (ADR-0009). It says what the
	// session MAY do, not that it did: only the proxy knows whether the waiver
	// was actually used, and it says so in the audit trail (session.breakglass).
	BreakGlass bool

	// The review a granted break-glass owes (ADR-0193). ReviewOwed is set by the write that makes
	// the break-glass active — its approval, or its creation when approval is disabled — and never
	// cleared: it says the session must be reviewed. ReviewedBy, ReviewedAt and ReviewOutcome say
	// by whom, when and with which conclusion it was; ReviewedAt nil is a review still due.
	ReviewOwed    bool
	ReviewedBy    string
	ReviewedAt    *time.Time
	ReviewOutcome string

	// Access is what the conditions of access are judged on when nobody is asking (ADR-0236).
	Access AccessContext

	// ShadowRequestID and ShadowStateDigest bind the current Shadow request and its cumulative
	// budget to this signed session row (ADR-0205, extension of ADR-0116). The digest is SHA-256
	// over the canonical request+budget projection. Empty ID and nil digest preserve legacy MACs.
	ShadowRequestID   string
	ShadowStateDigest []byte

	// TakeoverRequestID and TakeoverStateDigest bind the current takeover request to this signed
	// session row (ADR-0206). They preserve a separate authorization projection from read-only
	// Shadow observation.
	TakeoverRequestID   string
	TakeoverStateDigest []byte

	// MetadataRevision is the row's revision (ADR-0116 §2): 1 at creation, one more at every change,
	// covered by the row's MAC. Integrity is what the store established when it read the row; set
	// by the store, never by a caller.
	MetadataRevision uint64
	Integrity        MetadataIntegrity
	// Stored is the row as it was last read, its MAC verified: once changed, what its new revision
	// follows. Set by the store.
	Stored MetadataHead
}

// Holder is the one person the session belongs to: who connects to it, whose rights opened it and
// are asked again, and who is observed (ADR-0207). An administrator who opened it for somebody else
// is not its holder.
func (s Session) Holder() string {
	if s.OnBehalfOf != "" {
		return s.OnBehalfOf
	}
	return s.RequesterID
}

// Initiator returns who asked for the session when it is not its holder (ADR-0207); empty for every
// ordinary session.
func (s Session) Initiator() string {
	if s.OnBehalfOf != "" {
		return s.RequesterID
	}
	return ""
}

// IsParty says userID asked for the session or holds it (ADR-0207): both may read it and end it,
// and neither may decide on it.
func (s Session) IsParty(userID string) bool {
	return userID != "" && (userID == s.RequesterID || userID == s.OnBehalfOf)
}

// EffectiveStatus returns Expired if the session is still marked Active — or a
// break-glass request still marked pending_approval — but past ExpiresAt,
// without mutating the stored record — a lightweight
// stand-in for the Scheduler's expiration sweep (docs/roadmap.md §2 MVP scope:
// "Scheduler (expiration de session uniquement)"), which is not yet
// implemented as its own service.
func (s Session) EffectiveStatus(now time.Time) SessionStatus {
	if (s.Status == StatusActive || s.Status == StatusPendingApproval) && now.After(s.ExpiresAt) {
		return StatusExpired
	}
	return s.Status
}

// Review outcomes (ADR-0193 §5).
const (
	ReviewJustified   = "justified"
	ReviewUnjustified = "unjustified"
)

// ReviewDue says the session is a granted break-glass whose review is still owed — whether or not
// it has ended; CanBeReviewed adds the end.
func (s Session) ReviewDue() bool { return s.BreakGlass && s.ReviewOwed && s.ReviewedAt == nil }

// CanBeReviewed says the review is due and the session over at now (ADR-0193 §3): terminated, or
// expired whether the expiry was written or only read.
func (s Session) CanBeReviewed(now time.Time) bool {
	if !s.ReviewDue() {
		return false
	}
	switch s.EffectiveStatus(now) {
	case StatusTerminated, StatusExpired:
		return true
	}
	return false
}

// ClipboardRights are what a session may do with the clipboard of an RDP target (ADR-0096),
// carried to the proxy at connect.
type ClipboardRights struct {
	ToTarget, FromTarget bool
}

// WorkflowDispatch is a durable Session Broker outbox row. Lease ownership is
// token-fenced so an expired worker cannot complete another worker's claim.
type WorkflowDispatch struct {
	SessionID     string
	Attempts      int
	DueAt         time.Time
	LeaseUntil    *time.Time
	LeaseToken    string
	LastErrorCode string
	CreatedAt     time.Time
}
