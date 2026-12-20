// These tests run against a real, running PostgreSQL. Skipped, not
// failed, when TEST_DATABASE_URL is unset — see /NOTES_SANDBOX.md.
// Mirrors services/vault/password-vault/internal/infrastructure/postgres_store_test.go
// and services/access/authorization/internal/infrastructure/postgres_store_test.go.
package infrastructure_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set — skipping PostgreSQL-backed tests (see /NOTES_SANDBOX.md)")
	}
	db, err := infrastructure.OpenPostgres(context.Background(), dsn)
	if err != nil {
		t.Fatalf("OpenPostgres: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// uniqueID avoids colliding with rows left behind by earlier runs against
// the same persistent database — audit_events.id has a UNIQUE
// constraint, exactly like policies and privileged_accounts elsewhere in
// this project.
func uniqueID(prefix string) string {
	return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
}

// Last() has no filter by design — it reads the whole table's tail
// (`ORDER BY seq DESC LIMIT 1`), matching AuditService.EmitEvent's own
// real use, which always wants the single most recent event regardless
// of who wrote it. That makes a true "empty chain" case impossible to
// assert here, since this database is shared and persistent across the
// other tests in this file — covered instead by
// TestPostgresFlow_EventChainSurvivesAuditServiceProcessRestart in
// test/integration, which starts a brand new process against a freshly
// truncated table.

func TestPostgresStore_AppendThenLast_RoundTrips(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	ctx := context.Background()

	before, err := store.Last(ctx)
	if err != nil {
		t.Fatalf("Last (before): %v", err)
	}
	var prevHash []byte
	if before != nil {
		prevHash = before.Hash
	}

	e := &domain.Event{
		ID: uniqueID("evt"), Timestamp: time.Now().UTC(), ActorID: "it-actor",
		Action: "session.connect", ResourceType: "session", ResourceID: uniqueID("sess"),
		Success: true, PrevHash: prevHash, Hash: []byte("fake-hash-" + uniqueID("h")),
	}
	if err := store.Append(ctx, e); err != nil {
		t.Fatalf("Append: %v", err)
	}

	got, err := store.Last(ctx)
	if err != nil {
		t.Fatalf("Last (after): %v", err)
	}
	if got == nil {
		t.Fatal("expected Last to return the just-appended event, got nil")
	}
	if got.ID != e.ID || got.Action != e.Action || got.ActorID != e.ActorID || string(got.Hash) != string(e.Hash) {
		t.Fatalf("unexpected round-tripped event: %+v", got)
	}
	if got.Timestamp.IsZero() {
		t.Fatal("expected Timestamp to be populated")
	}
}

func TestPostgresStore_EventDetailsRoundTrip(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	last, err := store.Last(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var prevHash []byte
	if last != nil {
		prevHash = last.Hash
	}
	e := &domain.Event{
		ID: uniqueID("evt-details"), Timestamp: time.Now().UTC().Truncate(time.Microsecond), ActorID: "it-actor", PrevHash: prevHash,
		Action: "session.approval_requested", ResourceType: "session", ResourceID: uniqueID("sess"),
		Details: map[string]string{"ticket": "CHG0001234"}, Success: true, Hash: []byte{1}, HashVersion: domain.HashV4,
	}
	if err := store.Append(ctx, e); err != nil {
		t.Fatal(err)
	}
	got, err := store.Last(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != e.ID || got.Details["ticket"] != e.Details["ticket"] {
		t.Fatalf("Last: details did not round-trip: %+v", got)
	}
	all, err := store.All(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, event := range all {
		if event.ID == e.ID {
			found = event.Details["ticket"] == "CHG0001234"
		}
	}
	if !found {
		t.Fatal("All: event details did not round-trip")
	}
}

func TestPostgresStore_Append_EmptyActorIDRoundTripsAsEmptyNotError(t *testing.T) {
	// A system action (Scheduler, bootstrap) has no actor — domain.Event
	// explicitly documents ActorID as "empty for a system action". The
	// column is nullable for exactly this case; this test pins that an
	// empty ActorID survives the NULL round trip as "", not as an error
	// or a literal "NULL" string.
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	ctx := context.Background()

	last, err := store.Last(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var prevHash []byte
	if last != nil {
		prevHash = last.Hash
	}
	e := &domain.Event{
		ID: uniqueID("evt-system"), Timestamp: time.Now().UTC(), ActorID: "", PrevHash: prevHash,
		Action: "scheduler.sweep", ResourceType: "session", ResourceID: uniqueID("sess"),
		Success: true, Hash: []byte("fake-hash-" + uniqueID("h")),
	}
	if err := store.Append(ctx, e); err != nil {
		t.Fatalf("Append: %v", err)
	}

	got, err := store.Last(ctx)
	if err != nil {
		t.Fatalf("Last: %v", err)
	}
	if got.ID != e.ID {
		t.Fatalf("expected Last to return the just-appended system event, got %+v", got)
	}
	if got.ActorID != "" {
		t.Fatalf("expected ActorID to round-trip as empty string, got %q", got.ActorID)
	}
}

func TestPostgresStore_All_ReturnsEventsInInsertionOrder(t *testing.T) {
	// All() must return rows in the order they were inserted (`seq`
	// ascending) — VerifyChain (audit_service.go) walks this slice
	// front-to-back and fails closed the moment prev_hash doesn't match
	// the preceding event, so any reordering here would make a perfectly
	// intact chain look tampered.
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	ctx := context.Background()

	run := uniqueID("chain")
	var hashes [3][]byte
	last, err := store.Last(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var prevHash []byte
	if last != nil {
		prevHash = last.Hash
	}
	for i := 0; i < 3; i++ {
		hashes[i] = []byte(fmt.Sprintf("%s-hash-%d", run, i))
		e := &domain.Event{
			ID: fmt.Sprintf("%s-evt-%d", run, i), Timestamp: time.Now().UTC(),
			ActorID: "it-actor", Action: "test.append", ResourceType: "chain-test",
			ResourceID: run, Success: true, PrevHash: prevHash, Hash: hashes[i],
		}
		if err := store.Append(ctx, e); err != nil {
			t.Fatalf("Append %d: %v", i, err)
		}
		prevHash = hashes[i]
	}

	all, err := store.All(ctx)
	if err != nil {
		t.Fatalf("All: %v", err)
	}

	// Filter down to just this run's events — All() returns the whole,
	// shared, persistent table, like Last() does.
	var ours []*domain.Event
	for _, e := range all {
		if e.ResourceID == run {
			ours = append(ours, e)
		}
	}
	if len(ours) != 3 {
		t.Fatalf("expected exactly 3 events for this run, got %d", len(ours))
	}
	for i, e := range ours {
		if string(e.Hash) != string(hashes[i]) {
			t.Fatalf("event %d out of order: got hash %q, want %q — All() did not return insertion order", i, e.Hash, hashes[i])
		}
		if i > 0 && string(e.PrevHash) != string(hashes[i-1]) {
			t.Fatalf("event %d: prev_hash %q does not chain to the preceding event's hash %q", i, e.PrevHash, hashes[i-1])
		}
	}
}

// The format of an event's hash, who wrote it and the key that signs it are stored with it,
// and read back as written (ADR-0026, ADR-0027).
func TestPostgresStore_HashVersionEmitterAndKeyRoundTrip(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	last, err := store.Last(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var prevHash []byte
	if last != nil {
		prevHash = last.Hash
	}
	for _, c := range []struct {
		v            int
		emitter, key string
	}{
		{domain.HashV1, "", ""}, {domain.HashV2, "", ""}, {domain.HashV3, "command-recorder", "b6e88eca7f335c67"},
	} {
		e := &domain.Event{ID: uniqueID("evt-version"), Timestamp: time.Now().UTC().Truncate(time.Microsecond), ActorID: "u", PrevHash: prevHash,
			Action: "session.read", ResourceType: "session", ResourceID: "s", Success: true, Hash: []byte{1}, HashVersion: c.v, Emitter: c.emitter, KeyID: c.key}
		if err := store.Append(ctx, e); err != nil {
			t.Fatal(err)
		}
		prevHash = e.Hash
		for _, read := range []func() (*domain.Event, error){
			func() (*domain.Event, error) { return store.Last(ctx) },
			func() (*domain.Event, error) {
				all, err := store.All(ctx)
				if err != nil {
					return nil, err
				}
				return all[len(all)-1], nil
			},
		} {
			got, err := read()
			if err != nil || got.ID != e.ID || got.HashVersion != c.v || got.Emitter != c.emitter || got.KeyID != c.key {
				t.Fatalf("%+v: read back %+v, %v", c, got, err)
			}
		}
	}
}

// DeleteThrough removes the start of the chain through an event, in one transaction, and only
// the number of events the caller expects (ADR-0032) — otherwise nothing.
func TestPostgresStore_DeleteThrough_TheStartExactlyOrNothing(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	// The whole table is the chain: start from an empty one, as the integration tests do.
	if _, err := db.ExecContext(ctx, `TRUNCATE session_alert_detection_outbox, session_alerts, audit_events RESTART IDENTITY CASCADE`); err != nil {
		t.Fatal(err)
	}
	store := infrastructure.NewPostgresStore(db)
	run := uniqueID("delete")
	ids := make([]string, 4)
	var prevHash []byte
	for i := range ids {
		ids[i] = fmt.Sprintf("%s-evt-%d", run, i)
		event := &domain.Event{ID: ids[i], Timestamp: time.Now().UTC().Truncate(time.Microsecond), Action: "test.delete",
			ResourceType: "chain-test", ResourceID: run, Success: true, PrevHash: prevHash, Hash: []byte{byte(i)}, HashVersion: domain.HashV3}
		if err := store.Append(ctx, event); err != nil {
			t.Fatal(err)
		}
		prevHash = event.Hash
	}
	count := func() int {
		all, err := store.All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return len(all)
	}
	for name, try := range map[string]func() error{
		"fewer expected than there are": func() error { return store.DeleteThrough(ctx, ids[2], 2) },
		"more expected than there are":  func() error { return store.DeleteThrough(ctx, ids[2], 4) },
		"an event that is not there":    func() error { return store.DeleteThrough(ctx, "evt_nowhere", 1) },
	} {
		if err := try(); err == nil {
			t.Fatalf("%s: no error", name)
		}
		if n := count(); n != 4 {
			t.Fatalf("%s: %d events left, want 4 — nothing deleted", name, n)
		}
	}
	if err := store.DeleteThrough(ctx, ids[2], 3); err != nil {
		t.Fatal(err)
	}
	all, _ := store.All(ctx)
	if len(all) != 1 || all[0].ID != ids[3] {
		t.Fatalf("left %v, want only the last event", all)
	}
	_, _ = db.ExecContext(ctx, `TRUNCATE session_alert_detection_outbox, session_alerts, audit_events RESTART IDENTITY CASCADE`)
}

func TestPostgresDetectionOutbox_IsAtomicAndWorkerIsIdempotent(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `TRUNCATE session_alerts, session_alert_detection_outbox, audit_events RESTART IDENTITY CASCADE`); err != nil {
		t.Fatal(err)
	}
	store := infrastructure.NewPostgresStore(db)
	keys := application.RandomChainKeys()
	svc := application.NewAuditService(store).WithChainKeys(keys)
	source, err := svc.EmitEventAsWithDetails(ctx, mtls.SSHProxy, "operator-1", "session.secret_injection_failed", "session", uniqueID("alert-session"), map[string]string{"protocol": "ssh"}, false)
	if err != nil {
		t.Fatal(err)
	}
	var pending int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM session_alert_detection_outbox WHERE source_event_id = $1`, source.ID).Scan(&pending); err != nil || pending != 1 {
		t.Fatalf("pending=%d err=%v, want 1", pending, err)
	}
	// A fresh store/service instance simulates a process restart; the durable outbox survives.
	restarted := application.NewAuditService(infrastructure.NewPostgresStore(db)).WithChainKeys(keys)
	processed, err := restarted.ProcessSessionAlertDetections(ctx, 10)
	if err != nil || processed != 1 {
		t.Fatalf("processed=%d err=%v", processed, err)
	}
	var alerts, outbox, detections int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM session_alerts WHERE source_event_id = $1`, source.ID).Scan(&alerts); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM session_alert_detection_outbox WHERE source_event_id = $1`, source.ID).Scan(&outbox); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM audit_events WHERE action = 'session.alert.detected' AND resource_id = $1`, source.ResourceID).Scan(&detections); err != nil {
		t.Fatal(err)
	}
	if alerts != 1 || outbox != 0 || detections != 1 {
		t.Fatalf("alerts=%d outbox=%d detection_events=%d", alerts, outbox, detections)
	}
	processed, err = restarted.ProcessSessionAlertDetections(ctx, 10)
	if err != nil || processed != 0 {
		t.Fatalf("replay processed=%d err=%v", processed, err)
	}
	if err := restarted.VerifyChain(ctx); err != nil {
		t.Fatalf("chain after detection: %v", err)
	}
}

func TestPostgresDetectionOutbox_FullQueueDoesNotAppendSourceEvent(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `TRUNCATE session_alerts, session_alert_detection_outbox, audit_events RESTART IDENTITY CASCADE`); err != nil {
		t.Fatal(err)
	}
	store := infrastructure.NewPostgresStore(db)
	first := &domain.Event{ID: uniqueID("source-one"), Timestamp: time.Now().UTC().Truncate(time.Microsecond), Action: "session.breakglass_requested", ResourceType: "session", ResourceID: uniqueID("session"), Emitter: "session-broker", Success: true, Hash: []byte("first"), HashVersion: domain.HashV3}
	if err := store.AppendWithDetection(ctx, first, application.SessionAlertCatalogVersion, 1); err != nil {
		t.Fatal(err)
	}
	last, err := store.Last(ctx)
	if err != nil {
		t.Fatal(err)
	}
	second := &domain.Event{ID: uniqueID("source-two"), Timestamp: time.Now().UTC().Truncate(time.Microsecond), Action: "session.breakglass_requested", ResourceType: "session", ResourceID: uniqueID("session"), Emitter: "session-broker", Success: true, PrevHash: last.Hash, Hash: []byte("second"), HashVersion: domain.HashV3}
	if err := store.AppendWithDetection(ctx, second, application.SessionAlertCatalogVersion, 1); err == nil {
		t.Fatal("full detection outbox accepted source event")
	}
	got, err := store.Last(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != first.ID {
		t.Fatalf("last event=%q, want first source %q", got.ID, first.ID)
	}
	var queued int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM session_alert_detection_outbox`).Scan(&queued); err != nil || queued != 1 {
		t.Fatalf("queued=%d err=%v", queued, err)
	}
}

func TestPostgresStore_AppendWithDetectionCommitsBothOrNeither(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	id := uniqueID("evt-detection")
	previous, err := store.Last(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var prevHash []byte
	if previous != nil {
		prevHash = previous.Hash
	}
	e := &domain.Event{ID: id, Timestamp: time.Now().UTC().Truncate(time.Microsecond), ActorID: "it-actor", Action: "session.breakglass_requested", ResourceType: "session", ResourceID: uniqueID("sess"), Success: true, PrevHash: prevHash, Hash: []byte("hash-" + id)}
	if err := store.AppendWithDetection(ctx, e, "", 4096); err == nil {
		t.Fatal("empty catalog version unexpectedly committed")
	}
	var events int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM audit_events WHERE id = $1`, id).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if events != 0 {
		t.Fatalf("failed transaction left %d audit event(s)", events)
	}

	if err := store.AppendWithDetection(ctx, e, "v1", 4096); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM audit_events WHERE id = $1`, id).Scan(&events); err != nil {
		t.Fatal(err)
	}
	var queued int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM session_alert_detection_outbox WHERE source_event_id = $1 AND catalog_version = 'v1'`, id).Scan(&queued); err != nil {
		t.Fatal(err)
	}
	if events != 1 || queued != 1 {
		t.Fatalf("atomic append: audit events=%d outbox rows=%d, want 1/1", events, queued)
	}
	if err := store.DeleteThrough(ctx, id, 1); err == nil {
		t.Fatal("archive deleted a source event whose detection is still pending")
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM session_alert_detection_outbox WHERE source_event_id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM audit_events WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
}

func TestPostgresRecordingCheckpointIdempotencyIsAtomic(t *testing.T) {
	adminDB := testDB(t)
	dsn := os.Getenv("TEST_DATABASE_URL")
	schema := uniqueID("recording_checkpoint")
	if _, err := adminDB.ExecContext(context.Background(), `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = adminDB.ExecContext(context.Background(), `DROP SCHEMA `+schema+` CASCADE`) })
	isolatedDSN := dsn
	if strings.Contains(isolatedDSN, "?") {
		isolatedDSN += "&search_path=" + schema
	} else {
		isolatedDSN += "?search_path=" + schema
	}
	isolatedDB, err := infrastructure.OpenPostgres(context.Background(), isolatedDSN)
	if err != nil {
		t.Fatalf("OpenPostgres isolated schema: %v", err)
	}
	t.Cleanup(func() { _ = isolatedDB.Close() })
	store := infrastructure.NewPostgresStore(isolatedDB)
	svc := application.NewAuditService(store)
	checkpoint := application.RecordingCheckpoint{Version: 1, RecordingKind: "command", OperationID: "operation-postgres-1", SessionID: "session-postgres-1", LastSequence: 5, HeadMAC: make([]byte, 32)}
	first, err := svc.EmitRecordingCheckpoint(context.Background(), "command-recorder", checkpoint)
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.EmitRecordingCheckpoint(context.Background(), "command-recorder", checkpoint)
	if err != nil || second != first {
		t.Fatalf("idempotent retry: first=%q second=%q err=%v", first, second, err)
	}
	checkpoint.LastSequence++
	// Simulate a database attacker changing only the idempotency projection to match a new
	// payload while leaving the signed event untouched. The service must verify the receipt
	// against the signed history and refuse to acknowledge the forged mapping.
	digest := sha256.New()
	digest.Write([]byte("openbastion/recording-checkpoint/v1\x00"))
	values := [][]byte{[]byte("1"), []byte("command"), []byte(checkpoint.OperationID), []byte(checkpoint.SessionID), []byte("6"), checkpoint.HeadMAC}
	var framed [8]byte
	for _, value := range values {
		binary.BigEndian.PutUint64(framed[:], uint64(len(value)))
		digest.Write(framed[:])
		digest.Write(value)
	}
	if _, err := isolatedDB.ExecContext(context.Background(), `UPDATE recording_checkpoint_idempotency SET payload_digest=$2 WHERE operation_id=$1`, checkpoint.OperationID, digest.Sum(nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.EmitRecordingCheckpoint(context.Background(), "command-recorder", checkpoint); !errors.Is(err, domain.ErrRecordingCheckpointConflict) {
		t.Fatalf("tampered idempotency projection: %v", err)
	}
	if err := svc.VerifyRecordingCheckpoint(context.Background(), "command-recorder", "command", "session-postgres-1", 5, make([]byte, 32)); err != nil {
		t.Fatalf("verified checkpoint: %v", err)
	}
}
