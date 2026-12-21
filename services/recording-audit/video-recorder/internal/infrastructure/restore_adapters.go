package infrastructure

import (
 "context"
 "database/sql"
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
