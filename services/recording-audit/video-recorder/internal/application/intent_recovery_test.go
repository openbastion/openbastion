package application_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/infrastructure"
)

type intentRecoveryRepository struct {
	domain.Repository
	intent domain.SegmentWriteIntent
	state  string
	owner  string
}

func (r *intentRecoveryRepository) CreateSegmentWriteIntent(_ context.Context, intent domain.SegmentWriteIntent) error {
	if r.state == "pending" {
		return domain.ErrConflict
	}
	r.intent = intent
	r.state = "pending"
	return nil
}

func (r *intentRecoveryRepository) ClaimPendingSegmentWriteIntents(_ context.Context, owner string, limit int, _ time.Duration, _ time.Duration) ([]domain.SegmentWriteIntent, error) {
	if limit < 1 {
		return nil, domain.ErrInvalidSegment
	}
	if r.state != "pending" {
		return nil, nil
	}
	r.owner = owner
	r.intent.LeaseOwner = owner
	r.state = "leased"
	return []domain.SegmentWriteIntent{r.intent}, nil
}
func (r *intentRecoveryRepository) CompleteSegmentWriteIntent(ctx context.Context, id, owner string, segment domain.SegmentMetadata) error {
	if id != r.intent.IntentID || owner != r.owner || r.state != "leased" {
		return domain.ErrConflict
	}
	if err := r.Repository.AppendSegment(ctx, segment); err != nil {
		return err
	}
	r.state = "completed"
	return nil
}
func (r *intentRecoveryRepository) RetrySegmentWriteIntent(_ context.Context, id, owner string, _ error, _ time.Duration) error {
	if id != r.intent.IntentID || owner != r.owner || r.state != "leased" {
		return domain.ErrConflict
	}
	r.state = "pending"
	return nil
}
func (r *intentRecoveryRepository) AbandonSegmentWriteIntent(_ context.Context, id, owner string) error {
	if id != r.intent.IntentID || owner != r.owner || r.state != "leased" {
		return domain.ErrConflict
	}
	r.state = "abandoned"
	return nil
}
func (r *intentRecoveryRepository) FailSegmentWriteIntentIntegrity(_ context.Context, id, owner, _ string) error {
	if id != r.intent.IntentID || owner != r.owner || r.state != "leased" {
		return domain.ErrConflict
	}
	r.state = "integrity_failed"
	return nil
}

func (s *objectStore) ListVersionsForKey(_ context.Context, key string, limit int) ([]domain.ObjectVersion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit < 1 {
		return nil, domain.ErrInvalidSegment
	}
	if _, ok := s.objects[key]; !ok {
		return nil, nil
	}
	return []domain.ObjectVersion{{Key: key, VersionID: "memory-version-1", LastModified: time.Now().UTC()}}, nil
}

func TestRecoverPendingSegmentWriteIntentFinalizesOnlyExactCiphertext(t *testing.T) {
	ctx := context.Background()
	base := infrastructure.NewMemoryStore()
	if err := base.BeginRecording(ctx, "recover-session", "kek-v1", []byte("wrapped")); err != nil {
		t.Fatal(err)
	}
	objects := newObjectStore()
	key := "recordings/v1/recovery-exact"
	ciphertext := []byte("encrypted segment bytes")
	if _, err := objects.Put(ctx, key, ciphertext); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(ciphertext)
	repo := &intentRecoveryRepository{Repository: base, state: "pending", intent: domain.SegmentWriteIntent{
		IntentID: "intent-recover", SessionID: "recover-session", FirstSequence: 1, LastSequence: 1,
		ObjectKey: key, CiphertextSHA256: digest[:], Status: "pending", CreatedAt: time.Now().Add(-time.Minute),
	}}
	svc := application.NewRecorderService(repo, objects, testKeyWrapper(t), &authorization{}, &auditEmitter{})
	if err := svc.RecoverPendingSegmentWriteIntents(ctx, 10, time.Hour); err != nil {
		t.Fatalf("recovery: %v", err)
	}
	stored, err := base.GetSegment(ctx, "recover-session", 1)
	if err != nil {
		t.Fatalf("recovered segment: %v", err)
	}
	if stored.ObjectKey != key || stored.VersionID != "memory-version-1" || repo.state != "completed" {
		t.Fatalf("stored=%+v intent state=%q", stored, repo.state)
	}
}

func TestRecoverPendingSegmentWriteIntentAllowsZeroGraceOnlyAsExplicitImmediateRecovery(t *testing.T) {
	ctx := context.Background()
	base := infrastructure.NewMemoryStore()
	if err := base.BeginRecording(ctx, "recover-immediate", "kek-v1", []byte("wrapped")); err != nil {
		t.Fatal(err)
	}
	objects := newObjectStore()
	key := "recordings/v1/recovery-immediate"
	ciphertext := []byte("encrypted segment bytes")
	if _, err := objects.Put(ctx, key, ciphertext); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(ciphertext)
	repo := &intentRecoveryRepository{Repository: base, state: "pending", intent: domain.SegmentWriteIntent{
		IntentID: "intent-immediate", SessionID: "recover-immediate", FirstSequence: 1, LastSequence: 1,
		ObjectKey: key, CiphertextSHA256: digest[:], Status: "pending", CreatedAt: time.Now(),
	}}
	svc := application.NewRecorderService(repo, objects, testKeyWrapper(t), &authorization{}, &auditEmitter{})
	if err := svc.RecoverPendingSegmentWriteIntents(ctx, 10, 0); err != nil {
		t.Fatalf("immediate recovery after confirmed writer termination: %v", err)
	}
	stored, err := base.GetSegment(ctx, "recover-immediate", 1)
	if err != nil {
		t.Fatalf("recovered segment: %v", err)
	}
	if stored.ObjectKey != key || stored.VersionID != "memory-version-1" || repo.state != "completed" {
		t.Fatalf("stored=%+v intent state=%q", stored, repo.state)
	}
}

func TestRecoverPendingSegmentWriteIntentRejectsNegativeGrace(t *testing.T) {
	svc := application.NewRecorderService(&intentRecoveryRepository{state: "pending"}, newObjectStore(), testKeyWrapper(t), &authorization{}, &auditEmitter{})
	if err := svc.RecoverPendingSegmentWriteIntents(context.Background(), 10, -time.Second); !errors.Is(err, domain.ErrInvalidSegment) {
		t.Fatalf("negative grace error=%v, want ErrInvalidSegment", err)
	}
}

func TestRecoverPendingSegmentWriteIntentRejectsDigestMismatch(t *testing.T) {
	ctx := context.Background()
	base := infrastructure.NewMemoryStore()
	if err := base.BeginRecording(ctx, "recover-bad-digest", "kek-v1", []byte("wrapped")); err != nil {
		t.Fatal(err)
	}
	objects := newObjectStore()
	key := "recordings/v1/recovery-bad-digest"
	if _, err := objects.Put(ctx, key, []byte("different ciphertext")); err != nil {
		t.Fatal(err)
	}
	repo := &intentRecoveryRepository{Repository: base, state: "pending", intent: domain.SegmentWriteIntent{
		IntentID: "intent-bad-digest", SessionID: "recover-bad-digest", FirstSequence: 1, LastSequence: 1,
		ObjectKey: key, CiphertextSHA256: make([]byte, sha256.Size), Status: "pending", CreatedAt: time.Now().Add(-time.Minute),
	}}
	svc := application.NewRecorderService(repo, objects, testKeyWrapper(t), &authorization{}, &auditEmitter{})
	if err := svc.RecoverPendingSegmentWriteIntents(ctx, 10, time.Hour); !errors.Is(err, domain.ErrIntegrity) {
		t.Fatalf("recovery error=%v, want ErrIntegrity", err)
	}
	if repo.state != "integrity_failed" {
		t.Fatalf("intent state=%q", repo.state)
	}
	if _, err := base.GetSegment(ctx, "recover-bad-digest", 1); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("segment after digest mismatch: %v", err)
	}
}

func TestRecoverPendingSegmentWriteIntentAbandonsOnlyAfterGrace(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name    string
		created time.Time
		want    string
	}{
		{name: "within grace", created: time.Now().Add(-time.Minute), want: "pending"},
		{name: "past grace", created: time.Now().Add(-2 * time.Hour), want: "abandoned"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := infrastructure.NewMemoryStore()
			sessionID := "recover-no-object-" + tc.want
			if err := base.BeginRecording(ctx, sessionID, "kek-v1", []byte("wrapped")); err != nil {
				t.Fatal(err)
			}
			repo := &intentRecoveryRepository{Repository: base, state: "pending", intent: domain.SegmentWriteIntent{
				IntentID: "intent-" + sessionID, SessionID: sessionID, FirstSequence: 1, LastSequence: 1,
				ObjectKey: "recordings/v1/" + sessionID, CiphertextSHA256: make([]byte, sha256.Size), Status: "pending", CreatedAt: tc.created,
			}}
			objects := newObjectStore()
			svc := application.NewRecorderService(repo, objects, testKeyWrapper(t), &authorization{}, &auditEmitter{})
			if err := svc.RecoverPendingSegmentWriteIntents(ctx, 10, time.Hour); err != nil {
				t.Fatalf("recovery: %v", err)
			}
			if repo.state != tc.want {
				t.Fatalf("intent state=%q, want %q", repo.state, tc.want)
			}
		})
	}
}

type intentAuditOutboxFake struct {
	event      domain.SegmentIntentAuditEvent
	state      string
	owner      string
	delivered  int
	retried    int
	retryCause error
	retryDelay time.Duration
}

func (f *intentAuditOutboxFake) ClaimSegmentIntentAuditEvents(_ context.Context, owner string, limit int, _ time.Duration) ([]domain.SegmentIntentAuditEvent, error) {
	if limit < 1 {
		return nil, domain.ErrInvalidSegment
	}
	if f.state != "pending" {
		return nil, nil
	}
	f.owner = owner
	f.state = "leased"
	f.event.LeaseOwner = owner
	return []domain.SegmentIntentAuditEvent{f.event}, nil
}
func (f *intentAuditOutboxFake) MarkSegmentIntentAuditEventDelivered(_ context.Context, eventID, owner string) error {
	if eventID != f.event.EventID || owner != f.owner || f.state != "leased" {
		return domain.ErrConflict
	}
	f.state = "delivered"
	f.delivered++
	return nil
}
func (f *intentAuditOutboxFake) RetrySegmentIntentAuditEvent(_ context.Context, eventID, owner string, cause error, delay time.Duration) error {
	if eventID != f.event.EventID || owner != f.owner || f.state != "leased" {
		return domain.ErrConflict
	}
	f.state = "pending"
	f.retried++
	f.retryCause = cause
	f.retryDelay = delay
	return nil
}

type intentAuditRepository struct {
	domain.Repository
	*intentAuditOutboxFake
}

func TestFlushSegmentIntentAuditEventsEmitsAndMarksDelivered(t *testing.T) {
	outbox := &intentAuditOutboxFake{state: "pending", event: domain.SegmentIntentAuditEvent{
		EventID: "intent-1:prepared", IntentID: "intent-1", EventType: "prepared", SessionID: "session-1",
		FirstSequence: 4, LastSequence: 5, SHA256: []byte{0xab, 0xcd}, Attempts: 1,
	}}
	audit := &auditEmitter{}
	svc := application.NewRecorderService(&intentAuditRepository{Repository: infrastructure.NewMemoryStore(), intentAuditOutboxFake: outbox},
		newObjectStore(), testKeyWrapper(t), &authorization{}, audit)
	if err := svc.FlushSegmentIntentAuditEvents(context.Background(), 10); err != nil {
		t.Fatalf("flush: %v", err)
	}
	if outbox.state != "delivered" || outbox.delivered != 1 || outbox.retried != 0 {
		t.Fatalf("outbox state=%q delivered=%d retried=%d", outbox.state, outbox.delivered, outbox.retried)
	}
	if len(audit.events) != 1 || audit.events[0].actor != "video-recorder" || audit.events[0].action != "recording.segment.intent.prepared" || audit.events[0].resourceID != "session-1" {
		t.Fatalf("audit events=%+v", audit.events)
	}
	if audit.details[0]["event_id"] != "intent-1:prepared" || audit.details[0]["ciphertext_sha256"] != "abcd" || audit.details[0]["first_sequence"] != "4" || audit.details[0]["last_sequence"] != "5" {
		t.Fatalf("audit details=%+v", audit.details[0])
	}
}

func TestFlushSegmentIntentAuditEventsRetriesAuditFailure(t *testing.T) {
	outbox := &intentAuditOutboxFake{state: "pending", event: domain.SegmentIntentAuditEvent{
		EventID: "intent-2:recovered", IntentID: "intent-2", EventType: "recovered", SessionID: "session-2", SHA256: make([]byte, sha256.Size), Attempts: 2,
	}}
	audit := &auditEmitter{err: errors.New("audit service unavailable")}
	svc := application.NewRecorderService(&intentAuditRepository{Repository: infrastructure.NewMemoryStore(), intentAuditOutboxFake: outbox},
		newObjectStore(), testKeyWrapper(t), &authorization{}, audit)
	if err := svc.FlushSegmentIntentAuditEvents(context.Background(), 10); err == nil {
		t.Fatal("flush succeeded despite audit failure")
	}
	if outbox.state != "pending" || outbox.retried != 1 || outbox.retryCause == nil || outbox.retryDelay <= 0 {
		t.Fatalf("outbox state=%q retried=%d cause=%v delay=%s", outbox.state, outbox.retried, outbox.retryCause, outbox.retryDelay)
	}
	if len(audit.events) != 0 {
		t.Fatalf("failed audit unexpectedly recorded events: %+v", audit.events)
	}
}

type versionInventoryObjectStore struct {
	domain.ObjectStore
	versions []domain.ObjectVersion
	objects  map[string][]byte
	listErr  error
	getErr   error
}

func (s *versionInventoryObjectStore) ListVersionsForKey(_ context.Context, key string, limit int) ([]domain.ObjectVersion, error) {
	if s.listErr != nil {
		return nil, s.listErr
	}
	if limit < 1 {
		return nil, domain.ErrInvalidSegment
	}
	var result []domain.ObjectVersion
	for _, version := range s.versions {
		if version.Key == key {
			result = append(result, version)
		}
	}
	return result, nil
}

func (s *versionInventoryObjectStore) Get(_ context.Context, _ string, versionID string) ([]byte, error) {
	if s.getErr != nil {
		return nil, s.getErr
	}
	data, ok := s.objects[versionID]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return append([]byte(nil), data...), nil
}

func TestRecoverPendingSegmentWriteIntentSelectsOldestExactDigestVersion(t *testing.T) {
	ctx := context.Background()
	base := infrastructure.NewMemoryStore()
	if err := base.BeginRecording(ctx, "recover-multiple-versions", "kek-v1", []byte("wrapped")); err != nil {
		t.Fatal(err)
	}
	key := "recordings/v1/recovery-multiple-versions"
	ciphertext := []byte("expected immutable ciphertext")
	digest := sha256.Sum256(ciphertext)
	baseTime := time.Now().UTC()
	objects := &versionInventoryObjectStore{
		versions: []domain.ObjectVersion{
			{Key: key, VersionID: "new-match", LastModified: baseTime.Add(2 * time.Minute)},
			{Key: key, VersionID: "delete-marker", LastModified: baseTime.Add(3 * time.Minute), IsDeleteMarker: true},
			{Key: key, VersionID: "wrong-digest", LastModified: baseTime.Add(-time.Minute)},
			{Key: key, VersionID: "old-match", LastModified: baseTime},
		},
		objects: map[string][]byte{
			"new-match":    append([]byte(nil), ciphertext...),
			"wrong-digest": []byte("not the prepared ciphertext"),
			"old-match":    append([]byte(nil), ciphertext...),
		},
	}
	repo := &intentRecoveryRepository{Repository: base, state: "pending", intent: domain.SegmentWriteIntent{
		IntentID: "intent-multiple-versions", SessionID: "recover-multiple-versions", FirstSequence: 1, LastSequence: 1,
		ObjectKey: key, CiphertextSHA256: digest[:], Status: "pending", CreatedAt: baseTime.Add(-time.Minute),
	}}
	svc := application.NewRecorderService(repo, objects, testKeyWrapper(t), &authorization{}, &auditEmitter{})
	if err := svc.RecoverPendingSegmentWriteIntents(ctx, 10, time.Hour); err != nil {
		t.Fatalf("recovery: %v", err)
	}
	stored, err := base.GetSegment(ctx, "recover-multiple-versions", 1)
	if err != nil {
		t.Fatalf("recovered segment: %v", err)
	}
	if stored.VersionID != "old-match" {
		t.Fatalf("selected VersionID=%q, want oldest digest-matching version old-match", stored.VersionID)
	}
}

func TestRecoverPendingSegmentWriteIntentRetriesWhenS3InventoryFails(t *testing.T) {
	ctx := context.Background()
	base := infrastructure.NewMemoryStore()
	if err := base.BeginRecording(ctx, "recover-s3-unavailable", "kek-v1", []byte("wrapped")); err != nil {
		t.Fatal(err)
	}
	listFailure := errors.New("temporary S3 listing failure")
	objects := &versionInventoryObjectStore{listErr: listFailure}
	repo := &intentRecoveryRepository{Repository: base, state: "pending", intent: domain.SegmentWriteIntent{
		IntentID: "intent-s3-unavailable", SessionID: "recover-s3-unavailable", FirstSequence: 1, LastSequence: 1,
		ObjectKey: "recordings/v1/recover-s3-unavailable", CiphertextSHA256: make([]byte, sha256.Size),
		Status: "pending", CreatedAt: time.Now().Add(-time.Hour),
	}}
	svc := application.NewRecorderService(repo, objects, testKeyWrapper(t), &authorization{}, &auditEmitter{})
	if err := svc.RecoverPendingSegmentWriteIntents(ctx, 10, time.Minute); err != nil {
		t.Fatalf("temporary S3 failure should be retried, not fail the worker: %v", err)
	}
	if repo.state != "pending" {
		t.Fatalf("intent state=%q, want pending after temporary S3 failure", repo.state)
	}
}

func TestRecoverPendingSegmentWriteIntentRejectsMalformedListedVersion(t *testing.T) {
	ctx := context.Background()
	base := infrastructure.NewMemoryStore()
	if err := base.BeginRecording(ctx, "recover-unexpected-key", "kek-v1", []byte("wrapped")); err != nil {
		t.Fatal(err)
	}
	objects := &versionInventoryObjectStore{versions: []domain.ObjectVersion{{
		Key: "recordings/v1/recover-unexpected-key", VersionID: "", LastModified: time.Now().UTC(),
	}}}
	repo := &intentRecoveryRepository{Repository: base, state: "pending", intent: domain.SegmentWriteIntent{
		IntentID: "intent-unexpected-key", SessionID: "recover-unexpected-key", FirstSequence: 1, LastSequence: 1,
		ObjectKey: "recordings/v1/recover-unexpected-key", CiphertextSHA256: make([]byte, sha256.Size),
		Status: "pending", CreatedAt: time.Now().Add(-time.Minute),
	}}
	svc := application.NewRecorderService(repo, objects, testKeyWrapper(t), &authorization{}, &auditEmitter{})
	if err := svc.RecoverPendingSegmentWriteIntents(ctx, 10, time.Hour); !errors.Is(err, domain.ErrIntegrity) {
		t.Fatalf("recovery error=%v, want ErrIntegrity", err)
	}
	if repo.state != "integrity_failed" {
		t.Fatalf("intent state=%q, want integrity_failed", repo.state)
	}
}
