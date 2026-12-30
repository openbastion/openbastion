package interfaces

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"time"
)

const (
	// maxMyProfileBytes bounds what the Gateway reads from the Authentication Service: a profile
	// is a few names, the roles and at most a handful of key dates.
	maxMyProfileBytes = 64 << 10
	// The bounds below guard against an answer out of all proportion, not against an account:
	// the Authentication Service keeps at most 5 security keys (MaxWebAuthnKeys).
	maxMyProfileStringBytes = 1024
	maxMyProfileRoles       = 256
	maxMyProfileKeys        = 16
	myProfileTimeout        = 10 * time.Second
)

// myProfileUpstream is the Authentication Service's answer (ADR-0163 §4), read strictly.
type myProfileUpstream struct {
	UserID         string                `json:"user_id"`
	Exists         *bool                 `json:"exists"`
	Active         *bool                 `json:"active"`
	Username       string                `json:"username"`
	DisplayName    string                `json:"display_name"`
	IdentitySource string                `json:"identity_source"`
	Roles          []string              `json:"roles"`
	MFA            *myProfileUpstreamMFA `json:"mfa"`
}

type myProfileUpstreamMFA struct {
	TOTP         *bool                  `json:"totp"`
	SecurityKeys []myProfileUpstreamKey `json:"security_keys"`
}

type myProfileUpstreamKey struct {
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

// MyProfileJSON is the body of GET /me/profile (ADR-0163 §4).
type MyProfileJSON struct {
	ID             string           `json:"id"`
	Username       string           `json:"username"`
	DisplayName    string           `json:"displayName"`
	IdentitySource string           `json:"identitySource"`
	Roles          []string         `json:"roles"`
	MFA            MyProfileMFAJSON `json:"mfa"`
}

// MyProfileMFAJSON is the state of the caller's second factor: no secret, no key identifier.
type MyProfileMFAJSON struct {
	TOTP         bool               `json:"totp"`
	SecurityKeys []MyProfileKeyJSON `json:"securityKeys"`
}

// MyProfileKeyJSON is one security key: when it was enrolled, and when it last signed a login.
type MyProfileKeyJSON struct {
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
}

// handleMeProfile serves GET /me/profile (ADR-0163 §4): the verified token's user, as the
// Authentication Service knows them now. An account disabled or removed since the token was
// issued gets 401, as a token that no longer holds.
func (g *GatewayServer) handleMeProfile(w http.ResponseWriter, r *http.Request, id identity) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "no parameter is accepted", http.StatusBadRequest)
		return
	}
	if id.UserID == "" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if g.authenticationURL == "" {
		http.Error(w, "profile unavailable", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), myProfileTimeout)
	defer cancel()
	upstream, err := http.NewRequestWithContext(ctx, http.MethodGet, g.authenticationURL+"/auth/v1/internal/users/"+url.PathEscape(id.UserID)+"/profile", nil)
	if err != nil {
		http.Error(w, "profile unavailable", http.StatusServiceUnavailable)
		return
	}
	resp, err := g.httpClient.Do(upstream)
	if err != nil {
		http.Error(w, "profile unavailable", http.StatusServiceUnavailable)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "no-store" {
		http.Error(w, "profile unavailable", http.StatusServiceUnavailable)
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxMyProfileBytes+1))
	if err != nil || len(data) > maxMyProfileBytes {
		http.Error(w, "profile unavailable", http.StatusServiceUnavailable)
		return
	}
	out, status := myProfileOf(data, id.UserID)
	switch status {
	case http.StatusOK:
	case http.StatusUnauthorized:
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	default:
		http.Error(w, "profile unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// myProfileOf reads the Authentication Service's answer about userID: 200 and the profile, 401
// for an account unknown or disabled, 503 for anything out of the contract — another user's
// profile included.
func myProfileOf(data []byte, userID string) (*MyProfileJSON, int) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var in myProfileUpstream
	if err := dec.Decode(&in); err != nil || dec.More() || in.UserID != userID || in.Exists == nil || in.Active == nil {
		return nil, http.StatusServiceUnavailable
	}
	if !*in.Exists || !*in.Active {
		return nil, http.StatusUnauthorized
	}
	bounded := func(v string, empty bool) bool { return (empty || v != "") && len(v) <= maxMyProfileStringBytes }
	if !bounded(in.Username, false) || !bounded(in.DisplayName, true) || in.Roles == nil || len(in.Roles) > maxMyProfileRoles ||
		in.MFA == nil || in.MFA.TOTP == nil || in.MFA.SecurityKeys == nil || len(in.MFA.SecurityKeys) > maxMyProfileKeys {
		return nil, http.StatusServiceUnavailable
	}
	switch in.IdentitySource {
	case "local", "oidc", "saml", "ldap":
	default:
		return nil, http.StatusServiceUnavailable
	}
	out := &MyProfileJSON{ID: in.UserID, Username: in.Username, DisplayName: in.DisplayName, IdentitySource: in.IdentitySource,
		Roles: make([]string, 0, len(in.Roles)), MFA: MyProfileMFAJSON{TOTP: *in.MFA.TOTP, SecurityKeys: make([]MyProfileKeyJSON, 0, len(in.MFA.SecurityKeys))}}
	for _, role := range in.Roles {
		if !bounded(role, false) {
			return nil, http.StatusServiceUnavailable
		}
		out.Roles = append(out.Roles, role)
	}
	for _, k := range in.MFA.SecurityKeys {
		if k.CreatedAt.IsZero() || (k.LastUsedAt != nil && k.LastUsedAt.IsZero()) {
			return nil, http.StatusServiceUnavailable
		}
		key := MyProfileKeyJSON{CreatedAt: k.CreatedAt.UTC()}
		if k.LastUsedAt != nil {
			last := k.LastUsedAt.UTC()
			key.LastUsedAt = &last
		}
		out.MFA.SecurityKeys = append(out.MFA.SecurityKeys, key)
	}
	return out, http.StatusOK
}
