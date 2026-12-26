package interfaces

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const (
	maxMySessionsBytes = 2 << 20 // 100 sessions, each with a justification of at most a few KiB
	mySessionsTimeout  = 15 * time.Second
	// maxMySessionsCursor bounds the cursor relayed: base64 of an RFC 3339 time and a session id.
	maxMySessionsCursor = 256
)

// mySessionStatus says whether v is a session status a page may be filtered on.
func mySessionStatus(v string) bool {
	switch v {
	case "pending_approval", "active", "expired", "terminated", "denied":
		return true
	}
	return false
}

// handleMeSessions serves GET /me/sessions?limit=&status=&before= (ADR-0161 § 2): a page of the
// sessions the caller requested. The requester is the verified token's user; the client gives the
// page, nothing else. The Gateway relays a page only if every session in it is the caller's.
func (g *GatewayServer) handleMeSessions(w http.ResponseWriter, r *http.Request, id identity) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if id.UserID == "" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	in := r.URL.Query()
	out := url.Values{"callerId": {id.UserID}}
	for key, values := range in {
		v := values[0]
		ok := len(values) == 1
		switch key {
		case "limit":
			n, err := strconv.Atoi(v)
			ok = ok && err == nil && n >= 1 && n <= 100
			out.Set("limit", strconv.Itoa(n))
		case "status":
			ok = ok && mySessionStatus(v)
			out.Set("status", v)
		case "before":
			ok = ok && v != "" && len(v) <= maxMySessionsCursor
			out.Set("cursor", v)
		default:
			ok = false
		}
		if !ok {
			http.Error(w, "only limit (1 to 100), status and before are accepted, once each", http.StatusBadRequest)
			return
		}
	}
	if g.sessionBrokerURL == "" {
		http.Error(w, "sessions unavailable", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), mySessionsTimeout)
	defer cancel()
	upstream, err := http.NewRequestWithContext(ctx, http.MethodGet, g.sessionBrokerURL+"/sessions/mine?"+out.Encode(), nil)
	if err != nil {
		http.Error(w, "sessions unavailable", http.StatusServiceUnavailable)
		return
	}
	resp, err := g.httpClient.Do(upstream)
	if err != nil {
		http.Error(w, "sessions unavailable", http.StatusServiceUnavailable)
		return
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusBadRequest:
		http.Error(w, "this cursor is not one a page gave", http.StatusBadRequest)
		return
	default:
		http.Error(w, "sessions unavailable", http.StatusServiceUnavailable)
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxMySessionsBytes+1))
	if err != nil || len(data) > maxMySessionsBytes {
		http.Error(w, "sessions unavailable", http.StatusServiceUnavailable)
		return
	}
	var page struct {
		Sessions []struct {
			RequestedBy string `json:"requestedBy"`
			OnBehalfOf  string `json:"onBehalfOf"`
		} `json:"sessions"`
		Next *string `json:"next"`
	}
	if err := json.Unmarshal(data, &page); err != nil || page.Sessions == nil || page.Next == nil {
		http.Error(w, "sessions unavailable", http.StatusServiceUnavailable)
		return
	}
	for _, s := range page.Sessions {
		holder := s.OnBehalfOf // the person an administrator opened it for (ADR-0207)
		if holder == "" {
			holder = s.RequestedBy
		}
		if holder != id.UserID {
			// Never a session that is not the caller's, whatever the Broker answered.
			http.Error(w, "sessions unavailable", http.StatusServiceUnavailable)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.Copy(w, bytes.NewReader(data))
}
