package infrastructure

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/host-telemetry/internal/domain"
)

// AuthorizationHTTPClient implements application.Authorizer.
type AuthorizationHTTPClient struct {
	BaseURL string
	Client  *http.Client
}

type checkAccessRequest struct {
	ActorRoles []string `json:"actor_roles"`
	Resource   string   `json:"resource"`
	Action     string   `json:"action"`
}

type checkAccessResponse struct {
	Allowed          bool   `json:"allowed"`
	RequiresApproval bool   `json:"requires_approval"`
	Reason           string `json:"decision_reason"`
}

func (c *AuthorizationHTTPClient) CheckAccess(ctx context.Context, actorRoles []string, resource, action string) (bool, string, error) {
	var out checkAccessResponse
	if err := post(ctx, c.Client, c.BaseURL+"/authz/v1/check-access", checkAccessRequest{ActorRoles: actorRoles, Resource: resource, Action: action}, &out); err != nil {
		return false, "", fmt.Errorf("check-access: %w", err)
	}
	return out.Allowed, out.Reason, nil
}

// AuditHTTPClient implements application.Auditor.
type AuditHTTPClient struct {
	BaseURL string
	Client  *http.Client
}

type emitEventRequestBody struct {
	ActorID      string            `json:"actor_id"`
	Action       string            `json:"action"`
	ResourceType string            `json:"resource_type"`
	ResourceID   string            `json:"resource_id"`
	Details      map[string]string `json:"details,omitempty"`
	Success      bool              `json:"success"`
}

func (c *AuditHTTPClient) Emit(ctx context.Context, e domain.Event) error {
	if err := post(ctx, c.Client, c.BaseURL+"/audit/v1/emit-event", emitEventRequestBody{ActorID: e.ActorID, Action: e.Action,
		ResourceType: e.ResourceType, ResourceID: e.ResourceID, Details: e.Details, Success: e.Success}, nil); err != nil {
		return fmt.Errorf("emit-event: %w", err)
	}
	return nil
}

// BrokerHTTPClient implements application.Broker.
type BrokerHTTPClient struct {
	BaseURL string
	Client  *http.Client
}

type recogniseLoginRequest struct {
	SessionID string    `json:"session_id"`
	Site      string    `json:"site"`
	Addresses []string  `json:"addresses"`
	Account   string    `json:"account"`
	At        time.Time `json:"at"`
}

type recogniseLoginResponse struct {
	Recognised *bool  `json:"recognised"`
	Reason     string `json:"reason"`
}

func (c *BrokerHTTPClient) Recognise(ctx context.Context, l domain.Claim) (bool, string, error) {
	var out recogniseLoginResponse
	if err := post(ctx, c.Client, c.BaseURL+"/internal/v1/recognise-login", recogniseLoginRequest{SessionID: l.Session, Site: l.Site, Addresses: l.Addresses, Account: l.Account, At: l.At}, &out); err != nil {
		return false, "", fmt.Errorf("recognise-login: %w", err)
	}
	if out.Recognised == nil || *out.Recognised != (out.Reason == "") {
		return false, "", errors.New("recognise-login: not an answer")
	}
	return *out.Recognised, out.Reason, nil
}

func post(ctx context.Context, client *http.Client, url string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(out)
}
