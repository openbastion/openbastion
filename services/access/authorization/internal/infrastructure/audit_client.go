package infrastructure

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
)

// auditTimeout bounds one write: the creation of an allow waits for it.
const auditTimeout = 5 * time.Second

// AuditHTTPClient writes to the Audit Service, under this service's certificate (ADR-0225).
type AuditHTTPClient struct {
	BaseURL string
	Client  *http.Client
}

// The body of the Audit Service's emit-event, with the field names of AuditIngestion's message
// (test/integration/contract_test.go holds them to it, ADR-0050).
type emitEventRequestBody struct {
	ActorID      string            `json:"actor_id"`
	Action       string            `json:"action"`
	ResourceType string            `json:"resource_type"`
	ResourceID   string            `json:"resource_id"`
	Details      map[string]string `json:"details,omitempty"`
	Success      bool              `json:"success"`
}

// Emit is application.AuditEmitter.
func (c *AuditHTTPClient) Emit(ctx context.Context, e domain.AuditEvent, success bool) error {
	ctx, cancel := context.WithTimeout(ctx, auditTimeout)
	defer cancel()
	body, err := json.Marshal(emitEventRequestBody{ActorID: e.ActorID, Action: e.Action, ResourceType: e.ResourceType, ResourceID: e.ResourceID, Details: e.Details, Success: success})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/audit/v1/emit-event", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("emit-event: status %d", resp.StatusCode)
	}
	return nil
}
