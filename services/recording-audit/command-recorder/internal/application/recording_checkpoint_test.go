package application

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/command-recorder/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/command-recorder/internal/infrastructure"
)

type checkpointRepo struct {
	requestID string
	*infrastructure.InMemoryStore
	checkpoint domain.IntegrityCheckpoint
	delivered  int
	retried    int
}

func (r *checkpointRepo) AppendBatchWithCheckpoints(ctx context.Context, requestID string, entries []domain.CommandEntry) ([]domain.IntegrityCheckpoint, error) {
	r.requestID = requestID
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
	_, _, err := svc.Record(context.Background(), "", []domain.CommandEntry{{SessionID: "session-1", Timestamp: time.Now(), Command: "whoami"}})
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
	n, last, err := svc.Record(context.Background(), "", []domain.CommandEntry{{SessionID: "session-2", Timestamp: time.Now(), Command: "id"}})
	if err != nil || n != 1 || last["session-2"] != 7 {
		t.Fatalf("Record = %d, %v", n, err)
	}
	if repo.delivered != 1 || repo.retried != 0 {
		t.Fatalf("delivered=%d retry=%d", repo.delivered, repo.retried)
	}
}

// A sender that names its batch must name it properly; what it names reaches the store as it is (ADR-0245).
func TestRecordNamesItsBatch(t *testing.T) {
	const id = "00112233445566778899aabbccddeeff"
	batch := []domain.CommandEntry{{SessionID: "s", Timestamp: time.Now(), Command: "id"}}
	repo := &checkpointRepo{InMemoryStore: infrastructure.NewInMemoryStore()}
	svc := NewRecorderService(repo, &fakeAuthz{}, &checkpointAudit{})
	for _, bad := range []string{"1", id[:31], id + "0", strings.ToUpper(id), id[:31] + "g", id + "\n", "00112233-4455-6677-8899-aabbccddeeff"} {
		if _, _, err := svc.Record(context.Background(), bad, batch); !errors.Is(err, domain.ErrInvalidEntry) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	for _, good := range []string{id, ""} {
		if _, _, err := svc.Record(context.Background(), good, batch); err != nil || repo.requestID != good {
			t.Errorf("%q: the store got %q, %v", good, repo.requestID, err)
		}
	}
	if !svc.KnowsRequestIDs() || NewRecorderService(infrastructure.NewInMemoryStore(), &fakeAuthz{}, &checkpointAudit{}).KnowsRequestIDs() {
		t.Error("only a store with checkpoints recognises a batch")
	}
}
