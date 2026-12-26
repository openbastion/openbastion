package infrastructure

import (
	"context"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/application"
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

func TestReadOnlyRestoreStoreRejectsMutations(t *testing.T) {
	store, err := NewS3ReadOnlyObjectStore("http://127.0.0.1:1", "recordings", "access", "secret", "", "", "", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	key := recordingPrefix + strings.Repeat("ab", 32)
	for name, mutate := range map[string]func() error{
		"Put":       func() error { _, err := store.Put(context.Background(), key, []byte("ciphertext")); return err },
		"bucket":    func() error { return store.EnsureBucket(context.Background()) },
		"retention": func() error { return store.ConfigureDefaultRetention(context.Background(), 365) },
	} {
		if err := mutate(); err == nil || !strings.Contains(err.Error(), "read-only") {
			t.Errorf("%s on a read-only restore store: %v, want a read-only refusal", name, err)
		}
	}
}

func TestS3ObjectStore_TakesRecordingSegmentsOnly(t *testing.T) {
	store, err := NewS3ObjectStore("http://127.0.0.1:1", "recordings", "access", "secret", "", "", "", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"", "audit/v1/x", recordingPrefix, recordingPrefix + "../x", recordingPrefix + strings.Repeat("zz", 32), recordingPrefix + strings.Repeat("ab", 33)} {
		if _, err := store.Put(context.Background(), key, []byte("x")); err == nil || !strings.Contains(err.Error(), "invalid S3 object") {
			t.Errorf("Put %q: %v, want a refusal before any request", key, err)
		}
	}
	tooLarge := make([]byte, application.MaxCiphertextBytes+1)
	if _, err := store.Put(context.Background(), recordingPrefix+strings.Repeat("ab", 32), tooLarge); err == nil || !strings.Contains(err.Error(), "invalid S3 object") {
		t.Errorf("Put of a segment over the limit: %v, want a refusal before any request", err)
	}
}
