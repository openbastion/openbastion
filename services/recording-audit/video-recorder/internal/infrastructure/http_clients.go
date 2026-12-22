package infrastructure

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/domain"
)

var ErrAuditCheckpointMissing = errors.New("audit recording checkpoint is missing")

type AuthorizationHTTPClient struct {
	BaseURL string
	Client  *http.Client
}

// checkAccessRequestBody is the Broker's Authorization route as this client writes it.
type checkAccessRequestBody struct {
	ActorRoles []string `json:"actor_roles"`
	Resource   string   `json:"resource"`
	Action     string   `json:"action"`
}

// checkAccessResponseBody is what the Authorization route answers.
type checkAccessResponseBody struct {
	Allowed          bool   `json:"allowed"`
	RequiresApproval bool   `json:"requires_approval"`
	DecisionReason   string `json:"decision_reason"`
}

func (c *AuthorizationHTTPClient) CheckAccess(ctx context.Context, actorRoles []string, resource, action string) (bool, string, error) {
	body, err := json.Marshal(checkAccessRequestBody{ActorRoles: actorRoles, Resource: resource, Action: action})
	if err != nil {
		return false, "", fmt.Errorf("encoding authorization request: %w", err)
	}
	endpoint, err := serviceEndpoint(c.BaseURL, "/authz/v1/check-access")
	if err != nil {
		return false, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return false, "", fmt.Errorf("building authorization request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if c.Client == nil {
		return false, "", fmt.Errorf("authorization HTTP client is missing")
	}
	resp, err := c.Client.Do(req)
	if err != nil {
		return false, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, "", fmt.Errorf("check-access: status %d", resp.StatusCode)
	}
	var result checkAccessResponseBody
	if err := decodeResponse(resp.Body, &result); err != nil {
		return false, "", fmt.Errorf("decoding authorization response: %w", err)
	}
	return result.Allowed && !result.RequiresApproval, result.DecisionReason, nil
}

type AuditHTTPClient struct {
	BaseURL string
	Client  *http.Client
}

// emitEventRequestBody is the Audit ingestion route as this client writes it.
type emitEventRequestBody struct {
	ActorID      string `json:"actor_id"`
	Action       string `json:"action"`
	ResourceType string `json:"resource_type"`
	ResourceID   string `json:"resource_id"`
	Success      bool   `json:"success"`
	// Details are bounded by the Audit Service (ADR-0068); omitted when there are none.
	Details map[string]string `json:"details,omitempty"`
}

// emitEventResponseBody is what the Audit ingestion route answers.
type emitEventResponseBody struct {
	EventID string `json:"event_id"`
}

func (c *AuditHTTPClient) EmitEvent(ctx context.Context, actorID, action, resourceType, resourceID string, success bool, details map[string]string) error {
	_, err := c.EmitEventWithID(ctx, actorID, action, resourceType, resourceID, success, details)
	return err
}

// EmitEventWithID returns the durable Audit Service event ID for signed evidence references.
func (c *AuditHTTPClient) EmitEventWithID(ctx context.Context, actorID, action, resourceType, resourceID string, success bool, details map[string]string) (string, error) {
	body, err := json.Marshal(emitEventRequestBody{ActorID: actorID, Action: action, ResourceType: resourceType, ResourceID: resourceID, Success: success, Details: details})
	if err != nil {
		return "", fmt.Errorf("encoding audit event: %w", err)
	}
	endpoint, err := serviceEndpoint(c.BaseURL, "/audit/v1/emit-event")
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("building audit request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if c.Client == nil {
		return "", fmt.Errorf("audit HTTP client is missing")
	}
	resp, err := c.Client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("emit-event: status %d", resp.StatusCode)
	}
	var result emitEventResponseBody
	if err := decodeResponse(resp.Body, &result); err != nil {
		return "", fmt.Errorf("decoding audit response: %w", err)
	}
	if result.EventID == "" {
		return "", fmt.Errorf("audit service returned an empty event id")
	}
	return result.EventID, nil
}

func serviceEndpoint(baseURL, route string) (string, error) {
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" || u.User != nil || u.Opaque != "" ||
		(u.Scheme != "https" && u.Scheme != "http") || (u.Path != "" && u.Path != "/") ||
		u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("service URL must be an HTTP(S) origin")
	}
	u.Path = route
	return u.String(), nil
}

func decodeResponse(body io.Reader, dst any) error {
	const maxResponseBytes = 16 << 10
	data, err := io.ReadAll(io.LimitReader(body, maxResponseBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxResponseBytes {
		return fmt.Errorf("service response exceeds %d bytes", maxResponseBytes)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("service response contains trailing data")
	}
	return nil
}

type videoCheckpointRequest struct {
	Version       int    `json:"version"`
	RecordingKind string `json:"recording_kind"`
	OperationID   string `json:"operation_id"`
	SessionID     string `json:"session_id"`
	LastSequence  int64  `json:"last_sequence"`
	HeadMAC       string `json:"head_mac"`
}

type videoCheckpointResponse struct {
	EventID string `json:"event_id"`
}

func (c *AuditHTTPClient) RecordManifestCheckpoint(ctx context.Context, checkpoint domain.ManifestCheckpoint) (string, error) {
	body, err := json.Marshal(videoCheckpointRequest{Version: 1, RecordingKind: "video", OperationID: checkpoint.OperationID,
		SessionID: checkpoint.SessionID, LastSequence: checkpoint.LastSequence, HeadMAC: hex.EncodeToString(checkpoint.HeadDigest)})
	if err != nil {
		return "", err
	}
	endpoint, err := serviceEndpoint(c.BaseURL, "/audit/v1/recording-checkpoints")
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.Client == nil {
		return "", fmt.Errorf("audit HTTP client is missing")
	}
	resp, err := c.Client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("recording-checkpoint: status %d", resp.StatusCode)
	}
	var result videoCheckpointResponse
	if err := decodeResponse(resp.Body, &result); err != nil {
		return "", err
	}
	if result.EventID == "" {
		return "", fmt.Errorf("audit service returned an empty checkpoint event id")
	}
	return result.EventID, nil
}

func (c *AuditHTTPClient) VerifyManifestCheckpoint(ctx context.Context, checkpoint domain.ManifestCheckpoint) error {
	body, err := json.Marshal(struct {
		RecordingKind string `json:"recording_kind"`
		SessionID     string `json:"session_id"`
		LastSequence  int64  `json:"last_sequence"`
		HeadMAC       string `json:"head_mac"`
	}{"video", checkpoint.SessionID, checkpoint.LastSequence, hex.EncodeToString(checkpoint.HeadDigest)})
	if err != nil {
		return err
	}
	endpoint, err := serviceEndpoint(c.BaseURL, "/audit/v1/recording-checkpoints/verify")
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.Client == nil {
		return fmt.Errorf("audit HTTP client is missing")
	}
	resp, err := c.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return ErrAuditCheckpointMissing
	}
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
	endpoint, err := serviceEndpoint(c.BaseURL, "/readyz")
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	if c.Client == nil {
		return fmt.Errorf("audit HTTP client is missing")
	}
	resp, err := c.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("audit service health: status %d", resp.StatusCode)
	}
	return nil
}
