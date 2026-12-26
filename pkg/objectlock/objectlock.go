// Package objectlock is an S3 client for buckets whose objects cannot be deleted before a date:
// versioning and Object Lock in COMPLIANCE mode (ADR-0219, ADR-0230). It reads an object by its
// exact version only, never "the latest", and has no way to delete, to shorten a retention or to
// bypass one.
package objectlock

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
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
)

// Config says which bucket, how to reach it, and what an object of it may be.
type Config struct {
	Endpoint, Bucket, AccessKey, SecretKey string
	CAFile                                 string // optional: an authority added to the system's
	TLSService                             string // optional: the service the server's certificate must name
	TrustDomain                            string // mtls.DefaultTrustDomain when empty
	ClientCredentials                      *mtls.Credentials
	AllowHTTP                              bool // tests against a local server only
	ReadOnly                               bool // refuses every write in this process, on top of the S3 policy

	ValidKey       func(key string) bool // required: the only keys this store writes or reads
	MaxObjectBytes int                   // required: a larger object is refused, both ways
}

// Version is one version of one object, or the marker a delete left.
type Version struct {
	Key, VersionID string
	LastModified   time.Time
	Size           int64
	IsDeleteMarker bool
}

// Store is one bucket.
type Store struct {
	client         *minio.Client
	bucket         string
	validKey       func(string) bool
	maxObjectBytes int
	retentionDays  uint
	readOnly       bool
}

var bucketNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)

// New checks cfg and returns the store; it does not call the server (see Ready).
func New(cfg Config) (*Store, error) {
	if cfg.ValidKey == nil || cfg.MaxObjectBytes < 1 {
		return nil, errors.New("an object store needs a key rule and a size limit")
	}
	u, err := url.Parse(cfg.Endpoint)
	if err != nil || u.Host == "" || u.User != nil || u.Opaque != "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("S3_ENDPOINT must be an origin with a host and no path or credentials")
	}
	if !bucketNamePattern.MatchString(cfg.Bucket) || strings.Contains(cfg.Bucket, "..") ||
		(strings.Count(cfg.Bucket, ".") == 3 && net.ParseIP(cfg.Bucket) != nil) || cfg.AccessKey == "" || cfg.SecretKey == "" {
		return nil, errors.New("S3_BUCKET must be a DNS-compatible bucket name, and S3_ACCESS_KEY and S3_SECRET_KEY are required")
	}
	secure := u.Scheme == "https"
	if !secure && !(cfg.AllowHTTP && u.Scheme == "http") {
		return nil, errors.New("S3_ENDPOINT must use https; plain HTTP requires S3_ALLOW_HTTP=true")
	}
	trustDomain := cfg.TrustDomain
	if trustDomain == "" {
		trustDomain = mtls.DefaultTrustDomain
	}
	if !mtls.ValidTrustDomain(trustDomain) {
		return nil, errors.New("S3_TLS_TRUST_DOMAIN is not a valid trust domain")
	}
	if !secure && (cfg.CAFile != "" || cfg.TLSService != "") {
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
		if cfg.CAFile != "" {
			pem, err := os.ReadFile(cfg.CAFile)
			if err != nil {
				return nil, fmt.Errorf("reading S3_CA_FILE: %w", err)
			}
			if !roots.AppendCertsFromPEM(pem) {
				return nil, errors.New("S3_CA_FILE contains no certificates")
			}
		}
		if cfg.TLSService != "" && !mtls.ValidServiceName(cfg.TLSService) {
			return nil, errors.New("S3_TLS_SERVICE is not a valid service name")
		}
		tlsConfig = &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots}
		if cfg.TLSService != "" {
			tlsConfig.VerifyConnection = func(cs tls.ConnectionState) error {
				if len(cs.PeerCertificates) == 0 {
					return mtls.ErrNoIdentity
				}
				got, err := mtls.ServiceFromCertificate(cs.PeerCertificates[0], trustDomain)
				if err != nil {
					return err
				}
				if got != cfg.TLSService {
					return fmt.Errorf("S3 endpoint answered as %q, expected %q", got, cfg.TLSService)
				}
				return nil
			}
		}
		if cfg.ClientCredentials != nil {
			tlsConfig.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
				return cfg.ClientCredentials.ClientCertificate(), nil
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
		Creds:        credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure:       secure,
		Region:       "us-east-1",
		Transport:    transport,
		BucketLookup: minio.BucketLookupPath,
	})
	if err != nil {
		return nil, fmt.Errorf("configuring S3 client: %w", err)
	}
	return &Store{client: client, bucket: cfg.Bucket, validKey: cfg.ValidKey, maxObjectBytes: cfg.MaxObjectBytes, readOnly: cfg.ReadOnly}, nil
}

// Bucket is the bucket's name.
func (s *Store) Bucket() string { return s.bucket }

// EnsureBucket creates the bucket with Object Lock if it does not exist.
func (s *Store) EnsureBucket(ctx context.Context) error {
	if s.readOnly {
		return errors.New("read-only object store cannot create or modify buckets")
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

// Put writes data as a new version of key and returns that version. A server that names no version
// is not keeping them: an error, never a version nobody can name.
func (s *Store) Put(ctx context.Context, key string, data []byte) (string, error) {
	if s.readOnly {
		return "", errors.New("read-only object store cannot write objects")
	}
	if !s.validKey(key) || len(data) == 0 || len(data) > s.maxObjectBytes {
		return "", errors.New("invalid S3 object")
	}
	info, err := s.client.PutObject(ctx, s.bucket, key, bytes.NewReader(data), int64(len(data)),
		// In one request whatever the size: one write is one version, and a failure leaves no parts.
		minio.PutObjectOptions{ContentType: "application/octet-stream", DisableMultipart: true})
	if err != nil {
		return "", fmt.Errorf("putting S3 object: %w", err)
	}
	if info.VersionID == "" {
		return "", errors.New("S3 did not return a VersionId")
	}
	return info.VersionID, nil
}

// MaxListedVersions bounds one inventory, which is held in memory.
const MaxListedVersions = 1_000_000

// ListVersions inventories every version, delete markers included, under prefix. It refuses
// to return a truncated inventory: callers must never mistake a partial listing for a clean scan.
func (s *Store) ListVersions(ctx context.Context, prefix string, limit int) ([]Version, error) {
	if limit < 1 || limit > MaxListedVersions {
		return nil, errors.New("S3 version inventory limit must be between 1 and 1000000")
	}
	versions := make([]Version, 0, min(limit, 1024))
	listCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	exceeded := false
	malformed := false
	for item := range s.client.ListObjects(listCtx, s.bucket, minio.ListObjectsOptions{
		Prefix: prefix, Recursive: true, WithVersions: true, MaxKeys: 1000,
	}) {
		if item.Err != nil {
			if (exceeded || malformed) && errors.Is(item.Err, context.Canceled) {
				break
			}
			return nil, fmt.Errorf("listing S3 versions: %w", item.Err)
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
		versions = append(versions, Version{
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
func (s *Store) ListVersionsForKey(ctx context.Context, key string, limit int) ([]Version, error) {
	if !s.validKey(key) || limit < 1 || limit > 10000 {
		return nil, errors.New("invalid S3 object key or version listing limit")
	}
	versions := make([]Version, 0, min(limit, 16))
	exceeded := false
	for item := range s.client.ListObjects(ctx, s.bucket, minio.ListObjectsOptions{
		Prefix: key, Recursive: true, WithVersions: true, MaxKeys: 1000,
	}) {
		if item.Err != nil {
			return nil, fmt.Errorf("listing S3 versions of a key: %w", item.Err)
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
		versions = append(versions, Version{Key: item.Key, VersionID: item.VersionID,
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

// Get reads one exact version of key.
func (s *Store) Get(ctx context.Context, key, versionID string) ([]byte, error) {
	if !s.validKey(key) || versionID == "" {
		return nil, errors.New("invalid S3 object key or missing VersionId")
	}
	object, err := s.client.GetObject(ctx, s.bucket, key, minio.GetObjectOptions{VersionID: versionID})
	if err != nil {
		return nil, fmt.Errorf("getting S3 object: %w", err)
	}
	defer object.Close()
	data, err := io.ReadAll(io.LimitReader(object, int64(s.maxObjectBytes)+1))
	if err != nil {
		return nil, fmt.Errorf("reading S3 object: %w", err)
	}
	if len(data) > s.maxObjectBytes {
		return nil, errors.New("S3 object exceeds the size limit")
	}
	return data, nil
}

// RequireDefaultRetention pins readiness to the deployment's declared retention period.
// A positive COMPLIANCE policy with a different period is not sufficient.
func (s *Store) RequireDefaultRetention(days uint) error {
	if days == 0 || days > 36500 {
		return errors.New("retention days must be between 1 and 36500")
	}
	s.retentionDays = days
	return nil
}

// Ready says whether the bucket keeps what is written to it: it exists, is versioned, and locks
// every object in COMPLIANCE mode for the retention RequireDefaultRetention named.
func (s *Store) Ready(ctx context.Context) error {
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
		return errors.New("S3 bucket COMPLIANCE retention does not match the configured retention period")
	}
	return nil
}

// ConfigureDefaultRetention is for a separate provisioner identity only.
// It initializes an absent policy once and refuses to silently change an existing policy.
func (s *Store) ConfigureDefaultRetention(ctx context.Context, days uint) error {
	if s.readOnly {
		return errors.New("read-only object store cannot configure bucket retention")
	}
	if days == 0 || days > 36500 {
		return errors.New("retention days must be between 1 and 36500")
	}
	// The provisioner intentionally has no bucket-level Read grant: SeaweedFS maps
	// Read:<bucket> to object reads as well. A missing bucket is reported by this
	// Object Lock API call; versioning is verified by the local SeaweedFS startup
	// guard and independently by the writing identity during readiness.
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
