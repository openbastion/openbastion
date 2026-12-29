package domain

import (
	"context"
	"errors"
	"fmt"
	"time"
)

var ErrNotFound = errors.New("session not found")

// ErrRecordingUnavailable means the proxy refused to start the session because
// it could not be recorded (ADR-0008). It is the operator's answer to "why can't
// I connect?" — distinct from a conflict with the session's own state, and
// worth retrying shortly, which is why the API reports it as 503, not 409.
var ErrRecordingUnavailable = errors.New("recording unavailable")

// The errors a decision on a break-glass request (ADR-0011) can end in. The HTTP
// layer maps them to 403, 409 and 503; the message that accompanies each is the
// reason, safe to show a client. A dependency's own error never travels with
// ErrUnavailable to the client.
var (
	ErrForbidden = errors.New("forbidden")
	// Authentication's answers about an action's second factor (ADR-0205, ADR-0206): refusals, not outages.
	ErrSecondFactorRefused  = fmt.Errorf("%w: the second factor was refused", ErrForbidden)
	ErrSecondFactorRequired = fmt.Errorf("%w: an eligible second factor is required", ErrForbidden)
	ErrUnsupportedProtocol  = errors.New("unsupported session protocol")
	ErrProtocolMismatch     = errors.New("session protocol does not match the privileged account")
	// ErrBreakGlassNotForDatabases: a database session is recorded or is not opened, without
	// exception (ADR-0237 §21). A request that says otherwise could never start.
	ErrBreakGlassNotForDatabases = errors.New("break-glass is not available for database sessions: their recording cannot be waived")

	// ErrBreakGlassNotForKubernetes: the same rule, for a shell in a pod (ADR-0238 §4).
	ErrBreakGlassNotForKubernetes = errors.New("break-glass is not available for Kubernetes sessions: their recording cannot be waived")

	// ErrKubernetesDisabled: the Kubernetes Proxy opens no session until it is turned on (ADR-0238 §3).
	ErrKubernetesDisabled = errors.New("Kubernetes sessions are not enabled on the platform")

	// ErrNotKubernetes: the connection asked for is one of a Kubernetes session, and this is not one.
	ErrNotKubernetes = errors.New("the session is not a Kubernetes one")

	// ErrDatabaseEngineDisabled: no Database Proxy serves the engine of the account.
	ErrDatabaseEngineDisabled = errors.New("this database engine is not served by the platform")

	// ErrNativeClientsDisabled: the Database Proxy takes no native client (ADR-0139).
	ErrNativeClientsDisabled = errors.New("native database clients are not served by the platform")

	// ErrNotADatabase: the session is of another kind.
	ErrNotADatabase = errors.New("the session is not a database's")

	// ErrConnectTransport: a database opens in the workbench (ADR-0237 §1), or a PostgreSQL one with a
	// native client that is asked for as such (ADR-0139), and a shell in a pod in the web terminal
	// (ADR-0238 §1); none opens anything else.
	ErrConnectTransport = errors.New("this session does not open with this transport")

	// ErrBreakGlassNotForScreens: a graphical session's recording cannot be waived (ADR-0069
	// rule 5, ADR-0071 §8), so an RDP or VNC account has no break-glass.
	ErrBreakGlassNotForScreens = errors.New("break-glass is not available for RDP and VNC sessions: their recording cannot be waived")
	ErrConflict                = errors.New("conflict")
	ErrUnavailable             = errors.New("a dependency is unavailable")

	// ErrTooManyPending is a break-glass request refused because its requester
	// already has as many waiting for a decision as the platform allows (ADR-0013).
	// The HTTP layer reports it as 429: it is the requester's own quota, and it
	// frees itself when one of their requests is decided or expires.
	ErrTooManyPending = errors.New("too many break-glass requests are waiting for a decision")

	// ErrAccountNotPinned is the Vault's refusal of a session on an account whose target's
	// host key is not pinned (ADR-0039), read from its stable code (ADR-0042). The message is
	// what the operator reads: what is wrong, and who can fix it.
	// ErrAccountNotFound: the Vault has no such (enabled) privileged account (ADR-0043).
	ErrAccountNotFound = errors.New("privileged account not found")

	ErrAccountNotPinned    = errors.New("the privileged account has no pinned host key: an administrator must pin it (PUT /vault/accounts/{id}/host-key) before any session")
	ErrAccountTLSNotPinned = errors.New("the graphical account has no pinned TLS certificate and target domain: an administrator must pin them (PUT /vault/accounts/{id}/tls-pin) before any session")

	// ErrAccountCreator: the account only creates the accounts of sessions (ADR-0240).
	ErrAccountCreator = errors.New("this account creates the temporary accounts of a database: no session opens with it")

	// ErrInvalidTicket: the account requires approval (ADR-0067), and the request carries no
	// ticket, or one that does not follow the format the platform declared.
	ErrInvalidTicket     = errors.New("this account requires approval: a ticket in the declared format is required")
	ErrWorkflowPermanent = errors.New("Workflow permanently refused the approval request")

	// ErrInvalidDuration: an ordinary session asked for less than MinSessionMinutes or more than
	// MaxSessionMinutes.
	ErrInvalidDuration = errors.New("durationMinutes must be between 1 and 480")
)

type SessionRepository interface {
	Save(ctx context.Context, s *Session) error
	Get(ctx context.Context, id string) (*Session, error)

	// SessionParties returns who asked for session id and, when that is somebody else, for whom
	// (ADR-0207), or ErrNotFound. It is for the events of the session: both are fixed at creation, so
	// the row is not compared with its head (ADR-0116 §6), and a row nobody attested names nobody.
	SessionParties(ctx context.Context, id string) (requestedBy, onBehalfOf string, err error)

	// SaveIfStatus replaces the stored session with s only if the stored one still
	// has status expected, and says whether it did — an atomic compare-and-swap.
	// It is what makes a decision on a break-glass request happen once: of two
	// decisions racing for the same pending request, exactly one swaps (ADR-0011).
	// An unknown id is not an error: it swaps nothing.
	SaveIfStatus(ctx context.Context, s *Session, expected SessionStatus) (swapped bool, err error)

	// ListPending returns the break-glass requests still waiting for a decision at
	// now — status pending_approval and a deadline (ExpiresAt) not before now, which is when
	// Session.EffectiveStatus still reads it as pending — soonest
	// deadline first, ties by id. At most limit are returned; more says there were
	// others (ADR-0012). It reads no secret and decides nothing: who may see which of
	// them is the service's question, not the store's.
	ListPending(ctx context.Context, now time.Time, limit int) (sessions []*Session, more bool, err error)

	// SearchSessions returns the sessions created in [From, To), after the cursor in the order
	// (created_at, id) descending, that match the search (ADR-0080), at most limit. It decides
	// nothing about who may see them.
	SearchSessions(ctx context.Context, q SessionSearch, limit int) ([]*Session, error)

	// CountPending is how many break-glass requests requestedBy has waiting at now —
	// the same predicate as ListPending: status pending_approval, deadline not before
	// now (ADR-0013). It is an early, cheap answer; the limit itself is held by
	// SaveIfUnderPendingLimit.
	CountPending(ctx context.Context, requestedBy string, now time.Time) (int, error)

	// SaveIfUnderPendingLimit stores the pending request s only if its requester has
	// fewer than limit others waiting at now, and says whether it did. Counting and
	// storing are ONE atomic step: of any number of requests from the same requester
	// racing for the last place, exactly the places left are taken — whichever
	// Broker replica they reached (ADR-0013). Refusing is not an error: nothing is
	// written and saved is false.
	SaveIfUnderPendingLimit(ctx context.Context, s *Session, limit int, now time.Time) (saved bool, err error)

	// SavePendingWithWorkflowOutbox atomically applies the shared requester quota,
	// persists an ordinary approval-required session, and inserts its durable
	// Workflow dispatch. It is never used for break-glass sessions.
	SavePendingWithWorkflowOutbox(ctx context.Context, s *Session, limit int, now time.Time) (saved bool, err error)
	ClaimWorkflowDispatches(ctx context.Context, now time.Time, lease time.Duration, limit int) ([]WorkflowDispatch, error)
	CompleteWorkflowDispatch(ctx context.Context, sessionID, leaseToken string) error
	RetryWorkflowDispatch(ctx context.Context, sessionID, leaseToken, errorCode string, dueAt time.Time) error
	HasPendingWorkflowDispatches(ctx context.Context) (bool, error)

	// ExpireDue marks expired the active sessions and pending requests whose end
	// (ExpiresAt) is before now — at most limit, soonest end first — and returns them as
	// they now are (ADR-0034). Each is ONE atomic step: a session is expired by exactly one
	// call, whichever Broker replica made it, and a decision or a termination racing with
	// it either wins its compare-and-swap or loses it. What it expires is left "to be
	// audited" until MarkExpiryAudited.
	ExpireDue(ctx context.Context, now time.Time, limit int) ([]*Session, error)

	// ExpiriesToAudit returns the sessions expired before `before` whose expiry is not yet
	// in the audit trail, at most limit, oldest first.
	ExpiriesToAudit(ctx context.Context, before time.Time, limit int) ([]*Session, error)

	// MarkExpiryAudited records that the expiry of session id is in the audit trail.
	MarkExpiryAudited(ctx context.Context, id string) error

	// AfterUseOwed returns the sessions that ended before endedBefore and whose end the Vault
	// has not yet been told (ADR-0044), at most limit, oldest end first. ExpireDue sets the
	// debt of an active session it expires; a termination sets it with SaveIfStatus.
	AfterUseOwed(ctx context.Context, endedBefore time.Time, limit int) ([]AfterUseNotice, error)
	// MarkAfterUseDelivered records that the Vault has the end of session id.
	MarkAfterUseDelivered(ctx context.Context, id string) error

	// The review a granted break-glass owes (ADR-0193). ReviewOwed is set by the write that grants
	// — SaveIfStatus at approval, Save at a creation without approval — and no write ever clears
	// it; ReviewedBy, ReviewedAt and ReviewOutcome are written by SaveReviewIfDue and by nothing
	// else, so that a write from a stale copy can neither drop the debt nor undo a review.

	// SaveReviewIfDue records the review that s carries (ReviewedBy, ReviewedAt, ReviewOutcome) only
	// if the stored session still owes one, and says whether it did — an atomic compare-and-swap: of
	// two reviews racing for the same session, exactly one is recorded. An unknown id swaps nothing.
	SaveReviewIfDue(ctx context.Context, s *Session) (saved bool, err error)

	// ListReviewsDue returns the break-glass sessions whose review is due and that are over at now
	// (Session.CanBeReviewed), oldest end first, ties by id; at most limit, and more says there were
	// others. Only rows that verify are returned. Who may review which is the service's question.
	ListReviewsDue(ctx context.Context, now time.Time, limit int) (sessions []*Session, more bool, err error)

	// The alert of a review that is late (ADR-0193 §7). Its bookkeeping — claimed when, written to
	// the trail or not — grants nothing and is not under the MAC, like the expiry's (ADR-0034).

	// ClaimReviewsOverdue claims the alert of the break-glass sessions whose review is due and that
	// ended before endedBefore, whose alert nobody claimed yet: at most limit, oldest end first. It
	// is ONE atomic step: an alert is claimed by exactly one call, whichever Broker replica made it.
	// It returns the claimed sessions that verify; a claimed row that does not verify is claimed and
	// left with nothing to write — a forged debt raises no alert, and never comes back. What it
	// returns is left "to be written" until MarkReviewOverdueAudited.
	ClaimReviewsOverdue(ctx context.Context, endedBefore, now time.Time, limit int) ([]*Session, error)

	// ReviewOverduesToAudit returns the ids of the sessions whose alert was claimed before `before`
	// and is not yet in the trail, at most limit, oldest claim first.
	ReviewOverduesToAudit(ctx context.Context, before time.Time, limit int) ([]string, error)

	// MarkReviewOverdueAudited records that the alert of session id is in the trail, or that there
	// is nothing to write.
	MarkReviewOverdueAudited(ctx context.Context, id string) error
}

// ShadowRepository persists the current Shadow request and its cumulative target-session budget.
// Implementations serialize by session_id, verify the session's ADR-0116 MAC/head, and atomically
// update the signed Shadow-state digest on every transition (ADR-0205).
type ShadowRepository interface {
	CreateShadowRequest(ctx context.Context, request *ShadowRequest) error
	GetShadowRequest(ctx context.Context, sessionID, requestID string) (*ShadowRequest, *ShadowBudget, error)
	CurrentShadowRequest(ctx context.Context, sessionID string) (*ShadowRequest, *ShadowBudget, error)
	// DecideShadowRequest and MarkShadowNotificationDelivered owe the journal their event in the
	// transaction that records the answer: of several answers one counts, and one event is owed. The
	// banner shown again is false, without an error.
	DecideShadowRequest(ctx context.Context, sessionID, requestID, requesterID, decision string, at time.Time) (bool, error)
	MarkShadowNotificationDelivered(ctx context.Context, sessionID, requestID string, at time.Time) (bool, error)
	ReserveShadowBudget(ctx context.Context, sessionID, requestID string, seconds int, at time.Time) (*ShadowBudget, error)
	StartShadowObservation(ctx context.Context, sessionID, requestID, leaseID string, observationDeadline, at time.Time) (bool, error)
	ListActiveShadowLeases(ctx context.Context, afterSessionID, afterRequestID string, limit int) ([]ShadowLeaseRef, error)
	EndShadowObservation(ctx context.Context, sessionID, requestID, terminalStatus, reasonCode string, at time.Time) (ShadowEndResult, bool, error)
	ReleaseShadowReservation(ctx context.Context, sessionID, requestID string) (bool, error)
}

// TakeoverRepository persists the current explicit-control request. It binds the request to
// the signed Session row and serves no target credential or proxy input capability.
type TakeoverRepository interface {
	CreateTakeoverRequest(ctx context.Context, request *TakeoverRequest) error
	GetTakeoverRequest(ctx context.Context, sessionID, requestID string) (*TakeoverRequest, error)
	CurrentTakeoverRequest(ctx context.Context, sessionID string) (*TakeoverRequest, error)
	// DecideTakeoverRequest and MarkTakeoverNotificationDelivered: as for an observation, above.
	DecideTakeoverRequest(ctx context.Context, sessionID, requestID, requesterID, decision string, at time.Time) (bool, error)
	MarkTakeoverNotificationDelivered(ctx context.Context, sessionID, requestID string, at time.Time) (bool, error)
	StartTakeover(ctx context.Context, sessionID, requestID, leaseID string, takeoverDeadline, at time.Time) (bool, error)
	// EndTakeover ends it and owes the journal its session.takeover_ended, in one transaction: of
	// several Brokers ending the same takeover, one changes it and one event is owed (ADR-0206).
	// false: it was over already, however it ended.
	EndTakeover(ctx context.Context, sessionID, requestID string, end TakeoverEnd) (TakeoverEndResult, bool, error)
	ListDueTakeovers(ctx context.Context, at time.Time, limit int) ([]*TakeoverRequest, error)
}

// AfterUseNotice is what the Vault is told when a session ends (ADR-0044).
type AfterUseNotice struct {
	SessionID, AccountID string
	EndedAt              time.Time
}

// SessionSearch is what a search of sessions looks for (ADR-0080, point 5). Text is matched as a
// substring, without case and without wildcards, in the requester, the account, the
// justification and the ticket; empty matches every session of the window.
type SessionSearch struct {
	Text                string
	From, To            time.Time
	Protocol            string // empty: any
	RequestedBy         string // who asked; empty: any
	Holder              string // whose session it is (Session.Holder); empty: any
	PrivilegedAccountID string // empty: any
	BreakGlass          *bool  // nil: either
	// After is where the previous page stopped: only sessions strictly before it are returned.
	After *SearchCursor
}

// SearchCursor is a position in the order (created_at, id) descending.
type SearchCursor struct {
	CreatedAt time.Time
	ID        string
}

// ShadowAuditOutboxEvent is a signed-audit delivery obligation committed atomically with
// the Shadow or takeover state transition that produced it. It contains metadata only, never credentials
// or frame content.
type ShadowObservationRef struct {
	SessionID string
	RequestID string
}

// ShadowLeaseRef identifies an active, attested observation whose Proxy lease needs renewal.
type ShadowLeaseRef struct {
	SessionID string
	RequestID string
}

type ShadowAuditOutboxEvent struct {
	ID, ActorID, Action, ResourceType, ResourceID string
	Details                                       map[string]string
	Success                                       bool
	Attempts                                      int
	DueAt                                         time.Time
	LeaseUntil                                    *time.Time
	LeaseToken                                    string
}

// ShadowAuditOutboxRepository persists post-transition audit obligations and leases them
// to one dispatcher at a time. EndShadowObservationWithAudit couples closure and enqueue.
type ShadowAuditOutboxRepository interface {
	EndShadowObservationWithAudit(ctx context.Context, sessionID, requestID, actorID, terminalStatus, reasonCode string, at time.Time, eventID string) (ShadowEndResult, bool, error)
	ListDueShadowObservations(ctx context.Context, now time.Time, limit int) ([]ShadowObservationRef, error)
	ClaimShadowAuditEvents(ctx context.Context, now time.Time, lease time.Duration, limit int) ([]ShadowAuditOutboxEvent, error)
	// ClaimSessionAuditEvents leases what is owed about one session, due or not, in the order it was
	// owed, and says how many more another Broker is writing now.
	ClaimSessionAuditEvents(ctx context.Context, sessionID string, now time.Time, lease time.Duration) (claimed []ShadowAuditOutboxEvent, elsewhere int, err error)
	CompleteShadowAuditEvent(ctx context.Context, eventID, leaseToken string) error
	RetryShadowAuditEvent(ctx context.Context, eventID, leaseToken string, dueAt time.Time) error
}
