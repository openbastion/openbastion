package application

import (
	"context"
	"errors"
	"testing"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
)

// overtaken is a store another process appends to between this one's read of the head and its write.
type overtaken struct {
	*infrastructure.InMemoryStore
	other *AuditService
	times int // how many writes are overtaken
	tries int
}

func (s *overtaken) Append(ctx context.Context, e *domain.Event) error {
	s.tries++
	if s.tries <= s.times {
		if _, err := s.other.EmitEvent(ctx, "other", "session.started", "session", "theirs", true); err != nil {
			return err
		}
	}
	return s.InMemoryStore.Append(ctx, e)
}

func TestEmitEvent_IsSignedAgainOnTheHeadAnotherProcessWrote(t *testing.T) {
	ctx := context.Background()
	memory := infrastructure.NewInMemoryStore()
	other := NewAuditService(memory)
	store := &overtaken{InMemoryStore: memory, other: other, times: 3}
	svc := NewAuditService(store).WithChainKeys(other.keys)
	e, err := svc.EmitEvent(ctx, "alice", "session.started", "session", "ours", true)
	if err != nil {
		t.Fatal(err)
	}
	all, _ := memory.All(ctx)
	if len(all) != 4 || all[3].ID != e.ID || store.tries != 4 {
		t.Fatalf("%d events, %d tries", len(all), store.tries)
	}
	if err := svc.VerifyChain(ctx); err != nil {
		t.Fatal(err)
	}
}

// Overtaken for ever, the event is refused and its caller told: never a loop without end.
func TestEmitEvent_GivesUpWhenAlwaysOvertaken(t *testing.T) {
	memory := infrastructure.NewInMemoryStore()
	other := NewAuditService(memory)
	store := &overtaken{InMemoryStore: memory, other: other, times: 1 << 30}
	svc := NewAuditService(store).WithChainKeys(other.keys)
	if _, err := svc.EmitEvent(context.Background(), "alice", "session.started", "session", "ours", true); !errors.Is(err, domain.ErrChainHeadMoved) {
		t.Fatalf("%v, want ErrChainHeadMoved", err)
	}
	if store.tries != maxChainAttempts {
		t.Fatalf("%d tries, want %d", store.tries, maxChainAttempts)
	}
}

// Any other failure is not tried again: the store may have written.
func TestEmitEvent_AnotherFailureIsNotTriedAgain(t *testing.T) {
	calls := 0
	svc := NewAuditService(infrastructure.NewInMemoryStore())
	_, err := svc.extendChain(context.Background(), "", "alice", "session.started", "session", "s", nil, true, func(*domain.Event) error {
		calls++
		return errors.New("connection lost")
	})
	if err == nil || calls != 1 {
		t.Fatalf("%v after %d calls", err, calls)
	}
}
