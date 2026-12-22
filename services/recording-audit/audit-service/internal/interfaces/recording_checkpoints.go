package interfaces

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
)

const maxRecordingCheckpointBodyBytes = 2 << 10

type recordingCheckpointRequest struct {
	Version       int    `json:"version"`
	RecordingKind string `json:"recording_kind"`
	OperationID   string `json:"operation_id"`
	SessionID     string `json:"session_id"`
	LastSequence  int64  `json:"last_sequence"`
	HeadMAC       string `json:"head_mac"`
}

type recordingCheckpointResponse struct {
	EventID string `json:"event_id"`
}

func (s *HTTPServer) handleRecordingCheckpoint(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body := http.MaxBytesReader(w, r.Body, maxRecordingCheckpointBodyBytes)
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	var req recordingCheckpointRequest
	if err := decoder.Decode(&req); err != nil {
		http.Error(w, "invalid recording checkpoint", http.StatusBadRequest)
		return
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		http.Error(w, "invalid recording checkpoint", http.StatusBadRequest)
		return
	}
	head, err := hex.DecodeString(req.HeadMAC)
	if err != nil || len(head) != 32 || !bytes.Equal([]byte(hex.EncodeToString(head)), []byte(req.HeadMAC)) {
		http.Error(w, "invalid recording checkpoint", http.StatusBadRequest)
		return
	}
	emitter, _ := mtls.CallerFrom(r.Context())
	eventID, err := s.svc.EmitRecordingCheckpoint(r.Context(), emitter, application.RecordingCheckpoint{
		Version: req.Version, RecordingKind: req.RecordingKind, OperationID: req.OperationID, SessionID: req.SessionID,
		LastSequence: req.LastSequence, HeadMAC: head,
	})
	if err != nil {
		if errors.Is(err, domain.ErrInvalidEvent) {
			http.Error(w, "invalid recording checkpoint", http.StatusBadRequest)
			return
		}
		if errors.Is(err, domain.ErrRecordingCheckpointConflict) {
			http.Error(w, "operation id was already used with a different checkpoint", http.StatusConflict)
			return
		}
		http.Error(w, "recording checkpoint could not be persisted", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(recordingCheckpointResponse{EventID: eventID})
}

// handleVerifyRecordingCheckpoint is the fail-closed read gate used by Command Recorder.
func (s *HTTPServer) handleVerifyRecordingCheckpoint(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRecordingCheckpointBodyBytes))
	decoder.DisallowUnknownFields()
	var req struct {
		RecordingKind string `json:"recording_kind"`
		SessionID     string `json:"session_id"`
		LastSequence  int64  `json:"last_sequence"`
		HeadMAC       string `json:"head_mac"`
	}
	if err := decoder.Decode(&req); err != nil {
		http.Error(w, "invalid recording checkpoint", http.StatusBadRequest)
		return
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		http.Error(w, "invalid recording checkpoint", http.StatusBadRequest)
		return
	}
	head, err := hex.DecodeString(req.HeadMAC)
	if err != nil || len(head) != 32 || hex.EncodeToString(head) != req.HeadMAC {
		http.Error(w, "invalid recording checkpoint", http.StatusBadRequest)
		return
	}
	emitter, _ := mtls.CallerFrom(r.Context())
	err = s.svc.VerifyRecordingCheckpoint(r.Context(), emitter, req.RecordingKind, req.SessionID, req.LastSequence, head)
	if errors.Is(err, domain.ErrRecordingCheckpointNotFound) {
		http.Error(w, "recording integrity checkpoint not found", http.StatusNotFound)
		return
	}
	if errors.Is(err, domain.ErrRecordingCheckpointMismatch) {
		http.Error(w, "recording integrity checkpoint mismatch", http.StatusConflict)
		return
	}
	if errors.Is(err, domain.ErrInvalidEvent) {
		http.Error(w, "invalid recording checkpoint", http.StatusBadRequest)
		return
	}
	if err != nil {
		http.Error(w, "recording integrity cannot be verified", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusOK)
}
