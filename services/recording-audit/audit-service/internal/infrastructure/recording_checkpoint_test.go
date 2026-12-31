package infrastructure_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
)

func TestRecordingCheckpointIdempotencyBindsOperationToPayload(t *testing.T) {
	store := infrastructure.NewInMemoryStore()
	svc := application.NewAuditService(store)
	checkpoint := application.RecordingCheckpoint{Version: 1, RecordingKind: "command", OperationID: "operation-001", SessionID: "session-001", LastSequence: 4, HeadMAC: make([]byte, 32)}
	first, err := svc.EmitRecordingCheckpoint(context.Background(), "command-recorder", checkpoint)
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.EmitRecordingCheckpoint(context.Background(), "command-recorder", checkpoint)
	if err != nil {
		t.Fatal(err)
	}
	if first == "" || second != first {
		t.Fatalf("retry returned %q after %q", second, first)
	}
	checkpoint.LastSequence++
	if _, err := svc.EmitRecordingCheckpoint(context.Background(), "command-recorder", checkpoint); !errors.Is(err, domain.ErrRecordingCheckpointConflict) {
		t.Fatalf("changed payload: got %v, want idempotency conflict", err)
	}
	events, err := store.All(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Fatalf("idempotent retry appended %d events, want 1", len(events))
	}
}

func TestRecordingCheckpointVerificationRequiresExactExternalHead(t *testing.T) {
	store := infrastructure.NewInMemoryStore()
	svc := application.NewAuditService(store)
	checkpoint := application.RecordingCheckpoint{Version: 1, RecordingKind: "command", OperationID: "verify-operation", SessionID: "verify-session", LastSequence: 9, HeadMAC: make([]byte, 32)}
	if _, err := svc.EmitRecordingCheckpoint(context.Background(), "command-recorder", checkpoint); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.EmitRecordingCheckpoint(context.Background(), "video-recorder", checkpoint); !errors.Is(err, domain.ErrInvalidEvent) {
		t.Fatalf("video recorder forged a command checkpoint: %v", err)
	}
	if err := svc.VerifyRecordingCheckpoint(context.Background(), "command-recorder", "command", checkpoint.SessionID, checkpoint.LastSequence, checkpoint.HeadMAC); err != nil {
		t.Fatalf("exact external head was refused: %v", err)
	}
	if err := svc.VerifyRecordingCheckpoint(context.Background(), "command-recorder", "command", checkpoint.SessionID, checkpoint.LastSequence-1, checkpoint.HeadMAC); !errors.Is(err, domain.ErrRecordingCheckpointMismatch) {
		t.Fatalf("truncated local head: got %v, want mismatch", err)
	}
	if err := svc.VerifyRecordingCheckpoint(context.Background(), "command-recorder", "command", "missing-session", 1, checkpoint.HeadMAC); !errors.Is(err, domain.ErrRecordingCheckpointNotFound) {
		t.Fatalf("missing external checkpoint: got %v, want not found", err)
	}
}

func TestRecordingCheckpointKindsAreIsolatedForSameSession(t *testing.T) {
	store := infrastructure.NewInMemoryStore()
	svc := application.NewAuditService(store)
	commandHead := bytes.Repeat([]byte{0x11}, 32)
	videoHead := bytes.Repeat([]byte{0x22}, 32)
	if _, err := svc.EmitRecordingCheckpoint(context.Background(), "command-recorder", application.RecordingCheckpoint{Version: 1, RecordingKind: "command", OperationID: "command-op", SessionID: "shared-session", LastSequence: 7, HeadMAC: commandHead}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.EmitRecordingCheckpoint(context.Background(), "video-recorder", application.RecordingCheckpoint{Version: 1, RecordingKind: "video", OperationID: "video-op", SessionID: "shared-session", LastSequence: 12, HeadMAC: videoHead}); err != nil {
		t.Fatal(err)
	}
	// A different trusted service may emit generic audit events, but cannot forge a
	// recording checkpoint for either recorder identity.
	_, err := svc.EmitEventAsWithDetails(context.Background(), "ssh-proxy", "", "recording.checkpoint", "session", "shared-session", map[string]string{
		"checkpoint_version": "1", "recording_kind": "command", "operation_id": "forged-operation", "last_sequence": "99",
		"head_mac": hex.EncodeToString(bytes.Repeat([]byte{0x33}, 32)), "payload_digest": hex.EncodeToString(bytes.Repeat([]byte{0x44}, 32)),
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.VerifyRecordingCheckpoint(context.Background(), "command-recorder", "command", "shared-session", 7, commandHead); err != nil {
		t.Fatalf("command checkpoint: %v", err)
	}
	if err := svc.VerifyRecordingCheckpoint(context.Background(), "video-recorder", "video", "shared-session", 12, videoHead); err != nil {
		t.Fatalf("video checkpoint: %v", err)
	}
	if err := svc.VerifyRecordingCheckpoint(context.Background(), "command-recorder", "command", "shared-session", 12, videoHead); !errors.Is(err, domain.ErrRecordingCheckpointMismatch) {
		t.Fatalf("cross-kind checkpoint accepted: %v", err)
	}
}

func TestAuditCheckpointIsNotAcknowledgedOnCorruptAuditHistory(t *testing.T) {
	store := infrastructure.NewInMemoryStore()
	svc := application.NewAuditService(store)
	if _, err := svc.EmitEventAs(context.Background(), "ssh-proxy", "", "recording.started", "session", "corrupt-history-session", true); err != nil {
		t.Fatal(err)
	}
	events, err := store.All(context.Background())
	if err != nil || len(events) != 1 {
		t.Fatalf("audit events=%d err=%v", len(events), err)
	}
	events[0].Hash[0] ^= 0xff
	checkpoint := application.RecordingCheckpoint{Version: 1, RecordingKind: "command", OperationID: "no-proof", SessionID: "corrupt-history-session", LastSequence: 1, HeadMAC: make([]byte, 32)}
	if _, err := svc.EmitRecordingCheckpoint(context.Background(), "command-recorder", checkpoint); !errors.Is(err, domain.ErrRecordingCheckpointUnavailable) {
		t.Fatalf("checkpoint on corrupt audit chain: %v", err)
	}
	after, err := store.All(context.Background())
	if err != nil || len(after) != 2 || after[1].Action != application.ActionChainUnverified {
		t.Fatalf("corrupt history received something else than the alert: count=%d err=%v", len(after), err)
	}
}
