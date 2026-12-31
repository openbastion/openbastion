package infrastructure

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
)

// InMemoryStore is an in-memory log for local development and tests: append-only, except that
// archived events leave from its start (ADR-0032).
type InMemoryStore struct {
	mu                   sync.Mutex
	events               []*domain.Event
	heads                map[string]domain.MetadataHead // ADR-0116 §3
	detectionOutbox      map[string]domain.AlertDetectionItem
	sessionAlerts        map[string]domain.SessionAlert
	recordingCheckpoints map[string]recordingCheckpointReceipt
	exports              []domain.ExportCursor // ADR-0227
	requests             map[[2]string]string  // emitter and request id → event id (ADR-0247)
}

func NewInMemoryStore() *InMemoryStore { return &InMemoryStore{} }

// NewInMemoryStoreHolding is a store found with these events in it, linked or not: Append refuses
// what does not follow the head, a database altered behind the service's back does not.
func NewInMemoryStoreHolding(events []*domain.Event) *InMemoryStore {
	return &InMemoryStore{events: append([]*domain.Event(nil), events...)}
}

func (s *InMemoryStore) Append(ctx context.Context, e *domain.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkHead(e); err != nil {
		return err
	}
	s.events = append(s.events, e)
	return nil
}

// checkHead is checkAuditChainHead for this store; the caller holds s.mu.
func (s *InMemoryStore) checkHead(e *domain.Event) error {
	var lastHash []byte
	if len(s.events) > 0 {
		lastHash = s.events[len(s.events)-1].Hash
	}
	if !bytes.Equal(lastHash, e.PrevHash) {
		return domain.ErrChainHeadMoved
	}
	return nil
}

// AppendWithDetection keeps the source event and its outbox reference atomic in memory.
func (s *InMemoryStore) AppendWithDetection(ctx context.Context, e *domain.Event, catalogVersion string, maxPending int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.detectionOutbox == nil {
		s.detectionOutbox = make(map[string]domain.AlertDetectionItem)
	}
	if _, exists := s.detectionOutbox[e.ID]; exists {
		return nil
	}
	if len(s.detectionOutbox) >= maxPending {
		return domain.ErrSessionAlertOutboxFull
	}
	if err := s.checkHead(e); err != nil {
		return err
	}
	s.events = append(s.events, e)
	s.detectionOutbox[e.ID] = domain.AlertDetectionItem{SourceEventID: e.ID, CatalogVersion: catalogVersion}
	return nil
}

func (s *InMemoryStore) Last(ctx context.Context) (*domain.Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.events) == 0 {
		return nil, nil
	}
	return s.events[len(s.events)-1], nil
}

func (s *InMemoryStore) All(ctx context.Context) ([]*domain.Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*domain.Event, len(s.events))
	copy(out, s.events)
	return out, nil
}

// HashOf returns the hash of one event, nil if the chain does not hold it (ADR-0230).
func (s *InMemoryStore) HashOf(ctx context.Context, id string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.events {
		if e.ID == id {
			return e.Hash, nil
		}
	}
	return nil, nil
}

// EventsFrom is domain.ChainReader.EventsFrom.
func (s *InMemoryStore) EventsFrom(ctx context.Context, id string, visit func(*domain.Event) error) error {
	return s.EventsFromAtMost(ctx, id, math.MaxInt, visit)
}

// EventsFromAtMost is domain.ChainReader.EventsFromAtMost.
func (s *InMemoryStore) EventsFromAtMost(ctx context.Context, id string, limit int, visit func(*domain.Event) error) error {
	events, _ := s.All(ctx)
	at := 0
	if id != "" {
		at = slices.IndexFunc(events, func(e *domain.Event) bool { return e.ID == id })
	}
	if at < 0 {
		return nil
	}
	for _, e := range events[at:][:min(limit, len(events)-at)] {
		if err := visit(e); err != nil {
			return err
		}
	}
	return nil
}

// Snapshot is application.Store.Snapshot.
func (s *InMemoryStore) Snapshot(ctx context.Context, read func(domain.ChainReader) error) error {
	events, _ := s.All(ctx)
	return read(NewInMemoryStoreHolding(events))
}

// DeleteThrough removes the events from the first through lastID, if they are exactly expected.
func (s *InMemoryStore) DeleteThrough(ctx context.Context, lastID string, expected int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, e := range s.events {
		if e.ID == lastID {
			for _, sourceEvent := range s.events[:i+1] {
				if _, pending := s.detectionOutbox[sourceEvent.ID]; pending {
					return fmt.Errorf("archiving through %s would remove a source event awaiting session alert detection: nothing deleted", lastID)
				}
			}
			if i+1 != expected {
				return fmt.Errorf("deleting through %s would remove %d events, not %d: nothing deleted", lastID, i+1, expected)
			}
			s.events = append([]*domain.Event(nil), s.events[i+1:]...)
			return nil
		}
	}
	return fmt.Errorf("event %s is not in the chain: nothing deleted", lastID)
}

// AppendAttestation is application.MetadataHeadStore.AppendAttestation, under the store's lock.
func (s *InMemoryStore) AppendAttestation(ctx context.Context, e *domain.Event, head domain.MetadataHead, previous *domain.MetadataHead) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, ok := s.heads[head.SessionID]
	if ok != (previous != nil) || ok && current.Revision != previous.Revision {
		return fmt.Errorf("the head of session %s moved: nothing written", head.SessionID)
	}
	if err := s.checkHead(e); err != nil {
		return err
	}
	if s.heads == nil {
		s.heads = map[string]domain.MetadataHead{}
	}
	s.events = append(s.events, e)
	s.heads[head.SessionID] = head
	return nil
}

// MetadataHead is application.MetadataHeadStore.MetadataHead.
func (s *InMemoryStore) MetadataHead(ctx context.Context, sessionID string) (*domain.MetadataHead, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	head, ok := s.heads[sessionID]
	if !ok {
		return nil, nil
	}
	return &head, nil
}

// AttestationEvent is application.MetadataHeadStore.AttestationEvent.
func (s *InMemoryStore) AttestationEvent(ctx context.Context, sessionID string, revision uint64) (*domain.Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.events {
		if e.Action == domain.ActionMetadataAttested && e.ResourceType == "session" && e.ResourceID == sessionID &&
			e.Details["revision"] == strconv.FormatUint(revision, 10) {
			return e, nil
		}
	}
	return nil, nil
}

// PendingDetections returns a bounded snapshot of due detection work.
func (s *InMemoryStore) PendingDetections(ctx context.Context, limit int) ([]domain.AlertDetectionItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]domain.AlertDetectionItem, 0, len(s.detectionOutbox))
	now := time.Now()
	for _, item := range s.detectionOutbox {
		if !item.NextAttemptAt.After(now) {
			out = append(out, item)
		}
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *InMemoryStore) DetectionSource(ctx context.Context, id string) (*domain.Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, event := range s.events {
		if event.ID == id {
			copy := *event
			return &copy, nil
		}
	}
	return nil, nil
}

func (s *InMemoryStore) CompleteDetection(ctx context.Context, item domain.AlertDetectionItem, alert domain.SessionAlert, event *domain.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.detectionOutbox[item.SourceEventID]; !ok {
		return domain.ErrAlertDetectionAlreadyProcessed
	}
	if s.sessionAlerts == nil {
		s.sessionAlerts = make(map[string]domain.SessionAlert)
	}
	if _, exists := s.sessionAlerts[alert.ID]; exists {
		return fmt.Errorf("session alert id already exists")
	}
	for _, existing := range s.sessionAlerts {
		if existing.SourceEventID == alert.SourceEventID && existing.RuleID == alert.RuleID {
			delete(s.detectionOutbox, item.SourceEventID)
			return domain.ErrAlertDetectionAlreadyProcessed
		}
	}
	if err := s.checkHead(event); err != nil {
		return err
	}
	s.events = append(s.events, event)
	s.sessionAlerts[alert.ID] = alert
	delete(s.detectionOutbox, item.SourceEventID)
	return nil
}

func (s *InMemoryStore) DiscardDetection(ctx context.Context, item domain.AlertDetectionItem) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.detectionOutbox, item.SourceEventID)
	return nil
}

func (s *InMemoryStore) RetryDetection(ctx context.Context, item domain.AlertDetectionItem, code string, next time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, ok := s.detectionOutbox[item.SourceEventID]
	if !ok {
		return nil
	}
	current.Attempts++
	current.NextAttemptAt = next
	s.detectionOutbox[item.SourceEventID] = current
	return nil
}

func (s *InMemoryStore) SessionAlerts() []domain.SessionAlert {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]domain.SessionAlert, 0, len(s.sessionAlerts))
	for _, alert := range s.sessionAlerts {
		out = append(out, alert)
	}
	return out
}

// AppendOnce is application.EventRequestStore.AppendOnce, under the store's lock.
func (s *InMemoryStore) AppendOnce(ctx context.Context, e *domain.Event, requestID string, detection *domain.Detection) (bool, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := [2]string{e.Emitter, requestID}
	if id, known := s.requests[key]; known {
		return false, id, nil
	}
	if detection != nil && len(s.detectionOutbox) >= detection.MaxPending {
		return false, "", domain.ErrSessionAlertOutboxFull
	}
	if err := s.checkHead(e); err != nil {
		return false, "", err
	}
	s.events = append(s.events, e)
	if detection != nil {
		if s.detectionOutbox == nil {
			s.detectionOutbox = make(map[string]domain.AlertDetectionItem)
		}
		s.detectionOutbox[e.ID] = domain.AlertDetectionItem{SourceEventID: e.ID, CatalogVersion: detection.CatalogVersion}
	}
	if s.requests == nil {
		s.requests = make(map[[2]string]string)
	}
	s.requests[key] = e.ID
	return true, "", nil
}

type recordingCheckpointReceipt struct {
	digest  []byte
	eventID string
}

// AppendRecordingCheckpoint is the in-memory equivalent of the PostgreSQL idempotency transaction.
func (s *InMemoryStore) AppendRecordingCheckpoint(ctx context.Context, e *domain.Event, operationID string, digest []byte) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.recordingCheckpoints == nil {
		s.recordingCheckpoints = make(map[string]recordingCheckpointReceipt)
	}
	if old, ok := s.recordingCheckpoints[operationID]; ok {
		if !bytes.Equal(old.digest, digest) {
			return "", false, domain.ErrRecordingCheckpointConflict
		}
		return old.eventID, false, nil
	}
	if err := s.checkHead(e); err != nil {
		return "", false, err
	}
	s.events = append(s.events, e)
	s.recordingCheckpoints[operationID] = recordingCheckpointReceipt{digest: append([]byte(nil), digest...), eventID: e.ID}
	return e.ID, true, nil
}

func (s *InMemoryStore) Ready(context.Context) error { return nil }
