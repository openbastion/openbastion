package infrastructure

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/openbastion/openbastion/services/recording-audit/command-recorder/internal/domain"
)

// AuditHTTPClient writes an event to the Audit Service — the same call, and the
// same request shape, as the Session Broker's client. It is how a read of a
// recording is on the record before it is served (ADR-0022).
type AuditHTTPClient struct {
	BaseURL string

	// Client is the HTTP client to use; nil means http.DefaultClient. Under
	// INTERNAL_TLS it is the mutual-TLS client pinned to this peer (ADR-0010).
	Client *http.Client
}

type emitEventRequestBody struct {
	ActorID      string            `json:"actor_id"`
	Action       string            `json:"action"`
	ResourceType string            `json:"resource_type"`
	ResourceID   string            `json:"resource_id"`
	Details      map[string]string `json:"details,omitempty"`
	Success      bool              `json:"success"`
}

// EmitEvent succeeds only on a 200: anything else is an event that may not be in
// the trail, and the caller must not act as if it were.
func (c *AuditHTTPClient) EmitEvent(ctx context.Context, actorID, action, resourceType, resourceID string, success bool) error {
	return c.EmitEventWithDetails(ctx, actorID, action, resourceType, resourceID, nil, success)
}

// EmitEventWithDetails is EmitEvent with bounded details, covered by the chain's hash (ADR-0068).
func (c *AuditHTTPClient) EmitEventWithDetails(ctx context.Context, actorID, action, resourceType, resourceID string, details map[string]string, success bool) error {
	body, _ := json.Marshal(emitEventRequestBody{
		ActorID: actorID, Action: action, ResourceType: resourceType, ResourceID: resourceID, Details: details, Success: success,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/audit/v1/emit-event", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("emit-event: status %d", resp.StatusCode)
	}
	return nil
}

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

// RecordCheckpoint retries the same operation id and exact payload until Audit Service confirms it.
func (c *AuditHTTPClient) RecordCheckpoint(ctx context.Context, checkpoint domain.IntegrityCheckpoint) (string, error) {
	body, err := json.Marshal(recordingCheckpointRequest{Version: 1, RecordingKind: "command", OperationID: checkpoint.OperationID,
		SessionID: checkpoint.SessionID, LastSequence: checkpoint.LastSequence, HeadMAC: hex.EncodeToString(checkpoint.HeadMAC)})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/audit/v1/recording-checkpoints", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("recording-checkpoint: status %d", resp.StatusCode)
	}
	var result recordingCheckpointResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", fmt.Errorf("decoding recording checkpoint acknowledgement: %w", err)
	}
	if result.EventID == "" {
		return "", fmt.Errorf("recording checkpoint acknowledgement has no event id")
	}
	return result.EventID, nil
}

// VerifyCheckpoint is called before any page of a PostgreSQL-backed recording is disclosed.
func (c *AuditHTTPClient) VerifyCheckpoint(ctx context.Context, checkpoint domain.IntegrityCheckpoint) error {
	body, err := json.Marshal(struct {
		RecordingKind string `json:"recording_kind"`
		SessionID     string `json:"session_id"`
		LastSequence  int64  `json:"last_sequence"`
		HeadMAC       string `json:"head_mac"`
	}{"command", checkpoint.SessionID, checkpoint.LastSequence, hex.EncodeToString(checkpoint.HeadMAC)})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/audit/v1/recording-checkpoints/verify", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusConflict {
		return domain.ErrIntegrity
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("verify-recording-checkpoint: status %d", resp.StatusCode)
	}
	return nil
}

// Ready confirms the Audit Service is reachable over the configured mutual-TLS client.
func (c *AuditHTTPClient) Ready(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/readyz", nil)
	if err != nil {
		return err
	}
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("audit service health: status %d", resp.StatusCode)
	}
	return nil
}
