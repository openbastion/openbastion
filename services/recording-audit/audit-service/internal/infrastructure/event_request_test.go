package infrastructure_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
)

const requestOne, requestTwo = "0123456789abcdef0123456789abcdef", "f0000000000000000000000000000001"

type countedAlerts struct{ n int }

func (c *countedAlerts) Notify(context.Context, domain.Event) { c.n++ }

// sent is one event as an emitter asks for it.
type sent struct {
	request, emitter, actor, action, kind, id string
	details                                   map[string]string
	success                                   bool
}

func (e sent) to(svc *application.AuditService) (*domain.Event, error) {
	return svc.EmitEventOnce(context.Background(), e.request, e.emitter, e.actor, e.action, e.kind, e.id, e.details, e.success)
}

func transfer() sent {
	return sent{requestOne, mtls.SSHProxy, "u_1", "session.sftp_transfer_started", "session", "s_1", map[string]string{"transfer_id": "t1", "path": "a"}, true}
}

// ADR-0247: an event sent again is the same event, and anything else under its name is refused.
func TestStores_AnEventSentAgainIsWrittenOnce(t *testing.T) {
	for name, store := range map[string]application.Store{
		"memory":   infrastructure.NewInMemoryStore(),
		"postgres": infrastructure.NewPostgresStore(ownDatabase(t)),
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			alerts := &countedAlerts{}
			svc := application.NewAuditService(store).WithAlertNotifier(alerts, false)
			events := func() int {
				t.Helper()
				all, err := store.All(ctx)
				if err != nil {
					t.Fatal(err)
				}
				return len(all)
			}
			first, err := transfer().to(svc)
			if err != nil {
				t.Fatal(err)
			}
			if first.Details["request_id"] != requestOne || first.Details["transfer_id"] != "t1" {
				t.Errorf("the signed event does not name its request: %v", first.Details)
			}
			if _, err := svc.EmitEvent(ctx, "u_2", "session.connect", "session", "s_2", true); err != nil { // no longer the head
				t.Fatal(err)
			}
			if again, err := transfer().to(svc); err != nil || again.ID != first.ID || events() != 2 {
				t.Fatalf("sent again: %+v (%v), %d events", again, err, events())
			}

			for what, change := range map[string]func(*sent){
				"another actor":    func(e *sent) { e.actor = "u_2" },
				"another action":   func(e *sent) { e.action = "session.sftp_transfer_failed" },
				"another kind":     func(e *sent) { e.kind = "account" },
				"another resource": func(e *sent) { e.id = "s_2" },
				"another outcome":  func(e *sent) { e.success = false },
				"another detail":   func(e *sent) { e.details["path"] = "b" },
				"one detail less":  func(e *sent) { delete(e.details, "path") },
			} {
				e := transfer()
				change(&e)
				if got, err := e.to(svc); !errors.Is(err, domain.ErrEventRequestConflict) || got != nil {
					t.Errorf("%s: %+v, %v", what, got, err)
				}
			}
			for what, change := range map[string]func(*sent){
				"no request":            func(e *sent) { e.request = "" },
				"short":                 func(e *sent) { e.request = "abc" },
				"capitals":              func(e *sent) { e.request = strings.ToUpper(e.request) },
				"a line more":           func(e *sent) { e.request += "\n" },
				"a detail of that name": func(e *sent) { e.details["request_id"] = requestOne },
				"sixteen details of its": func(e *sent) {
					for i := range 14 {
						e.details[fmt.Sprint("k", i)] = "v"
					}
				},
			} {
				e := transfer()
				change(&e)
				if _, err := e.to(svc); !errors.Is(err, domain.ErrInvalidEvent) {
					t.Errorf("%s: %v", what, err)
				}
			}
			if n := events(); n != 2 {
				t.Fatalf("%d events after what is refused, want 2", n)
			}

			other := transfer()
			other.emitter = mtls.DatabaseProxy
			if e, err := other.to(svc); err != nil || e.ID == first.ID {
				t.Errorf("another emitter's request of the same name: %+v, %v", e, err)
			}
			next := transfer()
			next.request = requestTwo
			if e, err := next.to(svc); err != nil || e.ID == first.ID {
				t.Errorf("the same event under another name: %+v, %v", e, err)
			}

			pushed := sent{requestTwo, mtls.PasswordVault, "", "vault.rotation_overdue", "account", "acc_1", nil, false}
			detected := sent{"d0000000000000000000000000000001", mtls.SessionBroker, "", "session.breakglass_requested", "session", "s_1", nil, true}
			for range 3 {
				for _, e := range []sent{pushed, detected} {
					if _, err := e.to(svc); err != nil {
						t.Fatal(err)
					}
				}
			}
			pending, err := store.(application.SessionAlertDetectionStore).PendingDetections(ctx, 10)
			if err != nil || len(pending) != 1 || alerts.n != 1 || events() != 6 {
				t.Errorf("sent three times: %d detections, %d alerts pushed, %d events (%v)", len(pending), alerts.n, events(), err)
			}
			if err := svc.VerifyChain(ctx); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestStores_AFullDetectionOutboxWritesNeitherTheEventNorItsRequest(t *testing.T) {
	for name, store := range map[string]application.Store{
		"memory":   infrastructure.NewInMemoryStore(),
		"postgres": infrastructure.NewPostgresStore(ownDatabase(t)),
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			e := &domain.Event{ID: "e1", Emitter: "x", Action: "a", ResourceType: "session", ResourceID: "s", Hash: []byte("h"), HashVersion: domain.HashV4, KeyID: "k"}
			once := store.(application.EventRequestStore)
			for _, max := range []int{0, 1} { // refused, and then taken: the refusal kept no trace of it
				written, _, err := once.AppendOnce(ctx, e, requestOne, &domain.Detection{CatalogVersion: "v1", MaxPending: max})
				if written != (max == 1) || errors.Is(err, domain.ErrSessionAlertOutboxFull) != (max == 0) {
					t.Fatalf("room for %d: %v, %v", max, written, err)
				}
			}
			// Known, it needs no room.
			if written, id, err := once.AppendOnce(ctx, e, requestOne, &domain.Detection{CatalogVersion: "v1", MaxPending: 1}); written || id != "e1" || err != nil {
				t.Errorf("sent again: %v %q %v", written, id, err)
			}
			stale := &domain.Event{ID: "e2", Emitter: "x", Action: "a", ResourceType: "session", ResourceID: "s", Hash: []byte("i"), HashVersion: domain.HashV4, KeyID: "k"}
			if written, _, err := once.AppendOnce(ctx, stale, requestTwo, nil); written || !errors.Is(err, domain.ErrChainHeadMoved) {
				t.Errorf("on a stale head: %v, %v", written, err)
			}
		})
	}
}

// Whoever writes in the database cannot make the service say that an event is in the chain when it is not.
func TestPostgresStore_AForgedRequestAcknowledgesNothing(t *testing.T) {
	ctx := context.Background()
	db := ownDatabase(t)
	svc := application.NewAuditService(infrastructure.NewPostgresStore(db))
	real, err := transfer().to(svc)
	if err != nil {
		t.Fatal(err)
	}
	twin := transfer()
	twin.request, twin.emitter = requestTwo, mtls.DatabaseProxy
	foreign, err := twin.to(svc)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	const wanted = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	for what, id := range map[string]string{"absent": "evt_nowhere", "empty": "", "the same transfer, already written": real.ID} {
		t.Run(what, func(t *testing.T) {
			exec(`DELETE FROM audit_event_requests WHERE request_id = $1`, wanted)
			exec(`INSERT INTO audit_event_requests (emitter, request_id, audit_event_id) VALUES ($1, $2, $3)`, mtls.SSHProxy, wanted, id)
			e := transfer()
			e.request = wanted
			if got, err := e.to(svc); !errors.Is(err, domain.ErrEventRequestConflict) || got != nil {
				t.Errorf("acknowledged on a forged row: %+v, %v", got, err)
			}
		})
	}
	t.Run("another emitter's event, of the same request and content", func(t *testing.T) {
		exec(`INSERT INTO audit_event_requests (emitter, request_id, audit_event_id) VALUES ($1, $2, $3)`, mtls.SSHProxy, requestTwo, foreign.ID)
		e := transfer()
		e.request = requestTwo
		if got, err := e.to(svc); !errors.Is(err, domain.ErrEventRequestConflict) || got != nil {
			t.Errorf("acknowledged on another emitter's event: %+v, %v", got, err)
		}
	})
	t.Run("a copy of a true event, rewritten to fit", func(t *testing.T) {
		exec(`INSERT INTO audit_events (id, ts, actor_id, action, resource_type, resource_id, details, success, prev_hash, hash, hash_version, emitter, chain_key_id)
			SELECT 'evt_forged', ts, actor_id, action, resource_type, resource_id, jsonb_set(details::jsonb, '{request_id}', to_jsonb($2::text)), success, prev_hash, hash, hash_version, emitter, chain_key_id
			FROM audit_events WHERE id = $1`, real.ID, wanted)
		exec(`UPDATE audit_event_requests SET audit_event_id = 'evt_forged' WHERE request_id = $1`, wanted)
		e := transfer()
		e.request = wanted
		if got, err := e.to(svc); !errors.Is(err, domain.ErrEventRequestConflict) || got != nil {
			t.Errorf("acknowledged on a forged event: %+v, %v", got, err)
		}
	})
	t.Run("the true event altered", func(t *testing.T) {
		exec(`UPDATE audit_events SET ts = ts + interval '1 hour' WHERE id = $1`, real.ID)
		if got, err := transfer().to(svc); !errors.Is(err, domain.ErrEventRequestConflict) || got != nil {
			t.Errorf("acknowledged on an altered event: %+v, %v", got, err)
		}
	})
	t.Run("the true event deleted", func(t *testing.T) {
		exec(`DELETE FROM audit_events WHERE id = $1`, real.ID)
		if got, err := transfer().to(svc); !errors.Is(err, domain.ErrEventRequestConflict) || got != nil {
			t.Errorf("acknowledged on a deleted event: %+v, %v", got, err)
		}
	})
}

// The event and its request are one transaction: neither is written without the other.
func TestPostgresStore_AnEventAndItsRequestAreWrittenTogether(t *testing.T) {
	db := ownDatabase(t)
	svc := application.NewAuditService(infrastructure.NewPostgresStore(db))
	for _, refusal := range [][2]string{
		{`ALTER TABLE audit_event_requests ADD CONSTRAINT nothing_enters CHECK (false)`, `ALTER TABLE audit_event_requests DROP CONSTRAINT nothing_enters`},
		// Refused at the commit, once both statements have passed.
		{`CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused'; END $$;
			CREATE CONSTRAINT TRIGGER at_commit AFTER INSERT ON audit_events DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION refuse()`,
			`DROP TRIGGER at_commit ON audit_events`},
	} {
		if _, err := db.Exec(refusal[0]); err != nil {
			t.Fatal(err)
		}
		if _, err := transfer().to(svc); err == nil {
			t.Error("acknowledged though the database refused it")
		}
		if _, err := db.Exec(refusal[1]); err != nil {
			t.Fatal(err)
		}
		var requests int
		if err := db.QueryRow(`SELECT count(*) FROM audit_event_requests`).Scan(&requests); err != nil || requests != 0 || countEvents(t, db) != 0 {
			t.Errorf("%d events, %d requests (%v)", countEvents(t, db), requests, err)
		}
	}
	if _, err := transfer().to(svc); err != nil {
		t.Errorf("sent again once the database takes it: %v", err)
	}
}

// Sixteen attempts at once, on two Audit Services: one event, one answer.
func TestPostgresStore_TheSameEventFromEverywhereAtOnceIsWrittenOnce(t *testing.T) {
	db := ownDatabase(t)
	keys, err := application.ParseChainKeys(strings.Repeat("5a", 32), "")
	if err != nil {
		t.Fatal(err)
	}
	var services []*application.AuditService
	for range 2 {
		services = append(services, application.NewAuditService(infrastructure.NewPostgresStore(db)).WithChainKeys(keys))
	}
	var wg sync.WaitGroup
	answers := make([]string, 16)
	for i := range answers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e, err := transfer().to(services[i%2])
			if err != nil {
				t.Error(err)
				return
			}
			answers[i] = e.ID
		}()
	}
	wg.Wait()
	for _, id := range answers {
		if id != answers[0] {
			t.Fatalf("different answers: %v", answers)
		}
	}
	if n := countEvents(t, db); n != 1 {
		t.Errorf("%d events", n)
	}
}

func countEvents(t *testing.T, db *sql.DB) (n int) {
	t.Helper()
	if err := db.QueryRow(`SELECT count(*) FROM audit_events`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
