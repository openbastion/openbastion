package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/command-recorder/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/command-recorder/internal/infrastructure"
)

type checkpointRepo struct {
	*infrastructure.InMemoryStore
	checkpoint domain.IntegrityCheckpoint
	delivered  int
	retried    int
}

func (r *checkpointRepo) AppendBatchWithCheckpoints(ctx context.Context, entries []domain.CommandEntry) ([]domain.IntegrityCheckpoint, error) {
	if err := r.InMemoryStore.AppendBatch(ctx, entries); err != nil {
		return nil, err
	}
	r.checkpoint = domain.IntegrityCheckpoint{OperationID: "op-1", SessionID: entries[0].SessionID, LastSequence: 7, HeadMAC: make([]byte, 32)}
	return []domain.IntegrityCheckpoint{r.checkpoint}, nil
}
func (r *checkpointRepo) PendingCheckpoints(context.Context, int) ([]domain.IntegrityCheckpoint, error) {
	return []domain.IntegrityCheckpoint{r.checkpoint}, nil
}
func (r *checkpointRepo) MarkCheckpointDelivered(context.Context, string, string) error {
	r.delivered++
	return nil
}
func (r *checkpointRepo) RetryCheckpoint(context.Context, string, error) error {
	r.retried++
	return nil
}

type checkpointAudit struct{ err error }

func (a *checkpointAudit) EmitEvent(context.Context, string, string, string, string, bool) error {
	return nil
}
func (a *checkpointAudit) RecordCheckpoint(context.Context, domain.IntegrityCheckpoint) (string, error) {
	if a.err != nil {
		return "", a.err
	}
	return "audit-event-1", nil
}

func TestRecordDoesNotAcknowledgeBeforeExternalCheckpoint(t *testing.T) {
	repo := &checkpointRepo{InMemoryStore: infrastructure.NewInMemoryStore()}
	audit := &checkpointAudit{err: errors.New("audit unavailable")}
	svc := NewRecorderService(repo, &fakeAuthz{}, audit)
	_, _, err := svc.Record(context.Background(), []domain.CommandEntry{{SessionID: "session-1", Timestamp: time.Now(), Command: "whoami"}})
	if !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("Record error = %v, want unavailable", err)
	}
	if repo.retried != 1 || repo.delivered != 0 {
		t.Fatalf("retry=%d delivered=%d", repo.retried, repo.delivered)
	}
}

func TestRecordAcknowledgesOnlyAfterExternalCheckpoint(t *testing.T) {
	repo := &checkpointRepo{InMemoryStore: infrastructure.NewInMemoryStore()}
	audit := &checkpointAudit{}
	svc := NewRecorderService(repo, &fakeAuthz{}, audit)
	n, last, err := svc.Record(context.Background(), []domain.CommandEntry{{SessionID: "session-2", Timestamp: time.Now(), Command: "id"}})
	if err != nil || n != 1 || last["session-2"] != 7 {
		t.Fatalf("Record = %d, %v", n, err)
	}
	if repo.delivered != 1 || repo.retried != 0 {
		t.Fatalf("delivered=%d retry=%d", repo.delivered, repo.retried)
	}
}
