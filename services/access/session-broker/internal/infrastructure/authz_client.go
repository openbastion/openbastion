// Package infrastructure implements the Session Broker's outbound HTTP
// clients (to Authorization, VaultAuthorization, AuditIngestion) and its
// in-memory session store. Each client satisfies exactly one narrow port
// defined in internal/application — see application.VaultAuthorizer's
// doc comment in particular for why that one has no FetchCredential
// method at all.
package infrastructure

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/openbastion/openbastion/pkg/accesscontext"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
)

type AuthorizationHTTPClient struct {
	BaseURL string

	// Client is the HTTP client to use; nil means http.DefaultClient. Under
	// INTERNAL_TLS it is the mutual-TLS client pinned to this peer (ADR-0010).
	Client *http.Client
}

type checkAccessRequestBody struct {
	ActorRoles []string            `json:"actor_roles"`
	Resource   string              `json:"resource"`
	Action     string              `json:"action"`
	Context    *accesscontext.JSON `json:"context,omitempty"` // ADR-0236
}

type checkAccessResponseBody struct {
	Allowed        bool     `json:"allowed"`
	DecisionReason string   `json:"decision_reason"`
	Unmet          []string `json:"unmet"`
	Conditional    bool     `json:"conditional"`
	AllowedUntil   string   `json:"allowed_until"`
}

func (c *AuthorizationHTTPClient) CheckAccess(ctx context.Context, actorRoles []string, resource, action string) (bool, string, error) {
	out, err := c.ask(ctx, checkAccessRequestBody{ActorRoles: actorRoles, Resource: resource, Action: action})
	return out.Allowed, out.DecisionReason, err
}

// CheckAccessUnder is CheckAccess with what is known of the request (ADR-0236 §13).
func (c *AuthorizationHTTPClient) CheckAccessUnder(ctx context.Context, known accesscontext.Facts, actorRoles []string, resource, action string) (application.AccessDecision, error) {
	context := known.JSON()
	out, err := c.ask(ctx, checkAccessRequestBody{ActorRoles: actorRoles, Resource: resource, Action: action, Context: &context})
	if err != nil {
		return application.AccessDecision{}, err
	}
	d := application.AccessDecision{Allowed: out.Allowed, Reason: out.DecisionReason, Unmet: out.Unmet, Conditional: out.Conditional}
	if out.AllowedUntil != "" {
		if d.Until, err = time.Parse(time.RFC3339, out.AllowedUntil); err != nil { // an end nobody can read is not no end
			return application.AccessDecision{}, errors.New("check-access: allowed_until cannot be read")
		}
	}
	return d, nil
}

func (c *AuthorizationHTTPClient) ask(ctx context.Context, question checkAccessRequestBody) (checkAccessResponseBody, error) {
	var out checkAccessResponseBody
	body, _ := json.Marshal(question)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/authz/v1/check-access", bytes.NewReader(body))
	if err != nil {
		return out, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return out, fmt.Errorf("check-access: status %d", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return out, err
	}
	return out, nil
}
