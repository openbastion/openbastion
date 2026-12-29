package infrastructure

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

// AuditClient emits the proxy's events. None of them holds what was typed, an answer of the cluster or a secret.
type AuditClient struct {
	BaseURL string
	Client  *http.Client
}

func (c *AuditClient) EmitEvent(ctx context.Context, action, resourceType, resourceID string, success bool) error {
	return c.emit(ctx, action, resourceType, resourceID, success, nil)
}

type emitEventRequestBody struct {
	ActorID      string            `json:"actor_id"`
	Action       string            `json:"action"`
	ResourceType string            `json:"resource_type"`
	ResourceID   string            `json:"resource_id"`
	Success      bool              `json:"success"`
	Details      map[string]string `json:"details,omitempty"`
}

// EmitEventWithDetails writes an event of a command policy (ADR-0228), in the name of actorID.
func (c *AuditClient) EmitEventWithDetails(ctx context.Context, actorID, action, resourceType, resourceID string, details map[string]string, success bool) error {
	return c.send(ctx, emitEventRequestBody{ActorID: actorID, Action: action, ResourceType: resourceType, ResourceID: resourceID, Success: success, Details: details})
}

// AuditTargetRefused writes session.target_refused: the proxy did not connect to the target's address
// (ADR-0222).
func (c *AuditClient) AuditTargetRefused(ctx context.Context, sessionID string, details map[string]string) error {
	return c.emit(ctx, "session.target_refused", "session", sessionID, false, details)
}

// AuditOpened writes session.kubernetes_opened: the pod a shell opened in, before anything is typed.
func (c *AuditClient) AuditOpened(ctx context.Context, sessionID string, details map[string]string) error {
	return c.emit(ctx, "session.kubernetes_opened", "session", sessionID, true, details)
}

// AuditRefused writes session.kubernetes_refused: why no shell opened.
func (c *AuditClient) AuditRefused(ctx context.Context, sessionID string, details map[string]string) error {
	return c.emit(ctx, "session.kubernetes_refused", "session", sessionID, false, details)
}

// AuditProcessMayRemain writes session.process_may_remain: the cluster did not confirm that the shell
// ended, so a program may still run in the container (ADR-0238 §14).
func (c *AuditClient) AuditProcessMayRemain(ctx context.Context, sessionID string, details map[string]string) error {
	return c.emit(ctx, "session.process_may_remain", "session", sessionID, false, details)
}

// AuditTargetPolicy writes proxy.target_policy_loaded: the exceptions and denials in force.
func (c *AuditClient) AuditTargetPolicy(ctx context.Context, details map[string]string) error {
	return c.emit(ctx, "proxy.target_policy_loaded", "service", "kubernetes-proxy", true, details)
}

func (c *AuditClient) emit(ctx context.Context, action, resourceType, resourceID string, success bool, details map[string]string) error {
	return c.send(ctx, emitEventRequestBody{Action: action, ResourceType: resourceType, ResourceID: resourceID, Success: success, Details: details})
}

func (c *AuditClient) send(ctx context.Context, event emitEventRequestBody) error {
	body, err := json.Marshal(event)
	if err != nil {
		return err
	}
	resp, err := post(ctx, c.Client, c.BaseURL+"/audit/v1/emit-event", body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("emit-event: status %d", resp.StatusCode)
	}
	return nil
}
