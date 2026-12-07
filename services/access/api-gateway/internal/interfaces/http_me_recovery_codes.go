package interfaces

// The holder's recovery codes (ADR-0177): POST /auth/me/recovery-codes/start opens a proof of the
// second factor for the verified token's account, POST /auth/me/recovery-codes ends it and gives
// out ten codes, once. Bodies are rebuilt; the Authentication Service's answers are read strictly,
// and anything out of their contract is a 503. A proof is a factor tried: the generation takes
// from the login budget of the address too.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
)

const (
	recoveryCodeCount = 10
	maxRecoveryBody   = 32 << 10
)

// MyRecoveryProofJSON is the body of POST /auth/me/recovery-codes/start.
type MyRecoveryProofJSON struct {
	Challenge string          `json:"challenge"`
	ExpiresIn int             `json:"expiresIn"`
	Factors   []string        `json:"factors"`
	WebAuthn  json.RawMessage `json:"webauthn,omitempty"`
}

type recoveryProofUpstream struct {
	Challenge string          `json:"challenge"`
	ExpiresIn int             `json:"expires_in"`
	Factors   []string        `json:"factors"`
	WebAuthn  json.RawMessage `json:"webauthn"`
}

type recoveryCodesUpstream struct {
	Codes []string `json:"codes"`
}

func (g *GatewayServer) recoveryURL(userID, suffix string) string {
	return g.authenticationURL + "/auth/v1/internal/users/" + url.PathEscape(userID) + "/recovery-codes" + suffix
}

// recoveryCall posts body to the Authentication Service and returns its answer when it is a 200
// marked no-store; it has answered otherwise.
func (g *GatewayServer) recoveryCall(w http.ResponseWriter, r *http.Request, target string, body []byte) ([]byte, bool) {
	ctx, cancel := context.WithTimeout(r.Context(), myDevicesTimeout)
	defer cancel()
	upstream, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		http.Error(w, "recovery codes unavailable", http.StatusServiceUnavailable)
		return nil, false
	}
	upstream.Header.Set("Content-Type", "application/json")
	resp, err := g.httpClient.Do(upstream)
	if err != nil {
		http.Error(w, "recovery codes unavailable", http.StatusServiceUnavailable)
		return nil, false
	}
	defer resp.Body.Close()
	// The caller's token was verified here: a 401 of the Authentication Service is a proof refused
	// (or an account gone), never an expired token. Said as 403, so that the page does not take it
	// for a sign-in to redo.
	if resp.StatusCode == http.StatusUnauthorized {
		http.Error(w, "the second factor was refused", http.StatusForbidden)
		return nil, false
	}
	if rejectUpstreamError(w, resp) {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxRecoveryBody+1))
	if err != nil || resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "no-store" || len(data) > maxRecoveryBody {
		http.Error(w, "recovery codes unavailable", http.StatusServiceUnavailable)
		return nil, false
	}
	return data, true
}

// meRecoveryPreamble checks what both routes share; false has answered.
func (g *GatewayServer) meRecoveryPreamble(w http.ResponseWriter, r *http.Request, id identity) bool {
	w.Header().Set("Cache-Control", "no-store")
	switch {
	case r.Method != http.MethodPost:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	case r.URL.RawQuery != "":
		http.Error(w, "no parameter is accepted", http.StatusBadRequest)
	case id.UserID == "":
		http.Error(w, "forbidden", http.StatusForbidden)
	case g.authenticationURL == "":
		http.Error(w, "recovery codes unavailable", http.StatusServiceUnavailable)
	default:
		return true
	}
	return false
}

func (g *GatewayServer) handleMeRecoveryStart(w http.ResponseWriter, r *http.Request, id identity) {
	if !g.meRecoveryPreamble(w, r, id) {
		return
	}
	data, ok := g.recoveryCall(w, r, g.recoveryURL(id.UserID, "/start"), nil)
	if !ok {
		return
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var in recoveryProofUpstream
	if err := dec.Decode(&in); err != nil || dec.More() || !proofIsWellFormed(in) {
		http.Error(w, "recovery codes unavailable", http.StatusServiceUnavailable)
		return
	}
	out := MyRecoveryProofJSON{Challenge: in.Challenge, ExpiresIn: in.ExpiresIn, Factors: in.Factors}
	if len(in.WebAuthn) > 0 && string(in.WebAuthn) != "null" {
		out.WebAuthn = in.WebAuthn
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// proofIsWellFormed: a challenge, a life of at most 10 minutes, one to two distinct factors of a
// proof — never a recovery code — and WebAuthn options only as an object.
func proofIsWellFormed(p recoveryProofUpstream) bool {
	if p.Challenge == "" || len(p.Challenge) > 128 || p.ExpiresIn <= 0 || p.ExpiresIn > 600 || len(p.Factors) == 0 || len(p.Factors) > 2 {
		return false
	}
	seen := map[string]bool{}
	for _, f := range p.Factors {
		if (f != "totp" && f != "webauthn") || seen[f] {
			return false
		}
		seen[f] = true
	}
	if len(p.WebAuthn) > 0 && string(p.WebAuthn) != "null" && (p.WebAuthn[0] != '{' || !json.Valid(p.WebAuthn)) {
		return false
	}
	return true
}

func (g *GatewayServer) handleMeRecoveryCodes(w http.ResponseWriter, r *http.Request, id identity) {
	if !g.meRecoveryPreamble(w, r, id) {
		return
	}
	if d := g.loginLimiter.Take(g.clientKey(r)); !d.Allowed {
		w.Header().Set("Retry-After", strconv.Itoa(d.RetryAfterSeconds()))
		http.Error(w, "too many attempts", http.StatusTooManyRequests)
		return
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, maxRecoveryBody))
	dec.DisallowUnknownFields()
	var in struct {
		Challenge  string          `json:"challenge"`
		Code       string          `json:"code"`
		Credential json.RawMessage `json:"credential"`
	}
	if err := dec.Decode(&in); err != nil || dec.More() || in.Challenge == "" || len(in.Challenge) > 128 || len(in.Code) > 16 {
		http.Error(w, "the body must be {\"challenge\", \"code\" or \"credential\"}", http.StatusBadRequest)
		return
	}
	out := map[string]any{"challenge": in.Challenge}
	switch {
	case len(in.Credential) > 0 && string(in.Credential) != "null":
		if in.Credential[0] != '{' || !json.Valid(in.Credential) {
			http.Error(w, "the credential must be an object", http.StatusBadRequest)
			return
		}
		out["credential"] = in.Credential
	case in.Code != "":
		out["code"] = in.Code
	default:
		http.Error(w, "a code or a credential is required", http.StatusBadRequest)
		return
	}
	body, _ := json.Marshal(out)
	data, ok := g.recoveryCall(w, r, g.recoveryURL(id.UserID, ""), body)
	if !ok {
		return
	}
	rd := json.NewDecoder(bytes.NewReader(data))
	rd.DisallowUnknownFields()
	var got recoveryCodesUpstream
	if err := rd.Decode(&got); err != nil || rd.More() || !codesAreWellFormed(got.Codes) {
		http.Error(w, "recovery codes unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string][]string{"codes": got.Codes})
}

// codesAreWellFormed: exactly ten distinct codes, each four groups of four of Crockford's base32.
func codesAreWellFormed(codes []string) bool {
	if len(codes) != recoveryCodeCount {
		return false
	}
	seen := map[string]bool{}
	for _, c := range codes {
		if len(c) != 19 || seen[c] {
			return false
		}
		seen[c] = true
		for i := 0; i < len(c); i++ {
			if i%5 == 4 {
				if c[i] != '-' {
					return false
				}
				continue
			}
			ch := c[i]
			if !((ch >= '0' && ch <= '9') || (ch >= 'A' && ch <= 'Z' && ch != 'I' && ch != 'L' && ch != 'O' && ch != 'U')) {
				return false
			}
		}
	}
	return true
}
