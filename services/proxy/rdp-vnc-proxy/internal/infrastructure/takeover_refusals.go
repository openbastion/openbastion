package infrastructure

import (
	"context"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/openbastion/openbastion/pkg/screenstream"
)

// Why an input was refused during a takeover (ADR-0206). The audit takes no other value: a reason
// is never made from what the client sent.
const (
	TakeoverRefusedNotBinary     = "not_binary"
	TakeoverRefusedTooLarge      = "message_too_large"
	TakeoverRefusedMalformed     = "malformed"
	TakeoverRefusedForbiddenType = "forbidden_type"
	TakeoverRefusedInactive      = "takeover_inactive"
	TakeoverRefusedQueueFull     = "queue_full"
	TakeoverRefusedExclusive     = "exclusive_mode"
	TakeoverRefusedInvalid       = "invalid_for_session"
	TakeoverRefusedOverBudget    = "input_budget_exceeded"
)

var takeoverRefusalReasons = map[string]bool{
	TakeoverRefusedNotBinary: true, TakeoverRefusedTooLarge: true, TakeoverRefusedMalformed: true,
	TakeoverRefusedForbiddenType: true, TakeoverRefusedInactive: true, TakeoverRefusedQueueFull: true,
	TakeoverRefusedExclusive: true, TakeoverRefusedInvalid: true, TakeoverRefusedOverBudget: true,
}

// TakeoverInputRefusal is what the audit says of an input that did not reach the target: who sent
// it, through which takeover, why it was refused. It holds nothing of the input itself, not even a
// fingerprint: a refused paste may be a password.
type TakeoverInputRefusal struct {
	SessionID, RequestID, Mode string
	Protocol                   screenstream.Protocol
	ActorKind, ActorUserID     string
	InputKind                  string
	Reason                     string
}

// takeoverInputError is ErrTakeoverInput with its reason.
type takeoverInputError struct{ reason string }

func (e *takeoverInputError) Error() string {
	return fmt.Sprintf("%v (%s)", ErrTakeoverInput, e.reason)
}
func (e *takeoverInputError) Unwrap() error { return ErrTakeoverInput }

// TakeoverRefusalReason is why PublishAdminInput refused an input, or "" when err is not a refusal:
// a channel that closed under the input refused nothing.
func TakeoverRefusalReason(err error) string {
	var refused *takeoverInputError
	if errors.As(err, &refused) {
		return refused.reason
	}
	return ""
}

// TakeoverInputKind names an input by its type byte alone, never by its content.
func TakeoverInputKind(data []byte) string {
	if len(data) < 2 {
		return "unknown"
	}
	switch screenstream.InputType(data[1]) {
	case screenstream.InputKey:
		return "key"
	case screenstream.InputPointer, screenstream.InputPointerRelative:
		return "pointer"
	case screenstream.InputReleaseAll:
		return "release_all"
	case screenstream.InputResize:
		return "resize"
	case screenstream.InputClipboard:
		return "clipboard"
	case screenstream.InputPaste:
		return "paste"
	}
	return "unknown"
}

var takeoverInputKinds = map[string]bool{"key": true, "pointer": true, "release_all": true, "resize": true, "clipboard": true, "paste": true, "unknown": true}

// AuditTakeoverInputRefused writes session.takeover_input_refused (ADR-0206).
func (c *AuditHTTPClient) AuditTakeoverInputRefused(ctx context.Context, refusal TakeoverInputRefusal) error {
	protocol := map[screenstream.Protocol]string{screenstream.ProtocolRDP: "rdp", screenstream.ProtocolVNC: "vnc"}[refusal.Protocol]
	if refusal.SessionID == "" || refusal.ActorUserID == "" || len(refusal.ActorUserID) > 256 || !utf8.ValidString(refusal.ActorUserID) ||
		refusal.RequestID == "" || len(refusal.RequestID) > 128 || protocol == "" ||
		(refusal.Mode != "shared" && refusal.Mode != "exclusive") ||
		(refusal.ActorKind != "requester" && refusal.ActorKind != "administrator") ||
		!takeoverInputKinds[refusal.InputKind] || !takeoverRefusalReasons[refusal.Reason] {
		return ErrTakeoverInput
	}
	return c.emit(ctx, auditEventRequest{ActorID: refusal.ActorUserID, Action: "session.takeover_input_refused", ResourceType: "session", ResourceID: refusal.SessionID,
		Success: false, Details: map[string]string{"protocol": protocol, "actor_kind": refusal.ActorKind, "takeover_request_id": refusal.RequestID,
			"takeover_mode": refusal.Mode, "input_kind": refusal.InputKind, "reason": refusal.Reason}})
}
