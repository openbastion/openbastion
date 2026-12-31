package infrastructure_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
)

// watched is an Audit Service on a real PostgreSQL, and what whoever writes to that database can do.
type watched struct {
	t       *testing.T
	db      *sql.DB
	keys    *application.ChainKeys
	anchors *infrastructure.FileAnchorSink
	svc     *application.AuditService
	lines   int
}

func newWatched(t *testing.T) *watched {
	t.Helper()
	keys, err := application.ParseChainKeys(strings.Repeat("5a", 32), "")
	if err != nil {
		t.Fatal(err)
	}
	anchors, err := infrastructure.NewFileAnchorSink(filepath.Join(t.TempDir(), "anchors.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	w := &watched{t: t, db: ownDatabase(t), keys: keys, anchors: anchors}
	w.svc = w.start(infrastructure.NewPostgresStore(w.db))
	return w
}

// start is a process that has just started on this database.
func (w *watched) start(store application.Store) *application.AuditService {
	return application.NewAuditService(store).WithChainKeys(w.keys).WithAnchors(w.anchors)
}

func (w *watched) line(svc *application.AuditService) error {
	w.lines++
	err := w.send(svc)
	if err != nil && !errors.Is(err, domain.ErrRecordingCheckpointUnavailable) {
		w.t.Fatalf("a refused line must say that the audit is unavailable: %v", err)
	}
	return err
}

// send sends the last line again.
func (w *watched) send(svc *application.AuditService) error {
	_, err := svc.EmitRecordingCheckpoint(context.Background(), "command-recorder", application.RecordingCheckpoint{Version: 1, RecordingKind: "command",
		OperationID: fmt.Sprintf("op-%d", w.lines), SessionID: "s-1", LastSequence: int64(w.lines), HeadMAC: bytes.Repeat([]byte{byte(w.lines)}, 32)})
	return err
}

func (w *watched) event(svc *application.AuditService) {
	w.t.Helper()
	if _, err := svc.EmitEventAs(context.Background(), "session-broker", "alice", "session.started", "session", "s-1", true); err != nil {
		w.t.Fatal(err)
	}
}

func (w *watched) must(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}

func (w *watched) exec(statement string, args ...any) {
	w.t.Helper()
	_, err := w.db.Exec(statement, args...)
	w.must(err)
}

func (w *watched) check() error {
	_, err := w.svc.CheckWholeChain(context.Background())
	return err
}

func (w *watched) alerts() (reasons []string) {
	w.t.Helper()
	rows, err := w.db.Query(`SELECT details::jsonb->>'reason' FROM audit_events WHERE action = $1 ORDER BY seq`, application.ActionChainUnverified)
	w.must(err)
	defer rows.Close()
	for rows.Next() {
		var reason string
		w.must(rows.Scan(&reason))
		reasons = append(reasons, reason)
	}
	return
}

// The table of ADR-0248: what whoever writes to the database changes is refused by the next line when
// it is recent, by the next full check when it is old. The chain: six old events, a line, two events.
func TestPostgresStore_AnAlteredChainStopsTheRecording(t *testing.T) {
	const forge = `INSERT INTO audit_events (id, ts, action, resource_type, resource_id, details, success, prev_hash, hash, hash_version, emitter, chain_key_id)
		SELECT 'forged', ts, 'session.started', resource_type, resource_id, details, success, hash, sha256('forged'), hash_version, emitter, chain_key_id FROM audit_events ORDER BY seq DESC LIMIT 1`
	for name, attack := range map[string]struct {
		statement string
		old       bool
	}{
		"the end of the chain is cut": {`DELETE FROM audit_events WHERE seq > 6`, false},
		"the last line is deleted":    {`DELETE FROM audit_events WHERE seq = 7`, false},
		"the last line is modified":   {`UPDATE audit_events SET resource_id = 's-2' WHERE seq = 7`, false},
		// Version 1 needs no key (ADR-0026): whoever writes to the database can compute it.
		"the end is rewritten without a key": {`WITH cut AS (DELETE FROM audit_events WHERE seq > 7)
			UPDATE audit_events SET hash_version = 1, emitter = '', chain_key_id = '', details = '{}', hash = sha256(prev_hash || convert_to(id || coalesce(actor_id, '')
				|| action || resource_type || resource_id, 'UTF8') || '\x01' || int8send((extract(epoch FROM ts) * 1000000000)::bigint)) WHERE seq = 7`, false},
		"a recent event is modified":     {`UPDATE audit_events SET actor_id = 'mallory' WHERE seq = 8`, false},
		"a recent event is deleted":      {`DELETE FROM audit_events WHERE seq = 8`, false},
		"two recent events are swapped":  {`UPDATE audit_events SET seq = CASE seq WHEN 8 THEN 90 ELSE 80 END WHERE seq IN (8, 9)`, false},
		"an event is forged at the end":  {forge, false},
		"an old event is modified":       {`UPDATE audit_events SET actor_id = 'mallory' WHERE seq = 3`, true},
		"an old event is deleted":        {`DELETE FROM audit_events WHERE seq = 3`, true},
		"the start of the chain is cut":  {`DELETE FROM audit_events WHERE seq <= 3`, true},
		"an old event is inserted":       {strings.Replace(strings.Replace(forge, "(id,", "(seq, id,", 1), "SELECT ", "SELECT 0, ", 1), true},
		"an old event cannot be decoded": {`UPDATE audit_events SET details = '["x"]' WHERE seq = 3`, true},
		"two old events are swapped":     {`UPDATE audit_events SET seq = CASE seq WHEN 3 THEN -1 ELSE -2 END WHERE seq IN (3, 4)`, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWatched(t)
			for range 6 {
				w.event(w.svc)
			}
			w.must(w.line(w.svc))
			w.event(w.svc)
			w.event(w.svc)
			w.exec(attack.statement)

			err := w.line(w.svc)
			if attack.old {
				w.must(err) // the price of ADR-0248: nothing says so before the next full check
				if err := w.check(); err == nil {
					t.Fatal("the full check verified an altered chain")
				}
				err = w.line(w.svc)
			}
			if err == nil {
				t.Fatal("a line was recorded on an altered chain")
			}
			if again := w.check(); again == nil {
				t.Error("the next full check verified an altered chain")
			}
			if w.line(w.svc) == nil {
				t.Error("a line was recorded after that check")
			}
			if got := w.alerts(); len(got) != 1 || got[0] != "altered" {
				t.Errorf("alerts %v, want one for this episode", got)
			}
		})
	}
}

// Once the chain verifies again, recording resumes without a restart, and what comes next is another
// episode.
func TestPostgresStore_RecordingResumesWhenTheChainVerifiesAgain(t *testing.T) {
	w := newWatched(t)
	for range 3 {
		w.event(w.svc)
	}
	w.must(w.line(w.svc))
	for episode := 1; episode <= 2; episode++ {
		w.exec(`UPDATE audit_events SET actor_id = 'mallory' WHERE seq = 2`)
		if w.check() == nil || w.line(w.svc) == nil {
			t.Fatal("an altered chain was accepted")
		}
		w.exec(`UPDATE audit_events SET actor_id = 'alice' WHERE seq = 2`)
		if w.line(w.svc) == nil {
			t.Fatal("a line was recorded before a full check succeeded")
		}
		w.must(w.check())
		w.must(w.line(w.svc))
		if got := w.alerts(); len(got) != episode {
			t.Fatalf("%d alerts after %d episodes", len(got), episode)
		}
	}
	w.must(w.svc.VerifyChain(context.Background()))
}

// The loop itself finds an altered event on a service nobody uses, and says so once.
func TestPostgresStore_TheChainIsVerifiedEvenAtRest(t *testing.T) {
	w := newWatched(t)
	for range 3 {
		w.event(w.svc)
	}
	w.svc.WithFullCheck(200 * time.Millisecond)
	ctx, stop := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { defer close(stopped); w.svc.WatchChain(ctx, t.Logf) }()
	defer func() { stop(); <-stopped }()
	time.Sleep(500 * time.Millisecond)
	if got := w.alerts(); len(got) != 0 {
		t.Fatalf("alerts %v on a sound chain", got)
	}
	w.exec(`UPDATE audit_events SET actor_id = 'mallory' WHERE seq = 2`)
	altered := time.Now()
	for len(w.alerts()) == 0 {
		if time.Since(altered) > 5*time.Second {
			t.Fatal("nobody was told")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if w.line(w.svc) == nil {
		t.Error("a line was recorded")
	}
}

// failingReads is a database that no longer answers a read of the chain.
type failingReads struct {
	*infrastructure.PostgresStore
	fail bool
}

func (f *failingReads) Snapshot(ctx context.Context, read func(domain.ChainReader) error) error {
	if f.fail {
		return fmt.Errorf("%w: down", domain.ErrAuditStoreUnavailable)
	}
	return f.PostgresStore.Snapshot(ctx, read)
}

// A full check that cannot read says nothing of the chain: recording goes on, for three delays.
func TestPostgresStore_WithoutAFullCheckForTooLongNothingIsRecorded(t *testing.T) {
	w := newWatched(t)
	store := &failingReads{PostgresStore: infrastructure.NewPostgresStore(w.db)}
	w.svc = w.start(store).WithFullCheck(400 * time.Millisecond)
	w.event(w.svc)
	w.must(w.check())
	began := time.Now()
	store.fail = true
	if w.check() == nil {
		t.Fatal("a chain that was not read was verified")
	}
	w.must(w.line(w.svc))
	for w.line(w.svc) == nil {
		if time.Since(began) > 5*time.Second {
			t.Fatal("lines are recorded although the chain is never verified")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if took := time.Since(began); took < time.Second {
		t.Errorf("refused after %v, before three delays", took)
	}
	for range 2 {
		if w.check() == nil {
			t.Fatal("a chain that was not read was verified")
		}
	}
	if got := w.alerts(); len(got) != 1 || got[0] != "late" {
		t.Errorf("alerts %v, want one that says late", got)
	}
	store.fail = false
	w.must(w.check())
	w.must(w.line(w.svc))
}

// After a restart, the last anchor lets lines be recorded at once: what follows it is verified, what
// precedes it waits for the first full check. An anchor that is absent or forged lets nothing through.
func TestPostgresStore_AfterARestartTheLastAnchorIsTheFirstMark(t *testing.T) {
	ctx := context.Background()
	prepare := func(t *testing.T) *watched {
		w := newWatched(t)
		for range 3 {
			w.event(w.svc)
		}
		return w
	}
	anchored := func(t *testing.T) *watched {
		w := prepare(t)
		if wrote, err := w.svc.Anchor(ctx); err != nil || !wrote {
			t.Fatalf("anchor: %v, %v", wrote, err)
		}
		w.event(w.svc)
		return w
	}
	restarted := func(w *watched) error {
		w.svc = w.start(infrastructure.NewPostgresStore(w.db))
		return w.line(w.svc)
	}
	t.Run("the chain before the anchor was altered", func(t *testing.T) {
		w := anchored(t)
		w.exec(`UPDATE audit_events SET actor_id = 'mallory' WHERE seq = 1`)
		w.must(restarted(w))
		if w.check() == nil || w.line(w.svc) == nil {
			t.Error("the first full check verified an altered chain")
		}
	})
	t.Run("the chain after the anchor was altered", func(t *testing.T) {
		w := anchored(t)
		w.exec(`UPDATE audit_events SET actor_id = 'mallory' WHERE seq = 4`)
		if restarted(w) == nil {
			t.Error("a line was recorded")
		}
	})
	t.Run("the anchored event is gone", func(t *testing.T) {
		w := anchored(t)
		w.exec(`DELETE FROM audit_events WHERE seq >= 3`)
		if restarted(w) == nil {
			t.Error("a line was recorded")
		}
	})
	t.Run("no anchor", func(t *testing.T) {
		w := prepare(t)
		w.exec(`UPDATE audit_events SET actor_id = 'mallory' WHERE seq = 1`)
		if restarted(w) == nil {
			t.Error("a line was recorded before the first full check")
		}
	})
	t.Run("a forged anchor", func(t *testing.T) {
		w := prepare(t)
		var id string
		var hash []byte
		w.must(w.db.QueryRow(`SELECT id, hash FROM audit_events WHERE seq = 3`).Scan(&id, &hash))
		w.must(w.anchors.Append(ctx, domain.Anchor{EventID: id, Hash: hash, At: time.Now().UTC().Truncate(time.Microsecond), KeyID: w.keys.CurrentID(), MAC: make([]byte, 32)}))
		if restarted(w) == nil {
			t.Error("a line was recorded")
		}
	})
	t.Run("a sound chain without an anchor", func(t *testing.T) {
		w := prepare(t)
		w.must(restarted(w))
	})
}

// The two processes of an update: each verifies what the other wrote, and the chain still verifies.
func TestPostgresStore_TwoAuditServicesEachVerifyWhatTheOtherWrites(t *testing.T) {
	w := newWatched(t)
	other := w.start(infrastructure.NewPostgresStore(w.db))
	for range 5 {
		w.must(w.line(w.svc))
		w.must(w.line(other))
		w.event(other)
	}
	w.exec(`UPDATE audit_events SET actor_id = 'mallory' WHERE seq = (SELECT max(seq) FROM audit_events)`)
	if w.line(w.svc) == nil {
		t.Error("a line was recorded over what the other process is said to have written")
	}
	w.exec(`UPDATE audit_events SET actor_id = 'alice' WHERE actor_id = 'mallory'`)
	w.must(w.check())
	w.must(w.line(w.svc))
	w.must(w.line(other))
	w.must(w.svc.VerifyChain(context.Background()))
}

// A line sent again is acknowledged by its own signed event, not by the table of operations.
func TestPostgresStore_ALineSentAgainNeedsItsSignedEvent(t *testing.T) {
	w := newWatched(t)
	w.must(w.line(w.svc))
	again := func() error { return w.send(w.svc) }
	w.must(again())
	w.event(w.svc)
	w.must(again())
	w.exec(`UPDATE audit_events SET actor_id = 'mallory' WHERE seq = 1`)
	if err := again(); !errors.Is(err, domain.ErrRecordingCheckpointConflict) {
		t.Errorf("its event altered: %v, want a conflict", err)
	}
	w.exec(`UPDATE audit_events SET actor_id = NULL WHERE seq = 1`)
	w.must(again())
	w.exec(`UPDATE recording_checkpoint_idempotency SET audit_event_id = (SELECT id FROM audit_events WHERE action = 'session.started')`)
	if err := again(); !errors.Is(err, domain.ErrRecordingCheckpointConflict) {
		t.Errorf("another event: %v, want a conflict", err)
	}
	w.exec(`UPDATE recording_checkpoint_idempotency SET audit_event_id = 'evt_none'`)
	if err := again(); !errors.Is(err, domain.ErrRecordingCheckpointConflict) {
		t.Errorf("no event: %v, want a conflict", err)
	}
}
