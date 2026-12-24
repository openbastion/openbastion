package application

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/domain"
)

const (
	VideoEventSecretInjectionStarted = "secret_injection_started"
	VideoEventSourceVault            = "vault"
	// An operator's password typed by the proxy (ADR-0133): its size and salted fingerprint only.
	VideoEventSecretPasteStarted = "secret_paste_started"
	VideoEventSourceOperator     = "operator"
	maxVideoEventPasteBytes      = 512 // 128 characters of at most four bytes
	DefaultVideoEventPageSize    = 50
	MaxVideoEventPageSize        = 100
	maxVideoEventCursorBytes     = 1024
)

type VideoEventPage struct {
	Events     []domain.VideoRecordingEvent
	NextCursor string
}

type videoEventCursor struct {
	SessionID  string    `json:"s"`
	OccurredAt time.Time `json:"t"`
	EventID    string    `json:"i"`
}

// RecordVideoEvent durably writes a metadata-only event. The repository assigns the timestamp.
func (s *RecorderService) RecordVideoEvent(ctx context.Context, event domain.VideoRecordingEvent) (domain.VideoRecordingEvent, error) {
	if !ValidVideoEvent(event) {
		return domain.VideoRecordingEvent{}, domain.ErrInvalidSegment
	}
	depCtx, cancel := dependencyContext(ctx)
	defer cancel()
	return s.repo.RecordVideoEvent(depCtx, event)
}

// ReadVideoEvents authorizes and audits every page before reading it, including an empty page.
func (s *RecorderService) ReadVideoEvents(ctx context.Context, actorID string, roles []string, sessionID, cursor string, limit int) (VideoEventPage, error) {
	return s.readVideoEvents(ctx, actorID, roles, sessionID, cursor, limit, "video_events", s.repo.GetVideoEvents)
}

// ReadVideoMarkers is ReadVideoEvents without the keyboard and pointer inputs, which bury a
// session's few markers.
func (s *RecorderService) ReadVideoMarkers(ctx context.Context, actorID string, roles []string, sessionID, cursor string, limit int) (VideoEventPage, error) {
	return s.readVideoEvents(ctx, actorID, roles, sessionID, cursor, limit, "video_markers", s.repo.GetVideoMarkers)
}

func (s *RecorderService) readVideoEvents(ctx context.Context, actorID string, roles []string, sessionID, cursor string, limit int, kind string,
	read func(context.Context, string, domain.EventCursor, int) ([]domain.VideoRecordingEvent, error)) (VideoEventPage, error) {
	if limit == 0 {
		limit = DefaultVideoEventPageSize
	}
	after, err := decodeVideoEventCursor(sessionID, cursor)
	if err := s.authorizeTimelineRead(ctx, actorID, roles, sessionID, kind, limit, err == nil); err != nil {
		return VideoEventPage{}, err
	}
	depCtx, cancel := dependencyContext(ctx)
	defer cancel()
	events, err := read(depCtx, sessionID, after, limit+1)
	if err != nil {
		return VideoEventPage{}, err
	}
	page := VideoEventPage{Events: events}
	if len(events) > limit {
		page.Events = events[:limit]
		last := page.Events[len(page.Events)-1]
		page.NextCursor = encodeVideoEventCursor(sessionID, last)
	}
	return page, nil
}

// authorizeTimelineRead is what every page of a recording's metadata passes before it is read: a
// well-formed request, the right to read this recording, and its audit event acknowledged.
func (s *RecorderService) authorizeTimelineRead(ctx context.Context, actorID string, roles []string, sessionID, kind string, limit int, cursorValid bool) error {
	if !usableSessionID(sessionID) || !usableSessionID(actorID) || len(roles) > maxActorRoles {
		return domain.ErrForbidden
	}
	for _, role := range roles {
		if !usableActorRole(role) {
			return domain.ErrForbidden
		}
	}
	if limit < 1 || limit > MaxVideoEventPageSize || !cursorValid {
		return domain.ErrInvalidSegment
	}

	depCtx, cancel := dependencyContext(ctx)
	allowed, _, err := s.authz.CheckAccess(depCtx, roles, RecordingResource+sessionID, ActionRead)
	cancel()
	if err != nil {
		return fmt.Errorf("%w: asking authorization: %v", domain.ErrUnavailable, err)
	}
	if !allowed {
		s.auditRefusedRead(ctx, actorID, sessionID)
		return domain.ErrForbidden
	}

	depCtx, cancel = dependencyContext(ctx)
	defer cancel()
	if err := s.audit.EmitEvent(depCtx, actorID, AuditActionRead, "session", sessionID, true, map[string]string{
		"recording_kind": kind, "page_limit": fmt.Sprint(limit),
	}); err != nil {
		return fmt.Errorf("%w: recording video event read: %v", domain.ErrUnavailable, err)
	}
	return nil
}

func encodeVideoEventCursor(sessionID string, event domain.VideoRecordingEvent) string {
	value, _ := json.Marshal(videoEventCursor{SessionID: sessionID, OccurredAt: event.OccurredAt.UTC(), EventID: event.EventID})
	return base64.RawURLEncoding.EncodeToString(value)
}

func decodeVideoEventCursor(sessionID, cursor string) (domain.EventCursor, error) {
	if cursor == "" {
		return domain.EventCursor{}, nil
	}
	if len(cursor) > maxVideoEventCursorBytes {
		return domain.EventCursor{}, domain.ErrInvalidSegment
	}
	for _, character := range cursor {
		if !((character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') ||
			(character >= '0' && character <= '9') || character == '_' || character == '-') {
			return domain.EventCursor{}, domain.ErrInvalidSegment
		}
	}
	data, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return domain.EventCursor{}, domain.ErrInvalidSegment
	}
	var value videoEventCursor
	if err := json.Unmarshal(data, &value); err != nil || value.SessionID != sessionID || value.OccurredAt.IsZero() || !usableOpaqueID(value.EventID, 128) {
		return domain.EventCursor{}, domain.ErrInvalidSegment
	}
	return domain.EventCursor{OccurredAt: value.OccurredAt.UTC(), EventID: value.EventID}, nil
}

func usableOpaqueID(value string, max int) bool {
	if value == "" || len(value) > max || !utf8.ValidString(value) {
		return false
	}
	for _, r := range value {
		if r < 0x21 || r > 0x7e {
			return false
		}
	}
	return true
}

// ValidVideoEvent is what a marker may be: a Vault secret's (its account reference, nothing else),
// or an operator's password's (its size, salt and salted fingerprint, never its text).
func ValidVideoEvent(event domain.VideoRecordingEvent) bool {
	if !usableSessionID(event.SessionID) || !usableOpaqueID(event.EventID, 128) ||
		!usableOpaqueID(event.AccountID, 256) || (event.Protocol != "vnc" && event.Protocol != "rdp") {
		return false
	}
	switch {
	case event.EventType == VideoEventSecretInjectionStarted && event.Source == VideoEventSourceVault:
		return event.PasteBytes == 0 && event.PasteSalt == "" && event.PasteSHA256 == "" && emptyInputEvidence(event)
	case event.EventType == VideoEventSecretPasteStarted && event.Source == VideoEventSourceOperator:
		return event.PasteBytes >= 1 && event.PasteBytes <= maxVideoEventPasteBytes &&
			lowerHex(event.PasteSalt, 32) && lowerHex(event.PasteSHA256, 64) && emptyInputEvidence(event)
	case event.EventType == "screen_input" && (event.Source == "requester" || event.Source == "administrator" || event.Source == "system"):
		if event.ActorUserID == "" || event.ActorKind != event.Source || event.InputSequence == 0 || event.InputSequence > uint64(^uint64(0)>>1) ||
			(event.InputKind != "key" && event.InputKind != "pointer" && event.InputKind != "release_all" && event.InputKind != "resize") || !lowerHex(event.InputSHA256, 64) ||
			event.PasteBytes != 0 || event.PasteSalt != "" || event.PasteSHA256 != "" {
			return false
		}
		if event.Source == "administrator" || event.Source == "system" {
			return event.TakeoverRequestID != "" && (event.TakeoverMode == "shared" || event.TakeoverMode == "exclusive")
		}
		if event.TakeoverRequestID == "" {
			return event.TakeoverMode == ""
		}
		return event.TakeoverMode == "shared" || event.TakeoverMode == "exclusive"
	}
	return false
}

func emptyInputEvidence(event domain.VideoRecordingEvent) bool {
	return event.ActorUserID == "" && event.ActorKind == "" && event.TakeoverRequestID == "" && event.InputSequence == 0 && event.InputKind == "" && event.InputSHA256 == "" && event.TakeoverMode == ""
}

func lowerHex(value string, length int) bool {
	if len(value) != length {
		return false
	}
	for _, c := range value {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}
