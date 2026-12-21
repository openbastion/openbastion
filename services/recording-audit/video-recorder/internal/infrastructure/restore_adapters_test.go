package infrastructure

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/restore"
)

func TestAuditCheckpointProofReaderVerifiesExactExternalVideoHead(t *testing.T) {
	var received struct {
		RecordingKind string `json:"recording_kind"`
		SessionID     string `json:"session_id"`
		LastSequence  int64  `json:"last_sequence"`
		HeadMAC       string `json:"head_mac"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/audit/v1/recording-checkpoints/verify" {
			t.Fatalf("unexpected Audit Service request: %s %s", r.Method, r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
			t.Fatalf("decode checkpoint verification request: %v", err)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	reader := AuditCheckpointProofReader{
		Audit: &AuditHTTPClient{BaseURL: server.URL, Client: server.Client()},
	}
	proof := restore.ExternalProof{
		Kind: "video-checkpoint", Reference: "audit-event-1",
		SessionID: "session-42", LastSequence: 99,
		Digest: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	}
	if err := reader.VerifyProof(context.Background(), proof); err != nil {
		t.Fatalf("VerifyProof: %v", err)
	}
	if received.RecordingKind != "video" || received.SessionID != proof.SessionID ||
		received.LastSequence != proof.LastSequence || received.HeadMAC != proof.Digest {
		t.Fatalf("Audit Service received wrong checkpoint coordinates: %+v", received)
	}
}

func TestAuditCheckpointProofReaderFailsClosedOnMissingOrUnsupportedProof(t *testing.T) {
	reader := AuditCheckpointProofReader{}
	for _, proof := range []restore.ExternalProof{
		{Kind: "video-checkpoint", SessionID: "session-1", LastSequence: 1, Digest: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		{Kind: "audit-anchor", Reference: "anchor-1", Digest: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
	} {
		if err := reader.VerifyProof(context.Background(), proof); err == nil {
			t.Fatal("unsupported or unconfigured external proof was accepted")
		}
	}
}
