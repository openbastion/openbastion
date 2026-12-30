package infrastructure_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
)

// ownDatabase is a whole database, not a schema: migration 006 names the public schema.
func ownDatabase(t *testing.T) *sql.DB {
	t.Helper()
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		t.Skip("TEST_DATABASE_URL not set — skipping PostgreSQL-backed tests (see /NOTES_SANDBOX.md)")
	}
	admin, err := sql.Open("postgres", base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	name := fmt.Sprintf("t_chain_%d", time.Now().UnixNano())
	if _, err := admin.Exec(`CREATE DATABASE ` + name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.Exec(`DROP DATABASE ` + name + ` WITH (FORCE)`) })
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	db, err := infrastructure.OpenPostgres(context.Background(), u.String())
	if err != nil {
		t.Fatalf("OpenPostgres: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// Two Audit Services on one database are not supported (ADR-0028), but a rolling update or an
// operator's mistake makes them overlap: the chain must survive it (ADR-0241 §15). Every kind of
// append runs at once from both; each is written, and the chain still verifies.
func TestPostgresStore_TwoAuditServicesNeverForkTheChain(t *testing.T) {
	db := ownDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	keys, err := application.ParseChainKeys(strings.Repeat("5a", 32), "")
	if err != nil {
		t.Fatal(err)
	}
	const writers, each = 4, 15
	var wg sync.WaitGroup
	errs := make(chan error, 2*writers*each)
	var services []*application.AuditService
	for p := range 2 {
		svc := application.NewAuditService(infrastructure.NewPostgresStore(db)).WithChainKeys(keys)
		services = append(services, svc)
		for w := range writers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range each {
					session := fmt.Sprintf("s-%d-%d-%d", p, w, i)
					var err error
					switch i % 4 {
					case 0:
						_, err = svc.EmitEvent(ctx, "alice", "session.started", "session", session, true)
					case 1: // an alert: the event and its detection, in one transaction
						_, err = svc.EmitEvent(ctx, "alice", "session.recording_lost", "session", session, false)
					case 2:
						digest := sha256.Sum256([]byte(session))
						_, err = svc.AttestSessionMetadata(ctx, "session-broker", session, 1, digest[:], "k1")
					case 3:
						_, err = svc.ProcessSessionAlertDetections(ctx, 5)
					}
					if err != nil {
						errs <- fmt.Errorf("%s (kind %d): %w", session, i%4, err)
					}
				}
			}()
		}
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	for i, svc := range services {
		if err := svc.VerifyChain(ctx); err != nil {
			t.Fatalf("service %d: %v", i, err)
		}
	}
	var forks int
	if err := db.QueryRow(`SELECT count(*) FROM (SELECT 1 FROM audit_events GROUP BY prev_hash HAVING count(*) > 1) f`).Scan(&forks); err != nil || forks != 0 {
		t.Fatalf("%d heads extended twice (%v)", forks, err)
	}
	var plain int
	if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE action IN ('session.started', 'session.recording_lost', 'session.metadata_attested')`).Scan(&plain); err != nil || plain < 2*writers*11 {
		t.Fatalf("%d events written (%v)", plain, err)
	}
}

// An event signed on a head that is no longer the head is refused by every append, and says so with
// the one error a caller may sign again on.
func TestStores_AnEventOnAStaleHeadIsRefused(t *testing.T) {
	for name, store := range map[string]application.Store{
		"memory":   infrastructure.NewInMemoryStore(),
		"postgres": infrastructure.NewPostgresStore(ownDatabase(t)),
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			event := func(id string, prev []byte) *domain.Event {
				h := sha256.Sum256([]byte(id))
				return &domain.Event{ID: id, Timestamp: time.Now().UTC(), Action: "session.started", ResourceType: "session",
					ResourceID: "s", Success: true, PrevHash: prev, Hash: h[:], HashVersion: domain.HashV3}
			}
			first := event("first", nil)
			if err := store.Append(ctx, first); err != nil {
				t.Fatal(err)
			}
			if err := store.Append(ctx, event("second", first.Hash)); err != nil {
				t.Fatal(err)
			}
			for what, err := range map[string]error{
				"append": store.Append(ctx, event("stale", first.Hash)),
				"attestation": store.(application.MetadataHeadStore).AppendAttestation(ctx, event("stale-2", first.Hash),
					domain.MetadataHead{SessionID: "s", Revision: 1, EventID: "stale-2"}, nil),
				"detection": store.(application.DetectionAppender).AppendWithDetection(ctx, event("stale-3", first.Hash), "v1", 10),
			} {
				if !errors.Is(err, domain.ErrChainHeadMoved) {
					t.Errorf("%s: %v, want ErrChainHeadMoved", what, err)
				}
			}
			if _, _, err := store.(application.RecordingCheckpointStore).AppendRecordingCheckpoint(ctx, event("stale-4", first.Hash), "op", first.Hash); !errors.Is(err, domain.ErrChainHeadMoved) {
				t.Errorf("checkpoint: %v, want ErrChainHeadMoved", err)
			}
			source := event("source", event("second", nil).Hash)
			if err := store.(application.DetectionAppender).AppendWithDetection(ctx, source, "v1", 10); err != nil {
				t.Fatal(err)
			}
			alert := domain.SessionAlert{ID: "alert_1", RuleID: "r", RuleVersion: "1", SourceEventID: source.ID, SessionID: "s",
				Severity: "high", Status: domain.AlertStatusUnacknowledged, Summary: "x", DetectedAt: time.Now(), CreatedAt: time.Now(), Revision: 1}
			item := domain.AlertDetectionItem{SourceEventID: source.ID, CatalogVersion: "v1"}
			if err := store.(application.SessionAlertDetectionStore).CompleteDetection(ctx, item, alert, event("stale-5", first.Hash)); !errors.Is(err, domain.ErrChainHeadMoved) {
				t.Errorf("completion: %v, want ErrChainHeadMoved", err)
			}
			all, err := store.All(ctx)
			if err != nil || len(all) != 3 {
				t.Fatalf("%d events, want 3 (%v)", len(all), err)
			}
			if head, err := store.(application.MetadataHeadStore).MetadataHead(ctx, "s"); err != nil || head != nil {
				t.Fatalf("a head without its event: %+v (%v)", head, err)
			}
		})
	}
}

// A process that stops answering while it holds the chain's lock — its node is lost, its virtual
// machine is frozen — must not stop the next one: the database takes the lock back.
func TestPostgresStore_AFrozenWriterDoesNotKeepTheChain(t *testing.T) {
	db := ownDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := infrastructure.LockAuditChain(ctx, tx); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	svc := application.NewAuditService(infrastructure.NewPostgresStore(db))
	if _, err := svc.EmitEvent(ctx, "alice", "session.started", "session", "s", true); err != nil {
		t.Fatalf("after %s: %v", time.Since(start), err)
	}
	if waited := time.Since(start); waited < time.Second || waited > 15*time.Second {
		t.Fatalf("waited %s: the lock was not held, or was kept too long", waited)
	}
}
