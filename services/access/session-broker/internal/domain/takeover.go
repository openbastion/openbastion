package domain

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"strconv"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	TakeoverProtocolRDP = "rdp"
	TakeoverProtocolVNC = "vnc"

	TakeoverModeShared    = "shared"
	TakeoverModeExclusive = "exclusive"

	TakeoverConsentExplicit         = "explicit"
	TakeoverConsentNotificationOnly = "notification_only"

	TakeoverPendingConsent       = "pending_consent"
	TakeoverApproved             = "approved"
	TakeoverRejected             = "rejected"
	TakeoverNotificationRequired = "notification_required"
	TakeoverActive               = "active"
	TakeoverEnded                = "ended"
	TakeoverExpired              = "expired"
	TakeoverRevoked              = "revoked"

	TakeoverDecisionApprove = "approve"
	TakeoverDecisionReject  = "reject"

	TakeoverMaximumSeconds = 15 * 60
	TakeoverMaximumMinutes = TakeoverMaximumSeconds / 60
)

var (
	ErrInvalidTakeoverRequest = errors.New("invalid takeover request")
	// ErrTakeoverTooLong: more minutes than the account's policy allows.
	ErrTakeoverTooLong     = fmt.Errorf("%w: longer than the account allows", ErrInvalidTakeoverRequest)
	ErrTakeoverConflict    = errors.New("takeover request is no longer in the expected state")
	takeoverIDPattern      = regexp.MustCompile(`^tak_[0-9a-f]{32}$`)
	takeoverTicketPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)
	takeoverLeaseIDPattern = regexp.MustCompile(`^lease_[0-9a-f]{64}$`)
	takeoverReasonPattern  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
)

type TakeoverRequest struct {
	ID, SessionID                   string
	AdminUserID, RequesterUserID    string
	AccountID, Protocol, Mode       string
	Status, ConsentMode             string
	Justification, TicketReference  string
	DurationMinutes                 int
	ConsumedSeconds, OverrunSeconds int
	EndReasonCode                   string
	LeaseID                         string
	RequestedAt, ExpiresAt          time.Time
	TakeoverExpiresAt               *time.Time
	DecidedAt, EndedAt              *time.Time
	Revision                        uint64
}

type TakeoverEndResult struct {
	ConsumedSeconds int
	OverrunSeconds  int
}

// TakeoverEnd is one end of a takeover: what the row becomes and what the journal is owed about it.
// ProxyConfirmed says whether the proxy said it is over, or the Broker concluded it.
type TakeoverEnd struct {
	Status, ReasonCode string
	ActorID            string
	ProxyConfirmed     bool
	At                 time.Time
}

// EndedEvent is what the journal is owed about an ended takeover. A takeover ends once, so its event
// has one identifier, which a delivery made twice repeats.
func (r TakeoverRequest) EndedEvent(end TakeoverEnd) ShadowAuditOutboxEvent {
	return ShadowAuditOutboxEvent{
		ID: "takeover-ended:" + r.ID, ActorID: end.ActorID, Action: "session.takeover_ended",
		ResourceType: "session", ResourceID: r.SessionID, Success: true,
		Details: map[string]string{
			"protocol": r.Protocol, "takeover_request_id": r.ID, "reason_code": end.ReasonCode,
			"lease_id": r.LeaseID, "proxy_confirmed": strconv.FormatBool(end.ProxyConfirmed),
		},
	}
}

// AnsweredEvent is what the journal is owed about the requester's answer. A request is answered once,
// by a decision or by a banner shown, so its event has one identifier.
func (r TakeoverRequest) AnsweredEvent(action string, answer map[string]string) ShadowAuditOutboxEvent {
	details := map[string]string{"protocol": r.Protocol, "takeover_request_id": r.ID}
	maps.Copy(details, answer)
	return ShadowAuditOutboxEvent{
		ID: "takeover-answered:" + r.ID, ActorID: r.RequesterUserID, Action: action,
		ResourceType: "session", ResourceID: r.SessionID, Success: true, Details: details,
	}
}

func (r TakeoverRequest) Validate() error {
	if !takeoverIDPattern.MatchString(r.ID) || r.SessionID == "" || r.AdminUserID == "" ||
		r.RequesterUserID == "" || r.AdminUserID == r.RequesterUserID || r.AccountID == "" {
		return fmt.Errorf("%w: identity or session binding", ErrInvalidTakeoverRequest)
	}
	if r.Protocol != TakeoverProtocolRDP && r.Protocol != TakeoverProtocolVNC {
		return fmt.Errorf("%w: protocol must be RDP or VNC", ErrInvalidTakeoverRequest)
	}
	if r.Mode != TakeoverModeShared && r.Mode != TakeoverModeExclusive {
		return fmt.Errorf("%w: unknown takeover mode", ErrInvalidTakeoverRequest)
	}
	if r.ConsentMode != TakeoverConsentExplicit && r.ConsentMode != TakeoverConsentNotificationOnly {
		return fmt.Errorf("%w: unknown consent mode", ErrInvalidTakeoverRequest)
	}
	switch r.Status {
	case TakeoverPendingConsent, TakeoverApproved, TakeoverRejected, TakeoverNotificationRequired,
		TakeoverActive, TakeoverEnded, TakeoverExpired, TakeoverRevoked:
	default:
		return fmt.Errorf("%w: unknown status", ErrInvalidTakeoverRequest)
	}
	if r.Status == TakeoverPendingConsent && r.ConsentMode != TakeoverConsentExplicit {
		return fmt.Errorf("%w: pending consent requires explicit mode", ErrInvalidTakeoverRequest)
	}
	if r.Status == TakeoverNotificationRequired && r.ConsentMode != TakeoverConsentNotificationOnly {
		return fmt.Errorf("%w: notification state requires notification-only mode", ErrInvalidTakeoverRequest)
	}
	if r.Status == TakeoverRejected && r.ConsentMode != TakeoverConsentExplicit {
		return fmt.Errorf("%w: rejected explicit request required", ErrInvalidTakeoverRequest)
	}
	if !utf8.ValidString(r.Justification) || len(r.Justification) < 10 || len(r.Justification) > 1024 ||
		containsTakeoverControl(r.Justification) {
		return fmt.Errorf("%w: justification must be 10 to 1024 UTF-8 bytes without control characters", ErrInvalidTakeoverRequest)
	}
	if !takeoverTicketPattern.MatchString(r.TicketReference) {
		return fmt.Errorf("%w: invalid ticket reference", ErrInvalidTakeoverRequest)
	}
	if r.DurationMinutes < 1 || r.DurationMinutes > TakeoverMaximumMinutes {
		return fmt.Errorf("%w: duration must be between 1 and 15 minutes", ErrInvalidTakeoverRequest)
	}
	if r.RequestedAt.IsZero() || r.ExpiresAt.IsZero() || !r.ExpiresAt.After(r.RequestedAt) || r.Revision == 0 {
		return fmt.Errorf("%w: timestamps and revision", ErrInvalidTakeoverRequest)
	}
	if r.DecidedAt != nil && r.DecidedAt.Before(r.RequestedAt) {
		return fmt.Errorf("%w: decision predates request", ErrInvalidTakeoverRequest)
	}
	if r.EndedAt != nil && r.EndedAt.Before(r.RequestedAt) {
		return fmt.Errorf("%w: end predates request", ErrInvalidTakeoverRequest)
	}
	if r.ConsumedSeconds < 0 || r.ConsumedSeconds > TakeoverMaximumSeconds ||
		r.OverrunSeconds < 0 || r.OverrunSeconds > TakeoverMaximumSeconds {
		return fmt.Errorf("%w: invalid consumed or overrun duration", ErrInvalidTakeoverRequest)
	}
	if r.LeaseID != "" && !takeoverLeaseIDPattern.MatchString(r.LeaseID) {
		return fmt.Errorf("%w: invalid Proxy lease id", ErrInvalidTakeoverRequest)
	}
	if r.EndReasonCode != "" && !takeoverReasonPattern.MatchString(r.EndReasonCode) {
		return fmt.Errorf("%w: invalid end reason code", ErrInvalidTakeoverRequest)
	}
	if r.EndedAt != nil && r.EndReasonCode == "" {
		return fmt.Errorf("%w: ended request has no reason code", ErrInvalidTakeoverRequest)
	}
	if (r.Status == TakeoverApproved || r.Status == TakeoverRejected || r.Status == TakeoverActive) && r.DecidedAt == nil {
		return fmt.Errorf("%w: decided request has no decision timestamp", ErrInvalidTakeoverRequest)
	}
	if r.TakeoverExpiresAt != nil && (!r.TakeoverExpiresAt.After(r.RequestedAt) || r.TakeoverExpiresAt.After(r.ExpiresAt)) {
		return fmt.Errorf("%w: takeover deadline is outside the target session", ErrInvalidTakeoverRequest)
	}
	if r.Status == TakeoverActive && r.TakeoverExpiresAt == nil {
		return fmt.Errorf("%w: active takeover has no server deadline", ErrInvalidTakeoverRequest)
	}
	if (r.Status == TakeoverEnded || r.Status == TakeoverExpired || r.Status == TakeoverRevoked) && r.EndedAt == nil {
		return fmt.Errorf("%w: terminal request has no end timestamp", ErrInvalidTakeoverRequest)
	}
	if r.Status != TakeoverEnded && r.Status != TakeoverExpired && r.Status != TakeoverRevoked && r.EndedAt != nil {
		return fmt.Errorf("%w: non-terminal request has an end timestamp", ErrInvalidTakeoverRequest)
	}
	return nil
}

func containsTakeoverControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func (r *TakeoverRequest) Decide(requesterID, decision string, at time.Time) error {
	if requesterID != r.RequesterUserID {
		return ErrForbidden
	}
	if r.Status != TakeoverPendingConsent || at.IsZero() || at.Before(r.RequestedAt) {
		return ErrTakeoverConflict
	}
	switch decision {
	case TakeoverDecisionApprove:
		r.Status = TakeoverApproved
	case TakeoverDecisionReject:
		r.Status = TakeoverRejected
	default:
		return fmt.Errorf("%w: unknown decision", ErrInvalidTakeoverRequest)
	}
	t := at.UTC()
	r.DecidedAt = &t
	r.Revision++
	return nil
}

func (r *TakeoverRequest) NotificationDelivered(at time.Time) error {
	if r.Status != TakeoverNotificationRequired || r.ConsentMode != TakeoverConsentNotificationOnly ||
		at.IsZero() || at.Before(r.RequestedAt) {
		return ErrTakeoverConflict
	}
	t := at.UTC()
	r.Status, r.DecidedAt = TakeoverApproved, &t
	r.Revision++
	return nil
}

func (r *TakeoverRequest) Start(at, sessionExpiresAt time.Time, reservedSeconds int, leaseID string, deadline time.Time) error {
	if r.Status != TakeoverApproved || at.IsZero() || at.Before(r.RequestedAt) || !at.Before(r.ExpiresAt) ||
		sessionExpiresAt.IsZero() || reservedSeconds < 1 || reservedSeconds > TakeoverMaximumSeconds ||
		!takeoverLeaseIDPattern.MatchString(leaseID) || deadline.IsZero() {
		return ErrTakeoverConflict
	}
	maximumDeadline := at.Add(time.Duration(reservedSeconds) * time.Second)
	if deadline.After(maximumDeadline) || deadline.After(sessionExpiresAt) || deadline.After(r.ExpiresAt) || !deadline.After(at) {
		return ErrTakeoverConflict
	}
	t := deadline.UTC()
	r.Status, r.TakeoverExpiresAt, r.LeaseID = TakeoverActive, &t, leaseID
	r.Revision++
	return nil
}

func (r *TakeoverRequest) End(status, reasonCode string, result TakeoverEndResult, at time.Time) error {
	if r.Status != TakeoverActive && r.Status != TakeoverApproved &&
		r.Status != TakeoverNotificationRequired && r.Status != TakeoverPendingConsent {
		return ErrTakeoverConflict
	}
	if status != TakeoverEnded && status != TakeoverExpired && status != TakeoverRevoked {
		return fmt.Errorf("%w: invalid terminal status", ErrInvalidTakeoverRequest)
	}
	if !takeoverReasonPattern.MatchString(reasonCode) || at.IsZero() || at.Before(r.RequestedAt) ||
		result.ConsumedSeconds < 0 || result.ConsumedSeconds > TakeoverMaximumSeconds ||
		result.OverrunSeconds < 0 || result.OverrunSeconds > TakeoverMaximumSeconds {
		return fmt.Errorf("%w: terminal reason or duration", ErrInvalidTakeoverRequest)
	}
	t := at.UTC()
	r.Status, r.EndedAt, r.EndReasonCode = status, &t, reasonCode
	r.ConsumedSeconds, r.OverrunSeconds = result.ConsumedSeconds, result.OverrunSeconds
	r.Revision++
	return nil
}

func TakeoverStatusTerminal(status string) bool {
	switch status {
	case TakeoverRejected, TakeoverEnded, TakeoverExpired, TakeoverRevoked:
		return true
	default:
		return false
	}
}

func TakeoverStateDigest(request TakeoverRequest) [sha256.Size]byte {
	b := []byte("openbastion/session-takeover-state/v1\x00")
	str := func(v string) {
		b = binary.BigEndian.AppendUint32(b, uint32(len(v)))
		b = append(b, v...)
	}
	i64 := func(v int64) { b = binary.BigEndian.AppendUint64(b, uint64(v)) }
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
	str(request.AdminUserID)
	str(request.RequesterUserID)
	str(request.AccountID)
	str(request.Protocol)
	str(request.Mode)
	str(request.Status)
	str(request.ConsentMode)
	str(request.Justification)
	str(request.TicketReference)
	i64(int64(request.DurationMinutes))
	i64(int64(request.ConsumedSeconds))
	i64(int64(request.OverrunSeconds))
	str(request.EndReasonCode)
	str(request.LeaseID)
	stamp(request.RequestedAt)
	stamp(request.ExpiresAt)
	optionalStamp(request.TakeoverExpiresAt)
	optionalStamp(request.DecidedAt)
	optionalStamp(request.EndedAt)
	i64(int64(request.Revision))
	return sha256.Sum256(b)
}
