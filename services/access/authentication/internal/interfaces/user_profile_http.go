package interfaces

import (
	"encoding/json"
	"log"
	"net/http"
	"time"
)

// userProfileResponse is GET /auth/v1/internal/users/{user_id}/profile (ADR-0163 §4). An unknown
// or disabled account carries exists and active only.
type userProfileResponse struct {
	UserID         string               `json:"user_id"`
	Exists         bool                 `json:"exists"`
	Active         bool                 `json:"active"`
	Username       string               `json:"username,omitempty"`
	DisplayName    string               `json:"display_name,omitempty"`
	IdentitySource string               `json:"identity_source,omitempty"`
	Roles          *[]string            `json:"roles,omitempty"` // present, even empty, for an active account
	MFA            *userProfileMFAState `json:"mfa,omitempty"`
}

// userProfileMFAState is the state of the second factor: never a secret, a key's identifier, nor
// its public key.
type userProfileMFAState struct {
	TOTP         bool                  `json:"totp"`
	SecurityKeys []userProfileKeyState `json:"security_keys"`
}

type userProfileKeyState struct {
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
}

func (s *HTTPServer) handleGetUserProfile(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	userID := r.PathValue("user_id")
	if !validInternalUserID(userID) {
		http.Error(w, "invalid user identifier", http.StatusBadRequest)
		return
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "no query is accepted", http.StatusBadRequest)
		return
	}
	p, err := s.svc.GetUserProfile(r.Context(), userID)
	if err != nil {
		log.Printf("authentication: user profile unavailable: %v", err)
		http.Error(w, "user profile unavailable", http.StatusServiceUnavailable)
		return
	}
	out := userProfileResponse{UserID: p.UserID, Exists: p.Exists, Active: p.Active}
	if p.Exists && p.Active {
		out.Username, out.DisplayName, out.IdentitySource = p.Username, p.DisplayName, p.IdentitySource
		roles := append([]string{}, p.Roles...)
		out.Roles = &roles
		mfa := &userProfileMFAState{TOTP: p.TOTP, SecurityKeys: []userProfileKeyState{}}
		for _, k := range p.SecurityKeys {
			state := userProfileKeyState{CreatedAt: k.CreatedAt}
			if !k.LastUsedAt.IsZero() {
				last := k.LastUsedAt
				state.LastUsedAt = &last
			}
			mfa.SecurityKeys = append(mfa.SecurityKeys, state)
		}
		out.MFA = mfa
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}
