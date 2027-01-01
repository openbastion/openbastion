// Package domain holds the Command Recorder's model: what a recorded
// command is, and what storing and reading recordings requires of a
// repository. It depends on nothing else in the service.
package domain

import (
	"context"
	"errors"
	"time"
)

var (
	// ErrInvalidEntry is returned for a batch the recorder refuses as a
	// whole: an entry with no session, no command or no timestamp.
	ErrInvalidEntry = errors.New("invalid command entry")

	// ErrNotASessionID is returned for a read of an id that cannot be a session's: empty,
	// longer than a stored session id may be, or not UTF-8 (ADR-0024). The answer is the
	// same for everyone, before anything is asked or written.
	ErrNotASessionID = errors.New("not a session id")

	// ErrForbidden is returned when the caller may not read a recording: no
	// authenticated user was named, or RBAC denied it.
	ErrForbidden = errors.New("access denied")

	// ErrUnavailable is returned when a read could not be decided or recorded
	// because a dependency did not answer — the Authorization Service, or the
	// Audit Service that must hold the read before it is served (ADR-0022). It
	// is not a refusal: the same read, once the dependency is back, is served.
	ErrUnavailable = errors.New("unavailable")
	// ErrRequestReused: the request id already names another content of the session (ADR-0245).
	ErrRequestReused = errors.New("this request id was already used for other entries")
	// ErrNoSuchLines: the recording does not reach the lines asked for.
	ErrNoSuchLines = errors.New("no such lines in this recording")
	ErrIntegrity   = errors.New("recording integrity verification failed")
)

// CommandEntry is one command an operator submitted in a session — the
// record behind proto/recording/v1/recording.proto's CommandEntry and the
// session_command_entries table (docs/architecture/data-architecture.md §3).
type CommandEntry struct {
	// ID is assigned by the store, in insertion order. It breaks ties
	// between entries with the same timestamp, so a replay keeps the order
	// the commands were recorded in.
	ID        int64
	SessionID string
	Timestamp time.Time
	Command   string
	// Kind is KindCommand, or what an entry of a database session is (ADR-0237); Statement is then the
	// number of the statement in its session, and Outcome how it ended, for a KindOutcome.
	Kind      string
	Statement int64
	Outcome   *Outcome
}

// CommandRepository is append-only by design: a recording is evidence, and
// nothing in this service — no method here, no endpoint above it — updates
// or deletes an entry. Retention, when it comes, is a decision about whole
// recordings, made outside the request path.
type CommandRepository interface {
	// AppendBatch stores every entry, or none: a failure part-way must not
	// leave half a batch recorded.
	AppendBatch(ctx context.Context, entries []CommandEntry) error

	// ListBySession returns one page of a session's entries ordered by
	// (Timestamp, ID), and the total number of entries the session has.
	// A session with no entries is an empty page, not an error.
	ListBySession(ctx context.Context, sessionID string, page, pageSize int) ([]CommandEntry, int, error)

	// RecordingsStartedBetween names the sessions whose recording started in [from, to), the
	// most recent first, at most limit (ADR-0080). Nothing is decrypted.
	RecordingsStartedBetween(ctx context.Context, from, to time.Time, limit int) ([]SearchCandidate, error)

	// EachCommand decrypts a session's entries in order, (Timestamp, ID), and hands each to fn
	// until fn returns false. The plaintext is not kept (ADR-0080).
	EachCommand(ctx context.Context, sessionID string, fn func(CommandEntry) bool) error
}

// SearchCandidate is a session a search may look into: its id and when its recording started.
type SearchCandidate struct {
	SessionID string
	StartedAt time.Time
}

// ReadinessChecker is implemented by a repository that can tell whether it
// could take a write right now. It is separate from CommandRepository because
// not every store has anything to check (the in-memory one never fails), and
// because it answers a different question from liveness: a recorder whose
// process is up but whose database is unreachable, or read-only after a
// failover, must report NOT ready — the proxies' record-or-refuse policy
// (ADR-0008) refuses sessions on exactly that signal.
type ReadinessChecker interface {
	Ready(ctx context.Context) error
}

// IntegrityCheckpoint is the durable proof the Audit Service must acknowledge before a
// recording batch is acknowledged to its caller. HeadMAC is the HMAC of the final entry.
type IntegrityCheckpoint struct {
	OperationID  string
	SessionID    string
	LastSequence int64
	HeadMAC      []byte
}

// CheckpointRepository atomically persists recording entries and their external-checkpoint
// outbox rows, then exposes retryable work until the Audit Service confirms it.
type CheckpointRepository interface {
	// AppendBatchWithCheckpoints writes a batch once: for a requestID a session already holds, it
	// writes nothing and returns the checkpoint of the first time, or ErrRequestReused if the entries
	// are not the same (ADR-0245). An empty requestID is never recognised.
	AppendBatchWithCheckpoints(ctx context.Context, requestID string, entries []CommandEntry) ([]IntegrityCheckpoint, error)
	PendingCheckpoints(ctx context.Context, limit int) ([]IntegrityCheckpoint, error)
	MarkCheckpointDelivered(ctx context.Context, operationID, auditEventID string) error
	RetryCheckpoint(ctx context.Context, operationID string, cause error) error
}

// IntegrityAwareRepository returns the verified local head alongside a page so the application
// can compare the exact snapshot with the external Audit Service checkpoint before replay.
type IntegrityAwareRepository interface {
	ListBySessionWithIntegrity(ctx context.Context, sessionID string, page, pageSize int) ([]CommandEntry, int, IntegrityCheckpoint, error)
	EachCommandWithIntegrity(ctx context.Context, sessionID string, fn func(CommandEntry) bool) (IntegrityCheckpoint, error)
}
