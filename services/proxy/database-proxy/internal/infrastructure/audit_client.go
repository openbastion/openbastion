package infrastructure

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

// AuditClient emits the proxy's events. None of them holds a statement, a result or a secret.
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

// AuditTargetRefused writes session.target_refused: the proxy did not connect to the target's address
// (ADR-0222).
func (c *AuditClient) AuditTargetRefused(ctx context.Context, sessionID string, details map[string]string) error {
	return c.emit(ctx, "session.target_refused", "session", sessionID, false, details)
}

// AuditOpened writes session.database_opened: the engine and the mode of a connection that opened, and
// "native" as its client when it is not the workbench.
func (c *AuditClient) AuditOpened(ctx context.Context, sessionID, protocol, mode, client string) error {
	details := map[string]string{"protocol": protocol, "mode": mode}
	if client != "" {
		details["client"] = client
	}
	return c.emit(ctx, "session.database_opened", "session", sessionID, true, details)
}

// AuditIdentityRefused writes session.database_identity_refused: a native client asked for another role
// or another database than those of the account (ADR-0139).
func (c *AuditClient) AuditIdentityRefused(ctx context.Context, sessionID string) error {
	return c.emit(ctx, "session.database_identity_refused", "session", sessionID, false, nil)
}

// AuditTargetPolicy writes proxy.target_policy_loaded: the exceptions and denials in force.
func (c *AuditClient) AuditTargetPolicy(ctx context.Context, details map[string]string) error {
	return c.emit(ctx, "proxy.target_policy_loaded", "service", "database-proxy", true, details)
}

func (c *AuditClient) emit(ctx context.Context, action, resourceType, resourceID string, success bool, details map[string]string) error {
	body, err := json.Marshal(emitEventRequestBody{Action: action, ResourceType: resourceType, ResourceID: resourceID, Success: success, Details: details})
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
