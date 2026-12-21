package application_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/infrastructure"
)

type checkpointVideoRepository struct {
	domain.Repository
	pending   []domain.ManifestCheckpoint
	delivered map[string]string
	retries   int
}

func (r *checkpointVideoRepository) AppendSegment(ctx context.Context, segment domain.SegmentMetadata) error {
	if err := r.Repository.AppendSegment(ctx, segment); err != nil {
		return err
	}
	r.pending = append(r.pending, domain.ManifestCheckpoint{OperationID: fmt.Sprintf("op-%s-%d", segment.SessionID, segment.FirstSequence), SessionID: segment.SessionID, LastSequence: segment.LastSequence, HeadDigest: bytes.Repeat([]byte{0x5a}, 32)})
	return nil
}
func (r *checkpointVideoRepository) PendingManifestCheckpoints(_ context.Context, limit int) ([]domain.ManifestCheckpoint, error) {
	var out []domain.ManifestCheckpoint
	for _, item := range r.pending {
		if _, ok := r.delivered[item.OperationID]; !ok {
			out = append(out, item)
			if len(out) == limit {
				break
			}
		}
	}
	return out, nil
}
func (r *checkpointVideoRepository) PendingManifestCheckpointsForSession(_ context.Context, sessionID string, limit int) ([]domain.ManifestCheckpoint, error) {
	var out []domain.ManifestCheckpoint
	for _, item := range r.pending {
		if item.SessionID == sessionID {
			if _, ok := r.delivered[item.OperationID]; !ok {
				out = append(out, item)
				if len(out) == limit {
					break
				}
			}
		}
	}
	return out, nil
}
func (r *checkpointVideoRepository) MarkManifestCheckpointDelivered(_ context.Context, operationID, eventID string) error {
	if r.delivered == nil {
		r.delivered = make(map[string]string)
	}
	r.delivered[operationID] = eventID
	return nil
}
func (r *checkpointVideoRepository) RetryManifestCheckpoint(context.Context, string, error) error {
	r.retries++
	return nil
}
func (r *checkpointVideoRepository) GetSegmentsFromWithManifest(ctx context.Context, sessionID string, first int64, limit int) ([]domain.StoredSegment, domain.ManifestCheckpoint, error) {
	segments, err := r.Repository.GetSegmentsFrom(ctx, sessionID, first, limit)
	if err != nil {
		return nil, domain.ManifestCheckpoint{}, err
	}
	var checkpoint domain.ManifestCheckpoint
	for _, item := range r.pending {
		if item.SessionID == sessionID && item.LastSequence >= checkpoint.LastSequence {
			checkpoint = item
		}
	}
	return segments, checkpoint, nil
}

type checkpointVideoAudit struct {
	*auditEmitter
	recordErr error
	verifyErr error
	records   int
	verifies  int
}

func (a *checkpointVideoAudit) RecordManifestCheckpoint(context.Context, domain.ManifestCheckpoint) (string, error) {
	a.records++
	if a.recordErr != nil {
		return "", a.recordErr
	}
	return "audit-event-video", nil
}
func (a *checkpointVideoAudit) VerifyManifestCheckpoint(context.Context, domain.ManifestCheckpoint) error {
	a.verifies++
	return a.verifyErr
}

func newCheckpointVideoRecorder(t *testing.T, repo *checkpointVideoRepository, audit *checkpointVideoAudit, objects *objectStore, authz *authorization) *application.RecorderService {
	t.Helper()
	kek, err := infrastructure.NewLocalKEKFromHexKey(strings.Repeat("ab", 32))
	if err != nil {
		t.Fatal(err)
	}
	return application.NewRecorderService(repo, objects, kek, authz, audit)
}

func TestVideoSegmentAcknowledgementRequiresExternalCheckpoint(t *testing.T) {
	repo := &checkpointVideoRepository{Repository: infrastructure.NewMemoryStore(), delivered: make(map[string]string)}
	objects := newObjectStore()
	audit := &checkpointVideoAudit{auditEmitter: &auditEmitter{}, recordErr: errors.New("audit unavailable")}
	svc := newCheckpointVideoRecorder(t, repo, audit, objects, &authorization{allowed: true})
	writer, err := svc.BeginRecording(context.Background(), "video-session")
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.RecordSegment(context.Background(), oneFrameSegment("video-session", 1)); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("RecordSegment error = %v, want unavailable", err)
	}
	if len(repo.delivered) != 0 || repo.retries != 1 || audit.records != 1 {
		t.Fatalf("delivered=%d retries=%d checkpoint calls=%d", len(repo.delivered), repo.retries, audit.records)
	}
}

func TestVideoReplayVerifiesExternalManifestBeforeFetchingObjects(t *testing.T) {
	repo := &checkpointVideoRepository{Repository: infrastructure.NewMemoryStore(), delivered: make(map[string]string)}
	objects := newObjectStore()
	audit := &checkpointVideoAudit{auditEmitter: &auditEmitter{}}
	svc := newCheckpointVideoRecorder(t, repo, audit, objects, &authorization{allowed: true})
	recordOne(t, svc, "video-replay-session")
	audit.verifyErr = domain.ErrIntegrity
	_, _, err := svc.ReadSegment(context.Background(), "u_reader", []string{"auditor"}, "video-replay-session", 1)
	if !errors.Is(err, domain.ErrIntegrity) {
		t.Fatalf("ReadSegment error = %v, want integrity failure", err)
	}
	if objects.gets != 0 || audit.verifies != 1 {
		t.Fatalf("object reads=%d checkpoint verifications=%d", objects.gets, audit.verifies)
	}
}
