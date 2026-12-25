package application_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/infrastructure"
)

const (
	wormCrashHelperEnv  = "OPENBASTION_WORM_CRASH_HELPER"
	wormCrashSessionEnv = "OPENBASTION_WORM_CRASH_SESSION_ID"
	wormCrashMarkerEnv  = "OPENBASTION_WORM_CRASH_MARKER"
)

type crashAuditEmitter struct{ *auditEmitter }

func (a *crashAuditEmitter) RecordManifestCheckpoint(_ context.Context, checkpoint domain.ManifestCheckpoint) (string, error) {
	return "crash-test-checkpoint-" + checkpoint.OperationID, nil
}

func (a *crashAuditEmitter) VerifyManifestCheckpoint(context.Context, domain.ManifestCheckpoint) error {
	return nil
}

type exitAfterS3Put struct {
	domain.ObjectStore
	markerPath string
}

// Put commits the S3 object and records its identity, then terminates the process before
// RecordSegment can receive the VersionId or start the PostgreSQL append transaction.
func (s exitAfterS3Put) Put(ctx context.Context, key string, ciphertext []byte) (string, error) {
	versionID, err := s.ObjectStore.Put(ctx, key, ciphertext)
	if err != nil {
		return "", err
	}
	if err := writeCrashMarker(s.markerPath, key, versionID); err != nil {
		return "", err
	}
	// Hold the child at the exact crash boundary. The parent sends SIGKILL, so no Go
	// defers or process shutdown hooks can run after the durable S3 PUT.
	select {}
}

// writeCrashMarker makes the marker appear whole: the parent kills this process as soon as it exists.
func writeCrashMarker(path, key, versionID string) error {
	marker, err := os.OpenFile(path+".tmp", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(marker, "%s\n%s\n", key, versionID); err != nil {
		_ = marker.Close()
		return err
	}
	if err := marker.Sync(); err != nil {
		_ = marker.Close()
		return err
	}
	if err := marker.Close(); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

func TestWriteCrashMarker_IsNeverSeenIncomplete(t *testing.T) {
	dir := t.TempDir()
	for i := range 200 {
		path := filepath.Join(dir, strconv.Itoa(i))
		written := make(chan error, 1)
		go func() { written <- writeCrashMarker(path, "key", "version") }()
		var seen []byte
		for err := os.ErrNotExist; errors.Is(err, os.ErrNotExist); {
			seen, err = os.ReadFile(path)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			if err != nil && len(written) == 1 {
				if _, statErr := os.Stat(path); statErr != nil {
					t.Fatalf("no marker: %v", <-written)
				}
			}
		}
		if string(seen) != "key\nversion\n" {
			t.Fatalf("marker %d first seen as %q", i, seen)
		}
		if err := <-written; err != nil {
			t.Fatal(err)
		}
	}
}

func TestCrashAfterS3PutBeforePostgresAppendLeavesDiscoverableVersion(t *testing.T) {
	if os.Getenv(wormCrashHelperEnv) == "1" {
		runWORMCrashChild(t)
		return
	}
	if runtime.GOOS != "linux" {
		t.Skip("the hard-crash integration test uses Linux SIGKILL semantics")
	}
	if os.Getenv("TEST_DATABASE_URL") == "" || os.Getenv("S3_WORM_TEST_ENDPOINT") == "" ||
		os.Getenv("S3_WORM_TEST_RECORDER_ACCESS_KEY") == "" || os.Getenv("S3_WORM_TEST_RECORDER_SECRET_KEY") == "" ||
		os.Getenv("S3_WORM_TEST_PROVISIONER_ACCESS_KEY") == "" || os.Getenv("S3_WORM_TEST_PROVISIONER_SECRET_KEY") == "" {
		t.Skip("requires TEST_DATABASE_URL and the two S3_WORM_TEST identities against a disposable Object-Lock bucket")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	db := openWORMCrashTestDB(t)
	repository := infrastructure.NewPostgresStore(db)
	provisioner, recorder, retentionDays := wormCrashTestObjectStores(t)
	if err := provisioner.ConfigureDefaultRetention(ctx, retentionDays); err != nil {
		t.Fatalf("provisioner retention readiness: %v", err)
	}
	if err := recorder.RequireDefaultRetention(retentionDays); err != nil {
		t.Fatal(err)
	}
	if err := recorder.Ready(ctx); err != nil {
		t.Fatalf("Recorder WORM readiness: %v", err)
	}

	sessionID := fmt.Sprintf("worm-crash-window-%d", time.Now().UnixNano())
	markerPath := filepath.Join(t.TempDir(), "written-object.txt")
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCrashAfterS3PutBeforePostgresAppendLeavesDiscoverableVersion$")
	cmd.Env = append(os.Environ(),
		wormCrashHelperEnv+"=1",
		wormCrashSessionEnv+"="+sessionID,
		wormCrashMarkerEnv+"="+markerPath,
	)
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		t.Fatalf("starting crash helper: %v", err)
	}
	childRunning := true
	defer func() {
		if childRunning {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	deadline := time.NewTimer(30 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(markerPath); err == nil {
			break
		} else if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("checking crash marker: %v", err)
		}
		select {
		case <-deadline.C:
			t.Fatalf("crash helper did not reach the post-PUT boundary within 30 seconds; output:\n%s", output.String())
		case <-ctx.Done():
			t.Fatalf("crash helper context ended before the post-PUT boundary: %v", ctx.Err())
		case <-ticker.C:
		}
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatalf("sending SIGKILL to crash helper: %v", err)
	}
	runErr := cmd.Wait()
	childRunning = false
	var exitErr *exec.ExitError
	if !errors.As(runErr, &exitErr) || exitErr.ExitCode() != -1 {
		t.Fatalf("crash helper exit = %v, want signal termination by SIGKILL; output:\n%s", runErr, output.String())
	}

	marker, err := os.ReadFile(markerPath)
	if err != nil {
		t.Fatalf("crash helper did not persist the written object identity: %v; output:\n%s", err, output.String())
	}
	parts := strings.Split(strings.TrimSpace(string(marker)), "\n")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		t.Fatalf("invalid crash marker %q", marker)
	}
	objectKey, versionID := parts[0], parts[1]

	if _, err := repository.GetSegment(ctx, sessionID, 1); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("PostgreSQL segment after abrupt exit = %v, want ErrNotFound", err)
	}
	ciphertext, err := recorder.Get(ctx, objectKey, versionID)
	if err != nil || len(ciphertext) == 0 {
		t.Fatalf("retained object version after crash: bytes=%d err=%v", len(ciphertext), err)
	}

	report, err := application.InventoryOrphanVersions(ctx, recorder, repository, time.Now().UTC(), 24*time.Hour, application.MaxInventoryVersions)
	if err != nil {
		t.Fatalf("read-only orphan inventory after crash: %v", err)
	}
	discovered := false
	for _, orphan := range report.OrphanVersions {
		if orphan.Key == objectKey && orphan.VersionID == versionID {
			discovered = true
			break
		}
	}
	if !discovered {
		t.Fatalf("inventory did not identify crash-orphaned version %q/%q; report: %+v", objectKey, versionID, report)
	}

	// ADR-0220: after the crash, a fresh Recorder instance must reconcile the durable
	// PostgreSQL intent with the exact immutable S3 version and publish the manifest checkpoint.
	audit := &crashAuditEmitter{auditEmitter: &auditEmitter{}}
	recovered := application.NewRecorderService(repository, recorder, testKeyWrapper(t), &authorization{}, audit)
	if err := recovered.RecoverPendingSegmentWriteIntents(ctx, 32, 0); err != nil {
		t.Fatalf("recovering pending intent after SIGKILL: %v", err)
	}
	stored, err := repository.GetSegment(ctx, sessionID, 1)
	if err != nil {
		t.Fatalf("reading recovered PostgreSQL segment: %v", err)
	}
	if stored.ObjectKey != objectKey || stored.VersionID != versionID || len(stored.SHA256) == 0 {
		t.Fatalf("recovered segment does not reference the exact crash object: %+v", stored)
	}
	segments, checkpoint, err := repository.GetSegmentsFromWithManifest(ctx, sessionID, 1, 10)
	if err != nil {
		t.Fatalf("verifying recovered manifest: %v", err)
	}
	if len(segments) != 1 || checkpoint.LastSequence != 1 || len(checkpoint.HeadDigest) == 0 {
		t.Fatalf("recovered manifest state: segments=%d checkpoint=%+v", len(segments), checkpoint)
	}
	if err := recovered.FlushSegmentIntentAuditEvents(ctx, 10); err != nil {
		t.Fatalf("flushing recovered intent audit event: %v", err)
	}
	if len(audit.events) == 0 {
		t.Fatal("recovered intent audit event was not emitted")
	}
}

func runWORMCrashChild(t *testing.T) {
	t.Helper()
	db := openWORMCrashTestDB(t)
	objects := wormCrashTestRecorderStore(t)
	repository := infrastructure.NewPostgresStore(db)
	sessionID := os.Getenv(wormCrashSessionEnv)
	markerPath := os.Getenv(wormCrashMarkerEnv)
	if sessionID == "" || markerPath == "" {
		t.Fatal("crash helper session and marker path are required")
	}
	service := application.NewRecorderService(
		repository,
		exitAfterS3Put{ObjectStore: objects, markerPath: markerPath},
		testKeyWrapper(t), &authorization{}, &auditEmitter{},
	)
	writer, err := service.BeginRecording(context.Background(), sessionID)
	if err != nil {
		t.Fatalf("BeginRecording before crash: %v", err)
	}
	if err := writer.RecordSegment(context.Background(), oneFrameSegment(sessionID, 1)); err != nil {
		t.Fatalf("RecordSegment before crash point: %v", err)
	}
	t.Fatal("crash injection did not terminate the child process")
}

func wormCrashTestObjectStores(t *testing.T) (*infrastructure.S3ObjectStore, *infrastructure.S3ObjectStore, uint) {
	t.Helper()
	endpoint := os.Getenv("S3_WORM_TEST_ENDPOINT")
	bucket := os.Getenv("S3_WORM_TEST_BUCKET")
	if bucket == "" {
		bucket = "openbastion-recordings"
	}
	provisioner, err := infrastructure.NewS3ObjectStore(endpoint, bucket,
		os.Getenv("S3_WORM_TEST_PROVISIONER_ACCESS_KEY"), os.Getenv("S3_WORM_TEST_PROVISIONER_SECRET_KEY"),
		"", "", "", nil, strings.HasPrefix(endpoint, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	recorder := wormCrashTestRecorderStore(t)
	return provisioner, recorder, wormCrashRetentionDays(t)
}

func openWORMCrashTestDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Fatal("TEST_DATABASE_URL is required for the WORM crash integration test")
	}
	db, err := infrastructure.OpenPostgres(context.Background(), dsn)
	if err != nil {
		t.Fatalf("opening PostgreSQL for WORM crash integration: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func wormCrashTestRecorderStore(t *testing.T) *infrastructure.S3ObjectStore {
	t.Helper()
	endpoint := os.Getenv("S3_WORM_TEST_ENDPOINT")
	bucket := os.Getenv("S3_WORM_TEST_BUCKET")
	if bucket == "" {
		bucket = "openbastion-recordings"
	}
	store, err := infrastructure.NewS3ObjectStore(endpoint, bucket,
		os.Getenv("S3_WORM_TEST_RECORDER_ACCESS_KEY"), os.Getenv("S3_WORM_TEST_RECORDER_SECRET_KEY"),
		"", "", "", nil, strings.HasPrefix(endpoint, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func wormCrashRetentionDays(t *testing.T) uint {
	t.Helper()
	if raw := os.Getenv("S3_WORM_TEST_RETENTION_DAYS"); raw != "" {
		parsed, err := strconv.ParseUint(raw, 10, 16)
		if err != nil || parsed == 0 || parsed > 36500 {
			t.Fatalf("invalid S3_WORM_TEST_RETENTION_DAYS %q", raw)
		}
		return uint(parsed)
	}
	return 365
}
