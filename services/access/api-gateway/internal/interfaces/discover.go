package interfaces

// POST /auth/discover (ADR-0180): where an identifier should log in. Public, in the budget of
// requests per address — it proves nothing and must not use up the login attempts. The body is
// rebuilt, the answer read strictly; nothing is logged, not even the identifier of a refusal (it
// may be a password typed in the wrong field).

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
)

// maxLoginIdentifier bounds the identifier of a discovery and the loginHint of an OIDC start, in
// bytes (ADR-0180 §2, §4).
const maxLoginIdentifier = 256

type discoverAnswer struct {
	Method   string  `json:"method"`
	Provider *string `json:"provider,omitempty"`
}

// validLoginHint: at most 256 bytes, no control character.
func validLoginHint(h string) bool {
	if len(h) > maxLoginIdentifier {
		return false
	}
	for _, r := range h {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func (g *GatewayServer) handleDiscover(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if d := g.requestLimiter.Take(g.clientKey(r)); !d.Allowed {
		w.Header().Set("Retry-After", strconv.Itoa(d.RetryAfterSeconds()))
		http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
		return
	}
	var in struct {
		Identifier  *string `json:"identifier"`
		Application string  `json:"application,omitempty"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&in); err != nil || in.Identifier == nil {
		http.Error(w, "the body is not a discovery", http.StatusBadRequest)
		return
	}
	if len(*in.Identifier) > maxLoginIdentifier {
		http.Error(w, "the identifier is longer than 256 bytes", http.StatusBadRequest)
		return
	}
	if !oidcApplication(in.Application) {
		http.Error(w, "unknown application", http.StatusBadRequest)
		return
	}
	body, _ := json.Marshal(struct {
		Identifier  string `json:"identifier"`
		Application string `json:"application,omitempty"`
	}{*in.Identifier, in.Application})
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, g.authenticationURL+"/auth/v1/discover", bytes.NewReader(body))
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.httpClient.Do(req)
	if err != nil {
		http.Error(w, "upstream unavailable", http.StatusServiceUnavailable)
		return
	}
	defer resp.Body.Close()
	if rejectUpstreamError(w, resp) {
		return
	}
	// Strict: a method of the two, a provider with "oidc" only and of a provider ID's shape.
	var out discoverAnswer
	dec := json.NewDecoder(io.LimitReader(resp.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil || !answerIsWellFormed(out) {
		http.Error(w, "upstream unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(out)
}

func answerIsWellFormed(a discoverAnswer) bool {
	switch a.Method {
	case "password":
		return a.Provider == nil
	case "oidc":
		if a.Provider == nil || len(*a.Provider) > 32 {
			return false
		}
		for _, c := range *a.Provider {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
		return true
	}
	return false
}
