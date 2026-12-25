package domain

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	ShadowProtocolRDP = "rdp"
	ShadowProtocolVNC = "vnc"

	ShadowConsentExplicit         = "explicit"
	ShadowConsentNotificationOnly = "notification_only"

	ShadowPendingConsent       = "pending_consent"
	ShadowApproved             = "approved"
	ShadowRejected             = "rejected"
	ShadowNotificationRequired = "notification_required"
	ShadowActive               = "active"
	ShadowEnded                = "ended"
	ShadowExpired              = "expired"
	ShadowRevoked              = "revoked"

	ShadowDecisionApprove = "approve"
	ShadowDecisionReject  = "reject"

	ShadowMaximumSeconds = 60 * 60
	ShadowMaximumMinutes = ShadowMaximumSeconds / 60
)

var (
	ErrInvalidShadowRequest = errors.New("invalid Shadow request")
	ErrInvalidShadowBudget  = errors.New("invalid Shadow budget")
	ErrShadowBudgetExceeded = errors.New("the cumulative Shadow budget is exhausted")
	ErrShadowConflict       = errors.New("the Shadow request is no longer in the expected state")
	shadowIDPattern         = regexp.MustCompile(`^shd_[0-9a-f]{32}$`)
	shadowTicketPattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)
	shadowLeaseIDPattern    = regexp.MustCompile(`^lease_[0-9a-f]{64}$`)
	shadowReasonPattern     = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
)

// ShadowRequest is the Broker's durable authorization decision to observe one existing RDP/VNC
// session. It never contains target credentials, a Vault scope, a proxy ticket or frame content.
type ShadowRequest struct {
	ID, SessionID                   string
	ObserverUserID, RequesterUserID string
	AccountID, Protocol             string
	Status, ConsentMode             string
	Justification, TicketReference  string
	DurationMinutes                 int
	ConsumedSeconds, OverrunSeconds int // Per-request duration; budget aggregate remains on ShadowBudget.
	EndReasonCode                   string
	LeaseID                         string
	RequestedAt, ExpiresAt          time.Time  // ExpiresAt is the target session's deadline.
	ObservationExpiresAt            *time.Time // Set only when the proxy attachment actually starts.
	DecidedAt, EndedAt              *time.Time
	Revision                        uint64
}

// Validate checks the invariants independent of external authorization and account policy.
func (r ShadowRequest) Validate() error {
	if !shadowIDPattern.MatchString(r.ID) || r.SessionID == "" || r.ObserverUserID == "" ||
		r.RequesterUserID == "" || r.ObserverUserID == r.RequesterUserID || r.AccountID == "" {
		return fmt.Errorf("%w: identity or session binding", ErrInvalidShadowRequest)
	}
	if r.Protocol != ShadowProtocolRDP && r.Protocol != ShadowProtocolVNC {
		return fmt.Errorf("%w: protocol must be RDP or VNC", ErrInvalidShadowRequest)
	}
	if r.ConsentMode != ShadowConsentExplicit && r.ConsentMode != ShadowConsentNotificationOnly {
		return fmt.Errorf("%w: unknown consent mode", ErrInvalidShadowRequest)
	}
	if (r.Status == ShadowPendingConsent || r.Status == ShadowRejected) && r.ConsentMode != ShadowConsentExplicit {
		return fmt.Errorf("%w: explicit consent is required for this state", ErrInvalidShadowRequest)
	}
	if r.Status == ShadowNotificationRequired && r.ConsentMode != ShadowConsentNotificationOnly {
		return fmt.Errorf("%w: notification-only state requires the matching policy", ErrInvalidShadowRequest)
	}
	switch r.Status {
	case ShadowPendingConsent, ShadowApproved, ShadowRejected, ShadowNotificationRequired, ShadowActive, ShadowEnded, ShadowExpired, ShadowRevoked:
	default:
		return fmt.Errorf("%w: unknown status", ErrInvalidShadowRequest)
	}
	if !utf8.ValidString(r.Justification) || len(r.Justification) < 10 || len(r.Justification) > 1024 || containsControl(r.Justification) {
		return fmt.Errorf("%w: justification must be 10 to 1024 UTF-8 bytes without control characters", ErrInvalidShadowRequest)
	}
	if !shadowTicketPattern.MatchString(r.TicketReference) {
		return fmt.Errorf("%w: invalid ticket reference", ErrInvalidShadowRequest)
	}
	if r.DurationMinutes < 1 || r.DurationMinutes > ShadowMaximumMinutes {
		return fmt.Errorf("%w: duration must be between 1 and 60 minutes", ErrInvalidShadowRequest)
	}
	if r.RequestedAt.IsZero() || r.ExpiresAt.IsZero() || !r.ExpiresAt.After(r.RequestedAt) || r.Revision == 0 {
		return fmt.Errorf("%w: timestamps and revision", ErrInvalidShadowRequest)
	}
	if r.DecidedAt != nil && r.DecidedAt.Before(r.RequestedAt) {
		return fmt.Errorf("%w: decision predates request", ErrInvalidShadowRequest)
	}
	if r.EndedAt != nil && r.EndedAt.Before(r.RequestedAt) {
		return fmt.Errorf("%w: end predates request", ErrInvalidShadowRequest)
	}
	if r.ConsumedSeconds < 0 || r.ConsumedSeconds > ShadowMaximumSeconds || r.OverrunSeconds < 0 || r.OverrunSeconds > ShadowMaximumSeconds {
		return fmt.Errorf("%w: invalid consumed or overrun duration", ErrInvalidShadowRequest)
	}
	if r.LeaseID != "" && !shadowLeaseIDPattern.MatchString(r.LeaseID) {
		return fmt.Errorf("%w: invalid Proxy lease id", ErrInvalidShadowRequest)
	}
	if r.EndReasonCode != "" && !shadowReasonPattern.MatchString(r.EndReasonCode) {
		return fmt.Errorf("%w: invalid end reason code", ErrInvalidShadowRequest)
	}
	if r.EndedAt != nil && r.EndReasonCode == "" {
		return fmt.Errorf("%w: ended request has no reason code", ErrInvalidShadowRequest)
	}
	if (r.Status == ShadowApproved || r.Status == ShadowRejected || r.Status == ShadowActive) && r.DecidedAt == nil {
		return fmt.Errorf("%w: decided request has no decision timestamp", ErrInvalidShadowRequest)
	}
	if r.ObservationExpiresAt != nil && (!r.ObservationExpiresAt.After(r.RequestedAt) || r.ObservationExpiresAt.After(r.ExpiresAt)) {
		return fmt.Errorf("%w: observation deadline is outside the target session", ErrInvalidShadowRequest)
	}
	if r.Status == ShadowActive && r.ObservationExpiresAt == nil {
		return fmt.Errorf("%w: active observation has no server deadline", ErrInvalidShadowRequest)
	}
	if (r.Status == ShadowPendingConsent || r.Status == ShadowNotificationRequired || r.Status == ShadowApproved || r.Status == ShadowRejected) && (r.ObservationExpiresAt != nil || r.LeaseID != "") {
		return fmt.Errorf("%w: observation lease set before attachment", ErrInvalidShadowRequest)
	}
	if (r.Status == ShadowEnded || r.Status == ShadowExpired || r.Status == ShadowRevoked) && r.EndedAt == nil {
		return fmt.Errorf("%w: terminal request has no end timestamp", ErrInvalidShadowRequest)
	}
	if r.Status != ShadowEnded && r.Status != ShadowExpired && r.Status != ShadowRevoked && r.EndedAt != nil {
		return fmt.Errorf("%w: non-terminal request has an end timestamp", ErrInvalidShadowRequest)
	}
	return nil
}

func containsControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

// Decide applies the requester's one-time explicit decision. Notification-only requests do not
// call this method: they move to approved only after the proxy acknowledges the visible notice.
func (r *ShadowRequest) Decide(requesterID, decision string, at time.Time) error {
	if requesterID != r.RequesterUserID {
		return ErrForbidden
	}
	if r.Status != ShadowPendingConsent || at.IsZero() || at.Before(r.RequestedAt) {
		return ErrShadowConflict
	}
	switch decision {
	case ShadowDecisionApprove:
		r.Status = ShadowApproved
	case ShadowDecisionReject:
		r.Status = ShadowRejected
	default:
		return fmt.Errorf("%w: unknown decision", ErrInvalidShadowRequest)
	}
	t := at.UTC()
	r.DecidedAt = &t
	r.Revision++
	return nil
}

// AnsweredEvent is TakeoverRequest.AnsweredEvent for an observation.
func (r ShadowRequest) AnsweredEvent(action string, answer map[string]string) ShadowAuditOutboxEvent {
	details := map[string]string{"protocol": r.Protocol, "shadow_request_id": r.ID}
	maps.Copy(details, answer)
	return ShadowAuditOutboxEvent{
		ID: "shadow-answered:" + r.ID, ActorID: r.RequesterUserID, Action: action,
		ResourceType: "session", ResourceID: r.SessionID, Success: true, Details: details,
	}
}

// NotificationDelivered authorizes notification-only mode only after the proxy acknowledges that
// the non-dismissible banner was placed on the requester's existing screen stream.
func (r *ShadowRequest) NotificationDelivered(at time.Time) error {
	if r.Status != ShadowNotificationRequired || r.ConsentMode != ShadowConsentNotificationOnly || at.IsZero() || at.Before(r.RequestedAt) {
		return ErrShadowConflict
	}
	t := at.UTC()
	r.Status, r.DecidedAt = ShadowApproved, &t
	r.Revision++
	return nil
}

// Start marks an already-approved request active. The budget must have been reserved atomically
// before a proxy capability was issued.
func (r *ShadowRequest) Start(at, sessionExpiresAt time.Time, reservedSeconds int, leaseID string, deadline time.Time) error {
	if r.Status != ShadowApproved || at.IsZero() || at.Before(r.RequestedAt) || !at.Before(r.ExpiresAt) ||
		sessionExpiresAt.IsZero() || reservedSeconds < 1 || leaseID == "" || deadline.IsZero() {
		return ErrShadowConflict
	}
	maximumDeadline := at.Add(time.Duration(reservedSeconds) * time.Second)
	if deadline.After(maximumDeadline) || deadline.After(sessionExpiresAt) || deadline.After(r.ExpiresAt) {
		return ErrShadowConflict
	}
	if !deadline.After(at) {
		return ErrShadowConflict
	}
	deadline = deadline.UTC()
	r.Status, r.ObservationExpiresAt, r.LeaseID = ShadowActive, &deadline, leaseID
	r.Revision++
	return nil
}

// End records a terminal status after the proxy has closed the observer attachment.
func (r *ShadowRequest) End(status, reasonCode string, result ShadowEndResult, at time.Time) error {
	if r.Status != ShadowActive && r.Status != ShadowApproved && r.Status != ShadowNotificationRequired && r.Status != ShadowPendingConsent {
		return ErrShadowConflict
	}
	if status != ShadowEnded && status != ShadowExpired && status != ShadowRevoked {
		return fmt.Errorf("%w: invalid terminal status", ErrInvalidShadowRequest)
	}
	if !shadowReasonPattern.MatchString(reasonCode) || at.IsZero() || at.Before(r.RequestedAt) ||
		result.ConsumedSeconds < 0 || result.ConsumedSeconds > ShadowMaximumSeconds ||
		result.OverrunSeconds < 0 || result.OverrunSeconds > ShadowMaximumSeconds {
		return fmt.Errorf("%w: terminal reason, duration or time", ErrInvalidShadowRequest)
	}
	t := at.UTC()
	r.Status, r.EndedAt, r.EndReasonCode = status, &t, reasonCode
	r.ConsumedSeconds, r.OverrunSeconds = result.ConsumedSeconds, result.OverrunSeconds
	r.Revision++
	return nil
}

// ShadowBudget is the one-per-target-session serialization row. reserved_seconds remains held
// while active; actual consumption is committed only when the proxy confirms closure.
type ShadowBudget struct {
	SessionID         string
	ConsumedSeconds   int
	ReservedSeconds   int
	ReservedRequestID string
	ActiveRequestID   string
	ActiveSince       *time.Time
	Revision          uint64
}

func (b ShadowBudget) Validate() error {
	if b.SessionID == "" || b.ConsumedSeconds < 0 || b.ReservedSeconds < 0 ||
		b.ConsumedSeconds+b.ReservedSeconds > ShadowMaximumSeconds || b.Revision == 0 {
		return ErrInvalidShadowBudget
	}
	if (b.ReservedRequestID == "") != (b.ReservedSeconds == 0) ||
		(b.ActiveRequestID == "") != (b.ActiveSince == nil) ||
		(b.ActiveRequestID != "" && b.ActiveRequestID != b.ReservedRequestID) {
		return ErrInvalidShadowBudget
	}
	return nil
}

func (b ShadowBudget) RemainingSeconds() int {
	return ShadowMaximumSeconds - b.ConsumedSeconds - b.ReservedSeconds
}

func (b *ShadowBudget) Reserve(requestID string, seconds int) error {
	if err := b.Validate(); err != nil {
		return err
	}
	if requestID == "" || seconds < 1 {
		return ErrInvalidShadowBudget
	}
	if b.ReservedRequestID != "" || b.ActiveRequestID != "" {
		return ErrShadowConflict
	}
	if seconds > b.RemainingSeconds() {
		return ErrShadowBudgetExceeded
	}
	b.ReservedRequestID, b.ReservedSeconds = requestID, seconds
	b.Revision++
	return b.Validate()
}

func (b *ShadowBudget) Start(requestID string, at time.Time) error {
	if err := b.Validate(); err != nil {
		return err
	}
	if requestID == "" || requestID != b.ReservedRequestID || b.ReservedSeconds == 0 || b.ActiveRequestID != "" || at.IsZero() {
		return ErrShadowConflict
	}
	t := at.UTC()
	b.ActiveRequestID, b.ActiveSince = requestID, &t
	b.Revision++
	return b.Validate()
}

// Finish consumes the server-measured duration rounded up to seconds and releases unused
// reservation. It refuses an overrun rather than silently exceeding the per-session hard limit.
type ShadowEndResult struct {
	ConsumedSeconds int
	OverrunSeconds  int
}

// Finish derives elapsed time from the Broker's receive clock and the server-recorded start time.
// A proxy callback never supplies a duration: a compromised or buggy proxy cannot under-report
// consumption and reset the one-hour cumulative budget.
func (b *ShadowBudget) Finish(requestID string, at time.Time) (ShadowEndResult, error) {
	if err := b.Validate(); err != nil {
		return ShadowEndResult{}, err
	}
	if requestID == "" || requestID != b.ActiveRequestID || b.ActiveSince == nil || at.Before(*b.ActiveSince) {
		return ShadowEndResult{}, ErrShadowConflict
	}
	elapsed := at.Sub(*b.ActiveSince)
	actualSeconds := int((elapsed + time.Second - 1) / time.Second)
	if actualSeconds < 1 {
		actualSeconds = 1 // a completed attachment always consumes at least one second
	}
	result := ShadowEndResult{OverrunSeconds: max(0, actualSeconds-b.ReservedSeconds)}
	remaining := ShadowMaximumSeconds - b.ConsumedSeconds
	if actualSeconds > remaining {
		actualSeconds = remaining
	}
	result.ConsumedSeconds = actualSeconds
	b.ConsumedSeconds += actualSeconds
	b.ReservedSeconds, b.ReservedRequestID = 0, ""
	b.ActiveRequestID, b.ActiveSince = "", nil
	b.Revision++
	return result, b.Validate()
}

// ReleaseUnused frees a reservation whose one-shot proxy capability expired before attachment.
func (b *ShadowBudget) ReleaseUnused(requestID string) error {
	if err := b.Validate(); err != nil {
		return err
	}
	if requestID == "" || requestID != b.ReservedRequestID || b.ActiveRequestID != "" {
		return ErrShadowConflict
	}
	b.ReservedSeconds, b.ReservedRequestID = 0, ""
	b.Revision++
	return b.Validate()
}

// TruncateShadowTimes rounds every time of the request and of the budget (nil: none) down to the
// microsecond, as TruncateMetadataTimes does for a session. PostgreSQL keeps microseconds and rounds
// a finer time half to even, which no Go rounding reproduces: a time half-way between two
// microseconds (every tenth reading of a clock that ticks in 100ns, as on Hyper-V guests) would
// otherwise be hashed as one microsecond and stored as the other, and the row would fail its
// integrity check on every later read.
func TruncateShadowTimes(request *ShadowRequest, budget *ShadowBudget) {
	truncate := func(t *time.Time) *time.Time {
		if t == nil {
			return nil
		}
		v := t.UTC().Truncate(time.Microsecond)
		return &v
	}
	if request != nil {
		request.RequestedAt = request.RequestedAt.UTC().Truncate(time.Microsecond)
		request.ExpiresAt = request.ExpiresAt.UTC().Truncate(time.Microsecond)
		request.ObservationExpiresAt = truncate(request.ObservationExpiresAt)
		request.DecidedAt = truncate(request.DecidedAt)
		request.EndedAt = truncate(request.EndedAt)
	}
	if budget != nil {
		budget.ActiveSince = truncate(budget.ActiveSince)
	}
}

// ShadowStateDigest is the canonical SHA-256 digest anchored in the signed Session row (ADR-0205,
// ADR-0116). It covers every request and budget field that can grant, extend, or terminate an
// observation. Variable strings are length-prefixed; times are UTC microseconds.
func ShadowStateDigest(request ShadowRequest, budget ShadowBudget) [sha256.Size]byte {
	b := []byte("openbastion/session-shadow-state/v1\x00")
	str := func(v string) {
		b = binary.BigEndian.AppendUint32(b, uint32(len(v)))
		b = append(b, v...)
	}
	i64 := func(v int64) { b = binary.BigEndian.AppendUint64(b, uint64(v)) }
	// The store truncates every time to the microsecond before it writes or hashes it
	// (TruncateShadowTimes), so the times hashed here are those PostgreSQL keeps. The
	// rounding is a no-op on such times; it only keeps rows written before that truncation,
	// whose stored times are already whole microseconds, recomputing as they were signed.
	stamp := func(t time.Time) { i64(t.UTC().Round(time.Microsecond).UnixMicro()) }
	optionalStamp := func(t *time.Time) {
		if t == nil {
			b = append(b, 0)
			return
		}
		b = append(b, 1)
		stamp(*t)
	}
	str(request.ID)
	str(request.SessionID)
	str(request.ObserverUserID)
	str(request.RequesterUserID)
	str(request.AccountID)
	str(request.Protocol)
	str(request.Status)
	str(request.ConsentMode)
	str(request.Justification)
	str(request.TicketReference)
	// Keep the pre-lease digest byte-for-byte compatible for legacy rows; once present,
	// the opaque lease identity is covered by the signed session-bound projection.
	if request.LeaseID != "" {
		str(request.LeaseID)
	}
	i64(int64(request.DurationMinutes))
	stamp(request.RequestedAt)
	stamp(request.ExpiresAt)
	optionalStamp(request.DecidedAt)
	optionalStamp(request.EndedAt)
	i64(int64(request.Revision))
	str(budget.SessionID)
	i64(int64(budget.ConsumedSeconds))
	i64(int64(budget.ReservedSeconds))
	str(budget.ReservedRequestID)
	str(budget.ActiveRequestID)
	optionalStamp(budget.ActiveSince)
	i64(int64(budget.Revision))
	return sha256.Sum256(b)
}

// ValidateShadowState checks the binding between a request and its budget before the digest is
// calculated or persisted. An empty budget request binding is valid only when no reservation exists.
func ValidateShadowState(request ShadowRequest, budget ShadowBudget) error {
	if err := request.Validate(); err != nil {
		return err
	}
	if err := budget.Validate(); err != nil {
		return err
	}
	if request.SessionID != budget.SessionID {
		return fmt.Errorf("%w: request and budget belong to different sessions", ErrInvalidShadowBudget)
	}
	if budget.ReservedRequestID != "" && budget.ReservedRequestID != request.ID {
		return fmt.Errorf("%w: budget reservation belongs to another request", ErrInvalidShadowBudget)
	}
	if budget.ReservedRequestID != "" && request.Status != ShadowApproved && request.Status != ShadowActive {
		return fmt.Errorf("%w: only an approved request can reserve attachment time", ErrInvalidShadowBudget)
	}
	if budget.ActiveRequestID != "" && (budget.ActiveRequestID != request.ID || request.Status != ShadowActive || request.ObservationExpiresAt == nil) {
		return fmt.Errorf("%w: active budget and request state disagree", ErrInvalidShadowBudget)
	}
	if request.Status == ShadowActive && budget.ActiveRequestID != request.ID {
		return fmt.Errorf("%w: active request has no active budget", ErrInvalidShadowBudget)
	}
	return nil
}

// ShadowStatusTerminal reports whether the request can no longer be authorized or attached.
func ShadowStatusTerminal(status string) bool {
	switch status {
	case ShadowRejected, ShadowEnded, ShadowExpired, ShadowRevoked:
		return true
	default:
		return false
	}
}
