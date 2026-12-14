package interfaces

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	maxDirectoryUsers            = 50
	maxDirectoryUserIDBytes      = 256
	maxDirectoryDisplayNameBytes = 1024
	maxDirectoryUpstreamBytes    = 64 << 10
	directoryUsersTimeout        = 5 * time.Second
	directoryUsersResource       = "directory:users:*"
	directoryUsersAction         = "directory:users:read"
)

type directoryUsersAccessRequest struct {
	ActorRoles []string `json:"actor_roles"`
	Resource   string   `json:"resource"`
	Action     string   `json:"action"`
}

type directoryUsersAccessResponse struct {
	Allowed          *bool  `json:"allowed"`
	RequiresApproval *bool  `json:"requires_approval"`
	DecisionReason   string `json:"decision_reason"`
}

type directoryUsersUpstreamRequest struct {
	IDs []string `json:"ids"`
}

type directoryUsersUpstreamResponse struct {
	Users []directoryUserUpstream `json:"users"`
}

type directoryUserUpstream struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
}

type directoryUsersAuditRequest struct {
	ActorID      string            `json:"actor_id"`
	Action       string            `json:"action"`
	ResourceType string            `json:"resource_type"`
	ResourceID   string            `json:"resource_id"`
	Details      map[string]string `json:"details"`
	Success      bool              `json:"success"`
}

type DirectoryUserJSON struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
}

type DirectoryUsersJSON struct {
	Users []DirectoryUserJSON `json:"users"`
}

// handleDirectoryUsers is a bounded, audited display-name projection, never a directory search.
// Authorization, Authentication and Audit are called only by this Gateway facade (ADR-0214).
func (g *GatewayServer) handleDirectoryUsers(w http.ResponseWriter, r *http.Request, id identity) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.Path != "/directory/users" {
		http.NotFound(w, r)
		return
	}
	ids, ok := directoryUserIDs(r.URL.RawQuery)
	if !ok || id.UserID == "" {
		http.Error(w, "invalid directory user request", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), directoryUsersTimeout)
	defer cancel()
	allowed, authErr := g.authorizeDirectoryUsers(ctx, id.Roles)
	if authErr != nil {
		http.Error(w, "directory users unavailable", http.StatusServiceUnavailable)
		return
	}
	if !allowed {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	profiles, err := g.resolveDirectoryUsers(ctx, ids)
	if err != nil {
		http.Error(w, "directory users unavailable", http.StatusServiceUnavailable)
		return
	}
	if err := g.auditDirectoryUsersRead(ctx, id.UserID, len(ids)); err != nil {
		http.Error(w, "directory users unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(DirectoryUsersJSON{Users: profiles})
}

func directoryUserIDs(rawQuery string) ([]string, bool) {
	values, err := url.ParseQuery(rawQuery)
	if err != nil || len(values) != 1 {
		return nil, false
	}
	ids, exists := values["ids"]
	if !exists || len(ids) < 1 || len(ids) > maxDirectoryUsers {
		return nil, false
	}
	seen := make(map[string]struct{}, len(ids))
	out := make([]string, 0, len(ids))
	for _, value := range ids {
		if value == "" || len(value) > maxDirectoryUserIDBytes || strings.IndexFunc(value, unicode.IsControl) >= 0 {
			return nil, false
		}
		for _, c := range value {
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
				return nil, false
			}
		}
		if _, duplicate := seen[value]; duplicate {
			return nil, false
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out, true
}

func (g *GatewayServer) authorizeDirectoryUsers(ctx context.Context, roles []string) (bool, error) {
	if g.authorizationURL == "" || g.httpClient == nil {
		return false, errors.New("authorization unavailable")
	}
	body, err := json.Marshal(directoryUsersAccessRequest{ActorRoles: roles, Resource: directoryUsersResource, Action: directoryUsersAction})
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(ctx, directoryUsersTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.authorizationURL+"/authz/v1/check-access", bytes.NewReader(body))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.doDirectoryUsersRequest(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, errors.New("authorization decision unavailable")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, (4<<10)+1))
	if err != nil || len(data) > 4<<10 {
		return false, errors.New("authorization response out of bounds")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var decision directoryUsersAccessResponse
	if err := dec.Decode(&decision); err != nil {
		return false, err
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return false, errors.New("authorization response has trailing data")
	}
	if decision.Allowed == nil || decision.RequiresApproval == nil {
		return false, errors.New("authorization response is incomplete")
	}
	return *decision.Allowed && !*decision.RequiresApproval, nil
}

func (g *GatewayServer) resolveDirectoryUsers(ctx context.Context, ids []string) ([]DirectoryUserJSON, error) {
	if g.authenticationURL == "" || g.httpClient == nil {
		return nil, errors.New("authentication unavailable")
	}
	body, err := json.Marshal(directoryUsersUpstreamRequest{IDs: ids})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, directoryUsersTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.authenticationURL+"/auth/v1/internal/users/profiles/resolve", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.doDirectoryUsersRequest(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "no-store" {
		return nil, errors.New("authentication response unavailable")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxDirectoryUpstreamBytes+1))
	if err != nil || len(data) > maxDirectoryUpstreamBytes {
		return nil, errors.New("authentication response out of bounds")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var upstream directoryUsersUpstreamResponse
	if err := dec.Decode(&upstream); err != nil {
		return nil, err
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, errors.New("authentication response has trailing data")
	}
	if upstream.Users == nil || len(upstream.Users) > len(ids) {
		return nil, errors.New("authentication response out of bounds")
	}
	wanted := make(map[string]struct{}, len(ids))
	for _, value := range ids {
		wanted[value] = struct{}{}
	}
	seen := make(map[string]struct{}, len(upstream.Users))
	out := make([]DirectoryUserJSON, 0, len(upstream.Users))
	for _, user := range upstream.Users {
		if _, ok := wanted[user.ID]; !ok || user.ID == "" || user.DisplayName == "" || len(user.DisplayName) > maxDirectoryDisplayNameBytes || strings.TrimSpace(user.DisplayName) == "" || strings.IndexFunc(user.DisplayName, unicode.IsControl) >= 0 {
			return nil, errors.New("authentication response violates the projection contract")
		}
		if _, duplicate := seen[user.ID]; duplicate {
			return nil, errors.New("authentication response contains duplicate IDs")
		}
		seen[user.ID] = struct{}{}
		out = append(out, DirectoryUserJSON{ID: user.ID, DisplayName: user.DisplayName})
	}
	return out, nil
}

func (g *GatewayServer) auditDirectoryUsersRead(ctx context.Context, actorID string, count int) error {
	if g.auditURL == "" || g.httpClient == nil {
		return errors.New("audit unavailable")
	}
	body, err := json.Marshal(directoryUsersAuditRequest{ActorID: actorID, Action: "directory.users.read", ResourceType: "directory", ResourceID: "users", Details: map[string]string{"requested_count": strconv.Itoa(count)}, Success: true})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, directoryUsersTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.auditURL+"/audit/v1/emit-event", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.doDirectoryUsersRequest(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New("audit event was not durably appended")
	}
	return nil
}

func (g *GatewayServer) doDirectoryUsersRequest(req *http.Request) (*http.Response, error) {
	client := g.httpClient
	if client == nil {
		return nil, errors.New("upstream client unavailable")
	}
	redirectFree := *client
	redirectFree.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
	return redirectFree.Do(req)
}
