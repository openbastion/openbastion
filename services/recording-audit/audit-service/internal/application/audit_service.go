// Package application implements AuditIngestion.EmitEvent
// (proto/audit/v1/audit.proto, docs/api/grpc/README.md §7) with the hash-chaining scheme
// described in docs/architecture/data-architecture.md §4 and docs/security/audit-integrity.md:
// each event's hash covers its own fields plus the previous event's hash,
// so a retroactive edit anywhere in the chain is detectable.
package application

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
)

// Store is the persistence port: append-only, except that what has been verified and archived
// (ADR-0032) leaves from the start of the chain.
type Store interface {
	// Append writes e only if it was signed on the last event of the chain, whatever process wrote
	// it; otherwise nothing is written and the error is domain.ErrChainHeadMoved (ADR-0241 §15).
	// The same holds of every other method that appends.
	Append(ctx context.Context, e *domain.Event) error
	Last(ctx context.Context) (*domain.Event, error) // nil, nil if the chain is empty
	All(ctx context.Context) ([]*domain.Event, error)
	// DeleteThrough removes the events from the first one through lastID, in one transaction,
	// and only if they are exactly `expected` events — otherwise nothing (ADR-0032).
	DeleteThrough(ctx context.Context, lastID string, expected int) error
	// ChainReader reads the chain as it is now; Snapshot, as it was at one instant (ADR-0248).
	domain.ChainReader
	Snapshot(ctx context.Context, read func(domain.ChainReader) error) error
}

// DetectionAppender atomically appends a source event and its detection outbox reference.
// Stores that cannot provide this transaction must refuse alert-producing events.
type DetectionAppender interface {
	AppendWithDetection(ctx context.Context, e *domain.Event, catalogVersion string, maxPending int) error
}

const MaxPendingSessionAlertDetections = 4096

// AuditService computes the hash chain itself — a caller never supplies or
// even knows the previous hash, by design (docs/architecture/data-architecture.md §4).
type AuditService struct {
	mu    sync.Mutex // serializes chain extension; a production deployment
	store Store      // would use a DB-level append lock instead of this

	// keys sign every event written (v3) and verify what earlier keys signed (ADR-0027).
	// Never nil: a service built by hand has a key that lives as long as it does.
	keys *ChainKeys

	// anchors keeps the heads of the chain outside the database (ADR-0028); nil = none.
	anchors      AnchorSink
	anchorMu     sync.Mutex
	lastAnchored string
	now          func() time.Time

	// tip is the last event THIS process appended, with the hash it computed (guarded by mu):
	// what an anchor names, rather than what the store says at the time of the anchor.
	tip *domain.Event

	// watch lets a line be recorded without the whole chain being verified again (ADR-0248).
	watch *chainWatch

	// remote publishes signed heads of the chain off this host (ADR-0230); nil = none.
	remote *remotePoints

	// archive moves verified months out of the database (ADR-0032); nil = never.
	archive *archiving

	// export sends the chain to a SIEM (ADR-0227); nil = none.
	export *exporting

	// alerts pushes the alerts written to the chain (ADR-0045); nil = none.
	alerts        AlertNotifier
	alertsUnnamed bool

	// activityReports counts the privileged-activity reports being computed (ADR-0160).
	activityReports atomic.Int32
	// myActivities counts the reads of a user's own activity being computed (ADR-0163).
	myActivities atomic.Int32
	// journalReads counts the reads of the audit journal being computed (ADR-0212).
	journalReads atomic.Int32
}

func NewAuditService(store Store) *AuditService {
	return &AuditService{store: store, keys: RandomChainKeys(), now: time.Now, watch: newChainWatch()}
}

// WithChainKeys sets the keys of the chain (ADR-0027).
func (s *AuditService) WithChainKeys(k *ChainKeys) *AuditService {
	s.keys = k
	return s
}

// The bounds of what an event may hold (ADR-0025). They are wider than anything an emitter
// writes today — actions such as session.breakglass_requested, the resource type "session",
// identifiers the Broker makes or the Recorder bounds to 256 bytes — and narrow enough that
// the trail is not a place to store what one likes.
const (
	MaxNameBytes      = 64  // action, resource type
	MaxIDBytes        = 256 // actor, resource id
	MaxDetailsEntries = 16
)

// validate says why an event cannot be taken, naming the field and the rule — never the value,
// which is the caller's and may be anything.
func validate(actorID, action, resourceType, resourceID string) error {
	if err := checkName("action", action, true); err != nil {
		return err
	}
	if err := checkName("resource_type", resourceType, false); err != nil {
		return err
	}
	if err := checkID("resource_id", resourceID, true); err != nil {
		return err
	}
	// An empty actor is a system action (a proxy, the Scheduler): allowed.
	return checkID("actor_id", actorID, false)
}

func validateDetails(details map[string]string) error {
	if len(details) > MaxDetailsEntries {
		return fmt.Errorf("%w: details may contain at most %d entries", domain.ErrInvalidEvent, MaxDetailsEntries)
	}
	for key, value := range details {
		if err := checkName("detail_key", key, true); err != nil {
			return err
		}
		if err := checkID("detail_value", value, true); err != nil {
			return err
		}
	}
	return nil
}

// checkName: 1 to 64 bytes of a-z, 0-9 and _, with dots too when dotted is set.
func checkName(field, v string, dotted bool) error {
	if v == "" || len(v) > MaxNameBytes {
		return fmt.Errorf("%w: %s must be 1 to %d bytes", domain.ErrInvalidEvent, field, MaxNameBytes)
	}
	for _, c := range v {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || dotted && c == '.') {
			return fmt.Errorf("%w: %s may hold only a-z, 0-9, _%s", domain.ErrInvalidEvent, field, map[bool]string{true: " and .", false: ""}[dotted])
		}
	}
	return nil
}

// checkEmitter: a service name as pkg/mtls knows them — 0 to 64 bytes of a-z, 0-9 and -.
// It comes from a verified certificate, not from the request; it is bounded all the same.
func checkEmitter(v string) error {
	if len(v) > MaxNameBytes {
		return fmt.Errorf("%w: emitter must be 0 to %d bytes", domain.ErrInvalidEvent, MaxNameBytes)
	}
	for _, c := range v {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return fmt.Errorf("%w: emitter may hold only a-z, 0-9 and -", domain.ErrInvalidEvent)
		}
	}
	return nil
}

// checkID: at most 256 bytes of UTF-8 without control characters (a newline in an identifier
// is a forged line in whatever log prints it).
func checkID(field, v string, required bool) error {
	if required && v == "" || len(v) > MaxIDBytes {
		return fmt.Errorf("%w: %s must be %s to %d bytes", domain.ErrInvalidEvent, field, map[bool]string{true: "1", false: "0"}[required], MaxIDBytes)
	}
	if !utf8.ValidString(v) {
		return fmt.Errorf("%w: %s must be UTF-8", domain.ErrInvalidEvent, field)
	}
	for _, c := range v {
		if unicode.IsControl(c) {
			return fmt.Errorf("%w: %s may not hold a control character", domain.ErrInvalidEvent, field)
		}
	}
	return nil
}

// EmitEvent appends one event to the chain with no emitter named (internal TLS disabled, or a
// caller in this process); see EmitEventAs.
// Ready reports whether the audit persistence layer can accept durable events.
func (s *AuditService) Ready(ctx context.Context) error {
	if checker, ok := s.store.(interface{ Ready(context.Context) error }); ok {
		return checker.Ready(ctx)
	}
	_, err := s.store.Last(ctx)
	return err
}

func (s *AuditService) EmitEvent(ctx context.Context, actorID, action, resourceType, resourceID string, success bool) (*domain.Event, error) {
	return s.EmitEventAs(ctx, "", actorID, action, resourceType, resourceID, success)
}

// EmitEventAs appends one event to the chain, written by `emitter` — the service its
// certificate names (ADR-0027). An event no emitter can mean is refused
// (domain.ErrInvalidEvent) before the chain is touched (ADR-0025). The event is signed with
// the current chain key (v3).
func (s *AuditService) EmitEventAs(ctx context.Context, emitter, actorID, action, resourceType, resourceID string, success bool) (*domain.Event, error) {
	return s.EmitEventAsWithDetails(ctx, emitter, actorID, action, resourceType, resourceID, nil, success)
}

// EmitEventAsWithDetails is EmitEventAs with bounded metadata covered by hash v4.
func (s *AuditService) EmitEventAsWithDetails(ctx context.Context, emitter, actorID, action, resourceType, resourceID string, details map[string]string, success bool) (*domain.Event, error) {
	return s.emit(ctx, "", emitter, actorID, action, resourceType, resourceID, details, success)
}

// emit writes one event; with a requestID, only if that request did not already (ADR-0247).
func (s *AuditService) emit(ctx context.Context, requestID, emitter, actorID, action, resourceType, resourceID string, details map[string]string, success bool) (*domain.Event, error) {
	if err := validate(actorID, action, resourceType, resourceID); err != nil {
		return nil, err
	}
	if err := validateDetails(details); err != nil {
		return nil, err
	}
	if err := checkEmitter(emitter); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	var earlier *domain.Event
	e, err := s.extendChain(ctx, emitter, actorID, action, resourceType, resourceID, details, success, func(e *domain.Event) (err error) {
		_, alert := MatchSessionAlert(e)
		if requestID != "" {
			var detection *domain.Detection
			if alert {
				detection = &domain.Detection{CatalogVersion: SessionAlertCatalogVersion, MaxPending: MaxPendingSessionAlertDetections}
			}
			earlier, err = s.appendOnce(ctx, e, requestID, detection)
			return err
		}
		if alert {
			appender, ok := s.store.(DetectionAppender)
			if !ok {
				return ErrSessionAlertDetectionUnavailable
			}
			return appender.AppendWithDetection(ctx, e, SessionAlertCatalogVersion, MaxPendingSessionAlertDetections)
		}
		return s.store.Append(ctx, e)
	})
	if err != nil {
		return nil, err
	}
	if earlier != nil {
		return earlier, nil
	}
	tip := *e
	s.tip = &tip
	// Only what is in the chain is pushed, and only once it is (ADR-0045).
	if s.alerts != nil && s.isAlert(e) {
		s.alerts.Notify(ctx, *e)
	}
	return e, nil
}

// VerifyChain re-derives every event's hash from its own fields and
// prev_hash, and confirms each event correctly links to the next. This is
// the runnable form of "toute altération rétroactive... devient
// détectable" (docs/architecture/data-architecture.md §4, docs/security/audit-integrity.md) — not just a design claim.
func (s *AuditService) VerifyChain(ctx context.Context) error {
	if r := s.remote; r != nil {
		// A chain is vouched for only against the remote points (ADR-0230): not read, no verdict.
		r.op.Lock()
		err := r.load(ctx)
		r.op.Unlock()
		if err != nil {
			return err
		}
	}
	_, err := s.verifiedRetained(ctx)
	return err
}

// verifiedRetainedChain is one read of the retained chain, verified as read: what a projection
// counts is exactly what was verified, not a second read that may hold events appended since.
type verifiedRetainedChain struct {
	events      []*domain.Event
	anchors     []domain.Anchor
	checkpoints []domain.Checkpoint
}

func (s *AuditService) verifiedRetained(ctx context.Context) (*verifiedRetainedChain, error) {
	var head *domain.RemotePoint
	var forked error
	if s.remote != nil {
		// Not read yet is not an error here: the checkpoint of a recording is an event written after
		// this verification, and storage that does not answer stops no event (ADR-0230 §5).
		if head, _, forked = s.remote.heads(); forked != nil {
			return nil, forked
		}
	}
	events, err := s.store.All(ctx)
	if err != nil {
		return nil, err
	}
	if s.remote != nil {
		if err := s.agreesWith(ctx, head, func(id string) ([]byte, error) {
			if at := indexOf(events, id); at >= 0 {
				return events[at].Hash, nil
			}
			return nil, nil
		}); err != nil {
			return nil, err
		}
	}
	var anchors []domain.Anchor
	var checkpoints []domain.Checkpoint
	if s.anchors != nil {
		if anchors, err = s.anchors.All(ctx); err != nil {
			return nil, fmt.Errorf("%w: %v", domain.ErrAnchorsUnavailable, err)
		}
		if checkpoints, err = s.anchors.Checkpoints(ctx); err != nil {
			return nil, fmt.Errorf("%w: %v", domain.ErrAnchorsUnavailable, err)
		}
	}
	start, err := s.startOfChain(events, checkpoints)
	if err != nil {
		return nil, err
	}
	if err := s.verifyEvents(events, start.LastHash, start.LastVersion); err != nil {
		return nil, err
	}
	position := make(map[string]int, len(events))
	for i, e := range events {
		position[e.ID] = i
	}
	if err := s.checkpointsAgree(checkpoints, func(id string) ([]byte, error) {
		if at, there := position[id]; there {
			return events[at].Hash, nil
		}
		return nil, nil
	}); err != nil {
		return nil, err
	}
	if err := s.verifyAnchors(anchors, start.AnchorsCovered, func(id string) (int, []byte, bool) {
		at, there := position[id]
		if !there {
			return 0, nil, false
		}
		return at, events[at].Hash, true
	}); err != nil {
		return nil, err
	}
	return &verifiedRetainedChain{events: events, anchors: anchors, checkpoints: checkpoints}, nil
}

// verifiedHistory is the whole history a projection may count: every archived event, read back
// and verified against its checkpoint and anchors (ADR-0032), then the retained chain, verified
// in the same read. Anything that cannot be verified is a refusal, never a shorter history
// (ADR-0112 §5 and §7).
func (s *AuditService) verifiedHistory(ctx context.Context) (all []*domain.Event, retained, archived int, err error) {
	chain, err := s.verifiedRetained(ctx)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("verify audit chain: %w", err)
	}
	var archivedEvents []*domain.Event
	if s.anchors != nil {
		archivedEvents, archived, err = s.readVerifiedArchives(ctx, chain.checkpoints, chain.anchors)
		if err != nil {
			return nil, 0, 0, err
		}
	} else if s.archive != nil {
		return nil, 0, 0, fmt.Errorf("archive reader is configured without an anchor/checkpoint source")
	}
	all = make([]*domain.Event, 0, len(archivedEvents)+len(chain.events))
	all = append(all, archivedEvents...)
	all = append(all, chain.events...)
	return all, len(chain.events), archived, nil
}

// verifyEvents checks event hashes, key ownership, version monotonicity and prev_hash linkage
// starting from a previously verified checkpoint.
func (s *AuditService) verifyEvents(events []*domain.Event, previousHash []byte, previousVersion int) error {
	walk := chainWalk{previous: previousHash, version: previousVersion}
	for _, e := range events {
		if err := s.verifyNext(&walk, e); err != nil {
			return err
		}
	}
	return nil
}

// chainWalk is how far a read of the chain has been verified: the zero value is before its first event.
type chainWalk struct {
	previous []byte
	version  int
	count    int
}

// verifyNext verifies the event that follows walk.
func (s *AuditService) verifyNext(walk *chainWalk, e *domain.Event) error {
	i := walk.count
	if e.HashVersion < domain.HashV1 || e.HashVersion > domain.HashV4 {
		return fmt.Errorf("event %d (%s): unknown hash version %d — tampered", i, e.ID, e.HashVersion)
	}
	if e.HashVersion < walk.version {
		return fmt.Errorf("event %d (%s): hash version %d after version %d — tampered", i, e.ID, e.HashVersion, walk.version)
	}
	var want []byte
	if e.HashVersion == domain.HashV3 || e.HashVersion == domain.HashV4 {
		key, held := s.keys.keys[e.KeyID]
		if !held {
			return fmt.Errorf("event %d (%s): signed with chain key %q, which this service does not hold — it cannot vouch for it", i, e.ID, e.KeyID)
		}
		if e.HashVersion == domain.HashV4 {
			if err := validateDetails(e.Details); err != nil {
				return fmt.Errorf("event %d (%s): details are invalid — tampered", i, e.ID)
			}
			want = computeHashV4(key, e)
		} else {
			if len(e.Details) != 0 {
				return fmt.Errorf("event %d (%s): details in a version 3 event — tampered", i, e.ID)
			}
			want = computeHashV3(key, e)
		}
	} else {
		if e.Emitter != "" || e.KeyID != "" || len(e.Details) != 0 {
			return fmt.Errorf("event %d (%s): an emitter or a key in a version %d event, which covers neither — tampered", i, e.ID, e.HashVersion)
		}
		want = computeHash(e)
	}
	if !hmac.Equal(want, e.Hash) || len(want) == 0 {
		return fmt.Errorf("event %d (%s): hash does not match its own fields — tampered", i, e.ID)
	}
	if !hmac.Equal(e.PrevHash, walk.previous) {
		return fmt.Errorf("event %d (%s): prev_hash does not match the preceding event — chain broken", i, e.ID)
	}
	walk.previous, walk.version = e.Hash, e.HashVersion
	walk.count++
	return nil
}

func cloneDetails(details map[string]string) map[string]string {
	if len(details) == 0 {
		return nil
	}
	cloned := make(map[string]string, len(details))
	for key, value := range details {
		cloned[key] = value
	}
	return cloned
}

// computeHash computes an event's hash in the unkeyed format its HashVersion names (v1, v2).
// Any other version — v3 included, which needs a key — has no hash here: nil.
func computeHash(e *domain.Event) []byte {
	switch e.HashVersion {
	case domain.HashV1:
		return computeHashV1(e)
	case domain.HashV2:
		return computeHashV2(e)
	default:
		return nil
	}
}

// hashV2Tag starts every v2 hash: a v2 hash can never be taken for a hash of another format
// or of another kind of record.
const hashV2Tag = "openbastion.audit.event.v2\x00"

// computeHashV2 (ADR-0026) frames each variable-length field by its length, so that moving
// bytes from a field to its neighbour changes the hash: what is hashed is a sequence of
// fields, not a string that several sequences could spell.
func computeHashV2(e *domain.Event) []byte {
	h := sha256.New()
	h.Write([]byte(hashV2Tag))
	var n [4]byte
	for _, field := range [][]byte{e.PrevHash, []byte(e.ID), []byte(e.ActorID), []byte(e.Action), []byte(e.ResourceType), []byte(e.ResourceID)} {
		binary.BigEndian.PutUint32(n[:], uint32(len(field)))
		h.Write(n[:])
		h.Write(field)
	}
	var successByte [1]byte
	if e.Success {
		successByte[0] = 1
	}
	h.Write(successByte[:])
	var tsBuf [8]byte
	binary.BigEndian.PutUint64(tsBuf[:], uint64(e.Timestamp.UnixNano()))
	h.Write(tsBuf[:])
	return h.Sum(nil)
}

// computeHashV1 is the format of the events written before ADR-0026: the fields concatenated
// as they are. It is kept only to verify them — moving bytes between two neighbouring fields
// of a v1 event is not detected, and nothing is written in this format any more.
func computeHashV1(e *domain.Event) []byte {
	h := sha256.New()
	h.Write(e.PrevHash)
	h.Write([]byte(e.ID))
	h.Write([]byte(e.ActorID))
	h.Write([]byte(e.Action))
	h.Write([]byte(e.ResourceType))
	h.Write([]byte(e.ResourceID))
	var successByte [1]byte
	if e.Success {
		successByte[0] = 1
	}
	h.Write(successByte[:])
	var tsBuf [8]byte
	binary.BigEndian.PutUint64(tsBuf[:], uint64(e.Timestamp.UnixNano()))
	h.Write(tsBuf[:])
	return h.Sum(nil)
}

var idCounter int64

// nextID is deliberately simple for this increment — swap for a UUID/ULID
// generator without touching the hashing logic above, which only needs
// e.ID to be stable and included in the hash input.
func nextID() string {
	return fmt.Sprintf("evt_%d_%d", time.Now().UTC().UnixNano(), atomic.AddInt64(&idCounter, 1))
}

// maxChainAttempts bounds how often an event is signed again. Each refusal means another process
// extended the chain meanwhile; with the two processes of an update, the chance to lose this many
// times in a row is negligible.
const maxChainAttempts = 50

// extendChain signs the next event and hands it to write, which appends it in one transaction
// under the store's lock. If another process moved the head since it was read, nothing was
// written: the event is signed again on the new head (ADR-0241 §15). The caller holds s.mu.
func (s *AuditService) extendChain(ctx context.Context, emitter, actorID, action, resourceType, resourceID string, details map[string]string, success bool, write func(*domain.Event) error) (*domain.Event, error) {
	for attempt := 1; ; attempt++ {
		e, err := s.nextEvent(ctx, emitter, actorID, action, resourceType, resourceID, details, success)
		if err != nil {
			return nil, err
		}
		if err = write(e); err == nil {
			return e, nil
		}
		if !errors.Is(err, domain.ErrChainHeadMoved) || attempt == maxChainAttempts {
			return nil, err
		}
	}
}

// nextEvent is the next event of the chain, signed, not yet appended. The caller holds s.mu.
func (s *AuditService) nextEvent(ctx context.Context, emitter, actorID, action, resourceType, resourceID string, details map[string]string, success bool) (*domain.Event, error) {
	last, err := s.store.Last(ctx)
	if err != nil {
		return nil, err
	}
	var prevHash []byte
	hashVersion := domain.HashV3
	if last != nil {
		prevHash = last.Hash
		if last.HashVersion >= domain.HashV4 || len(details) > 0 {
			hashVersion = domain.HashV4
		}
	} else if len(details) > 0 {
		hashVersion = domain.HashV4
	}

	e := &domain.Event{
		// Truncated to microsecond precision — not time.Now().UTC()'s
		// full nanosecond resolution — because computeHash below hashes
		// Timestamp byte-for-byte (via UnixNano), and PostgreSQL's
		// TIMESTAMPTZ column (001_init.sql) only HAS microsecond
		// precision: a value stored and reloaded loses its last three
		// nanosecond digits, silently. A hash computed on the
		// full-precision value and later recomputed from the
		// Postgres-truncated one would never match again — VerifyChain
		// would report every single event as tampered, forever, the
		// moment it round-tripped through a real database. This was a
		// real, latent bug until TestPostgresFlow_EventChainSurvivesAuditServiceProcessRestart
		// actually called verify-chain against a real Postgres-backed
		// chain — see NOTES_SANDBOX.md. Truncating here, before the hash
		// is ever computed, makes the hashed value identical to what any
		// storage engine (PostgresStore included) actually persists and
		// returns, InMemoryStore's untruncated precision notwithstanding
		// (it never had a precision mismatch to begin with, so this is a
		// no-op for it).
		ID: nextID(), Timestamp: s.now().UTC().Truncate(time.Microsecond), ActorID: actorID,
		Action: action, ResourceType: resourceType, ResourceID: resourceID,
		Details: cloneDetails(details), Success: success, PrevHash: prevHash, HashVersion: hashVersion,
		Emitter: emitter, KeyID: s.keys.current,
	}
	if e.HashVersion == domain.HashV4 {
		e.Hash = computeHashV4(s.keys.keys[s.keys.current], e)
	} else {
		e.Hash = computeHashV3(s.keys.keys[s.keys.current], e)
	}

	return e, nil
}
