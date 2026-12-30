package infrastructure

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/openbastion/openbastion/services/vault/target-discovery/internal/application"
)

// VaultClient hands the state of a namespace to PUT /vault/v1/declared-targets.
type VaultClient struct {
	BaseURL string
	Client  *http.Client
}

type declaredTargets struct {
	Namespace string `json:"namespace"`
	Problem   string `json:"problem,omitempty"`
	// Declarations is null with a problem, and never otherwise: only an empty list says that nothing is declared.
	Declarations []application.Declaration `json:"declarations"`
}

// Report implements application.Vault.
func (c *VaultClient) Report(ctx context.Context, namespace string, declared []application.Declaration) error {
	if declared == nil {
		return errors.New("no state to report")
	}
	return c.put(ctx, declaredTargets{Namespace: namespace, Declarations: declared})
}

// ReportUnread implements application.Vault.
func (c *VaultClient) ReportUnread(ctx context.Context, namespace, problem string) error {
	return c.put(ctx, declaredTargets{Namespace: namespace, Problem: problem})
}

func (c *VaultClient) put(ctx context.Context, state declaredTargets) error {
	body, err := json.Marshal(state)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.BaseURL+"/vault/v1/declared-targets", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Client.Do(req)
	if err != nil {
		return errors.New("it cannot be reached")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}
