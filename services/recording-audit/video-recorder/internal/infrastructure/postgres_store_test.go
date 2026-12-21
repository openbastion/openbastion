package infrastructure_test

import (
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
