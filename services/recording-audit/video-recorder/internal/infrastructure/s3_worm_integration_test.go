package infrastructure

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
)

// TestSeaweedFSWORMComplianceIntegration exercises the pinned SeaweedFS S3 implementation.
// It is opt-in because it requires a disposable, Object-Lock-enabled bucket and two independent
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
	if err := provisioner.client.RemoveBucket(ctx, bucket); !isS3AccessDenied(err) {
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
	mode, retainUntil, err := recorder.client.GetObjectRetention(ctx, bucket, key, firstVersion)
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
	if err := recorder.client.SetBucketObjectLockConfig(ctx, bucket, ptr(minio.Compliance), &days, ptr(minio.Days)); !isS3AccessDenied(err) {
		t.Fatalf("recorder SetBucketObjectLockConfig error = %v, want AccessDenied", err)
	}
	if err := recorder.client.RemoveBucket(ctx, bucket); !isS3AccessDenied(err) {
		t.Fatalf("recorder RemoveBucket error = %v, want AccessDenied", err)
	}
	if err := recorder.client.RemoveObject(ctx, bucket, key, minio.RemoveObjectOptions{VersionID: firstVersion, GovernanceBypass: true}); !isS3AccessDenied(err) {
		t.Fatalf("GovernanceBypass deletion error = %v, want AccessDenied", err)
	}
	if err := recorder.client.RemoveObject(ctx, bucket, key, minio.RemoveObjectOptions{VersionID: firstVersion}); !isS3AccessDenied(err) {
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
	if err := recorder.client.RemoveObject(ctx, bucket, key, minio.RemoveObjectOptions{}); err != nil {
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
	copyInfo, err := recorder.client.CopyObject(ctx, minio.CopyDestOptions{Bucket: bucket, Object: copyKey},
		minio.CopySrcOptions{Bucket: bucket, Object: key, VersionID: firstVersion})
	if err != nil {
		t.Fatalf("CopyObject from pinned source version: %v", err)
	}
	if copyInfo.VersionID == "" {
		t.Fatal("CopyObject returned an empty destination VersionId")
	}
	copyMode, copyRetainUntil, err := recorder.client.GetObjectRetention(ctx, bucket, copyKey, copyInfo.VersionID)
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
	multipartInfo, err := recorder.client.PutObject(ctx, bucket, multipartKey, bytes.NewReader(multipartPayload), int64(len(multipartPayload)),
		minio.PutObjectOptions{ContentType: "application/octet-stream", PartSize: 5 << 20})
	if err != nil {
		t.Fatalf("multipart PutObject: %v", err)
	}
	if multipartInfo.VersionID == "" {
		t.Fatal("multipart PutObject returned an empty VersionId")
	}
	multipartMode, multipartRetainUntil, err := recorder.client.GetObjectRetention(ctx, bucket, multipartKey, multipartInfo.VersionID)
	if err != nil {
		t.Fatalf("reading multipart object retention: %v", err)
	}
	if multipartMode == nil || *multipartMode != minio.Compliance || multipartRetainUntil == nil || !multipartRetainUntil.After(time.Now()) {
		t.Fatalf("multipart object retention = mode %v until %v, want future COMPLIANCE retention", multipartMode, multipartRetainUntil)
	}
	obj, err := recorder.client.GetObject(ctx, bucket, multipartKey, minio.GetObjectOptions{VersionID: multipartInfo.VersionID})
	if err != nil {
		t.Fatalf("opening multipart version: %v", err)
	}
	gotMultipart, readErr := io.ReadAll(obj)
	closeErr := obj.Close()
	if readErr != nil || closeErr != nil || !bytes.Equal(gotMultipart, multipartPayload) {
		t.Fatalf("multipart version content mismatch: bytes=%d readErr=%v closeErr=%v", len(gotMultipart), readErr, closeErr)
	}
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
