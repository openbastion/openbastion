package infrastructure_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/infrastructure"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set — skipping PostgreSQL-backed Video Recorder tests")
	}
	db, err := infrastructure.OpenPostgres(context.Background(), dsn)
	if err != nil {
		t.Fatalf("OpenPostgres: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func clearPendingSegmentIntentsForTest(t *testing.T, db *sql.DB) {
	t.Helper()
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `UPDATE video_recording_segment_intents
		SET status='abandoned', lease_owner=NULL, lease_until=NULL, updated_at=now()
		WHERE status='pending'`); err != nil {
		t.Fatalf("isolating pending segment intents: %v", err)
	}
}

func uniqueSessionID(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
}

func runRepositoryContract(t *testing.T, repository domain.Repository) {
	t.Helper()
	ctx := context.Background()
	sessionID := uniqueSessionID("recording")
	wrapped := []byte("wrapped data encryption key")
	if err := repository.BeginRecording(ctx, sessionID, "kek-v1", wrapped); err != nil {
		t.Fatalf("BeginRecording: %v", err)
	}
	event := domain.VideoRecordingEvent{EventID: "event-" + sessionID, SessionID: sessionID, EventType: "secret_injection_started", Protocol: "vnc", Source: "vault", AccountID: "account-1"}
	storedEvent, err := repository.RecordVideoEvent(ctx, event)
	if err != nil || storedEvent.OccurredAt.IsZero() {
		t.Fatalf("RecordVideoEvent before frames: %+v err=%v", storedEvent, err)
	}
	retryEvent, err := repository.RecordVideoEvent(ctx, event)
	if err != nil || !retryEvent.OccurredAt.Equal(storedEvent.OccurredAt) {
		t.Fatalf("idempotent event retry: %+v err=%v", retryEvent, err)
	}
	conflictingEvent := event
	conflictingEvent.AccountID = "different-account"
	if _, err := repository.RecordVideoEvent(ctx, conflictingEvent); !errors.Is(err, domain.ErrEventConflict) {
		t.Fatalf("conflicting event id = %v, want ErrEventConflict", err)
	}
	events, err := repository.GetVideoEvents(ctx, sessionID, domain.EventCursor{}, 10)
	if err != nil || len(events) != 1 || events[0].EventID != event.EventID {
		t.Fatalf("GetVideoEvents = %+v err=%v", events, err)
	}
	if err := repository.BeginRecording(ctx, sessionID, "kek-v1", wrapped); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Fatalf("duplicate BeginRecording = %v, want ErrAlreadyExists", err)
	}

	segment := domain.SegmentMetadata{
		SessionID: sessionID, FirstSequence: 1, LastSequence: 2,
		ObjectKey: "test/" + sessionID + "/1", VersionID: "test-version", SHA256: make([]byte, 32),
	}
	if err := repository.AppendSegment(ctx, segment); err != nil {
		t.Fatalf("AppendSegment: %v", err)
	}
	if checkpointRepo, ok := repository.(domain.ManifestCheckpointRepository); ok {
		pending, err := checkpointRepo.PendingManifestCheckpointsForSession(ctx, sessionID, 100)
		if err != nil {
			t.Fatalf("PendingManifestCheckpoints: %v", err)
		}
		for _, item := range pending {
			if item.SessionID == sessionID {
				if err := checkpointRepo.MarkManifestCheckpointDelivered(ctx, item.OperationID, "audit-test-"+item.OperationID); err != nil {
					t.Fatalf("MarkManifestCheckpointDelivered: %v", err)
				}
			}
		}
	}
	if err := repository.AppendSegment(ctx, domain.SegmentMetadata{
		SessionID: sessionID, FirstSequence: 4, LastSequence: 4,
		ObjectKey: "test/" + sessionID + "/4", VersionID: "test-version", SHA256: make([]byte, 32),
	}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("sequence gap = %v, want ErrConflict", err)
	}
	stored, err := repository.GetSegment(ctx, sessionID, 1)
	if err != nil || stored.Complete || stored.LastSequence != 2 || stored.KeyID != "kek-v1" ||
		string(stored.WrappedDEK) != string(wrapped) || stored.ObjectKey != segment.ObjectKey || stored.VersionID != segment.VersionID {
		t.Fatalf("incomplete segment read: %+v err=%v", stored, err)
	}
	if err := repository.CompleteRecording(ctx, sessionID, 1); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("wrong completion sequence = %v, want ErrConflict", err)
	}
	if err := repository.CompleteRecording(ctx, sessionID, 2); err != nil {
		t.Fatalf("CompleteRecording: %v", err)
	}
	stored, err = repository.GetSegment(ctx, sessionID, 1)
	if err != nil || !stored.Complete {
		t.Fatalf("completed segment read: %+v err=%v", stored, err)
	}
	if err := repository.AppendSegment(ctx, domain.SegmentMetadata{
		SessionID: sessionID, FirstSequence: 3, LastSequence: 3,
		ObjectKey: "test/" + sessionID + "/3", VersionID: "test-version", SHA256: make([]byte, 32),
	}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("append after completion = %v, want ErrConflict", err)
	}
}

func TestMemoryStore_RecordingRepositoryContract(t *testing.T) {
	runRepositoryContract(t, infrastructure.NewMemoryStore())
}

func TestPostgresStore_RecordingRepositoryContract(t *testing.T) {
	db := testDB(t)
	runRepositoryContract(t, infrastructure.NewPostgresStore(db))
}

func TestPostgresStore_HasObjectVersionMatchesExactVersion(t *testing.T) {
	db := testDB(t)
	repository := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	sessionID := uniqueSessionID("object-version-reference")
	if err := repository.BeginRecording(ctx, sessionID, "kek-v1", []byte("wrapped key")); err != nil {
		t.Fatal(err)
	}
	objectKey := fmt.Sprintf("recordings/v1/%064x", time.Now().UnixNano())
	if err := repository.AppendSegment(ctx, domain.SegmentMetadata{
		SessionID: sessionID, FirstSequence: 1, LastSequence: 1, ObjectKey: objectKey,
		VersionID: "seaweed-version-exact", SHA256: make([]byte, 32),
	}); err != nil {
		t.Fatalf("AppendSegment: %v", err)
	}
	references, err := repository.FindReferencedObjectVersions(ctx, []string{objectKey, objectKey})
	if err != nil {
		t.Fatalf("FindReferencedObjectVersions: %v", err)
	}
	if _, ok := references[domain.ObjectVersionReference{Key: objectKey, VersionID: "seaweed-version-exact"}]; !ok {
		t.Fatalf("exact object version reference missing: %+v", references)
	}
	if _, ok := references[domain.ObjectVersionReference{Key: objectKey, VersionID: "different-version"}]; ok {
		t.Fatalf("different VersionId unexpectedly referenced: %+v", references)
	}
	if _, err := db.ExecContext(ctx, `UPDATE video_recording_segments SET s3_version_id = NULL WHERE object_key = $1`, objectKey); err != nil {
		t.Fatalf("making legacy key-only reference fixture: %v", err)
	}
	legacy, err := repository.FindReferencedObjectVersions(ctx, []string{objectKey})
	if err != nil {
		t.Fatalf("reading legacy key-only reference: %v", err)
	}
	if _, ok := legacy[domain.ObjectVersionReference{Key: objectKey}]; !ok {
		t.Fatalf("legacy key-only reference missing: %+v", legacy)
	}
}

func TestPostgresStore_ConcurrentSequenceAppendHasOneWinner(t *testing.T) {
	db := testDB(t)
	repository := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	sessionID := uniqueSessionID("concurrent")
	if err := repository.BeginRecording(ctx, sessionID, "kek-v1", []byte("wrapped key")); err != nil {
		t.Fatal(err)
	}

	results := make(chan error, 2)
	var wait sync.WaitGroup
	for i := 0; i < 2; i++ {
		wait.Add(1)
		go func(i int) {
			defer wait.Done()
			results <- repository.AppendSegment(ctx, domain.SegmentMetadata{
				SessionID: sessionID, FirstSequence: 1, LastSequence: 1,
				ObjectKey: fmt.Sprintf("test/%s/%d", sessionID, i), VersionID: "test-version", SHA256: make([]byte, 32),
			})
		}(i)
	}
	wait.Wait()
	close(results)

	successes, conflicts := 0, 0
	for err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, domain.ErrConflict):
			conflicts++
		default:
			t.Fatalf("unexpected append result: %v", err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("append results: %d success, %d conflicts; want one each", successes, conflicts)
	}
}

// The run of segments a read serves (ADR-0093): from the first sequence asked, in order, bounded,
// with the recording's key and status; nothing from another session.
func runSegmentRangeContract(t *testing.T, repository domain.Repository) {
	t.Helper()
	ctx := context.Background()
	sessionID := uniqueSessionID("range")
	other := uniqueSessionID("other")
	for _, id := range []string{sessionID, other} {
		if err := repository.BeginRecording(ctx, id, "kek-v1", []byte("wrapped")); err != nil {
			t.Fatal(err)
		}
	}
	for i := int64(1); i <= 5; i++ {
		if err := repository.AppendSegment(ctx, domain.SegmentMetadata{SessionID: sessionID, FirstSequence: i, LastSequence: i,
			ObjectKey: fmt.Sprintf("test/%s/%d", sessionID, i), VersionID: "test-version", SHA256: make([]byte, 32)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := repository.AppendSegment(ctx, domain.SegmentMetadata{SessionID: other, FirstSequence: 1, LastSequence: 1,
		ObjectKey: "test/" + other + "/1", VersionID: "test-version", SHA256: make([]byte, 32)}); err != nil {
		t.Fatal(err)
	}
	if checkpointRepo, ok := repository.(domain.ManifestCheckpointRepository); ok {
		pending, err := checkpointRepo.PendingManifestCheckpointsForSession(ctx, sessionID, 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range pending {
			if item.SessionID == sessionID {
				if err := checkpointRepo.MarkManifestCheckpointDelivered(ctx, item.OperationID, "audit-test-"+item.OperationID); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	if manifestRepo, ok := repository.(domain.ManifestAwareRepository); ok {
		segments, checkpoint, err := manifestRepo.GetSegmentsFromWithManifest(ctx, sessionID, 1, 10)
		if err != nil || len(segments) != 5 || checkpoint.LastSequence != 5 || len(checkpoint.HeadDigest) != 32 {
			t.Fatalf("manifest-aware read: segments=%d checkpoint=%+v err=%v", len(segments), checkpoint, err)
		}
	}
	if err := repository.CompleteRecording(ctx, sessionID, 5); err != nil {
		t.Fatal(err)
	}
	firsts := func(segments []domain.StoredSegment) []int64 {
		var out []int64
		for _, s := range segments {
			if s.SessionID != sessionID || s.KeyID != "kek-v1" || !s.Complete || s.LastSequence != s.FirstSequence {
				t.Fatalf("segment %+v", s)
			}
			out = append(out, s.FirstSequence)
		}
		return out
	}
	for _, c := range []struct {
		first int64
		limit int
		want  string
	}{{1, 10, "[1 2 3 4 5]"}, {3, 10, "[3 4 5]"}, {2, 2, "[2 3]"}, {6, 10, "[]"}, {1, 0, "[]"}} {
		got, err := repository.GetSegmentsFrom(ctx, sessionID, c.first, c.limit)
		if err != nil || fmt.Sprint(firsts(got)) != c.want {
			t.Fatalf("from %d, limit %d: %v, %v; want %s", c.first, c.limit, firsts(got), err, c.want)
		}
	}
	if got, err := repository.GetSegmentsFrom(ctx, "no-such-session", 1, 10); err != nil || len(got) != 0 {
		t.Fatalf("an unknown session: %v, %v", got, err)
	}
}

func TestMemoryStore_SegmentRangeContract(t *testing.T) {
	runSegmentRangeContract(t, infrastructure.NewMemoryStore())
}

func TestPostgresStore_SegmentRangeContract(t *testing.T) {
	runSegmentRangeContract(t, infrastructure.NewPostgresStore(testDB(t)))
}

func TestPostgresStore_GetSegmentsFromDoesNotLockCheckpointRow(t *testing.T) {
	db := testDB(t)
	repository := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	sessionID := uniqueSessionID("checkpoint-read")
	if err := repository.BeginRecording(ctx, sessionID, "kek-v1", []byte("wrapped")); err != nil {
		t.Fatal(err)
	}
	writer, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Rollback()
	if _, err := writer.ExecContext(ctx, `UPDATE video_recordings SET manifest_status = manifest_status WHERE session_id = $1`, sessionID); err != nil {
		t.Fatal(err)
	}
	readCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	read := make(chan error, 1)
	go func() {
		segments, _, err := repository.GetSegmentsFromWithManifest(readCtx, sessionID, 1, 10)
		if err == nil && len(segments) != 0 {
			err = fmt.Errorf("got %d segments for an empty recording", len(segments))
		}
		read <- err
	}()
	select {
	case err := <-read:
		if err != nil {
			t.Fatalf("read while a checkpoint update holds the recording row: %v", err)
		}
	case <-readCtx.Done():
		t.Fatal("repeatable-read segment lookup blocked behind a checkpoint update")
	}
}

func TestPostgresStore_VideoRecordingEventsAreAppendOnly(t *testing.T) {
	db := testDB(t)
	repository := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	sessionID := uniqueSessionID("append-only")
	event, err := repository.RecordVideoEvent(ctx, domain.VideoRecordingEvent{EventID: "event-" + sessionID, SessionID: sessionID, EventType: "secret_injection_started", Protocol: "rdp", Source: "vault", AccountID: "account-1"})
	if err != nil {
		t.Fatal(err)
	}
	beforeFrame, err := repository.GetVideoEvents(ctx, sessionID, domain.EventCursor{}, 10)
	if err != nil || len(beforeFrame) != 1 || beforeFrame[0].EventID != event.EventID {
		t.Fatalf("event before video recording row: %+v err=%v", beforeFrame, err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE video_recording_events SET account_id = 'tampered' WHERE event_id = $1`, event.EventID); err == nil {
		t.Fatal("UPDATE unexpectedly succeeded on append-only video event")
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM video_recording_events WHERE event_id = $1`, event.EventID); err == nil {
		t.Fatal("DELETE unexpectedly succeeded on append-only video event")
	}
	if _, err := db.ExecContext(ctx, `TRUNCATE video_recording_events`); err == nil {
		t.Fatal("TRUNCATE unexpectedly succeeded on append-only video events")
	}
}

// ADR-0133: an operator's password leaves its size and salted fingerprint, read back as written; the
// table refuses a Vault marker with a fingerprint, and an operator marker without one or with its
// text where the fingerprint goes.
func TestPostgresStore_AnOperatorPasteMarker(t *testing.T) {
	db := testDB(t)
	repository := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	sessionID := uniqueSessionID("paste")
	salt, sum := strings.Repeat("a", 32), strings.Repeat("b", 64)
	paste := domain.VideoRecordingEvent{EventID: "paste-" + sessionID, SessionID: sessionID, EventType: "secret_paste_started", Protocol: "rdp", Source: "operator",
		AccountID: "account-1", PasteBytes: 12, PasteSalt: salt, PasteSHA256: sum}
	stored, err := repository.RecordVideoEvent(ctx, paste)
	if err != nil || stored.PasteBytes != 12 || stored.PasteSalt != salt || stored.PasteSHA256 != sum {
		t.Fatalf("stored %+v, %v", stored, err)
	}
	again, err := repository.RecordVideoEvent(ctx, paste)
	if err != nil || again.PasteSHA256 != sum {
		t.Fatalf("the same marker again: %+v, %v", again, err)
	}
	other := paste
	other.PasteSHA256 = strings.Repeat("c", 64)
	if _, err := repository.RecordVideoEvent(ctx, other); !errors.Is(err, domain.ErrEventConflict) {
		t.Fatalf("the same event with another fingerprint: %v", err)
	}
	events, err := repository.GetVideoEvents(ctx, sessionID, domain.EventCursor{}, 10)
	if err != nil || len(events) != 1 || events[0].PasteBytes != 12 || events[0].PasteSalt != salt || events[0].PasteSHA256 != sum {
		t.Fatalf("read back: %+v, %v", events, err)
	}
	for name, query := range map[string]string{
		"a Vault marker with a fingerprint":   `INSERT INTO video_recording_events (event_id, session_id, event_type, protocol, source, account_id, paste_bytes, paste_salt, paste_sha256) VALUES ($1, $2, 'secret_injection_started', 'rdp', 'vault', 'a', 1, repeat('a', 32), repeat('b', 64))`,
		"an operator marker without one":      `INSERT INTO video_recording_events (event_id, session_id, event_type, protocol, source, account_id) VALUES ($1, $2, 'secret_paste_started', 'rdp', 'operator', 'a')`,
		"the text where the fingerprint goes": `INSERT INTO video_recording_events (event_id, session_id, event_type, protocol, source, account_id, paste_bytes, paste_salt, paste_sha256) VALUES ($1, $2, 'secret_paste_started', 'rdp', 'operator', 'a', 8, repeat('a', 32), 'hunter22')`,
		"an operator marker of the Vault":     `INSERT INTO video_recording_events (event_id, session_id, event_type, protocol, source, account_id, paste_bytes, paste_salt, paste_sha256) VALUES ($1, $2, 'secret_paste_started', 'rdp', 'vault', 'a', 8, repeat('a', 32), repeat('b', 64))`,
	} {
		if _, err := db.ExecContext(ctx, query, uniqueSessionID("bad"), sessionID); err == nil {
			t.Errorf("%s was stored", name)
		}
	}
}

func TestPostgresStore_ManifestTamperingFailsClosed(t *testing.T) {
	db := testDB(t)
	repository := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	sessionID := uniqueSessionID("manifest-tamper")
	if err := repository.BeginRecording(ctx, sessionID, "kek-v1", []byte("wrapped")); err != nil {
		t.Fatal(err)
	}
	if err := repository.AppendSegment(ctx, domain.SegmentMetadata{SessionID: sessionID, FirstSequence: 1, LastSequence: 2,
		ObjectKey: "test/" + sessionID + "/1", VersionID: "test-version", SHA256: make([]byte, 32)}); err != nil {
		t.Fatal(err)
	}
	checkpoints, err := repository.PendingManifestCheckpointsForSession(ctx, sessionID, 10)
	if err != nil || len(checkpoints) != 1 {
		t.Fatalf("pending checkpoints: %+v %v", checkpoints, err)
	}
	if err := repository.MarkManifestCheckpointDelivered(ctx, checkpoints[0].OperationID, "audit-test-"+checkpoints[0].OperationID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE video_recording_manifest SET digest = set_byte(digest, 0, get_byte(digest, 0) # 1) WHERE session_id = $1`, sessionID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := repository.GetSegmentsFromWithManifest(ctx, sessionID, 1, 10); !errors.Is(err, domain.ErrIntegrity) {
		t.Fatalf("tampered manifest replay error = %v, want ErrIntegrity", err)
	}
	if err := repository.AppendSegment(ctx, domain.SegmentMetadata{SessionID: sessionID, FirstSequence: 3, LastSequence: 3, ObjectKey: "test/" + sessionID + "/3", VersionID: "test-version", SHA256: make([]byte, 32)}); !errors.Is(err, domain.ErrIntegrity) {
		t.Fatalf("tampered manifest append error = %v, want ErrIntegrity", err)
	}
}

func TestPostgresStore_LegacyVideoManifestIsNeverReconstructed(t *testing.T) {
	db := testDB(t)
	repository := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	sessionID := uniqueSessionID("legacy-video")
	if err := repository.BeginRecording(ctx, sessionID, "kek-v1", []byte("wrapped")); err != nil {
		t.Fatal(err)
	}
	if err := repository.AppendSegment(ctx, domain.SegmentMetadata{SessionID: sessionID, FirstSequence: 1, LastSequence: 1, ObjectKey: "legacy/" + sessionID + "/1", VersionID: "test-version", SHA256: make([]byte, 32)}); err != nil {
		t.Fatal(err)
	}
	pending, err := repository.PendingManifestCheckpointsForSession(ctx, sessionID, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range pending {
		if err := repository.MarkManifestCheckpointDelivered(ctx, item.OperationID, "audit-test-"+item.OperationID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ExecContext(ctx, `UPDATE video_recordings SET manifest_status='legacy-unanchored' WHERE session_id=$1`, sessionID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := repository.GetSegmentsFromWithManifest(ctx, sessionID, 1, 10); !errors.Is(err, domain.ErrIntegrity) {
		t.Fatalf("legacy video replay error=%v", err)
	}
	if err := repository.AppendSegment(ctx, domain.SegmentMetadata{SessionID: sessionID, FirstSequence: 2, LastSequence: 2, ObjectKey: "legacy/" + sessionID + "/2", VersionID: "test-version", SHA256: make([]byte, 32)}); !errors.Is(err, domain.ErrIntegrity) {
		t.Fatalf("legacy video append error=%v", err)
	}
}

func TestPostgresStore_SegmentWriteIntentFinalizesAtomicallyAndChecksLease(t *testing.T) {
	db := testDB(t)
	clearPendingSegmentIntentsForTest(t, db)
	repository := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	sessionID := uniqueSessionID("write-intent")
	if err := repository.BeginRecording(ctx, sessionID, "kek-v1", []byte("wrapped key")); err != nil {
		t.Fatal(err)
	}
	intent := domain.SegmentWriteIntent{IntentID: "intent-" + sessionID, SessionID: sessionID,
		FirstSequence: 1, LastSequence: 2, ObjectKey: "recordings/v1/" + sessionID + "/" + strings.Repeat("a", 64),
		CiphertextSHA256: bytes.Repeat([]byte{0x42}, 32)}
	if err := repository.CreateSegmentWriteIntent(ctx, intent); err != nil {
		t.Fatalf("CreateSegmentWriteIntent: %v", err)
	}
	if err := repository.CreateSegmentWriteIntent(ctx, intent); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("duplicate active intent = %v, want ErrUnavailable", err)
	}
	var last int64
	if err := db.QueryRowContext(ctx, `SELECT last_sequence FROM video_recordings WHERE session_id = $1`, sessionID).Scan(&last); err != nil || last != 0 {
		t.Fatalf("recording last_sequence=%d err=%v; intent must not advance sequence", last, err)
	}
	freshClaims, err := repository.ClaimPendingSegmentWriteIntents(ctx, "fresh-worker", 10, time.Minute, time.Minute)
	if err != nil || len(freshClaims) != 0 {
		t.Fatalf("fresh intent claim=%+v err=%v; recent reservations must remain owned by the synchronous writer", freshClaims, err)
	}
	claimed, err := repository.ClaimPendingSegmentWriteIntents(ctx, "worker-a", 10, time.Minute, 0)
	if err != nil || len(claimed) != 1 || claimed[0].IntentID != intent.IntentID {
		t.Fatalf("claim=%+v err=%v", claimed, err)
	}
	if second, err := repository.ClaimPendingSegmentWriteIntents(ctx, "worker-b", 10, time.Minute, 0); err != nil || len(second) != 0 {
		t.Fatalf("second worker claim=%+v err=%v; active lease must exclude it", second, err)
	}
	segment := domain.SegmentMetadata{SessionID: sessionID, FirstSequence: 1, LastSequence: 2,
		ObjectKey: intent.ObjectKey, VersionID: "worm-version-1", SHA256: append([]byte(nil), intent.CiphertextSHA256...)}
	if err := repository.CompleteSegmentWriteIntent(ctx, intent.IntentID, "worker-b", segment); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("wrong lease owner finalization = %v, want ErrConflict", err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE video_recording_segment_intents SET lease_until = now() - interval '1 second' WHERE intent_id = $1`, intent.IntentID); err != nil {
		t.Fatalf("expire worker-a lease: %v", err)
	}
	reclaimed, err := repository.ClaimPendingSegmentWriteIntents(ctx, "worker-b", 10, time.Minute, 0)
	if err != nil || len(reclaimed) != 1 || reclaimed[0].IntentID != intent.IntentID || reclaimed[0].Attempts != 2 {
		t.Fatalf("reclaimed expired lease=%+v err=%v", reclaimed, err)
	}
	if err := repository.CompleteSegmentWriteIntent(ctx, intent.IntentID, "worker-a", segment); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("expired lease owner finalization = %v, want ErrConflict", err)
	}
	if err := repository.CompleteSegmentWriteIntent(ctx, intent.IntentID, "worker-b", segment); err != nil {
		t.Fatalf("CompleteSegmentWriteIntent after lease reclaim: %v", err)
	}
	if err := repository.CompleteSegmentWriteIntent(ctx, intent.IntentID, "", segment); err != nil {
		t.Fatalf("idempotent completed finalization: %v", err)
	}
	stored, err := repository.GetSegment(ctx, sessionID, 1)
	if err != nil || stored.VersionID != segment.VersionID || !bytes.Equal(stored.SHA256, segment.SHA256) {
		t.Fatalf("stored segment=%+v err=%v", stored, err)
	}
	var intentStatus string
	var writeIntentID sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT i.status, s.write_intent_id FROM video_recording_segment_intents i
		JOIN video_recording_segments s ON s.write_intent_id = i.intent_id WHERE i.intent_id = $1`, intent.IntentID).Scan(&intentStatus, &writeIntentID); err != nil {
		t.Fatalf("reading final intent and segment: %v", err)
	}
	if intentStatus != "completed" || !writeIntentID.Valid || writeIntentID.String != intent.IntentID {
		t.Fatalf("intent status=%q segment write_intent_id=%+v", intentStatus, writeIntentID)
	}
	var manifests, checkpoints int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM video_recording_manifest WHERE session_id = $1`, sessionID).Scan(&manifests); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM video_recording_checkpoint_outbox WHERE session_id = $1`, sessionID).Scan(&checkpoints); err != nil {
		t.Fatal(err)
	}
	if manifests != 1 || checkpoints != 1 {
		t.Fatalf("manifest rows=%d checkpoint outbox rows=%d", manifests, checkpoints)
	}
}

func TestPostgresStore_SegmentWriteIntentIntegrityFailureBlocksSequence(t *testing.T) {
	db := testDB(t)
	clearPendingSegmentIntentsForTest(t, db)
	repository := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	sessionID := uniqueSessionID("write-intent-integrity")
	if err := repository.BeginRecording(ctx, sessionID, "kek-v1", []byte("wrapped key")); err != nil {
		t.Fatal(err)
	}
	intent := domain.SegmentWriteIntent{IntentID: "intent-" + sessionID, SessionID: sessionID,
		FirstSequence: 1, LastSequence: 1, ObjectKey: "recordings/v1/" + sessionID + "/" + strings.Repeat("b", 64), CiphertextSHA256: make([]byte, 32)}
	if err := repository.CreateSegmentWriteIntent(ctx, intent); err != nil {
		t.Fatal(err)
	}
	claimed, err := repository.ClaimPendingSegmentWriteIntents(ctx, "worker-integrity", 1, time.Minute, 0)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claim=%+v err=%v", claimed, err)
	}
	if err := repository.FailSegmentWriteIntentIntegrity(ctx, intent.IntentID, "worker-integrity", "digest mismatch"); err != nil {
		t.Fatal(err)
	}
	if err := repository.CreateSegmentWriteIntent(ctx, domain.SegmentWriteIntent{IntentID: "another-" + sessionID, SessionID: sessionID,
		FirstSequence: 1, LastSequence: 1, ObjectKey: "recordings/v1/" + sessionID + "/" + strings.Repeat("c", 64), CiphertextSHA256: make([]byte, 32)}); !errors.Is(err, domain.ErrIntegrity) {
		t.Fatalf("new intent after integrity failure = %v, want ErrIntegrity", err)
	}
	var last int64
	if err := db.QueryRowContext(ctx, `SELECT last_sequence FROM video_recordings WHERE session_id = $1`, sessionID).Scan(&last); err != nil || last != 0 {
		t.Fatalf("last_sequence=%d err=%v", last, err)
	}
}

func TestPostgresStore_SegmentIntentAuditOutboxLifecycleAndLeases(t *testing.T) {
	db := testDB(t)
	repository := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	// The shared integration database may contain pending rows from prior interrupted runs.
	if _, err := db.ExecContext(ctx, `UPDATE video_recording_intent_audit_outbox SET status='delivered', delivered_at=now(), lease_owner=NULL, lease_until=NULL WHERE status='pending'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE video_recording_segment_intents SET status='abandoned', lease_owner=NULL, lease_until=NULL, updated_at=now() WHERE status='pending'`); err != nil {
		t.Fatal(err)
	}
	sessionID := uniqueSessionID("intent-audit-outbox")
	if err := repository.BeginRecording(ctx, sessionID, "kek-v1", []byte("wrapped key")); err != nil {
		t.Fatal(err)
	}
	intent := domain.SegmentWriteIntent{IntentID: "intent-" + sessionID, SessionID: sessionID,
		FirstSequence: 1, LastSequence: 1, ObjectKey: "recordings/v1/" + sessionID + "/" + strings.Repeat("d", 64),
		CiphertextSHA256: bytes.Repeat([]byte{0x44}, 32)}
	if err := repository.CreateSegmentWriteIntent(ctx, intent); err != nil {
		t.Fatalf("CreateSegmentWriteIntent: %v", err)
	}
	var prepared int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM video_recording_intent_audit_outbox WHERE intent_id=$1 AND event_type='prepared' AND status='pending'`, intent.IntentID).Scan(&prepared); err != nil || prepared != 1 {
		t.Fatalf("prepared outbox rows=%d err=%v", prepared, err)
	}

	claimed, err := repository.ClaimSegmentIntentAuditEvents(ctx, "audit-worker-a", 10, time.Minute)
	if err != nil || len(claimed) != 1 || claimed[0].EventType != "prepared" || claimed[0].Attempts != 1 {
		t.Fatalf("first audit claim=%+v err=%v", claimed, err)
	}
	if second, err := repository.ClaimSegmentIntentAuditEvents(ctx, "audit-worker-b", 10, time.Minute); err != nil || len(second) != 0 {
		t.Fatalf("concurrent audit claim=%+v err=%v; lease must exclude another worker", second, err)
	}
	if err := repository.MarkSegmentIntentAuditEventDelivered(ctx, claimed[0].EventID, "audit-worker-b"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("wrong-owner delivery=%v, want ErrConflict", err)
	}
	if err := repository.RetrySegmentIntentAuditEvent(ctx, claimed[0].EventID, "audit-worker-a", errors.New("temporary audit outage"), time.Second); err != nil {
		t.Fatalf("RetrySegmentIntentAuditEvent: %v", err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE video_recording_intent_audit_outbox SET next_attempt_at=now() WHERE event_id=$1`, claimed[0].EventID); err != nil {
		t.Fatal(err)
	}
	reclaimed, err := repository.ClaimSegmentIntentAuditEvents(ctx, "audit-worker-b", 10, time.Minute)
	if err != nil || len(reclaimed) != 1 || reclaimed[0].Attempts != 2 {
		t.Fatalf("retry audit claim=%+v err=%v", reclaimed, err)
	}
	if err := repository.MarkSegmentIntentAuditEventDelivered(ctx, reclaimed[0].EventID, "audit-worker-b"); err != nil {
		t.Fatalf("MarkSegmentIntentAuditEventDelivered: %v", err)
	}

	segment := domain.SegmentMetadata{SessionID: sessionID, FirstSequence: 1, LastSequence: 1,
		ObjectKey: intent.ObjectKey, VersionID: "worm-version-outbox", SHA256: append([]byte(nil), intent.CiphertextSHA256...)}
	if err := repository.CompleteSegmentWriteIntent(ctx, intent.IntentID, "", segment); err != nil {
		t.Fatalf("CompleteSegmentWriteIntent: %v", err)
	}
	var recovered int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM video_recording_intent_audit_outbox WHERE intent_id=$1 AND event_type='recovered' AND status='pending'`, intent.IntentID).Scan(&recovered); err != nil || recovered != 1 {
		t.Fatalf("recovered outbox rows=%d err=%v", recovered, err)
	}
	recoveredEvents, err := repository.ClaimSegmentIntentAuditEvents(ctx, "audit-worker-c", 10, time.Minute)
	if err != nil || len(recoveredEvents) != 1 || recoveredEvents[0].EventType != "recovered" {
		t.Fatalf("recovered event claim=%+v err=%v", recoveredEvents, err)
	}
	if err := repository.MarkSegmentIntentAuditEventDelivered(ctx, recoveredEvents[0].EventID, "audit-worker-c"); err != nil {
		t.Fatalf("mark recovered event delivered: %v", err)
	}
}

func TestPostgresStore_SegmentIntentAbandonedAndIntegrityFailureEmitOutboxEvents(t *testing.T) {
	db := testDB(t)
	repository := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	// Keep claims scoped to rows created by this test, even after an interrupted prior run.
	if _, err := db.ExecContext(ctx, `UPDATE video_recording_intent_audit_outbox SET status='delivered', delivered_at=now(), lease_owner=NULL, lease_until=NULL WHERE status='pending'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE video_recording_segment_intents SET status='abandoned', lease_owner=NULL, lease_until=NULL, updated_at=now() WHERE status='pending'`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		finalize  func(string, string) error
		wantEvent string
	}{
		{name: "abandoned", wantEvent: "abandoned", finalize: func(id, owner string) error { return repository.AbandonSegmentWriteIntent(ctx, id, owner) }},
		{name: "integrity failed", wantEvent: "integrity_failed", finalize: func(id, owner string) error {
			return repository.FailSegmentWriteIntentIntegrity(ctx, id, owner, "digest mismatch")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sessionID := uniqueSessionID("intent-audit-" + strings.ReplaceAll(tc.name, " ", "-"))
			if err := repository.BeginRecording(ctx, sessionID, "kek-v1", []byte("wrapped key")); err != nil {
				t.Fatal(err)
			}
			intent := domain.SegmentWriteIntent{IntentID: "intent-" + sessionID, SessionID: sessionID,
				FirstSequence: 1, LastSequence: 1, ObjectKey: "recordings/v1/" + sessionID + "/" + strings.Repeat("e", 64),
				CiphertextSHA256: bytes.Repeat([]byte{0x55}, 32)}
			if err := repository.CreateSegmentWriteIntent(ctx, intent); err != nil {
				t.Fatal(err)
			}
			claimed, err := repository.ClaimPendingSegmentWriteIntents(ctx, "worker-"+tc.wantEvent, 1, time.Minute, 0)
			if err != nil || len(claimed) != 1 {
				t.Fatalf("claim intent=%+v err=%v", claimed, err)
			}
			if err := tc.finalize(intent.IntentID, "worker-"+tc.wantEvent); err != nil {
				t.Fatalf("finalize intent: %v", err)
			}
			var count int
			if err := db.QueryRowContext(ctx, `SELECT count(*) FROM video_recording_intent_audit_outbox WHERE intent_id=$1 AND event_type=$2 AND status='pending'`, intent.IntentID, tc.wantEvent).Scan(&count); err != nil || count != 1 {
				t.Fatalf("%s outbox rows=%d err=%v", tc.wantEvent, count, err)
			}
		})
	}
}

func TestPostgresStore_AbandonedSegmentIntentAllowsClientResubmission(t *testing.T) {
	db := testDB(t)
	clearPendingSegmentIntentsForTest(t, db)
	repository := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	sessionID := uniqueSessionID("write-intent-resubmit")
	if err := repository.BeginRecording(ctx, sessionID, "kek-v1", []byte("wrapped key")); err != nil {
		t.Fatal(err)
	}
	first := domain.SegmentWriteIntent{IntentID: "intent-first-" + sessionID, SessionID: sessionID,
		FirstSequence: 1, LastSequence: 1, ObjectKey: "recordings/v1/" + sessionID + "/" + strings.Repeat("f", 64),
		CiphertextSHA256: bytes.Repeat([]byte{0x66}, 32)}
	if err := repository.CreateSegmentWriteIntent(ctx, first); err != nil {
		t.Fatalf("create first intent: %v", err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE video_recording_segment_intents SET created_at=now()-interval '2 hours' WHERE intent_id=$1`, first.IntentID); err != nil {
		t.Fatalf("age intent beyond grace: %v", err)
	}
	claimed, err := repository.ClaimPendingSegmentWriteIntents(ctx, "abandon-worker", 1, time.Minute, time.Minute)
	if err != nil || len(claimed) != 1 || claimed[0].IntentID != first.IntentID {
		t.Fatalf("claim expired intent=%+v err=%v", claimed, err)
	}
	if err := repository.AbandonSegmentWriteIntent(ctx, first.IntentID, "abandon-worker"); err != nil {
		t.Fatalf("abandon intent: %v", err)
	}
	second := domain.SegmentWriteIntent{IntentID: "intent-second-" + sessionID, SessionID: sessionID,
		FirstSequence: 1, LastSequence: 1, ObjectKey: "recordings/v1/" + sessionID + "/" + strings.Repeat("1", 64),
		CiphertextSHA256: bytes.Repeat([]byte{0x77}, 32)}
	if err := repository.CreateSegmentWriteIntent(ctx, second); err != nil {
		t.Fatalf("new intent after abandoned reservation: %v", err)
	}
	var firstStatus, secondStatus string
	if err := db.QueryRowContext(ctx, `SELECT status FROM video_recording_segment_intents WHERE intent_id=$1`, first.IntentID).Scan(&firstStatus); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT status FROM video_recording_segment_intents WHERE intent_id=$1`, second.IntentID).Scan(&secondStatus); err != nil {
		t.Fatal(err)
	}
	if firstStatus != "abandoned" || secondStatus != "pending" {
		t.Fatalf("intent states first=%q second=%q", firstStatus, secondStatus)
	}
}

// ADR-0206: both stores read the inputs in their order and the markers without them.
func TestVideoInputsAndMarkers(t *testing.T) {
	t.Run("memory", func(t *testing.T) { runVideoInputContract(t, infrastructure.NewMemoryStore()) })
	t.Run("postgres", func(t *testing.T) { runVideoInputContract(t, infrastructure.NewPostgresStore(testDB(t))) })
}

func runVideoInputContract(t *testing.T, repository domain.Repository) {
	t.Helper()
	ctx, sessionID := context.Background(), uniqueSessionID("inputs")
	// Event ids in the reverse order of the sequence: the sequence alone orders the inputs.
	for _, sequence := range []uint64{1, 2, 3} {
		event := domain.VideoRecordingEvent{EventID: fmt.Sprintf("in-%d-%s", 9-sequence, sessionID), SessionID: sessionID, EventType: "screen_input", Protocol: "vnc",
			Source: "requester", AccountID: "a1", ActorUserID: "u-alice", ActorKind: "requester", InputSequence: sequence, InputKind: "key", InputSHA256: strings.Repeat("a", 64)}
		if sequence == 2 {
			event.Source, event.ActorKind, event.ActorUserID, event.TakeoverRequestID, event.TakeoverMode = "administrator", "administrator", "u-admin", "tak_1", "shared"
		}
		if _, err := repository.RecordVideoEvent(ctx, event); err != nil {
			t.Fatal(err)
		}
	}
	marker := domain.VideoRecordingEvent{EventID: "vault-" + sessionID, SessionID: sessionID, EventType: "secret_injection_started", Protocol: "vnc", Source: "vault", AccountID: "a1"}
	if _, err := repository.RecordVideoEvent(ctx, marker); err != nil {
		t.Fatal(err)
	}
	scan := func(after uint64, limit, stopAfter int) (got []string) {
		if err := repository.ScanVideoInputs(ctx, sessionID, after, limit, func(e domain.VideoRecordingEvent) bool {
			if e.OccurredAt.IsZero() {
				t.Errorf("input %d without its time", e.InputSequence)
			}
			got = append(got, fmt.Sprintf("%d:%s/%s/%s/%s/%s", e.InputSequence, e.ActorUserID, e.ActorKind, e.TakeoverRequestID, e.TakeoverMode, e.InputKind))
			return len(got) < stopAfter
		}); err != nil {
			t.Fatal(err)
		}
		return got
	}
	want := []string{"1:u-alice/requester///key", "2:u-admin/administrator/tak_1/shared/key", "3:u-alice/requester///key"}
	for name, c := range map[string]struct {
		got, want []string
	}{
		"all":        {scan(0, 10, 10), want},
		"after one":  {scan(1, 10, 10), want[1:]},
		"limited":    {scan(0, 2, 10), want[:2]},
		"stopped":    {scan(0, 10, 1), want[:1]},
		"at the end": {scan(3, 10, 10), nil},
	} {
		if strings.Join(c.got, " ") != strings.Join(c.want, " ") {
			t.Errorf("%s: %v, want %v", name, c.got, c.want)
		}
	}
	markers, err := repository.GetVideoMarkers(ctx, sessionID, domain.EventCursor{}, 10)
	if err != nil || len(markers) != 1 || markers[0].EventID != marker.EventID {
		t.Fatalf("markers = %+v, %v", markers, err)
	}
	if events, err := repository.GetVideoEvents(ctx, sessionID, domain.EventCursor{}, 10); err != nil || len(events) != 4 {
		t.Fatalf("events = %+v, %v", events, err)
	}
}
