package application

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
)

var (
	ErrDetectionOutboxUnavailable = errors.New("session alert detection outbox unavailable")
	ErrDetectionAlreadyProcessed  = errors.New("session alert detection already processed")
	// ErrSessionAlertDetectionUnavailable is the stable HTTP-facing alias used by the ingestion handler.
	ErrSessionAlertDetectionUnavailable = ErrDetectionOutboxUnavailable
)

// SessionAlertDetectionStore is the durable worker port. Completion atomically writes
// the alert projection, its audit event, and removes the outbox item.
type SessionAlertDetectionStore interface {
	PendingDetections(context.Context, int) ([]domain.AlertDetectionItem, error)
	DetectionSource(context.Context, string) (*domain.Event, error)
	CompleteDetection(context.Context, domain.AlertDetectionItem, domain.SessionAlert, *domain.Event) error
	DiscardDetection(context.Context, domain.AlertDetectionItem) error
	RetryDetection(context.Context, domain.AlertDetectionItem, string, time.Time) error
}

// ProcessSessionAlertDetections turns waiting source events into alerts, each one once the end of the
// chain and the event itself are verified; the full check answers for the rest (ADR-0249 §10). What
// cannot be verified stays in the outbox.
func (s *AuditService) ProcessSessionAlertDetections(ctx context.Context, limit int) (int, error) {
	store, ok := s.store.(SessionAlertDetectionStore)
	if !ok {
		return 0, ErrDetectionOutboxUnavailable
	}
	if limit < 1 || limit > 100 {
		return 0, fmt.Errorf("detection batch limit must be between 1 and 100")
	}
	items, err := store.PendingDetections(ctx, limit)
	if err != nil || len(items) == 0 {
		return 0, err
	}

	processed := 0
	var deferredErr error
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return processed, err
		}
		// The chain is given back between two alerts: whoever waits for it goes first (ADR-0249).
		if err := s.onVerifiedChain(ctx, func() error { return s.processDetection(ctx, store, item) }); err != nil {
			if retryErr := s.deferDetection(ctx, store, item); retryErr != nil {
				return processed, fmt.Errorf("process session alert detection: %v; persist retry: %w", err, retryErr)
			}
			if deferredErr == nil {
				deferredErr = fmt.Errorf("session alert detection deferred: %w", err)
			}
			continue
		}
		processed++
	}
	return processed, deferredErr
}

func (s *AuditService) deferDetection(ctx context.Context, store SessionAlertDetectionStore, item domain.AlertDetectionItem) error {
	attempt := item.Attempts + 1
	delay := time.Second << min(attempt, 6)
	if delay > time.Minute {
		delay = time.Minute
	}
	return store.RetryDetection(ctx, item, "processing_failed", s.now().Add(delay))
}

// processDetection is called with s.mu held.
func (s *AuditService) processDetection(ctx context.Context, store SessionAlertDetectionStore, item domain.AlertDetectionItem) error {
	if err := s.catchUp(ctx); err != nil {
		return err
	}
	source, err := store.DetectionSource(ctx, item.SourceEventID)
	if err != nil {
		return err
	}
	if source == nil || source.ID != item.SourceEventID {
		return fmt.Errorf("detection source event is unavailable")
	}
	// It may be before the mark: its own signature says that nobody changed it since. Versions 1 and 2
	// have none, and no alert ever came from them.
	walk := chainWalk{previous: source.PrevHash, version: domain.HashV3}
	if err := s.verifyNext(&walk, source); err != nil {
		return fmt.Errorf("detection source event: %w", err)
	}
	rule, matched, err := MatchSessionAlertForVersion(source, item.CatalogVersion)
	if err != nil {
		return err
	}
	if !matched {
		return store.DiscardDetection(ctx, item)
	}
	alertID, err := newAlertID()
	if err != nil {
		return err
	}
	alert := domain.SessionAlert{
		ID: alertID, RuleID: rule.ID, RuleVersion: rule.Version,
		SourceEventID: source.ID, SessionID: source.ResourceID,
		Severity: rule.Severity, Status: domain.AlertStatusUnacknowledged,
		Summary: rule.Summary, DetectedAt: s.now().UTC().Truncate(time.Microsecond),
		CreatedAt: s.now().UTC().Truncate(time.Microsecond), Revision: 1,
	}
	details := map[string]string{
		"alert_id": alert.ID, "rule_id": rule.ID, "rule_version": rule.Version,
		"source_event_id": source.ID, "severity": string(rule.Severity),
	}
	event, err := s.extendChain(ctx, "audit-service", source.ActorID, "session.alert.detected", "session", source.ResourceID, details, true, func(e *domain.Event) error {
		return store.CompleteDetection(ctx, item, alert, e)
	})
	if err != nil {
		if errors.Is(err, domain.ErrAlertDetectionAlreadyProcessed) {
			return nil
		}
		return err
	}
	tip := *event
	s.tip = &tip
	return nil
}

func newAlertID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate alert id: %w", err)
	}
	return "alert_" + hex.EncodeToString(raw[:]), nil
}
