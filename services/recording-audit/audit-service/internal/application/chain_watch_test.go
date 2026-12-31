package application

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
)

// pausedReads runs reading once the events of a snapshot are read, before what is compared with them.
type pausedReads struct {
	*infrastructure.InMemoryStore
	reading func()
}

func (p *pausedReads) Snapshot(ctx context.Context, read func(domain.ChainReader) error) error {
	return p.InMemoryStore.Snapshot(ctx, func(chain domain.ChainReader) error { return read(pausedChain{chain, p}) })
}

type pausedChain struct {
	domain.ChainReader
	store *pausedReads
}

func (c pausedChain) EventsFrom(ctx context.Context, id string, visit func(*domain.Event) error) error {
	err := c.ChainReader.EventsFrom(ctx, id, visit)
	if reading := c.store.reading; reading != nil {
		c.store.reading = nil
		reading()
	}
	return err
}

// A month that leaves the database — before a line, or while a full check reads — is not a cut. An
// archive altered since is (ADR-0248).
func TestChainWatch_AnArchivedMonthIsNotACut(t *testing.T) {
	ctx := context.Background()
	line := 0
	record := func(svc *AuditService) error {
		line++
		_, err := svc.EmitRecordingCheckpoint(ctx, "command-recorder", RecordingCheckpoint{Version: 1, RecordingKind: "command",
			OperationID: fmt.Sprintf("op-%d", line), SessionID: "s-1", LastSequence: int64(line), HeadMAC: make([]byte, 32)})
		return err
	}
	check := func(svc *AuditService) error { _, err := svc.CheckWholeChain(ctx); return err }
	event := func(t *testing.T, svc *AuditService) {
		t.Helper()
		if _, err := svc.EmitEventAs(ctx, "session-broker", "alice", "session.started", "session", "s-1", true); err != nil {
			t.Fatal(err)
		}
	}
	// setup: a month that is due, whose last event is the mark.
	setup := func(t *testing.T) (svc *AuditService, store *pausedReads, dir string) {
		dir = t.TempDir()
		archives, err := infrastructure.NewFileArchiver(dir)
		if err != nil {
			t.Fatal(err)
		}
		store = &pausedReads{InMemoryStore: infrastructure.NewInMemoryStore()}
		svc = NewAuditService(store).WithAnchors(&memoryAnchors{}).WithArchive(archives, 1)
		svc.now = func() time.Time { return time.Now().AddDate(0, -3, 0) }
		for range 3 {
			event(t, svc)
		}
		if err := record(svc); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Anchor(ctx); err != nil {
			t.Fatal(err)
		}
		svc.now = time.Now
		return svc, store, dir
	}
	archive := func(t *testing.T, svc *AuditService) string {
		t.Helper()
		names, err := svc.ArchiveDue(ctx)
		if err != nil || len(names) != 1 {
			t.Fatalf("archived %v: %v", names, err)
		}
		return names[0]
	}
	t.Run("the mark left with its month", func(t *testing.T) {
		svc, _, dir := setup(t)
		path := filepath.Join(dir, archive(t, svc))
		for range 2 {
			if err := record(svc); err != nil {
				t.Fatalf("a line after the archive: %v", err)
			}
		}
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, bytes.Replace(content, []byte("alice"), []byte("clara"), 1), 0o600); err != nil {
			t.Fatal(err)
		}
		if check(svc) == nil || record(svc) == nil {
			t.Error("an altered archive was verified")
		}
	})
	t.Run("the month leaves, and the head is anchored, while a full check reads", func(t *testing.T) {
		svc, store, _ := setup(t)
		store.reading = func() {
			archive(t, svc)
			event(t, svc)
			if wrote, err := svc.Anchor(ctx); err != nil || !wrote {
				t.Errorf("anchor: %v, %v", wrote, err)
			}
		}
		for range 2 {
			if err := check(svc); err != nil {
				t.Fatalf("a sound chain: %v", err)
			}
		}
		if err := record(svc); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("the events of the month are gone and no archive holds the last one", func(t *testing.T) {
		svc, store, _ := setup(t)
		if err := store.DeleteThrough(ctx, svc.watch.mark.id, 4); err != nil {
			t.Fatal(err)
		}
		if record(svc) == nil {
			t.Error("a line was recorded")
		}
	})
}

// A line recorded while a full check reads leaves the mark further than that check: it stays there.
func TestChainWatch_AFullCheckNeverMovesTheMarkBack(t *testing.T) {
	ctx := context.Background()
	store := &pausedReads{InMemoryStore: infrastructure.NewInMemoryStore()}
	svc := NewAuditService(store)
	record := func(n int64) {
		t.Helper()
		if _, err := svc.EmitRecordingCheckpoint(ctx, "command-recorder", RecordingCheckpoint{Version: 1, RecordingKind: "command",
			OperationID: fmt.Sprintf("op-%d", n), SessionID: "s-1", LastSequence: n, HeadMAC: make([]byte, 32)}); err != nil {
			t.Fatal(err)
		}
	}
	record(1)
	var reached string
	store.reading = func() { record(2); reached = svc.watch.mark.id }
	if _, err := svc.CheckWholeChain(ctx); err != nil {
		t.Fatal(err)
	}
	if svc.watch.mark.id != reached {
		t.Errorf("the mark is at %s, want %s", svc.watch.mark.id, reached)
	}
}

// A chain rewritten from its first event in a format without a key links from end to end. Even with no
// anchor, the event that was verified last says that it is another one.
func TestChainWatch_AChainRewrittenWithoutAKeyIsNotTheOneThatWasVerified(t *testing.T) {
	ctx := context.Background()
	store := infrastructure.NewInMemoryStore()
	svc := NewAuditService(store)
	emitN(t, svc, 3)
	if err := svc.checkWholeChain(ctx); err != nil {
		t.Fatal(err)
	}
	events, _ := store.All(ctx)
	var prev []byte
	for _, e := range events {
		e.ResourceID, e.PrevHash, e.HashVersion, e.Emitter, e.KeyID = "s_forged", prev, domain.HashV2, "", ""
		e.Hash = computeHashV2(e)
		prev = e.Hash
	}
	if err := svc.VerifyChain(ctx); err != nil {
		t.Fatalf("the rewritten chain is meant to be sound in itself: %v", err)
	}
	if svc.checkWholeChain(ctx) == nil {
		t.Error("the full check verified it")
	}
}

// stoppedAtTheEnd cancels its caller once the last event is read.
type stoppedAtTheEnd struct {
	*infrastructure.InMemoryStore
	stop context.CancelFunc
}

func (s stoppedAtTheEnd) Snapshot(ctx context.Context, read func(domain.ChainReader) error) error {
	return s.InMemoryStore.Snapshot(ctx, func(r domain.ChainReader) error { return read(stoppedReader{r, s.stop}) })
}

type stoppedReader struct {
	domain.ChainReader
	stop context.CancelFunc
}

func (r stoppedReader) EventsFrom(ctx context.Context, id string, visit func(*domain.Event) error) error {
	defer r.stop()
	return r.ChainReader.EventsFrom(ctx, id, visit)
}

func TestVerifyChain_StoppedBeforeTheAnchorsIsNoVerdict(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	svc := NewAuditService(stoppedAtTheEnd{infrastructure.NewInMemoryStore(), stop})
	emitN(t, svc, 2)
	if err := svc.VerifyChain(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want the cancellation", err)
	}
}
