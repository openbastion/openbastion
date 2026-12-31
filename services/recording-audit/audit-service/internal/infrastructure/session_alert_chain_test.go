package infrastructure_test

import (
	"context"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
)

// readCount counts the events read from the chain, and tells when a full check reads it.
type readCount struct {
	*infrastructure.PostgresStore
	events, fulls int
}

func (s *readCount) EventsFrom(ctx context.Context, id string, visit func(*domain.Event) error) error {
	return s.PostgresStore.EventsFrom(ctx, id, func(e *domain.Event) error { s.events++; return visit(e) })
}

func (s *readCount) Snapshot(ctx context.Context, read func(domain.ChainReader) error) error {
	s.fulls++
	return s.PostgresStore.Snapshot(ctx, read)
}

func (s *readCount) All(ctx context.Context) ([]*domain.Event, error) {
	s.fulls++
	return s.PostgresStore.All(ctx)
}

func (w *watched) refused(svc *application.AuditService) {
	w.t.Helper()
	_, err := svc.EmitEventAs(context.Background(), "ssh-proxy", "alice", "session.command_refused", "session", "s-1", false)
	w.must(err)
}

func (w *watched) detect(svc *application.AuditService) (int, error) {
	w.exec(`UPDATE session_alert_detection_outbox SET next_attempt_at = now() - interval '1 second'`)
	return svc.ProcessSessionAlertDetections(context.Background(), 32)
}

func (w *watched) sessionAlerts() (n int) {
	w.t.Helper()
	w.must(w.db.QueryRow(`SELECT count(*) FROM session_alerts`).Scan(&n))
	return
}

// ADR-0249 §10: what an alert costs does not follow the age of the chain.
func TestPostgresStore_AnAlertDoesNotReadTheWholeChain(t *testing.T) {
	w := newWatched(t)
	store := &readCount{PostgresStore: infrastructure.NewPostgresStore(w.db)}
	svc := w.start(store)
	for range 300 {
		w.event(svc)
	}
	_, err := svc.CheckWholeChain(context.Background())
	w.must(err)
	for i := range 3 {
		w.refused(svc)
		store.events, store.fulls = 0, 0
		if n, err := w.detect(svc); err != nil || n != 1 {
			t.Fatalf("%d alerts, %v", n, err)
		}
		if store.fulls != 0 || store.events > 5 {
			t.Errorf("alert %d: %d events read, %d whole reads", i, store.events, store.fulls)
		}
	}
	w.must(svc.VerifyChain(context.Background()))
}

// A command refused in a loop leaves a gap between two alerts for whoever waits.
func TestPostgresStore_AnAlertBatchDoesNotKeepTheChain(t *testing.T) {
	w := newWatched(t)
	for range 32 {
		w.refused(w.svc)
	}
	done := make(chan error, 1)
	go func() { _, err := w.detect(w.svc); done <- err }()
	eventually(t, "a first alert", func() bool { return w.sessionAlerts() > 0 })
	w.event(w.svc)
	between := w.sessionAlerts()
	w.must(<-done)
	if between == 32 {
		t.Error("an event waited for the whole batch")
	}
	if got := w.sessionAlerts(); got != 32 {
		t.Errorf("%d alerts, want 32", got)
	}
}

// What whoever writes to the database changes never becomes an alert, and the alert is not lost.
func TestPostgresStore_AnAlertNeedsAVerifiedChain(t *testing.T) {
	for name, attack := range map[string]struct {
		statement, repair string
		old               bool // only a full check says so
	}{
		"the source names someone else": {`UPDATE audit_events SET actor_id = 'mallory' WHERE seq = 4`, `UPDATE audit_events SET actor_id = 'alice' WHERE seq = 4`, false},
		"the source is another session": {`UPDATE audit_events SET resource_id = 's-9' WHERE seq = 4`, `UPDATE audit_events SET resource_id = 's-1' WHERE seq = 4`, false},
		"an event after it is changed":  {`UPDATE audit_events SET actor_id = 'mallory' WHERE seq = 5`, `UPDATE audit_events SET actor_id = 'alice' WHERE seq = 5`, false},
		"an old event is changed":       {`UPDATE audit_events SET actor_id = 'mallory' WHERE seq = 2`, `UPDATE audit_events SET actor_id = 'alice' WHERE seq = 2`, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWatched(t)
			for range 3 {
				w.event(w.svc)
			}
			w.must(w.check())
			w.refused(w.svc)
			w.event(w.svc)
			w.exec(attack.statement)
			if attack.old && w.check() == nil {
				t.Fatal("the full check verified an altered chain")
			}
			if n, err := w.detect(w.svc); err == nil || n != 0 || w.sessionAlerts() != 0 {
				t.Fatalf("%d alerts on an altered chain, %v", n, err)
			}
			w.exec(attack.repair)
			w.must(w.check())
			if n, err := w.detect(w.svc); err != nil || n != 1 {
				t.Fatalf("the alert is lost: %d, %v", n, err)
			}
		})
	}
}

// The mark may be past the source: its own signature is what says that it was not changed since.
func TestPostgresStore_AnAlertVerifiesItsOwnSource(t *testing.T) {
	for name, statement := range map[string]string{
		"changed": `UPDATE audit_events SET actor_id = 'mallory' WHERE seq = 2`,
		// Version 1 needs no key (ADR-0026), and without its emitter the event would match no rule.
		"signed without a key": `UPDATE audit_events SET hash_version = 1, details = '{}', chain_key_id = '', emitter = '',
			hash = sha256(prev_hash || convert_to(id || 'mallory' || action || resource_type || resource_id, 'UTF8') || '\x00' || int8send((extract(epoch FROM ts) * 1000000000)::bigint)),
			actor_id = 'mallory' WHERE seq = 2`,
		"deleted": `ALTER TABLE session_alert_detection_outbox DROP CONSTRAINT session_alert_detection_outbox_source_event_fk; DELETE FROM audit_events WHERE seq = 2`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWatched(t)
			w.event(w.svc)
			w.refused(w.svc)
			w.event(w.svc)
			w.must(w.check())
			w.exec(statement)
			if n, err := w.detect(w.svc); err == nil || n != 0 || w.sessionAlerts() != 0 {
				t.Fatalf("%d alerts from an altered source, %v", n, err)
			}
			var left int
			w.must(w.db.QueryRow(`SELECT count(*) FROM session_alert_detection_outbox`).Scan(&left))
			if left != 1 {
				t.Error("the alert is no longer waiting")
			}
		})
	}
}

// verify-chain verifies on its own, whatever the last full check said, and keeps no event.
func TestPostgresStore_VerifyChainReadsAsItGoes(t *testing.T) {
	w := newWatched(t)
	store := &readCount{PostgresStore: infrastructure.NewPostgresStore(w.db)}
	svc := w.start(noAll{store, t})
	for range 5 {
		w.event(svc)
	}
	_, err := svc.CheckWholeChain(context.Background())
	w.must(err)
	w.must(svc.VerifyChain(context.Background()))
	w.exec(`UPDATE audit_events SET actor_id = 'mallory' WHERE seq = 3`)
	if err := svc.VerifyChain(context.Background()); err == nil || !strings.Contains(err.Error(), "tampered") {
		t.Fatalf("an altered chain verified: %v", err)
	}
}

type noAll struct {
	*readCount
	t *testing.T
}

func (s noAll) All(context.Context) ([]*domain.Event, error) {
	s.t.Error("the whole chain was loaded")
	return nil, nil
}
