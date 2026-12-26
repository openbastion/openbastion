package infrastructure

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/openbastion/openbastion/pkg/accesscontext"
)

type AuthorizationHTTPClient struct {
	BaseURL string

	// Client is the HTTP client to use; nil means http.DefaultClient. Under
	// INTERNAL_TLS it is the mutual-TLS client pinned to this peer (ADR-0010).
	Client *http.Client
}

func (c *AuthorizationHTTPClient) CheckAccess(ctx context.Context, actorRoles []string, resource, action string) (bool, string, error) {
	body, _ := json.Marshal(checkAccessRequestBody{ActorRoles: actorRoles, Resource: resource, Action: action})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/authz/v1/check-access", bytes.NewReader(body))
	if err != nil {
		return false, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return false, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, "", fmt.Errorf("check-access: status %d", resp.StatusCode)
	}
	var out checkAccessResponseBody
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return false, "", err
	}
	return out.Allowed, out.DecisionReason, nil
}

// AllowedExact asks the Authorization Service's capabilities route (ADR-0131) exact questions —
// CheckAccess's own decision — one per resource (ADR-0161). Anything but one boolean per
// question is an error.
func (c *AuthorizationHTTPClient) AllowedExact(ctx context.Context, known *accesscontext.Facts, actorRoles []string, action string, resources []string) ([]bool, [][]string, error) {
	queries := make([]capabilityQueryBody, len(resources))
	for i, r := range resources {
		queries[i] = capabilityQueryBody{Resource: r, Action: action}
	}
	question := capabilitiesRequestBody{ActorRoles: actorRoles, Queries: queries}
	if known != nil {
		context := known.JSON()
		question.Context = &context
	}
	body, _ := json.Marshal(question)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/authz/v1/capabilities", bytes.NewReader(body))
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("capabilities: status %d", resp.StatusCode)
	}
	var out capabilitiesResponseBody
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&out); err != nil {
		return nil, nil, err
	}
	if len(out.Allowed) != len(resources) || out.Unmet != nil && len(out.Unmet) != len(resources) {
		return nil, nil, fmt.Errorf("capabilities: %d answers to %d questions", len(out.Allowed), len(resources))
	}
	return out.Allowed, out.Unmet, nil
}

// The bodies of the Authorization Service's capabilities route (ADR-0131), exact questions only.
type capabilityQueryBody struct {
	Resource string `json:"resource"`
	Action   string `json:"action"`
	Prefix   bool   `json:"prefix"`
}

type capabilitiesRequestBody struct {
	ActorRoles []string              `json:"actor_roles"`
	Queries    []capabilityQueryBody `json:"queries"`
	Context    *accesscontext.JSON   `json:"context,omitempty"` // ADR-0236
}

type capabilitiesResponseBody struct {
	Allowed []bool     `json:"allowed"`
	Unmet   [][]string `json:"unmet"`
}

// The bodies of the Authorization Service's check-access (docs/api/grpc/README.md §8; not yet in
// proto/, declared as such in test/integration/contract_test.go).
type checkAccessRequestBody struct {
	ActorRoles []string `json:"actor_roles"`
	Resource   string   `json:"resource"`
	Action     string   `json:"action"`
}

type checkAccessResponseBody struct {
	Allowed        bool   `json:"allowed"`
	DecisionReason string `json:"decision_reason"`
}
