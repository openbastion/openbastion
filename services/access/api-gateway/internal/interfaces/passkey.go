package interfaces

// Whether a passkey signs in (ADR-0176), for the login page: it offers the button only then.

import (
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"
)

// flagCache remembers one answer of a route that says only whether something is on.
type flagCache struct {
	mu      sync.Mutex
	enabled bool
	at      time.Time
}

// handlePasskeyInfo is GET /auth/passkey (public): {"enabled": bool}, rebuilt from the service's
// answer — read strictly, any other answer is a 503 — and kept LDAPInfoTTL, so that the login
// page, asked at every visit, does not reach the Authentication Service at will.
func (g *GatewayServer) handlePasskeyInfo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	c := &g.passkeyInfo
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.at.IsZero() || time.Since(c.at) >= LDAPInfoTTL {
		req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, g.authenticationURL+"/auth/v1/passkey", nil)
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		resp, err := g.httpClient.Do(req)
		if err != nil {
			http.Error(w, "upstream unavailable", http.StatusServiceUnavailable)
			return
		}
		var in struct {
			Enabled *bool `json:"enabled"`
		}
		dec := json.NewDecoder(io.LimitReader(resp.Body, 4<<10))
		dec.DisallowUnknownFields()
		err = dec.Decode(&in)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || err != nil || in.Enabled == nil {
			http.Error(w, "upstream unavailable", http.StatusServiceUnavailable)
			return
		}
		c.enabled, c.at = *in.Enabled, time.Now()
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"enabled": c.enabled})
}
