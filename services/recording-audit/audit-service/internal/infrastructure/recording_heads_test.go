package infrastructure_test

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
)

// replay is a Recorder that asks to serve the recording of w.line, up to its line n.
func (w *watched) replay(svc *application.AuditService, n int) error {
	return svc.VerifyRecordingCheckpoint(context.Background(), "command-recorder", "command", "s-1", int64(n), bytes.Repeat([]byte{byte(n)}, 32))
}

func (w *watched) wants(what string, got, want error) {
	w.t.Helper()
	if !errors.Is(got, want) {
		w.t.Errorf("%s: %v, want %v", what, got, want)
	}
}

// A proof deleted from the database does not let a shortened recording be served (ADR-0248).
func TestPostgresStore_AShortenedRecordingIsNeverServed(t *testing.T) {
	for name, attack := range map[string]string{
		"the last proof is deleted":           `DELETE FROM audit_events WHERE seq = 4`,
		"the last proof and what follows":     `DELETE FROM audit_events WHERE seq >= 4`,
		"every proof is deleted":              `DELETE FROM audit_events WHERE action = 'recording.checkpoint'`,
		"the last proof is given to another":  `UPDATE audit_events SET resource_id = 's-2' WHERE seq = 4`,
		"the last proof is said to be older":  `UPDATE audit_events SET details = jsonb_set(details::jsonb, '{last_sequence}', '"1"') WHERE seq = 4`,
		"the last proof is no longer a proof": `UPDATE audit_events SET action = 'session.started' WHERE seq = 4`,
	} {
		t.Run(name, func(t *testing.T) {
			w := newWatched(t)
			for range 4 {
				w.must(w.line(w.svc))
			}
			w.event(w.svc)
			w.must(w.replay(w.svc, 4))
			w.wants("a shortened recording", w.replay(w.svc, 3), domain.ErrRecordingCheckpointMismatch)

			w.exec(attack)
			if w.replay(w.svc, 3) == nil {
				t.Error("the shortened recording is served")
			}
			w.svc = w.start(infrastructure.NewPostgresStore(w.db))
			_ = w.check()
			// Without the anchors, nothing else tells after a restart that the end was cut (ADR-0028).
			if err := w.replay(w.svc, 3); err == nil && name != "the last proof and what follows" {
				t.Error("the shortened recording is served after a restart")
			}
		})
	}
}

// After a restart, replay waits for the whole chain: a line does not (ADR-0248).
func TestPostgresStore_AfterARestartReplayWaitsForTheWholeChain(t *testing.T) {
	w := newWatched(t)
	w.must(w.line(w.svc))
	w.must(w.line(w.svc))
	if wrote, err := w.svc.Anchor(context.Background()); err != nil || !wrote {
		t.Fatalf("anchor: %v, %v", wrote, err)
	}
	store := &failingReads{PostgresStore: infrastructure.NewPostgresStore(w.db), fail: true}
	w.svc = w.start(store)
	w.must(w.line(w.svc))
	w.wants("before the first full check", w.replay(w.svc, 3), domain.ErrRecordingCheckpointUnavailable)
	store.fail = false
	w.must(w.replay(w.svc, 3))
	store.fail = true // the whole chain is not read again
	w.must(w.line(w.svc))
	w.must(w.replay(w.svc, 4))

	w.exec(`UPDATE audit_events SET actor_id = 'mallory' WHERE seq = 1`)
	w.svc = w.start(infrastructure.NewPostgresStore(w.db))
	w.wants("an altered chain", w.replay(w.svc, 4), domain.ErrRecordingCheckpointUnavailable)
}

// What another Audit Service proves counts here at once.
func TestPostgresStore_ReplayKnowsTheLinesOfAnotherAuditService(t *testing.T) {
	w := newWatched(t)
	other := w.start(infrastructure.NewPostgresStore(w.db))
	w.must(w.line(w.svc))
	w.must(w.replay(w.svc, 1))
	w.must(w.line(other))
	w.must(w.replay(w.svc, 2))
	w.wants("the end before", w.replay(w.svc, 1), domain.ErrRecordingCheckpointMismatch)
	w.must(w.line(other))
	w.must(w.check()) // not a replay: it brings the mark further, and must not lose the line
	w.must(w.replay(w.svc, 3))
	w.wants("the end before", w.replay(w.svc, 2), domain.ErrRecordingCheckpointMismatch)
}

// An old event altered stops replay at the next full check, until the chain verifies again.
func TestPostgresStore_AnAlteredChainStopsReplay(t *testing.T) {
	w := newWatched(t)
	w.event(w.svc)
	w.must(w.line(w.svc))
	w.must(w.check())
	w.exec(`UPDATE audit_events SET actor_id = 'mallory' WHERE seq = 1`)
	if w.check() == nil {
		t.Fatal("an altered chain was verified")
	}
	w.wants("an altered chain", w.replay(w.svc, 1), domain.ErrRecordingCheckpointUnavailable)
	w.exec(`UPDATE audit_events SET actor_id = 'alice' WHERE seq = 1`)
	w.must(w.check())
	w.must(w.replay(w.svc, 1))
}
