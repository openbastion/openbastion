package infrastructure

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"

	"github.com/openbastion/openbastion/pkg/transit"

	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/restore"
)

// ReadVersion exposes only exact-version reads to the restore validator. No latest-version
// fallback is possible through this adapter.
func (s *S3ObjectStore) ReadVersion(ctx context.Context, key, versionID string) ([]byte, error) {
	return s.Get(ctx, key, versionID)
}

// ReferencedVersions snapshots the exact S3 references in the restored PostgreSQL database.
// Historical rows without VersionId are returned separately and never promoted to WORM proof.
func (s *PostgresStore) ReferencedVersions(ctx context.Context) (map[string]string, []restore.LegacyReference, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT session_id, object_key, COALESCE(s3_version_id, ''), encode(ciphertext_sha256, 'hex')
  FROM video_recording_segments ORDER BY session_id, first_sequence`)
	if err != nil {
		return nil, nil, fmt.Errorf("querying restored video segment references: %w", err)
	}
	defer rows.Close()
	refs := make(map[string]string)
	legacy := make([]restore.LegacyReference, 0)
	for rows.Next() {
		var sessionID, objectKey, versionID, digest string
		if err := rows.Scan(&sessionID, &objectKey, &versionID, &digest); err != nil {
			return nil, nil, err
		}
		if versionID == "" {
			legacy = append(legacy, restore.LegacyReference{ObjectKey: objectKey, SessionID: sessionID, Reason: "missing S3 VersionId"})
			continue
		}
		id := objectKey + "\x00" + versionID
		if _, exists := refs[id]; exists {
			return nil, nil, fmt.Errorf("duplicate PostgreSQL object version reference %q", id)
		}
		refs[id] = digest
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	if err := rows.Close(); err != nil && err != sql.ErrNoRows {
		return nil, nil, err
	}
	return refs, legacy, nil
}

// WrappedKeys reads the complete restored recording-key inventory using SELECT only.
// Ciphertexts are passed directly to the verifier and are never copied into reports or logs.
func (s *PostgresStore) WrappedKeys(ctx context.Context) ([]restore.WrappedKey, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT session_id, key_id, wrapped_dek FROM video_recordings ORDER BY session_id`)
	if err != nil {
		return nil, fmt.Errorf("querying restored recording key material: %w", err)
	}
	defer rows.Close()
	keys := make([]restore.WrappedKey, 0)
	for rows.Next() {
		var item restore.WrappedKey
		if err := rows.Scan(&item.SessionID, &item.KeyID, &item.Ciphertext); err != nil {
			return nil, fmt.Errorf("scanning restored recording key material: %w", err)
		}
		keys = append(keys, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating restored recording key material: %w", err)
	}
	return keys, nil
}

// ListObjectVersions returns the complete, bounded version inventory without mutation.
func (s *S3ObjectStore) ListObjectVersions(ctx context.Context, limit int) ([]restore.InventoryObject, error) {
	versions, err := s.ListVersions(ctx, limit)
	if err != nil {
		return nil, err
	}
	result := make([]restore.InventoryObject, 0, len(versions))
	for _, version := range versions {
		result = append(result, restore.InventoryObject{ObjectKey: version.Key, VersionID: version.VersionID, Size: version.Size, DeleteMarker: version.IsDeleteMarker})
	}
	return result, nil
}

// ListRestoreIntents reads every durable segment intent and its finalized VersionId, if any.
// It is intentionally SELECT-only: restore validation never leases, recovers, abandons, or
// updates an intent.
func (s *PostgresStore) ListRestoreIntents(ctx context.Context) ([]restore.IntentSnapshot, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT i.intent_id, i.session_id, i.object_key,
			encode(i.ciphertext_sha256, 'hex'), i.status, i.created_at,
			COALESCE(s.s3_version_id, '')
		FROM video_recording_segment_intents i
		LEFT JOIN video_recording_segments s ON s.write_intent_id = i.intent_id
		ORDER BY i.created_at, i.intent_id`)
	if err != nil {
		return nil, fmt.Errorf("querying restored video segment intents: %w", err)
	}
	defer rows.Close()
	intents := make([]restore.IntentSnapshot, 0)
	for rows.Next() {
		var item restore.IntentSnapshot
		if err := rows.Scan(&item.IntentID, &item.SessionID, &item.ObjectKey,
			&item.SHA256Ciphertext, &item.Status, &item.CreatedAt, &item.VersionID); err != nil {
			return nil, fmt.Errorf("scanning restored video segment intent: %w", err)
		}
		intents = append(intents, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating restored video segment intents: %w", err)
	}
	return intents, nil
}

// AuditCheckpointProofReader verifies a video manifest head against the independently
// persisted Audit Service checkpoint over the already configured mutual-TLS client.
type AuditCheckpointProofReader struct {
	Audit *AuditHTTPClient
}

func (r AuditCheckpointProofReader) VerifyProof(ctx context.Context, proof restore.ExternalProof) error {
	if r.Audit == nil || proof.Kind != "video-checkpoint" || proof.SessionID == "" || proof.LastSequence < 1 {
		return restore.ErrProofMissing
	}
	digest, err := hex.DecodeString(proof.Digest)
	if err != nil || len(digest) != 32 {
		return errors.New("invalid external video checkpoint digest")
	}
	err = r.Audit.VerifyManifestCheckpoint(ctx, domain.ManifestCheckpoint{
		SessionID: proof.SessionID, LastSequence: proof.LastSequence, HeadDigest: digest,
	})
	if errors.Is(err, ErrAuditCheckpointMissing) {
		return restore.ErrProofMissing
	}
	return err
}

// AuditKeyProofRecorder writes a signed, secret-free event to the independent Audit Service
// after a historical wrapped DEK has been successfully decrypted.
type AuditKeyProofRecorder struct {
	Audit *AuditHTTPClient
}

func (r AuditKeyProofRecorder) RecordKeyProof(ctx context.Context, manifestID string, wrapped restore.WrappedKey, version restore.KeyVersion) (string, error) {
	if r.Audit == nil || manifestID == "" || wrapped.SessionID == "" || wrapped.KeyID == "" || version.Provider != "transit" || version.KeyID != wrapped.KeyID || version.Version == "" {
		return "", errors.New("restore key proof audit coordinates are incomplete")
	}
	return r.Audit.EmitEventWithID(ctx, "", "recording.restore.key_decryption_verified", "recording_key_restore", wrapped.SessionID, true, map[string]string{
		"manifest_id":  manifestID,
		"key_id":       wrapped.KeyID,
		"key_version":  version.Version,
		"verification": "transit_decrypt",
	})
}

// TransitKeyAvailability checks the exact historical Transit key version and performs a
// non-mutating DEK decryption proof. It never rotates or encrypts key material.
type TransitKeyAvailability struct {
	Client *transit.Client
}

func (v TransitKeyAvailability) VerifyKeyVersion(ctx context.Context, version restore.KeyVersion) error {
	if v.Client == nil || version.Provider != "transit" || version.KeyID != v.Client.KeyID() {
		return errors.New("restore manifest references an unavailable or unexpected Transit key")
	}
	number, err := strconv.ParseUint(version.Version, 10, 64)
	if err != nil || number == 0 {
		return errors.New("restore manifest contains an invalid Transit key version")
	}
	return v.Client.KeyVersionAvailable(ctx, number)
}

// VerifyWrappedKey proves that the exact historical Transit version can decrypt the
// wrapped DEK stored for this session, using the original domain AAD. Plaintext is
// constrained to a 256-bit DEK and zeroed before returning; it is never logged or emitted.
func (v TransitKeyAvailability) VerifyWrappedKey(ctx context.Context, version restore.KeyVersion, wrapped restore.WrappedKey) error {
	if v.Client == nil || version.Provider != "transit" || version.KeyID != v.Client.KeyID() || wrapped.KeyID != version.KeyID {
		return errors.New("restore key identity does not match the configured Transit key")
	}
	ciphertext := string(wrapped.Ciphertext)
	actualVersion, err := transit.CiphertextVersion(ciphertext)
	if err != nil {
		return errors.New("restored wrapped DEK has an invalid Transit ciphertext version")
	}
	expectedVersion, err := strconv.ParseUint(version.Version, 10, 64)
	if err != nil || expectedVersion == 0 || actualVersion != expectedVersion {
		return errors.New("restored wrapped DEK version differs from the signed manifest")
	}
	if err := v.Client.KeyVersionAvailable(ctx, actualVersion); err != nil {
		return err
	}
	plaintext, err := v.Client.Decrypt(ctx, ciphertext, domain.DEKAssociatedData(wrapped.KeyID, wrapped.SessionID))
	if err != nil {
		return errors.New("Transit could not decrypt the restored wrapped DEK with its original associated data")
	}
	defer zeroRestoreSecret(plaintext)
	if len(plaintext) != 32 {
		return errors.New("Transit returned a restored data key with an invalid length")
	}
	return nil
}

func zeroRestoreSecret(secret []byte) {
	for i := range secret {
		secret[i] = 0
	}
}

// RestoreBackupCoordinates must be populated from the independent backup catalog, never
// inferred from the restored database or bucket being validated.
type RestoreBackupCoordinates struct {
	PostgreSQLBackupID      string
	PostgreSQLSystemID      string
	PostgreSQLWALStart      string
	PostgreSQLWALEnd        string
	PostgreSQLSchemaVersion string
	ObjectProvider          string
	ObjectBucket            string
	ObjectBackupID          string
	ObjectReplicationPoint  string
}

// RestoreBackupIdentityVerifier binds the signed manifest to the backup catalog and checks
// the restored PostgreSQL system identifier, WAL recovery point, and schema migration version.
type RestoreBackupIdentityVerifier struct {
	DB       *sql.DB
	Objects  *S3ObjectStore
	Expected RestoreBackupCoordinates
}

func (v RestoreBackupIdentityVerifier) VerifyPostgreSQLBackup(ctx context.Context, backup restore.PostgreSQLBackup) error {
	expected := v.Expected
	if v.DB == nil || expected.PostgreSQLBackupID == "" || expected.PostgreSQLSystemID == "" ||
		expected.PostgreSQLWALStart == "" || expected.PostgreSQLWALEnd == "" || expected.PostgreSQLSchemaVersion == "" {
		return errors.New("independent PostgreSQL backup coordinates are incomplete")
	}
	if backup.BackupID != expected.PostgreSQLBackupID || backup.SystemID != expected.PostgreSQLSystemID ||
		backup.WALStart != expected.PostgreSQLWALStart || backup.WALEnd != expected.PostgreSQLWALEnd ||
		backup.SchemaVersion != expected.PostgreSQLSchemaVersion {
		return errors.New("PostgreSQL backup coordinates differ from the independent backup catalog")
	}
	var systemID string
	var walEndReached bool
	if err := v.DB.QueryRowContext(ctx, `
		SELECT system_identifier::text,
			$1::pg_lsn <= COALESCE(pg_last_wal_replay_lsn(), pg_current_wal_lsn())
		FROM pg_control_system()`, backup.WALEnd).Scan(&systemID, &walEndReached); err != nil {
		return fmt.Errorf("verifying restored PostgreSQL system identity and WAL position: %w", err)
	}
	if systemID != backup.SystemID || !walEndReached {
		return errors.New("restored PostgreSQL system identifier or WAL recovery point does not match the manifest")
	}
	var walRangeValid bool
	if err := v.DB.QueryRowContext(ctx, "SELECT $1::pg_lsn <= $2::pg_lsn", backup.WALStart, backup.WALEnd).Scan(&walRangeValid); err != nil {
		return fmt.Errorf("validating PostgreSQL backup WAL range: %w", err)
	}
	if !walRangeValid {
		return errors.New("PostgreSQL backup WAL start is after its end")
	}
	var schemaVersion int64
	if err := v.DB.QueryRowContext(ctx, `
		SELECT COALESCE(max(version), 0)
		FROM schema_migrations WHERE component = 'video-recorder'`).Scan(&schemaVersion); err != nil {
		return fmt.Errorf("reading restored Video Recorder schema version: %w", err)
	}
	if fmt.Sprintf("%03d", schemaVersion) != backup.SchemaVersion {
		return errors.New("restored Video Recorder schema version differs from the signed manifest")
	}
	return nil
}

func (v RestoreBackupIdentityVerifier) VerifyObjectBackup(_ context.Context, backup restore.ObjectBackup) error {
	expected := v.Expected
	if v.Objects == nil || expected.ObjectProvider == "" || expected.ObjectBucket == "" ||
		expected.ObjectBackupID == "" || expected.ObjectReplicationPoint == "" {
		return errors.New("independent object-store backup coordinates are incomplete")
	}
	if backup.Provider != expected.ObjectProvider || backup.Bucket != expected.ObjectBucket ||
		backup.BackupID != expected.ObjectBackupID || backup.ReplicationPoint != expected.ObjectReplicationPoint ||
		v.Objects.Bucket() != backup.Bucket {
		return errors.New("object-store backup coordinates differ from the independent backup catalog")
	}
	return nil
}
