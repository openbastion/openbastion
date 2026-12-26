package domain

import (
	"context"
	"errors"
	"fmt"
	"time"
)

var (
	ErrInvalidSegment = errors.New("invalid video segment")
	ErrAlreadyExists  = errors.New("video recording already exists")
	ErrConflict       = errors.New("video recording sequence conflict")
	ErrNotFound       = errors.New("video segment not found")
	ErrForbidden      = errors.New("video recording access denied")
	ErrUnavailable    = errors.New("video recording dependency unavailable")
	ErrIntegrity      = errors.New("video recording integrity check failed")
	ErrEventConflict  = errors.New("video recording event idempotency conflict")
)

type VideoFrame struct {
	Timestamp time.Time `json:"timestamp"`
	Data      []byte    `json:"data"`
	Codec     string    `json:"codec"`
}

type VideoSegment struct {
	SessionID               string       `json:"session_id"`
	FirstSequence           int64        `json:"first_sequence"`
	LastSequence            int64        `json:"last_sequence"`
	Frames                  []VideoFrame `json:"frames"`
	Terminal                bool         `json:"terminal"`
	TerminalThroughSequence int64        `json:"terminal_through_sequence"`
}

type VideoRecordingEvent struct {
	EventID    string    `json:"event_id"`
	SessionID  string    `json:"session_id"`
	EventType  string    `json:"event_type"`
	Protocol   string    `json:"protocol"`
	Source     string    `json:"source"`
	AccountID  string    `json:"account_id"`
	OccurredAt time.Time `json:"occurred_at"`
	// An operator's password (source operator, ADR-0133 §4): its size and its salted fingerprint,
	// hex SHA-256(salt || text), never the text. Zero and empty for a Vault secret.
	PasteBytes  int    `json:"paste_bytes,omitempty"`
	PasteSalt   string `json:"paste_salt,omitempty"`
	PasteSHA256 string `json:"paste_sha256,omitempty"`
	// ADR-0206: per-input attribution. Only hashes and identity metadata are retained, never key text.
	ActorUserID       string `json:"actor_user_id,omitempty"`
	ActorKind         string `json:"actor_kind,omitempty"`
	TakeoverRequestID string `json:"takeover_request_id,omitempty"`
	InputSequence     uint64 `json:"input_sequence,omitempty"`
	InputKind         string `json:"input_kind,omitempty"`
	InputSHA256       string `json:"input_sha256,omitempty"`
	TakeoverMode      string `json:"takeover_mode,omitempty"`
}

// SameEvidence compares immutable metadata carried by an idempotent event ID.
func (e VideoRecordingEvent) SameEvidence(other VideoRecordingEvent) bool {
	return e.PasteBytes == other.PasteBytes && e.PasteSalt == other.PasteSalt && e.PasteSHA256 == other.PasteSHA256 &&
		e.ActorUserID == other.ActorUserID && e.ActorKind == other.ActorKind && e.TakeoverRequestID == other.TakeoverRequestID &&
		e.InputSequence == other.InputSequence && e.InputKind == other.InputKind && e.InputSHA256 == other.InputSHA256 && e.TakeoverMode == other.TakeoverMode
}

// SamePaste is retained for existing call sites and tests.
func (e VideoRecordingEvent) SamePaste(other VideoRecordingEvent) bool { return e.SameEvidence(other) }

// VideoInputRun is consecutive inputs of one author, in one takeover and one mode (ADR-0206).
type VideoInputRun struct {
	ActorUserID       string
	ActorKind         string
	TakeoverRequestID string
	TakeoverMode      string
	FirstSequence     uint64
	LastSequence      uint64
	StartedAt         time.Time
	EndedAt           time.Time
	Inputs            uint64
	Keys              uint64
	Pointers          uint64
}

type EventCursor struct {
	OccurredAt time.Time
	EventID    string
}

type SegmentMetadata struct {
	SessionID     string
	FirstSequence int64
	LastSequence  int64
	ObjectKey     string
	VersionID     string
	SHA256        []byte
}

// SegmentWriteIntent is the durable, content-free reservation for one encrypted S3 object.
type SegmentWriteIntent struct {
	IntentID         string
	SessionID        string
	FirstSequence    int64
	LastSequence     int64
	ObjectKey        string
	CiphertextSHA256 []byte
	Status           string
	Attempts         int
	NextAttemptAt    time.Time
	CreatedAt        time.Time
	LeaseOwner       string
	LeaseUntil       time.Time
}

// SegmentWriteIntentRepository persists intent-before-object writes and their atomic finalization.
type SegmentIntentAuditEvent struct {
	EventID       string
	IntentID      string
	EventType     string
	SessionID     string
	FirstSequence int64
	LastSequence  int64
	SHA256        []byte
	Attempts      int
	LeaseOwner    string
}

type SegmentIntentAuditOutbox interface {
	ClaimSegmentIntentAuditEvents(ctx context.Context, owner string, limit int, lease time.Duration) ([]SegmentIntentAuditEvent, error)
	MarkSegmentIntentAuditEventDelivered(ctx context.Context, eventID, owner string) error
	RetrySegmentIntentAuditEvent(ctx context.Context, eventID, owner string, cause error, delay time.Duration) error
}

type SegmentWriteIntentRepository interface {
	CreateSegmentWriteIntent(ctx context.Context, intent SegmentWriteIntent) error
	CompleteSegmentWriteIntent(ctx context.Context, intentID, leaseOwner string, segment SegmentMetadata) error
	ClaimPendingSegmentWriteIntents(ctx context.Context, owner string, limit int, lease, minimumAge time.Duration) ([]SegmentWriteIntent, error)
	RetrySegmentWriteIntent(ctx context.Context, intentID, owner string, cause error, delay time.Duration) error
	AbandonSegmentWriteIntent(ctx context.Context, intentID, owner string) error
	FailSegmentWriteIntentIntegrity(ctx context.Context, intentID, owner, reason string) error
}

type StoredSegment struct {
	SegmentMetadata
	KeyID      string
	WrappedDEK []byte
	Complete   bool
}

type Repository interface {
	BeginRecording(ctx context.Context, sessionID, keyID string, wrappedDEK []byte) error
	AppendSegment(ctx context.Context, segment SegmentMetadata) error
	CompleteRecording(ctx context.Context, sessionID string, throughSequence int64) error
	GetSegment(ctx context.Context, sessionID string, firstSequence int64) (StoredSegment, error)
	// GetSegmentsFrom returns, in order, at most limit segments of the session whose first
	// sequence is firstSequence or later (ADR-0093): the caller keeps the run without a gap.
	GetSegmentsFrom(ctx context.Context, sessionID string, firstSequence int64, limit int) ([]StoredSegment, error)
	RecordVideoEvent(ctx context.Context, event VideoRecordingEvent) (VideoRecordingEvent, error)
	GetVideoEvents(ctx context.Context, sessionID string, after EventCursor, limit int) ([]VideoRecordingEvent, error)
	// GetVideoMarkers is GetVideoEvents without the keyboard and pointer inputs.
	GetVideoMarkers(ctx context.Context, sessionID string, after EventCursor, limit int) ([]VideoRecordingEvent, error)
	// ScanVideoInputs visits a session's inputs after a sequence number, in that order, limit at
	// most, until visit says to stop.
	ScanVideoInputs(ctx context.Context, sessionID string, after uint64, limit int, visit func(VideoRecordingEvent) bool) error
	Ready(ctx context.Context) error
}

type ObjectStore interface {
	Put(ctx context.Context, key string, ciphertext []byte) (versionID string, err error)
	Get(ctx context.Context, key, versionID string) ([]byte, error)
	Ready(ctx context.Context) error
}

// ObjectVersion is one immutable S3 version returned by a version-aware inventory.
type ObjectVersion struct {
	Key            string
	VersionID      string
	LastModified   time.Time
	Size           int64
	IsDeleteMarker bool
}

// ObjectVersionInventory lists every version, including delete markers, without mutation.
type ObjectVersionInventory interface {
	ListVersions(ctx context.Context, limit int) ([]ObjectVersion, error)
}

// ObjectVersionKeyInventory lists versions of one exact object key, including delete markers.
type ObjectVersionKeyInventory interface {
	ListVersionsForKey(ctx context.Context, key string, limit int) ([]ObjectVersion, error)
}

// ObjectVersionReference is the exact key/version pair persisted by PostgreSQL.
type ObjectVersionReference struct {
	Key       string
	VersionID string
}

// ObjectVersionReferences resolves exact versions and legacy key-only references in one query.
type ObjectVersionReferences interface {
	FindReferencedObjectVersions(ctx context.Context, keys []string) (map[ObjectVersionReference]struct{}, error)
}

// DEKAssociatedData returns the canonical AAD used when wrapping a recording data key.
// Keep this in the domain package so recording and restore verification cannot drift.
func DEKAssociatedData(keyID, sessionID string) []byte {
	return []byte(fmt.Sprintf("openbastion/video-dek/v1|%d:%s|%d:%s", len(keyID), keyID, len(sessionID), sessionID))
}

type KeyWrapper interface {
	KeyID() string
	Wrap(ctx context.Context, dek, aad []byte) ([]byte, error)
	Unwrap(ctx context.Context, wrapped, aad []byte) ([]byte, error)
	Ready(ctx context.Context) error
}

type AuthorizationClient interface {
	CheckAccess(ctx context.Context, actorRoles []string, resource, action string) (bool, string, error)
}

type AuditEmitter interface {
	// details are the event's bounded details (ADR-0068), nil for none: the range a read served.
	EmitEvent(ctx context.Context, actorID, action, resourceType, resourceID string, success bool, details map[string]string) error
}

// ManifestCheckpoint is the cryptographic head of the ordered video-segment manifest.
type ManifestCheckpoint struct {
	OperationID  string
	SessionID    string
	LastSequence int64
	HeadDigest   []byte
}

// ManifestCheckpointRepository exposes the durable video checkpoint outbox.
type ManifestCheckpointRepository interface {
	PendingManifestCheckpoints(ctx context.Context, limit int) ([]ManifestCheckpoint, error)
	PendingManifestCheckpointsForSession(ctx context.Context, sessionID string, limit int) ([]ManifestCheckpoint, error)
	MarkManifestCheckpointDelivered(ctx context.Context, operationID, auditEventID string) error
	RetryManifestCheckpoint(ctx context.Context, operationID string, cause error) error
}

// ManifestAwareRepository returns a page and the exact verified manifest head used for it.
type ManifestAwareRepository interface {
	GetSegmentsFromWithManifest(ctx context.Context, sessionID string, firstSequence int64, limit int) ([]StoredSegment, ManifestCheckpoint, error)
}
