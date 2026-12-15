package interfaces

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

const gatewayAuditTimeout = 3 * time.Second

type gatewayAuditEventRequest struct {
	ActorID      string            `json:"actor_id"`
	Action       string            `json:"action"`
	ResourceType string            `json:"resource_type"`
	ResourceID   string            `json:"resource_id"`
	Details      map[string]string `json:"details,omitempty"`
	Success      bool              `json:"success"`
}

// emitAuditEvent accepts only a durable 200 from the mTLS-pinned Audit Service.
// Callers must not complete the operation if the event cannot be appended.
func (g *GatewayServer) emitAuditEvent(ctx context.Context, event gatewayAuditEventRequest) error {
	if g.auditURL == "" || g.httpClient == nil {
		return errors.New("audit unavailable")
	}
	body, err := json.Marshal(event)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, gatewayAuditTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.auditURL+"/audit/v1/emit-event", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.doInternalRequest(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New("audit event was not durably appended")
	}
	return nil
}

func (g *GatewayServer) doInternalRequest(req *http.Request) (*http.Response, error) {
	if g.httpClient == nil {
		return nil, errors.New("upstream client unavailable")
	}
	redirectFree := *g.httpClient
	redirectFree.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
	return redirectFree.Do(req)
}
