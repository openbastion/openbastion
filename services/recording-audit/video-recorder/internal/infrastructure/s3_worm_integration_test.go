package infrastructure

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lib/pq"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/openbastion/openbastion/pkg/dbpool"
	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/restore"
)

// rawS3 is a bare S3 client, for what S3ObjectStore has no method for.
func rawS3(t *testing.T, endpoint, access, secret string) *minio.Client {
	t.Helper()
	u, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	client, err := minio.New(u.Host, &minio.Options{
		Creds: credentials.NewStaticV4(access, secret, ""), Secure: u.Scheme == "https",
		Region: "us-east-1", BucketLookup: minio.BucketLookupPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// TestSeaweedFSWORMComplianceIntegration exercises the pinned SeaweedFS S3 implementation.
// It is opt-in because it requires a disposable, Object-Lock-enabled bucket and three independent
// S3 identities. The provisioner identity must not have object or delete permissions.
func TestSeaweedFSWORMComplianceIntegration(t *testing.T) {
	endpoint := os.Getenv("S3_WORM_TEST_ENDPOINT")
	if endpoint == "" {
		t.Skip("set S3_WORM_TEST_ENDPOINT to run the SeaweedFS WORM integration test")
	}
	bucket := envOrDefault("S3_WORM_TEST_BUCKET", "openbastion-recordings")
	provisionerAccess := os.Getenv("S3_WORM_TEST_PROVISIONER_ACCESS_KEY")
	provisionerSecret := os.Getenv("S3_WORM_TEST_PROVISIONER_SECRET_KEY")
	recorderAccess := os.Getenv("S3_WORM_TEST_RECORDER_ACCESS_KEY")
	recorderSecret := os.Getenv("S3_WORM_TEST_RECORDER_SECRET_KEY")
	if provisionerAccess == "" || provisionerSecret == "" || recorderAccess == "" || recorderSecret == "" {
		t.Fatal("both provisioner and recorder S3 test credentials are required")
	}
	days := uint(365)
	if raw := os.Getenv("S3_WORM_TEST_RETENTION_DAYS"); raw != "" {
		parsed, err := strconv.ParseUint(raw, 10, 16)
		if err != nil || parsed == 0 || parsed > 36500 {
			t.Fatalf("invalid S3_WORM_TEST_RETENTION_DAYS %q", raw)
		}
		days = uint(parsed)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	provisioner, err := NewS3ObjectStore(endpoint, bucket, provisionerAccess, provisionerSecret, "", "", "", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	recorder, err := NewS3ObjectStore(endpoint, bucket, recorderAccess, recorderSecret, "", "", "", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	// The store cannot delete nor change a lock: these clients, with the same identities, try to.
	provisionerS3 := rawS3(t, endpoint, provisionerAccess, provisionerSecret)
	recorderS3 := rawS3(t, endpoint, recorderAccess, recorderSecret)
	if err := provisioner.ConfigureDefaultRetention(ctx, days); err != nil {
		t.Fatalf("provisioner could not configure COMPLIANCE retention: %v", err)
	}
	if err := provisioner.ConfigureDefaultRetention(ctx, days+1); err == nil {
		t.Fatal("provisioner silently changed an existing default retention policy")
	}
	if err := recorder.RequireDefaultRetention(days); err != nil {
		t.Fatal(err)
	}
	if err := recorder.Ready(ctx); err != nil {
		t.Fatalf("recorder readiness rejected the configured WORM bucket: %v", err)
	}

	// The provisioner must not be able to write recording objects.
	key := newWORMTestObjectKey(t)
	if _, err := provisioner.Put(ctx, key, []byte("provisioner must not write objects")); !isS3AccessDenied(err) {
		t.Fatalf("provisioner Put error = %v, want AccessDenied", err)
	}
	if err := provisionerS3.RemoveBucket(ctx, bucket); !isS3AccessDenied(err) {
		t.Fatalf("provisioner RemoveBucket error = %v, want AccessDenied", err)
	}

	firstPayload := []byte("first immutable recording segment")
	firstVersion, err := recorder.Put(ctx, key, firstPayload)
	if err != nil {
		t.Fatalf("recorder Put: %v", err)
	}
	if firstVersion == "" {
		t.Fatal("SeaweedFS returned an empty VersionId")
	}
	mode, retainUntil, err := recorderS3.GetObjectRetention(ctx, bucket, key, firstVersion)
	if err != nil {
		t.Fatalf("reading object retention: %v", err)
	}
	if mode == nil || *mode != minio.Compliance || retainUntil == nil || !retainUntil.After(time.Now()) {
		t.Fatalf("object retention = mode %v until %v, want future COMPLIANCE retention", mode, retainUntil)
	}
	if _, err := provisioner.Get(ctx, key, firstVersion); !isS3AccessDenied(err) {
		t.Fatalf("provisioner Get error = %v, want AccessDenied", err)
	}
	got, err := recorder.Get(ctx, key, firstVersion)
	if err != nil || !bytes.Equal(got, firstPayload) {
		t.Fatalf("version-pinned Get = %q, err=%v", got, err)
	}

	// The recorder cannot change bucket retention, delete the bucket, or bypass Governance.
	if err := recorderS3.SetBucketObjectLockConfig(ctx, bucket, ptr(minio.Compliance), &days, ptr(minio.Days)); !isS3AccessDenied(err) {
		t.Fatalf("recorder SetBucketObjectLockConfig error = %v, want AccessDenied", err)
	}
	if err := recorderS3.RemoveBucket(ctx, bucket); !isS3AccessDenied(err) {
		t.Fatalf("recorder RemoveBucket error = %v, want AccessDenied", err)
	}
	if err := recorderS3.RemoveObject(ctx, bucket, key, minio.RemoveObjectOptions{VersionID: firstVersion, GovernanceBypass: true}); !isS3AccessDenied(err) {
		t.Fatalf("GovernanceBypass deletion error = %v, want AccessDenied", err)
	}
	if err := recorderS3.RemoveObject(ctx, bucket, key, minio.RemoveObjectOptions{VersionID: firstVersion}); !isS3AccessDenied(err) {
		t.Fatalf("protected version deletion error = %v, want AccessDenied", err)
	}

	// Overwriting the key creates a new version; the original remains addressable by VersionId.
	secondPayload := []byte("second version of the recording segment")
	secondVersion, err := recorder.Put(ctx, key, secondPayload)
	if err != nil {
		t.Fatalf("recorder overwrite: %v", err)
	}
	if secondVersion == "" || secondVersion == firstVersion {
		t.Fatalf("overwrite VersionId = %q, first VersionId = %q", secondVersion, firstVersion)
	}
	got, err = recorder.Get(ctx, key, firstVersion)
	if err != nil || !bytes.Equal(got, firstPayload) {
		t.Fatalf("original version after overwrite = %q, err=%v", got, err)
	}
	got, err = recorder.Get(ctx, key, secondVersion)
	if err != nil || !bytes.Equal(got, secondPayload) {
		t.Fatalf("second version = %q, err=%v", got, err)
	}

	// A key-only DELETE may add a delete marker; it must not destroy the protected versions.
	if err := recorderS3.RemoveObject(ctx, bucket, key, minio.RemoveObjectOptions{}); err != nil {
		t.Fatalf("key-only delete marker: %v", err)
	}
	for version, want := range map[string][]byte{firstVersion: firstPayload, secondVersion: secondPayload} {
		got, err := recorder.Get(ctx, key, version)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("version %s after delete marker = %q, err=%v", version, got, err)
		}
	}
	listed, err := recorder.ListVersions(ctx, 100)
	if err != nil {
		t.Fatalf("version-aware S3 inventory: %v", err)
	}
	if _, err := recorder.ListVersions(ctx, 1); err == nil {
		t.Fatal("truncated version inventory unexpectedly returned a partial success")
	}
	seen := map[string]bool{}
	for _, item := range listed {
		if item.Key == key {
			seen[item.VersionID] = item.IsDeleteMarker
		}
	}
	if _, ok := seen[firstVersion]; !ok {
		t.Fatalf("version inventory omitted original version %q", firstVersion)
	}
	if _, ok := seen[secondVersion]; !ok {
		t.Fatalf("version inventory omitted overwritten version %q", secondVersion)
	}
	markers := 0
	for _, isMarker := range seen {
		if isMarker {
			markers++
		}
	}
	if markers == 0 {
		t.Fatalf("version inventory omitted delete marker for %q: %+v", key, seen)
	}

	// CopyObject must create a separately retained destination version while preserving
	// the exact source version selected by VersionId (not whichever version is current).
	copyKey := newWORMTestObjectKey(t)
	copyInfo, err := recorderS3.CopyObject(ctx, minio.CopyDestOptions{Bucket: bucket, Object: copyKey},
		minio.CopySrcOptions{Bucket: bucket, Object: key, VersionID: firstVersion})
	if err != nil {
		t.Fatalf("CopyObject from pinned source version: %v", err)
	}
	if copyInfo.VersionID == "" {
		t.Fatal("CopyObject returned an empty destination VersionId")
	}
	copyMode, copyRetainUntil, err := recorderS3.GetObjectRetention(ctx, bucket, copyKey, copyInfo.VersionID)
	if err != nil {
		t.Fatalf("reading copied object retention: %v", err)
	}
	if copyMode == nil || *copyMode != minio.Compliance || copyRetainUntil == nil || !copyRetainUntil.After(time.Now()) {
		t.Fatalf("copied object retention = mode %v until %v, want future COMPLIANCE retention", copyMode, copyRetainUntil)
	}
	copied, err := recorder.Get(ctx, copyKey, copyInfo.VersionID)
	if err != nil || !bytes.Equal(copied, firstPayload) {
		t.Fatalf("copied pinned source = %q, err=%v", copied, err)
	}

	// Force the SDK's multipart path (>16 MiB) and verify that the completed upload
	// receives its own immutable version and the bucket's default COMPLIANCE retention.
	multipartKey := newWORMTestObjectKey(t)
	multipartPayload := bytes.Repeat([]byte("worm-multipart-segment-"), (17<<20)/len("worm-multipart-segment-"))
	multipartInfo, err := recorderS3.PutObject(ctx, bucket, multipartKey, bytes.NewReader(multipartPayload), int64(len(multipartPayload)),
		minio.PutObjectOptions{ContentType: "application/octet-stream", PartSize: 5 << 20})
	if err != nil {
		t.Fatalf("multipart PutObject: %v", err)
	}
	if multipartInfo.VersionID == "" {
		t.Fatal("multipart PutObject returned an empty VersionId")
	}
	multipartMode, multipartRetainUntil, err := recorderS3.GetObjectRetention(ctx, bucket, multipartKey, multipartInfo.VersionID)
	if err != nil {
		t.Fatalf("reading multipart object retention: %v", err)
	}
	if multipartMode == nil || *multipartMode != minio.Compliance || multipartRetainUntil == nil || !multipartRetainUntil.After(time.Now()) {
		t.Fatalf("multipart object retention = mode %v until %v, want future COMPLIANCE retention", multipartMode, multipartRetainUntil)
	}
	obj, err := recorderS3.GetObject(ctx, bucket, multipartKey, minio.GetObjectOptions{VersionID: multipartInfo.VersionID})
	if err != nil {
		t.Fatalf("opening multipart version: %v", err)
	}
	gotMultipart, readErr := io.ReadAll(obj)
	closeErr := obj.Close()
	if readErr != nil || closeErr != nil || !bytes.Equal(gotMultipart, multipartPayload) {
		t.Fatalf("multipart version content mismatch: bytes=%d readErr=%v closeErr=%v", len(gotMultipart), readErr, closeErr)
	}
}

type restoreIntegrationProofs struct{}

func (restoreIntegrationProofs) VerifyProof(context.Context, restore.ExternalProof) error { return nil }

type restoreIntegrationKeys struct{}

func (restoreIntegrationKeys) VerifyKeyVersion(context.Context, restore.KeyVersion) error { return nil }
func (restoreIntegrationKeys) VerifyWrappedKey(context.Context, restore.KeyVersion, restore.WrappedKey) error {
	return nil
}

type restoreIntegrationKeyAuditor struct{}

func (restoreIntegrationKeyAuditor) RecordKeyProof(_ context.Context, manifestID string, wrapped restore.WrappedKey, version restore.KeyVersion) (string, error) {
	if manifestID == "" || wrapped.SessionID == "" || wrapped.KeyID != version.KeyID || version.Version == "" {
		return "", errors.New("invalid test key proof")
	}
	return "audit-key-proof-" + wrapped.SessionID, nil
}

// This fixture integration proves the PostgreSQL/S3 read-only adapters and refusal of writes.
// Its checkpoint and key verifiers are deterministic fakes; the independent backup/replication
// exercise with real mTLS Audit and Transit dependencies lives in cmd/video-recorder tests.
func TestVideoRestoreValidatorPostgreSQLAndSeaweedFSReadOnlyFixtureIntegration(t *testing.T) {
	endpoint := os.Getenv("S3_WORM_TEST_ENDPOINT")
	dsn := os.Getenv("TEST_DATABASE_URL")
	bucket := envOrDefault("S3_WORM_TEST_BUCKET", "openbastion-recordings")
	recorderAccess := os.Getenv("S3_WORM_TEST_RECORDER_ACCESS_KEY")
	recorderSecret := os.Getenv("S3_WORM_TEST_RECORDER_SECRET_KEY")
	restoreAccess := os.Getenv("S3_WORM_TEST_RESTORE_ACCESS_KEY")
	restoreSecret := os.Getenv("S3_WORM_TEST_RESTORE_SECRET_KEY")
	if endpoint == "" || dsn == "" {
		t.Skip("S3_WORM_TEST_ENDPOINT and TEST_DATABASE_URL are required")
	}
	if recorderAccess == "" || recorderSecret == "" || restoreAccess == "" || restoreSecret == "" {
		t.Fatal("recorder and read-only restore S3 identities are required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	writer, err := NewS3ObjectStore(endpoint, bucket, recorderAccess, recorderSecret, "", "", "", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	days := uint(365)
	if raw := os.Getenv("S3_WORM_TEST_RETENTION_DAYS"); raw != "" {
		parsed, parseErr := strconv.ParseUint(raw, 10, 16)
		if parseErr != nil || parsed == 0 || parsed > 36500 {
			t.Fatalf("invalid S3_WORM_TEST_RETENTION_DAYS %q", raw)
		}
		days = uint(parsed)
	}
	if err := writer.RequireDefaultRetention(days); err != nil {
		t.Fatal(err)
	}
	if err := writer.Ready(ctx); err != nil {
		t.Fatalf("writer WORM readiness: %v", err)
	}

	db, err := OpenPostgres(ctx, dsn)
	if err != nil {
		t.Fatalf("opening PostgreSQL fixture database: %v", err)
	}
	defer db.Close()
	repository := NewPostgresStore(db)
	sessionID := fmt.Sprintf("restore-validator-%d", time.Now().UnixNano())
	if err := repository.BeginRecording(ctx, sessionID, "transit:transit/video-dek", []byte("wrapped-test-dek")); err != nil {
		t.Fatalf("BeginRecording: %v", err)
	}
	objectKey := newWORMTestObjectKey(t)
	ciphertext := []byte("test-only encrypted video segment payload")
	digest := sha256.Sum256(ciphertext)
	versionID, err := writer.Put(ctx, objectKey, ciphertext)
	if err != nil {
		t.Fatalf("writing immutable fixture segment: %v", err)
	}
	if err := repository.AppendSegment(ctx, domain.SegmentMetadata{
		SessionID: sessionID, FirstSequence: 1, LastSequence: 1,
		ObjectKey: objectKey, VersionID: versionID, SHA256: digest[:],
	}); err != nil {
		t.Fatalf("AppendSegment: %v", err)
	}

	var systemID string
	if err := db.QueryRowContext(ctx, "SELECT system_identifier::text FROM pg_control_system()").Scan(&systemID); err != nil {
		t.Fatalf("reading PostgreSQL system identifier: %v", err)
	}
	var schemaVersion int64
	if err := db.QueryRowContext(ctx, "SELECT max(version) FROM schema_migrations WHERE component = 'video-recorder'").Scan(&schemaVersion); err != nil {
		t.Fatalf("reading Video Recorder migration version: %v", err)
	}

	s3Versions, err := writer.ListVersions(ctx, 100000)
	if err != nil {
		t.Fatalf("listing complete source S3 version inventory: %v", err)
	}
	versionSizes := make(map[string]int64, len(s3Versions))
	for _, item := range s3Versions {
		if !item.IsDeleteMarker {
			versionSizes[item.Key+"\\x00"+item.VersionID] = item.Size
		}
	}
	segmentRows, err := db.QueryContext(ctx, `
		SELECT session_id, object_key, COALESCE(s3_version_id, ''), encode(ciphertext_sha256, 'hex')
		FROM video_recording_segments ORDER BY session_id, first_sequence`)
	if err != nil {
		t.Fatalf("reading all restored segment references: %v", err)
	}
	objects := make([]restore.ObjectVersion, 0)
	sessions := make(map[string]struct{})
	for segmentRows.Next() {
		var sessionID, objectKey, versionID, digestHex string
		if err := segmentRows.Scan(&sessionID, &objectKey, &versionID, &digestHex); err != nil {
			segmentRows.Close()
			t.Fatal(err)
		}
		if versionID == "" {
			segmentRows.Close()
			t.Fatalf("test database contains legacy segment without VersionId: session=%s key=%s", sessionID, objectKey)
		}
		size, exists := versionSizes[objectKey+"\\x00"+versionID]
		if !exists {
			segmentRows.Close()
			t.Fatalf("test database references absent exact S3 version: key=%s version=%s", objectKey, versionID)
		}
		objects = append(objects, restore.ObjectVersion{
			ObjectKey: objectKey, VersionID: versionID, SHA256Ciphertext: digestHex, Size: size,
		})
		sessions[sessionID] = struct{}{}
	}
	if err := segmentRows.Err(); err != nil {
		segmentRows.Close()
		t.Fatalf("iterating restored segment references: %v", err)
	}
	if err := segmentRows.Close(); err != nil {
		t.Fatalf("closing restored segment reference rows: %v", err)
	}
	if len(objects) == 0 {
		t.Fatal("restore integration requires at least one real PostgreSQL segment reference")
	}

	externalProofs := make([]restore.ExternalProof, 0, len(sessions))
	for sessionID := range sessions {
		var lastSequence int64
		var headDigest string
		if err := db.QueryRowContext(ctx, `
			SELECT last_sequence, encode(manifest_head, 'hex')
			FROM video_recordings WHERE session_id = $1`, sessionID).Scan(&lastSequence, &headDigest); err != nil {
			t.Fatalf("reading manifest checkpoint for session %s: %v", sessionID, err)
		}
		externalProofs = append(externalProofs, restore.ExternalProof{
			Kind: "video-checkpoint", Reference: "audit-event-" + sessionID,
			SessionID: sessionID, LastSequence: lastSequence, Digest: headDigest,
		})
	}
	keyRows, err := db.QueryContext(ctx, `
		SELECT DISTINCT r.key_id FROM video_recordings r
		JOIN video_recording_segments s ON s.session_id = r.session_id
		ORDER BY r.key_id`)
	if err != nil {
		t.Fatalf("reading all recording key identities: %v", err)
	}
	keyVersions := make([]restore.KeyVersion, 0)
	for keyRows.Next() {
		var keyID string
		if err := keyRows.Scan(&keyID); err != nil {
			keyRows.Close()
			t.Fatal(err)
		}
		keyVersions = append(keyVersions, restore.KeyVersion{Provider: "transit", KeyID: keyID, Version: "4"})
	}
	if err := keyRows.Err(); err != nil {
		keyRows.Close()
		t.Fatal(err)
	}
	if err := keyRows.Close(); err != nil {
		t.Fatal(err)
	}

	manifest := restore.Manifest{
		SchemaVersion: restore.ManifestSchemaVersion,
		ManifestID:    fmt.Sprintf("integration-%d", time.Now().UnixNano()),
		CreatedAt:     time.Now().UTC(), CreatedBy: "restore-integration-test",
		PostgreSQL: restore.PostgreSQLBackup{
			BackupID: "postgres-integration-backup", SystemID: systemID,
			WALStart: "0/0", WALEnd: "0/0", SchemaVersion: fmt.Sprintf("%03d", schemaVersion),
		},
		ObjectStore: restore.ObjectBackup{
			Provider: "s3", Bucket: bucket, BackupID: "seaweedfs-integration-backup",
			ReplicationPoint: "integration-replication-point",
		},
		Objects: objects, ExternalProofs: externalProofs, KeyVersions: keyVersions,
	}
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := manifest.Sign("integration-manifest-key", privateKey); err != nil {
		t.Fatalf("signing fixture manifest: %v", err)
	}

	restoreDSN, cleanupRole := createReadOnlyRestoreRole(t, ctx, db, dsn)
	defer cleanupRole()
	readOnlyDB, err := OpenPostgresReadOnly(ctx, restoreDSN, dbpool.Defaults())
	if err != nil {
		t.Fatalf("opening read-only restored PostgreSQL role: %v", err)
	}
	defer readOnlyDB.Close()

	readOnlyObjects, err := NewS3ReadOnlyObjectStore(endpoint, bucket, restoreAccess, restoreSecret, "", "", "", nil, true)
	if err != nil {
		t.Fatalf("creating read-only S3 restore adapter: %v", err)
	}
	if err := readOnlyObjects.RequireDefaultRetention(days); err != nil {
		t.Fatal(err)
	}
	if err := readOnlyObjects.Ready(ctx); err != nil {
		t.Fatalf("read-only restore S3 readiness: %v", err)
	}

	expected := RestoreBackupCoordinates{
		PostgreSQLBackupID:      manifest.PostgreSQL.BackupID,
		PostgreSQLSystemID:      manifest.PostgreSQL.SystemID,
		PostgreSQLWALStart:      manifest.PostgreSQL.WALStart,
		PostgreSQLWALEnd:        manifest.PostgreSQL.WALEnd,
		PostgreSQLSchemaVersion: manifest.PostgreSQL.SchemaVersion,
		ObjectProvider:          manifest.ObjectStore.Provider,
		ObjectBucket:            manifest.ObjectStore.Bucket,
		ObjectBackupID:          manifest.ObjectStore.BackupID,
		ObjectReplicationPoint:  manifest.ObjectStore.ReplicationPoint,
	}
	readOnlyStore := NewPostgresStore(readOnlyDB)
	validator := restore.Validator{
		Objects: readOnlyObjects, Inventory: readOnlyObjects,
		Catalog: readOnlyStore, Intents: readOnlyStore,
		Proofs: restoreIntegrationProofs{}, Keys: restoreIntegrationKeys{},
		KeyCatalog:      NewPostgresStore(readOnlyDB),
		KeyProofAuditor: restoreIntegrationKeyAuditor{},
		Backups:         RestoreBackupIdentityVerifier{DB: readOnlyDB, Objects: readOnlyObjects, Expected: expected},
	}
	report, err := validator.Validate(ctx, manifest, publicKey)
	if err != nil {
		t.Fatalf("validating real PostgreSQL and SeaweedFS restore fixtures: %v", err)
	}
	if !report.Valid {
		t.Fatalf("valid PostgreSQL + exact S3 version fixture rejected: %+v", report)
	}
	reportPublicKey, reportPrivateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := report.Sign("integration-report-key", reportPrivateKey); err != nil {
		t.Fatalf("signing restore report: %v", err)
	}
	if err := report.Verify(reportPublicKey); err != nil {
		t.Fatalf("verifying signed restore report: %v", err)
	}

	if _, err := readOnlyDB.ExecContext(ctx, "UPDATE video_recordings SET status = status WHERE session_id = $1", sessionID); err == nil {
		t.Fatal("read-only PostgreSQL restore role accepted UPDATE")
	}
	if _, err := readOnlyObjects.Put(ctx, objectKey, ciphertext); err == nil {
		t.Fatal("read-only S3 restore adapter accepted PUT")
	}
}

func createReadOnlyRestoreRole(t *testing.T, ctx context.Context, db *sql.DB, dsn string) (string, func()) {
	t.Helper()
	parsed, err := url.Parse(dsn)
	if err != nil || parsed.Scheme == "" || (parsed.Host == "" && parsed.Query().Get("host") == "") {
		t.Skip("read-only restore integration requires a PostgreSQL URL DSN with a TCP or Unix-socket host")
	}
	role := fmt.Sprintf("restore_validator_%d", time.Now().UnixNano())
	if _, err := db.ExecContext(ctx, "CREATE ROLE "+pq.QuoteIdentifier(role)+" NOLOGIN"); err != nil {
		t.Fatalf("creating read-only restore role: %v", err)
	}
	dropRole := func() {
		roleID := pq.QuoteIdentifier(role)
		_, _ = db.ExecContext(context.Background(), "REVOKE pg_monitor FROM "+roleID)
		_, _ = db.ExecContext(context.Background(), "DROP OWNED BY "+roleID)
		_, _ = db.ExecContext(context.Background(), "DROP ROLE IF EXISTS "+roleID)
	}
	var databaseName string
	if err := db.QueryRowContext(ctx, "SELECT current_database()").Scan(&databaseName); err != nil {
		dropRole()
		t.Fatal(err)
	}
	statements := []string{
		"GRANT CONNECT ON DATABASE " + pq.QuoteIdentifier(databaseName) + " TO " + pq.QuoteIdentifier(role),
		"GRANT USAGE ON SCHEMA public TO " + pq.QuoteIdentifier(role),
		"GRANT SELECT ON ALL TABLES IN SCHEMA public TO " + pq.QuoteIdentifier(role),
		"GRANT pg_monitor TO " + pq.QuoteIdentifier(role),
	}
	for _, statement := range statements {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			dropRole()
			t.Fatalf("granting read-only restore privilege: %v", err)
		}
	}
	// CI PostgreSQL uses peer authentication over a Unix socket and deliberately has no
	// TCP/password listener. Keep the authenticated superuser identity from TEST_DATABASE_URL,
	// then switch every pooled connection to the restricted NOLOGIN role at startup. The role
	// and default_transaction_read_only setting are applied before any application query runs.
	query := parsed.Query()
	options := strings.TrimSpace(query.Get("options") + " -c role=" + role + " -c default_transaction_read_only=on")
	query.Set("options", options)
	parsed.RawQuery = query.Encode()
	return parsed.String(), dropRole
}

func isS3AccessDenied(err error) bool {
	for current := err; current != nil; current = errors.Unwrap(current) {
		if minio.ToErrorResponse(current).Code == "AccessDenied" {
			return true
		}
	}
	return false
}

func newWORMTestObjectKey(t *testing.T) string {
	t.Helper()
	var nonce [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		t.Fatal(err)
	}
	return "recordings/v1/" + hex.EncodeToString(nonce[:])
}

func envOrDefault(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func ptr[T any](value T) *T { return &value }
