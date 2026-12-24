package application

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/domain"
)

const (
	intentRecoveryBatchSize = 32
	intentRecoveryLease     = 2 * time.Minute
	intentVersionLimit      = 256
)

// RecoverPendingSegmentWriteIntents reconciles durable reservations with immutable S3 versions.
// A zero grace is reserved for a caller that has independently confirmed the original writer
// is dead (for example, after SIGKILL); normal background recovery must use a positive grace
// so it cannot claim an in-flight synchronous PUT. It never deletes objects, changes retention,
// or reads an unversioned object.
func (s *RecorderService) RecoverPendingSegmentWriteIntents(ctx context.Context, limit int, grace time.Duration) error {
	repo, ok := s.repo.(domain.SegmentWriteIntentRepository)
	if !ok {
		return nil
	}
	inventory, ok := s.objects.(domain.ObjectVersionKeyInventory)
	if !ok {
		return fmt.Errorf("%w: exact-key S3 version inventory is unavailable", domain.ErrUnavailable)
	}
	if limit < 1 || limit > 1000 || grace < 0 || grace > 24*time.Hour {
		return domain.ErrInvalidSegment
	}
	owner, err := randomIntentID()
	if err != nil {
		return fmt.Errorf("creating intent recovery lease owner: %w", err)
	}
	items, err := repo.ClaimPendingSegmentWriteIntents(ctx, owner, limit, intentRecoveryLease, grace)
	if err != nil {
		return fmt.Errorf("claiming pending segment write intents: %w", err)
	}
	var firstErr error
	for _, item := range items {
		if err := s.recoverOneSegmentWriteIntent(ctx, repo, inventory, owner, item, grace); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (s *RecorderService) recoverOneSegmentWriteIntent(ctx context.Context, repo domain.SegmentWriteIntentRepository,
	inventory domain.ObjectVersionKeyInventory, owner string, intent domain.SegmentWriteIntent, grace time.Duration) error {
	versions, err := inventory.ListVersionsForKey(ctx, intent.ObjectKey, intentVersionLimit)
	if err != nil {
		return s.retrySegmentIntent(ctx, repo, intent, owner, err)
	}
	objects := make([]domain.ObjectVersion, 0, len(versions))
	for _, version := range versions {
		if version.Key != intent.ObjectKey || version.VersionID == "" {
			return s.failSegmentIntentIntegrity(ctx, repo, intent, owner, "S3 returned a malformed or unexpected object version")
		}
		if !version.IsDeleteMarker {
			objects = append(objects, version)
		}
	}
	if len(objects) == 0 {
		if !intent.CreatedAt.IsZero() && time.Since(intent.CreatedAt) >= grace {
			if err := repo.AbandonSegmentWriteIntent(ctx, intent.IntentID, owner); err != nil {
				return fmt.Errorf("abandoning expired segment intent: %w", err)
			}
			return nil
		}
		return s.retrySegmentIntent(ctx, repo, intent, owner, errors.New("S3 object version not visible yet"))
	}
	// A stable order makes the selected immutable version deterministic if a PUT was retried.
	sort.Slice(objects, func(i, j int) bool {
		if objects[i].LastModified.Equal(objects[j].LastModified) {
			return objects[i].VersionID < objects[j].VersionID
		}
		return objects[i].LastModified.Before(objects[j].LastModified)
	})
	var selected *domain.ObjectVersion
	for i := range objects {
		ciphertext, getErr := s.objects.Get(ctx, intent.ObjectKey, objects[i].VersionID)
		if getErr != nil {
			return s.retrySegmentIntent(ctx, repo, intent, owner, getErr)
		}
		digest := sha256.Sum256(ciphertext)
		if len(intent.CiphertextSHA256) == sha256.Size && subtle.ConstantTimeCompare(digest[:], intent.CiphertextSHA256) == 1 {
			candidate := objects[i]
			selected = &candidate
			break
		}
	}
	if selected == nil {
		return s.failSegmentIntentIntegrity(ctx, repo, intent, owner, "S3 versions exist for the intent key but none match the persisted ciphertext SHA-256")
	}
	segment := domain.SegmentMetadata{SessionID: intent.SessionID, FirstSequence: intent.FirstSequence,
		LastSequence: intent.LastSequence, ObjectKey: intent.ObjectKey, VersionID: selected.VersionID,
		SHA256: append([]byte(nil), intent.CiphertextSHA256...)}
	if err := repo.CompleteSegmentWriteIntent(ctx, intent.IntentID, owner, segment); err != nil {
		// A concurrent Recorder/worker may have committed the same intent. Accept only the exact row.
		stored, readErr := s.repo.GetSegment(ctx, intent.SessionID, intent.FirstSequence)
		if readErr == nil && stored.ObjectKey == segment.ObjectKey && stored.VersionID == segment.VersionID &&
			stored.FirstSequence == segment.FirstSequence && stored.LastSequence == segment.LastSequence &&
			len(stored.SHA256) == len(segment.SHA256) && subtle.ConstantTimeCompare(stored.SHA256, segment.SHA256) == 1 {
			return nil
		}
		if errors.Is(err, domain.ErrIntegrity) {
			return s.failSegmentIntentIntegrity(ctx, repo, intent, owner, "intent finalization rejected a mismatched object reference")
		}
		return s.retrySegmentIntent(ctx, repo, intent, owner, err)
	}
	if _, durable := s.repo.(domain.ManifestCheckpointRepository); durable {
		if err := s.FlushManifestCheckpointsForSession(ctx, intent.SessionID); err != nil {
			return fmt.Errorf("%w: recovered segment checkpoint remains pending", domain.ErrUnavailable)
		}
	}
	return nil
}

func (s *RecorderService) retrySegmentIntent(ctx context.Context, repo domain.SegmentWriteIntentRepository,
	intent domain.SegmentWriteIntent, owner string, cause error) error {
	delay := time.Duration(1<<min(intent.Attempts, 8)) * time.Second
	if delay > 5*time.Minute {
		delay = 5 * time.Minute
	}
	if err := repo.RetrySegmentWriteIntent(ctx, intent.IntentID, owner, cause, delay); err != nil {
		return fmt.Errorf("retrying segment write intent after %v: %w", cause, err)
	}
	return nil
}

func (s *RecorderService) failSegmentIntentIntegrity(ctx context.Context, repo domain.SegmentWriteIntentRepository,
	intent domain.SegmentWriteIntent, owner, reason string) error {
	if err := repo.FailSegmentWriteIntentIntegrity(ctx, intent.IntentID, owner, reason); err != nil {
		return fmt.Errorf("marking segment write intent integrity failure: %w", err)
	}
	return fmt.Errorf("%w: intent %s: %s", domain.ErrIntegrity, intent.IntentID, reason)
}

// FlushSegmentIntentAuditEvents delivers the durable intent lifecycle outbox using the Recorder's
// mTLS-authenticated Audit Service client. Delivery is at-least-once; event_id is included so the
// audit side can correlate a retry without exposing the S3 object key or session content.
func (s *RecorderService) FlushSegmentIntentAuditEvents(ctx context.Context, limit int) error {
	repo, ok := s.repo.(domain.SegmentIntentAuditOutbox)
	if !ok {
		return nil
	}
	owner, err := randomIntentID()
	if err != nil {
		return fmt.Errorf("creating intent audit lease owner: %w", err)
	}
	events, err := repo.ClaimSegmentIntentAuditEvents(ctx, owner, limit, intentRecoveryLease)
	if err != nil {
		return fmt.Errorf("claiming intent audit outbox: %w", err)
	}
	var firstErr error
	for _, event := range events {
		action := "recording.segment.intent." + event.EventType
		details := map[string]string{
			"event_id":          event.EventID,
			"intent_id":         event.IntentID,
			"first_sequence":    fmt.Sprint(event.FirstSequence),
			"last_sequence":     fmt.Sprint(event.LastSequence),
			"ciphertext_sha256": hex.EncodeToString(event.SHA256),
		}
		auditCtx, cancel := dependencyContext(ctx)
		err := s.audit.EmitEvent(auditCtx, "video-recorder", action, "session", event.SessionID, true, details)
		cancel()
		if err == nil {
			err = repo.MarkSegmentIntentAuditEventDelivered(ctx, event.EventID, owner)
		}
		if err != nil {
			delay := time.Duration(1<<min(event.Attempts, 8)) * time.Second
			if delay > 5*time.Minute {
				delay = 5 * time.Minute
			}
			if retryErr := repo.RetrySegmentIntentAuditEvent(ctx, event.EventID, owner, err, delay); retryErr != nil && firstErr == nil {
				firstErr = fmt.Errorf("retrying intent audit event %s: %w", event.EventID, retryErr)
			}
			if firstErr == nil {
				firstErr = fmt.Errorf("delivering intent audit event %s: %w", event.EventID, err)
			}
		}
	}
	return firstErr
}
