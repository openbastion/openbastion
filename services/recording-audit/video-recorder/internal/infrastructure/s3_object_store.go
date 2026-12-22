package infrastructure

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/domain"
)

type S3ObjectStore struct {
	client        *minio.Client
	bucket        string
	retentionDays uint
	readOnly      bool
}

var bucketNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)

func NewS3ObjectStore(endpoint, bucket, accessKey, secretKey, caFile, expectedService, trustDomain string, clientCredentials *mtls.Credentials, allowHTTP bool) (*S3ObjectStore, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" || u.User != nil || u.Opaque != "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("S3_ENDPOINT must be an origin with a host and no path or credentials")
	}
	if !bucketNamePattern.MatchString(bucket) || strings.Contains(bucket, "..") ||
		(strings.Count(bucket, ".") == 3 && net.ParseIP(bucket) != nil) || accessKey == "" || secretKey == "" {
		return nil, errors.New("S3_BUCKET must be a DNS-compatible bucket name, and S3_ACCESS_KEY and S3_SECRET_KEY are required")
	}
	secure := u.Scheme == "https"
	if !secure && !(allowHTTP && u.Scheme == "http") {
		return nil, errors.New("S3_ENDPOINT must use https; plain HTTP requires S3_ALLOW_HTTP=true")
	}
	if trustDomain == "" {
		trustDomain = mtls.DefaultTrustDomain
	}
	if !mtls.ValidTrustDomain(trustDomain) {
		return nil, errors.New("S3_TLS_TRUST_DOMAIN is not a valid trust domain")
	}
	if !secure && (caFile != "" || expectedService != "") {
		return nil, errors.New("S3_CA_FILE and S3_TLS_SERVICE require an HTTPS S3 endpoint")
	}

	var tlsConfig *tls.Config
	if secure {
		roots, err := x509.SystemCertPool()
		if err != nil {
			return nil, fmt.Errorf("loading system certificate authorities: %w", err)
		}
		if roots == nil {
			return nil, errors.New("system certificate authorities are unavailable")
		}
		if caFile != "" {
			pem, err := os.ReadFile(caFile)
			if err != nil {
				return nil, fmt.Errorf("reading S3_CA_FILE: %w", err)
			}
			if !roots.AppendCertsFromPEM(pem) {
				return nil, errors.New("S3_CA_FILE contains no certificates")
			}
		}
		if expectedService != "" && !mtls.ValidServiceName(expectedService) {
			return nil, errors.New("S3_TLS_SERVICE is not a valid service name")
		}
		tlsConfig = &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots}
		if expectedService != "" {
			tlsConfig.VerifyConnection = func(cs tls.ConnectionState) error {
				if len(cs.PeerCertificates) == 0 {
					return mtls.ErrNoIdentity
				}
				got, err := mtls.ServiceFromCertificate(cs.PeerCertificates[0], trustDomain)
				if err != nil {
					return err
				}
				if got != expectedService {
					return fmt.Errorf("S3 endpoint answered as %q, expected %q", got, expectedService)
				}
				return nil
			}
		}
		if clientCredentials != nil {
			tlsConfig.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
				return clientCredentials.ClientCertificate(), nil
			}
		}
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		Proxy: nil, DialContext: dialer.DialContext, TLSClientConfig: tlsConfig,
		TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 10 * time.Second,
		IdleConnTimeout: 30 * time.Second, MaxIdleConnsPerHost: 4,
	}

	client, err := minio.New(u.Host, &minio.Options{
		Creds:        credentials.NewStaticV4(accessKey, secretKey, ""),
		Secure:       secure,
		Region:       "us-east-1",
		Transport:    transport,
		BucketLookup: minio.BucketLookupPath,
	})
	if err != nil {
		return nil, fmt.Errorf("configuring S3 client: %w", err)
	}
	return &S3ObjectStore{client: client, bucket: bucket}, nil
}

// NewS3ReadOnlyObjectStore creates a validator-only client. Its credentials must also be
// constrained by the S3 policy to ListBucket/GetObject/GetObjectVersion; this local guard is
// defense in depth and prevents accidental writes through this adapter.
func NewS3ReadOnlyObjectStore(endpoint, bucket, accessKey, secretKey, caFile, expectedService, trustDomain string, clientCredentials *mtls.Credentials, allowHTTP bool) (*S3ObjectStore, error) {
	store, err := NewS3ObjectStore(endpoint, bucket, accessKey, secretKey, caFile, expectedService, trustDomain, clientCredentials, allowHTTP)
	if err != nil {
		return nil, err
	}
	store.readOnly = true
	return store, nil
}

func (s *S3ObjectStore) EnsureBucket(ctx context.Context) error {
	if s.readOnly {
		return errors.New("read-only restore object store cannot create or modify buckets")
	}
	exists, err := s.client.BucketExists(ctx, s.bucket)
	if err != nil {
		return fmt.Errorf("checking S3 bucket: %w", err)
	}
	if exists {
		return nil
	}
	if err := s.client.MakeBucket(ctx, s.bucket, minio.MakeBucketOptions{Region: "us-east-1", ObjectLocking: true}); err != nil {
		if exists, checkErr := s.client.BucketExists(ctx, s.bucket); checkErr == nil && exists {
			return nil
		}
		return fmt.Errorf("creating S3 bucket: %w", err)
	}
	return nil
}

func (s *S3ObjectStore) Put(ctx context.Context, key string, ciphertext []byte) (string, error) {
	if s.readOnly {
		return "", errors.New("read-only restore object store cannot write objects")
	}
	if !validRecordingObjectKey(key) || len(ciphertext) == 0 || len(ciphertext) > application.MaxCiphertextBytes {
		return "", errors.New("invalid S3 recording object")
	}
	info, err := s.client.PutObject(ctx, s.bucket, key, bytes.NewReader(ciphertext), int64(len(ciphertext)),
		minio.PutObjectOptions{ContentType: "application/octet-stream"})
	if err != nil {
		return "", fmt.Errorf("putting S3 object: %w", err)
	}
	if info.VersionID == "" {
		return "", errors.New("S3 did not return a VersionId")
	}
	return info.VersionID, nil
}

// ListVersions inventories every version under the dedicated recording prefix. It refuses
// to return a truncated inventory: callers must never mistake a partial listing for a clean scan.
func (s *S3ObjectStore) ListVersions(ctx context.Context, limit int) ([]domain.ObjectVersion, error) {
	if limit < 1 || limit > 100000 {
		return nil, errors.New("S3 version inventory limit must be between 1 and 100000")
	}
	versions := make([]domain.ObjectVersion, 0, min(limit, 1024))
	listCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	exceeded := false
	malformed := false
	for item := range s.client.ListObjects(listCtx, s.bucket, minio.ListObjectsOptions{
		Prefix: "recordings/v1/", Recursive: true, WithVersions: true, MaxKeys: 1000,
	}) {
		if item.Err != nil {
			if (exceeded || malformed) && errors.Is(item.Err, context.Canceled) {
				break
			}
			return nil, fmt.Errorf("listing S3 recording versions: %w", item.Err)
		}
		if exceeded {
			continue
		}
		if item.Key == "" || item.VersionID == "" {
			malformed = true
			cancel()
			continue
		}
		if len(versions) == limit {
			exceeded = true
			cancel()
			continue
		}
		versions = append(versions, domain.ObjectVersion{
			Key: item.Key, VersionID: item.VersionID, LastModified: item.LastModified,
			Size: item.Size, IsDeleteMarker: item.IsDeleteMarker,
		})
	}
	if malformed {
		return nil, errors.New("S3 version inventory returned an incomplete key or VersionId")
	}
	if exceeded {
		return nil, fmt.Errorf("S3 version inventory exceeds the configured limit of %d; refusing a partial report", limit)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return versions, nil
}

// ListVersionsForKey lists a bounded, complete version history for one exact key.
func (s *S3ObjectStore) ListVersionsForKey(ctx context.Context, key string, limit int) ([]domain.ObjectVersion, error) {
	if !validRecordingObjectKey(key) || limit < 1 || limit > 10000 {
		return nil, errors.New("invalid S3 object key or version listing limit")
	}
	versions := make([]domain.ObjectVersion, 0, min(limit, 16))
	exceeded := false
	for item := range s.client.ListObjects(ctx, s.bucket, minio.ListObjectsOptions{
		Prefix: key, Recursive: true, WithVersions: true, MaxKeys: 1000,
	}) {
		if item.Err != nil {
			return nil, fmt.Errorf("listing S3 versions for intent key: %w", item.Err)
		}
		if item.Key != key {
			continue
		}
		if item.VersionID == "" {
			return nil, errors.New("S3 key version listing returned an empty VersionId")
		}
		if len(versions) == limit {
			exceeded = true
			break
		}
		versions = append(versions, domain.ObjectVersion{Key: item.Key, VersionID: item.VersionID,
			LastModified: item.LastModified, Size: item.Size, IsDeleteMarker: item.IsDeleteMarker})
	}
	if exceeded {
		return nil, fmt.Errorf("S3 key version history exceeds the limit of %d", limit)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return versions, nil
}

func (s *S3ObjectStore) Get(ctx context.Context, key, versionID string) ([]byte, error) {
	if !validRecordingObjectKey(key) || versionID == "" {
		return nil, errors.New("invalid S3 recording object key or missing VersionId")
	}
	object, err := s.client.GetObject(ctx, s.bucket, key, minio.GetObjectOptions{VersionID: versionID})
	if err != nil {
		return nil, fmt.Errorf("getting S3 object: %w", err)
	}
	defer object.Close()
	data, err := io.ReadAll(io.LimitReader(object, application.MaxCiphertextBytes+1))
	if err != nil {
		return nil, fmt.Errorf("reading S3 object: %w", err)
	}
	if len(data) > application.MaxCiphertextBytes {
		return nil, errors.New("S3 object exceeds the ciphertext limit")
	}
	return data, nil
}

// RequireDefaultRetention pins readiness to the deployment's declared retention period.
// A positive COMPLIANCE policy with a different period is not sufficient.
func (s *S3ObjectStore) RequireDefaultRetention(days uint) error {
	if days == 0 || days > 36500 {
		return errors.New("recording retention days must be between 1 and 36500")
	}
	s.retentionDays = days
	return nil
}

func (s *S3ObjectStore) Ready(ctx context.Context) error {
	exists, err := s.client.BucketExists(ctx, s.bucket)
	if err != nil {
		return fmt.Errorf("checking S3 bucket: %w", err)
	}
	if !exists {
		return errors.New("S3 bucket does not exist")
	}
	versioning, err := s.client.GetBucketVersioning(ctx, s.bucket)
	if err != nil {
		return fmt.Errorf("checking S3 bucket versioning: %w", err)
	}
	if versioning.Status != minio.Enabled {
		return errors.New("S3 bucket versioning is not enabled")
	}
	lockEnabled, mode, validity, unit, err := s.client.GetObjectLockConfig(ctx, s.bucket)
	if err != nil {
		return fmt.Errorf("checking S3 Object Lock configuration: %w", err)
	}
	if lockEnabled != "Enabled" || mode == nil || *mode != minio.Compliance || validity == nil || *validity == 0 || unit == nil || *unit != minio.Days {
		return errors.New("S3 bucket must have Object Lock enabled with a positive COMPLIANCE retention in days")
	}
	if s.retentionDays == 0 || *validity != s.retentionDays {
		return errors.New("S3 bucket COMPLIANCE retention does not match the configured recording retention period")
	}
	return nil
}

// ConfigureDefaultRetention is restricted to the separate recording-provisioner identity.
// It initializes an absent policy once and refuses to silently change an existing policy.
func (s *S3ObjectStore) ConfigureDefaultRetention(ctx context.Context, days uint) error {
	if s.readOnly {
		return errors.New("read-only restore object store cannot configure bucket retention")
	}
	if days == 0 || days > 36500 {
		return errors.New("recording retention days must be between 1 and 36500")
	}
	// The provisioner intentionally has no bucket-level Read grant: SeaweedFS maps
	// Read:<bucket> to object reads as well. A missing bucket is reported by this
	// Object Lock API call; versioning is verified by the local SeaweedFS startup
	// guard and independently by the Recorder identity during readiness.
	lockEnabled, mode, validity, unit, err := s.client.GetObjectLockConfig(ctx, s.bucket)
	if err != nil {
		return fmt.Errorf("reading S3 Object Lock configuration: %w", err)
	}
	if lockEnabled != "Enabled" {
		return errors.New("S3 Object Lock is not enabled on the bucket")
	}
	if mode == nil && validity == nil && unit == nil {
		compliance, retentionUnit := minio.Compliance, minio.Days
		if err := s.client.SetBucketObjectLockConfig(ctx, s.bucket, &compliance, &days, &retentionUnit); err != nil {
			return fmt.Errorf("setting default S3 COMPLIANCE retention: %w", err)
		}
	} else if mode == nil || *mode != minio.Compliance || validity == nil || *validity != days || unit == nil || *unit != minio.Days {
		return errors.New("existing S3 default retention differs from requested COMPLIANCE policy; refusing to modify it")
	}
	lockEnabled, mode, validity, unit, err = s.client.GetObjectLockConfig(ctx, s.bucket)
	if err != nil {
		return fmt.Errorf("verifying S3 Object Lock configuration: %w", err)
	}
	if lockEnabled != "Enabled" || mode == nil || *mode != minio.Compliance || validity == nil || *validity != days || unit == nil || *unit != minio.Days {
		return errors.New("S3 default retention verification failed")
	}
	return nil
}

var _ domain.ObjectStore = (*S3ObjectStore)(nil)

func validRecordingObjectKey(key string) bool {
	const prefix = "recordings/v1/"
	if !strings.HasPrefix(key, prefix) || len(key) != len(prefix)+64 {
		return false
	}
	_, err := hex.DecodeString(key[len(prefix):])
	return err == nil
}
