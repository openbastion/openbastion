package infrastructure

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// UserDirectoryHTTPClient implements application.UserDirectory by Authentication's
// GET /auth/v1/internal/users/{id}/authorization-context (ADR-0138, ADR-0223).
type UserDirectoryHTTPClient struct {
	BaseURL string
	Client  *http.Client
}

// userAuthorizationContextResponse is openbastion.authentication.v1.UserAuthorizationContext. The pointers
// tell a field that is false from one that is missing.
type userAuthorizationContextResponse struct {
	UserID string   `json:"user_id"`
	Exists *bool    `json:"exists"`
	Active *bool    `json:"active"`
	Roles  []string `json:"roles"`
}

// GetUserAuthorization reads the user's state and roles. An answer that is not about this user, or
// that contradicts itself, is no answer: it never becomes a refusal, nor a right.
func (c *UserDirectoryHTTPClient) GetUserAuthorization(ctx context.Context, userID string) (domain.UserAuthorization, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/auth/v1/internal/users/"+url.PathEscape(userID)+"/authorization-context", nil)
	if err != nil {
		return domain.UserAuthorization{}, err
	}
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return domain.UserAuthorization{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return domain.UserAuthorization{}, fmt.Errorf("authorization-context: status %d", resp.StatusCode)
	}
	var out userAuthorizationContextResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&out); err != nil {
		return domain.UserAuthorization{}, fmt.Errorf("authorization-context: %w", err)
	}
	if userID == "" || out.UserID != userID || out.Exists == nil || out.Active == nil || (*out.Active && (!*out.Exists || out.Roles == nil)) {
		return domain.UserAuthorization{}, fmt.Errorf("authorization-context: inconsistent answer")
	}
	return domain.UserAuthorization{Exists: *out.Exists, Active: *out.Active, Roles: out.Roles}, nil
}
