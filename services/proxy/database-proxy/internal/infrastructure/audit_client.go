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

// AuditTargetRefused writes session.target_refused: the proxy did not connect to the target's address
// (ADR-0222).
func (c *AuditClient) AuditTargetRefused(ctx context.Context, sessionID string, details map[string]string) error {
	return c.emit(ctx, "session.target_refused", "session", sessionID, false, details)
}

// AuditOpened writes session.database_opened: the engine and the mode of a connection that opened.
func (c *AuditClient) AuditOpened(ctx context.Context, sessionID, protocol, mode string) error {
	return c.emit(ctx, "session.database_opened", "session", sessionID, true, map[string]string{"protocol": protocol, "mode": mode})
}

// AuditTargetPolicy writes proxy.target_policy_loaded: the exceptions and denials in force.
func (c *AuditClient) AuditTargetPolicy(ctx context.Context, details map[string]string) error {
	return c.emit(ctx, "proxy.target_policy_loaded", "service", "database-proxy", true, details)
}

func (c *AuditClient) emit(ctx context.Context, action, resourceType, resourceID string, success bool, details map[string]string) error {
	event := map[string]any{"actor_id": "", "action": action, "resource_type": resourceType, "resource_id": resourceID, "success": success}
	if len(details) > 0 {
		event["details"] = details
	}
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
