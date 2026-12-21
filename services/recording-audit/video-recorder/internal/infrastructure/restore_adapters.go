package infrastructure

import (
 "context"
 "database/sql"
 "encoding/hex"
 "errors"
 "strconv"

 "github.com/openbastion/openbastion/pkg/transit"

 "github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/domain"
 "fmt"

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
 if err != nil { return nil, nil, fmt.Errorf("querying restored video segment references: %w", err) }
 defer rows.Close()
 refs := make(map[string]string)
 legacy := make([]restore.LegacyReference, 0)
 for rows.Next() {
  var sessionID, objectKey, versionID, digest string
  if err := rows.Scan(&sessionID, &objectKey, &versionID, &digest); err != nil { return nil, nil, err }
  if versionID == "" {
   legacy = append(legacy, restore.LegacyReference{ObjectKey: objectKey, SessionID: sessionID, Reason: "missing S3 VersionId"})
   continue
  }
  id := objectKey + "\x00" + versionID
  if _, exists := refs[id]; exists { return nil, nil, fmt.Errorf("duplicate PostgreSQL object version reference %q", id) }
  refs[id] = digest
 }
 if err := rows.Err(); err != nil { return nil, nil, err }
 if err := rows.Close(); err != nil && err != sql.ErrNoRows { return nil, nil, err }
 return refs, legacy, nil
}

 
// ListObjectVersions returns the complete, bounded version inventory without mutation.
func (s *S3ObjectStore) ListObjectVersions(ctx context.Context, limit int) ([]restore.InventoryObject, error) {
 versions, err := s.ListVersions(ctx, limit)
 if err != nil { return nil, err }
 result := make([]restore.InventoryObject, 0, len(versions))
 for _, version := range versions {
  result = append(result, restore.InventoryObject{ObjectKey:version.Key, VersionID:version.VersionID, Size:version.Size, DeleteMarker:version.IsDeleteMarker})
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
	return r.Audit.VerifyManifestCheckpoint(ctx, domain.ManifestCheckpoint{
		SessionID: proof.SessionID, LastSequence: proof.LastSequence, HeadDigest: digest,
	})
}

 
// TransitKeyAvailability checks that the exact historical Transit key version is still
// decryptable. It does not rotate, encrypt, decrypt, or otherwise mutate key material.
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
