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
)

const loginApprovalResponseLimit = 8 << 10

type pushStartInput struct {
	Challenge string `json:"challenge"`
}
type pushPollInput struct {
	Challenge string `json:"challenge"`
}

func (g *GatewayServer) handleLoginApprovalStart(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", 405)
		return
	}
	if d := g.loginLimiter.Take(g.clientKey(r)); !d.Allowed {
		w.Header().Set("Retry-After", strconv.Itoa(d.RetryAfterSeconds()))
		http.Error(w, "too many login attempts", 429)
		return
	}
	var in pushStartInput
	dec := json.NewDecoder(io.LimitReader(r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil || in.Challenge == "" || len(in.Challenge) > 128 {
		http.Error(w, "the body is not a request", 400)
		return
	}
	application := "unknown"
	if ref, err := url.Parse(r.Referer()); err == nil && ref.Host != "" && strings.EqualFold(ref.Host, r.Host) {
		switch {
		case strings.HasPrefix(ref.Path, "/portal/"):
			application = "user"
		default:
			application = "admin" // Admin UI is served at the Gateway root (and /ui/ in prefixed deployments).
		}
	}
	body, _ := json.Marshal(map[string]string{"challenge": in.Challenge, "application": application, "sourceAddress": g.clientKey(r)})
	g.forwardLoginApproval(w, r.Context(), "/auth/v1/mfa/push/start", body)
}

// Poll has its own per-challenge, server-side one-per-second limit (ADR-0179); it does not consume
// the password/second-factor attempt budget on every poll.
func (g *GatewayServer) handleLoginApprovalPoll(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", 405)
		return
	}
	var in pushPollInput
	dec := json.NewDecoder(io.LimitReader(r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil || in.Challenge == "" || len(in.Challenge) > 128 {
		http.Error(w, "the body is not a request", 400)
		return
	}
	body, _ := json.Marshal(in)
	g.forwardLoginApproval(w, r.Context(), "/auth/v1/mfa/push/poll", body)
}

func (g *GatewayServer) forwardLoginApproval(w http.ResponseWriter, ctx context.Context, path string, body []byte) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.authenticationURL+path, bytes.NewReader(body))
	if err != nil {
		http.Error(w, "approval unavailable", 503)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.httpClient.Do(req)
	if err != nil {
		http.Error(w, "approval unavailable", 503)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == 429 {
		if v := resp.Header.Get("Retry-After"); v != "" {
			w.Header().Set("Retry-After", v)
		}
	}
	if resp.StatusCode >= 500 {
		http.Error(w, "approval unavailable", 503)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, loginApprovalResponseLimit))
}

type loginApprovalListResponse struct {
	Items []struct {
		ID            string    `json:"id"`
		RequestedAt   time.Time `json:"requestedAt"`
		ExpiresAt     time.Time `json:"expiresAt"`
		Application   string    `json:"application"`
		SourceAddress string    `json:"sourceAddress"`
	} `json:"items"`
}

func (g *GatewayServer) handleMeLoginApprovals(w http.ResponseWriter, r *http.Request, id identity) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", 405)
		return
	}
	if r.URL.RawQuery != "" || id.UserID == "" {
		http.Error(w, "invalid request", 400)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	url := g.authenticationURL + "/auth/v1/internal/users/" + url.PathEscape(id.UserID) + "/login-approvals"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		http.Error(w, "approvals unavailable", 503)
		return
	}
	resp, err := g.httpClient.Do(req)
	if err != nil {
		http.Error(w, "approvals unavailable", 503)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != "no-store" {
		http.Error(w, "approvals unavailable", 503)
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, loginApprovalResponseLimit+1))
	if err != nil || len(data) > loginApprovalResponseLimit {
		http.Error(w, "approvals unavailable", 503)
		return
	}
	var out loginApprovalListResponse
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	// The answer is relayed as read, so nothing may follow the one value checked here (ADR-0179):
	// a second value would reach the approving session unread.
	if err := dec.Decode(&out); err != nil || !errors.Is(dec.Decode(&struct{}{}), io.EOF) || out.Items == nil || len(out.Items) > 1 {
		http.Error(w, "approvals unavailable", 503)
		return
	}
	for _, a := range out.Items {
		if len(a.ID) < 8 || len(a.ID) > 64 || (a.Application != "admin" && a.Application != "user" && a.Application != "unknown") || a.RequestedAt.IsZero() || !a.ExpiresAt.After(a.RequestedAt) || len(a.SourceAddress) > 128 || strings.ContainsAny(a.SourceAddress, "\r\n\x00") {
			http.Error(w, "approvals unavailable", 503)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}

type loginApprovalDecisionInput struct {
	Decision string `json:"decision"`
	Number   string `json:"number,omitempty"`
}

func (g *GatewayServer) handleMeLoginApprovalDecision(w http.ResponseWriter, r *http.Request, id identity) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost || id.UserID == "" {
		http.Error(w, "invalid request", 400)
		return
	}
	approvalID := strings.TrimPrefix(r.URL.Path, "/auth/me/login-approvals/")
	if approvalID == "" || strings.Contains(approvalID, "/") || len(approvalID) > 64 {
		http.Error(w, "no such approval", 404)
		return
	}
	var in loginApprovalDecisionInput
	dec := json.NewDecoder(io.LimitReader(r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil || (in.Decision != "approve" && in.Decision != "deny") || len(in.Number) > 2 {
		http.Error(w, "the body is not a decision", 400)
		return
	}
	body, _ := json.Marshal(in)
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	upstream := g.authenticationURL + "/auth/v1/internal/users/" + url.PathEscape(id.UserID) + "/login-approvals/" + url.PathEscape(approvalID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, upstream, bytes.NewReader(body))
	if err != nil {
		http.Error(w, "approval unavailable", 503)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.httpClient.Do(req)
	if err != nil {
		http.Error(w, "approval unavailable", 503)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 {
		http.Error(w, "approval unavailable", 503)
		return
	}
	w.WriteHeader(resp.StatusCode)
}
