package interfaces

// A holder's own means of signing in, and their names (ADR-0175): GET /auth/me/devices and
// PATCH /auth/me/devices/{deviceId}. The account is always the verified token's sub; the
// Authentication Service's answer is read strictly, and anything out of its contract is a 503.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxMyDevicesBytes = 64 << 10
	// The Authentication Service keeps at most 5 security keys (MaxWebAuthnKeys), and ADR-0178
	// will add at most 10 trusted devices: 32 guards against an answer out of all proportion.
	maxMyDevices        = 32
	maxDeviceNameRunes  = 64
	maxDeviceRenameBody = 4 << 10
	myDevicesTimeout    = 10 * time.Second
)

type myDevicesUpstream struct {
	UserID  string                    `json:"user_id"`
	Exists  *bool                     `json:"exists"`
	Active  *bool                     `json:"active"`
	Devices *[]myDeviceUpstreamRecord `json:"devices"`
	// ADR-0177: at most recoveryCodeCount left, and when they were generated.
	RecoveryCodes *myRecoveryCodesUpstream `json:"recovery_codes"`
}

type myRecoveryCodesUpstream struct {
	Remaining *int      `json:"remaining"`
	CreatedAt time.Time `json:"created_at"`
}

type myDeviceUpstreamRecord struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`
	Name       *string    `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	ExpiresAt  *time.Time `json:"expires_at"`
	// ADR-0176: the authenticator's BE and BS flags, both always said.
	BackupEligible *bool `json:"backup_eligible"`
	BackedUp       *bool `json:"backed_up"`
}

// MyDevicesJSON is the body of GET /auth/me/devices.
type MyDevicesJSON struct {
	Devices []MyDeviceJSON `json:"devices"`
	// RecoveryCodes: how many are left, when they are on and the account has had codes (ADR-0177).
	RecoveryCodes *MyRecoveryCodesJSON `json:"recoveryCodes,omitempty"`
}

// MyRecoveryCodesJSON never carries a code.
type MyRecoveryCodesJSON struct {
	Remaining int       `json:"remaining"`
	CreatedAt time.Time `json:"createdAt"`
}

// MyDeviceJSON is one means of signing in: no secret, no public key, no credential identifier.
type MyDeviceJSON struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
	ExpiresAt  *time.Time `json:"expiresAt,omitempty"`
	// BackupEligible and BackedUp (ADR-0176): its provider may copy it, or has copied it, to other
	// devices — a synced passkey. Said, never decisive.
	BackupEligible bool `json:"backupEligible"`
	BackedUp       bool `json:"backedUp"`
}

// knownDeviceKinds are the kinds this Gateway relays; another is out of the contract.
var knownDeviceKinds = map[string]bool{"security-key": true, "passkey": true, "trusted-device": true}

// validDeviceID is the Authentication Service's opaque form: "k_" and 22 base64url characters.
func validDeviceID(v string) bool {
	if len(v) != 24 || (!strings.HasPrefix(v, "k_") && !strings.HasPrefix(v, "t_")) {
		return false
	}
	for i := 2; i < len(v); i++ {
		c := v[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func (g *GatewayServer) devicesURL(userID string) string {
	return g.authenticationURL + "/auth/v1/internal/users/" + url.PathEscape(userID) + "/devices"
}

// handleMeDevices serves GET /auth/me/devices. An account disabled or removed since the token was
// issued gets 401, as GET /me/profile does.
func (g *GatewayServer) handleMeDevices(w http.ResponseWriter, r *http.Request, id identity) {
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
		http.Error(w, "devices unavailable", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), myDevicesTimeout)
	defer cancel()
	upstream, err := http.NewRequestWithContext(ctx, http.MethodGet, g.devicesURL(id.UserID), nil)
	if err != nil {
		http.Error(w, "devices unavailable", http.StatusServiceUnavailable)
		return
	}
	resp, err := g.httpClient.Do(upstream)
	if err != nil {
		http.Error(w, "devices unavailable", http.StatusServiceUnavailable)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "no-store" {
		http.Error(w, "devices unavailable", http.StatusServiceUnavailable)
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxMyDevicesBytes+1))
	if err != nil || len(data) > maxMyDevicesBytes {
		http.Error(w, "devices unavailable", http.StatusServiceUnavailable)
		return
	}
	out, status := myDevicesOf(data, id.UserID)
	switch status {
	case http.StatusOK:
	case http.StatusUnauthorized:
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	default:
		http.Error(w, "devices unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// myDevicesOf reads the Authentication Service's answer about userID: 200 and the list, 401 for an
// account unknown or disabled, 503 for anything out of the contract — another user's list included.
func myDevicesOf(data []byte, userID string) (*MyDevicesJSON, int) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var in myDevicesUpstream
	if err := dec.Decode(&in); err != nil || dec.More() || in.UserID != userID || in.Exists == nil || in.Active == nil {
		return nil, http.StatusServiceUnavailable
	}
	if !*in.Exists || !*in.Active {
		return nil, http.StatusUnauthorized
	}
	if in.Devices == nil || len(*in.Devices) > maxMyDevices {
		return nil, http.StatusServiceUnavailable
	}
	out := &MyDevicesJSON{Devices: []MyDeviceJSON{}}
	seen := map[string]bool{}
	for _, d := range *in.Devices {
		if !validDeviceID(d.ID) || seen[d.ID] || !knownDeviceKinds[d.Kind] || d.Name == nil ||
			!utf8.ValidString(*d.Name) || utf8.RuneCountInString(*d.Name) > maxDeviceNameRunes || d.CreatedAt.IsZero() ||
			d.BackupEligible == nil || d.BackedUp == nil || (*d.BackedUp && !*d.BackupEligible) {
			return nil, http.StatusServiceUnavailable
		}
		if d.Kind == "trusted-device" {
			if !strings.HasPrefix(d.ID, "t_") || d.ExpiresAt == nil || !d.ExpiresAt.After(d.CreatedAt) || !d.ExpiresAt.After(time.Now()) || *d.BackupEligible || *d.BackedUp {
				return nil, http.StatusServiceUnavailable
			}
		} else if !strings.HasPrefix(d.ID, "k_") || d.ExpiresAt != nil {
			return nil, http.StatusServiceUnavailable
		}
		seen[d.ID] = true
		out.Devices = append(out.Devices, MyDeviceJSON{ID: d.ID, Kind: d.Kind, Name: *d.Name, CreatedAt: d.CreatedAt.UTC(), LastUsedAt: d.LastUsedAt,
			ExpiresAt: d.ExpiresAt, BackupEligible: *d.BackupEligible, BackedUp: *d.BackedUp})
	}
	if rc := in.RecoveryCodes; rc != nil {
		if rc.Remaining == nil || *rc.Remaining < 0 || *rc.Remaining > recoveryCodeCount || rc.CreatedAt.IsZero() {
			return nil, http.StatusServiceUnavailable
		}
		out.RecoveryCodes = &MyRecoveryCodesJSON{Remaining: *rc.Remaining, CreatedAt: rc.CreatedAt.UTC()}
	}
	return out, http.StatusOK
}

// handleMeDevice serves PATCH /auth/me/devices/{deviceId}: the holder renames one of their means.
// Only {"name": "…"} is read and rebuilt; the Authentication Service normalizes and bounds it.
func (g *GatewayServer) handleMeDevice(w http.ResponseWriter, r *http.Request, id identity) {
	w.Header().Set("Cache-Control", "no-store")
	deviceID, ok := strings.CutPrefix(r.URL.Path, "/auth/me/devices/")
	if !ok || !validDeviceID(deviceID) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if r.Method == http.MethodDelete {
		if !strings.HasPrefix(deviceID, "t_") {
			http.Error(w, "no such device", http.StatusNotFound)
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
			http.Error(w, "devices unavailable", http.StatusServiceUnavailable)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), myDevicesTimeout)
		defer cancel()
		upstream, err := http.NewRequestWithContext(ctx, http.MethodDelete, g.devicesURL(id.UserID)+"/"+deviceID, nil)
		if err != nil {
			http.Error(w, "devices unavailable", http.StatusServiceUnavailable)
			return
		}
		resp, err := g.httpClient.Do(upstream)
		if err != nil {
			http.Error(w, "devices unavailable", http.StatusServiceUnavailable)
			return
		}
		defer resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusNoContent:
			w.WriteHeader(http.StatusNoContent)
		case http.StatusNotFound:
			http.Error(w, "no such device", http.StatusNotFound)
		default:
			http.Error(w, "devices unavailable", http.StatusServiceUnavailable)
		}
		return
	}
	if r.Method != http.MethodPatch {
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
		http.Error(w, "devices unavailable", http.StatusServiceUnavailable)
		return
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, maxDeviceRenameBody))
	dec.DisallowUnknownFields()
	var in struct {
		Name *string `json:"name"`
	}
	if err := dec.Decode(&in); err != nil || dec.More() || in.Name == nil {
		http.Error(w, "the body must be {\"name\": \"…\"}", http.StatusBadRequest)
		return
	}
	body, _ := json.Marshal(map[string]string{"name": *in.Name})
	ctx, cancel := context.WithTimeout(r.Context(), myDevicesTimeout)
	defer cancel()
	upstream, err := http.NewRequestWithContext(ctx, http.MethodPatch, g.devicesURL(id.UserID)+"/"+deviceID, bytes.NewReader(body))
	if err != nil {
		http.Error(w, "devices unavailable", http.StatusServiceUnavailable)
		return
	}
	upstream.Header.Set("Content-Type", "application/json")
	resp, err := g.httpClient.Do(upstream)
	if err != nil {
		http.Error(w, "devices unavailable", http.StatusServiceUnavailable)
		return
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent:
		w.WriteHeader(http.StatusNoContent)
	case http.StatusBadRequest:
		http.Error(w, "the device name is out of bounds", http.StatusBadRequest)
	case http.StatusNotFound:
		http.Error(w, "no such device", http.StatusNotFound)
	default:
		http.Error(w, "devices unavailable", http.StatusServiceUnavailable)
	}
}
