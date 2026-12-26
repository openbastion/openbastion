package infrastructure

import (
	"context"
	"encoding/hex"
	"strings"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/objectlock"
	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/domain"
)

const recordingPrefix = "recordings/v1/"

// S3ObjectStore keeps the encrypted video segments in a bucket whose objects cannot be deleted
// before the end of their retention (ADR-0219): pkg/objectlock, with the keys and the size of a
// recording segment.
type S3ObjectStore struct{ *objectlock.Store }

func NewS3ObjectStore(endpoint, bucket, accessKey, secretKey, caFile, expectedService, trustDomain string, clientCredentials *mtls.Credentials, allowHTTP bool) (*S3ObjectStore, error) {
	return newS3ObjectStore(endpoint, bucket, accessKey, secretKey, caFile, expectedService, trustDomain, clientCredentials, allowHTTP, false)
}

// NewS3ReadOnlyObjectStore creates a validator-only client. Its credentials must also be
// constrained by the S3 policy to ListBucket/GetObject/GetObjectVersion; this local guard is
// defense in depth and prevents accidental writes through this adapter.
func NewS3ReadOnlyObjectStore(endpoint, bucket, accessKey, secretKey, caFile, expectedService, trustDomain string, clientCredentials *mtls.Credentials, allowHTTP bool) (*S3ObjectStore, error) {
	return newS3ObjectStore(endpoint, bucket, accessKey, secretKey, caFile, expectedService, trustDomain, clientCredentials, allowHTTP, true)
}

func newS3ObjectStore(endpoint, bucket, accessKey, secretKey, caFile, expectedService, trustDomain string, clientCredentials *mtls.Credentials, allowHTTP, readOnly bool) (*S3ObjectStore, error) {
	store, err := objectlock.New(objectlock.Config{
		Endpoint: endpoint, Bucket: bucket, AccessKey: accessKey, SecretKey: secretKey,
		CAFile: caFile, TLSService: expectedService, TrustDomain: trustDomain,
		ClientCredentials: clientCredentials, AllowHTTP: allowHTTP, ReadOnly: readOnly,
		ValidKey: validRecordingObjectKey, MaxObjectBytes: application.MaxCiphertextBytes,
	})
	if err != nil {
		return nil, err
	}
	return &S3ObjectStore{store}, nil
}

// ListVersions inventories every version under the dedicated recording prefix, or fails: it never
// returns a truncated inventory.
func (s *S3ObjectStore) ListVersions(ctx context.Context, limit int) ([]domain.ObjectVersion, error) {
	versions, err := s.Store.ListVersions(ctx, recordingPrefix, limit)
	return objectVersions(versions), err
}

// ListVersionsForKey lists a bounded, complete version history for one exact key.
func (s *S3ObjectStore) ListVersionsForKey(ctx context.Context, key string, limit int) ([]domain.ObjectVersion, error) {
	versions, err := s.Store.ListVersionsForKey(ctx, key, limit)
	return objectVersions(versions), err
}

func objectVersions(versions []objectlock.Version) []domain.ObjectVersion {
	if versions == nil {
		return nil
	}
	out := make([]domain.ObjectVersion, len(versions))
	for i, v := range versions {
		out[i] = domain.ObjectVersion{Key: v.Key, VersionID: v.VersionID, LastModified: v.LastModified, Size: v.Size, IsDeleteMarker: v.IsDeleteMarker}
	}
	return out
}

var _ domain.ObjectStore = (*S3ObjectStore)(nil)

func validRecordingObjectKey(key string) bool {
	if !strings.HasPrefix(key, recordingPrefix) || len(key) != len(recordingPrefix)+64 {
		return false
	}
	_, err := hex.DecodeString(key[len(recordingPrefix):])
	return err == nil
}
