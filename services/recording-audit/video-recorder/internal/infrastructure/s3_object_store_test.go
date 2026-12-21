package infrastructure

import (
	"context"
	"testing"
)

func TestNewS3ObjectStoreRequiresSecureOriginUnlessExplicitlyLocalHTTP(t *testing.T) {
	tests := []struct {
		name, endpoint string
		allowHTTP      bool
		wantErr        bool
	}{
		{"missing scheme", "s3.example.test:9000", false, true},
		{"plain HTTP default denied", "http://127.0.0.1:8333", false, true},
		{"URL credentials denied", "https://user:pass@s3.example.test:9000", false, true},
		{"URL path denied", "https://s3.example.test:9000/prefix", false, true},
		{"explicit local HTTP", "http://127.0.0.1:8333", true, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := NewS3ObjectStore(test.endpoint, "recordings", "access", "secret", "", "", "", nil, test.allowHTTP)
			if (err != nil) != test.wantErr {
				t.Fatalf("NewS3ObjectStore error = %v, wantErr=%v", err, test.wantErr)
			}
		})
	}
}

func TestRequireDefaultRetentionRejectsInvalidPeriods(t *testing.T) {
	store := &S3ObjectStore{}
	for _, days := range []uint{0, 36501} {
		if err := store.RequireDefaultRetention(days); err == nil {
			t.Errorf("RequireDefaultRetention(%d) unexpectedly succeeded", days)
		}
	}
	if err := store.RequireDefaultRetention(365); err != nil {
		t.Fatalf("RequireDefaultRetention(365): %v", err)
	}
	if store.retentionDays != 365 {
		t.Fatalf("retentionDays = %d, want 365", store.retentionDays)
	}
}

func TestReadOnlyRestoreStoreRejectsMutations(t *testing.T) {
	store := &S3ObjectStore{readOnly: true}
	if _, err := store.Put(context.Background(), "recordings/v1/session/1", []byte("ciphertext")); err == nil {
		t.Fatal("read-only restore store accepted Put")
	}
	if err := store.EnsureBucket(context.Background()); err == nil {
		t.Fatal("read-only restore store accepted bucket mutation")
	}
	if err := store.ConfigureDefaultRetention(context.Background(), 365); err == nil {
		t.Fatal("read-only restore store accepted retention mutation")
	}
}
