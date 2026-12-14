package interfaces

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
)

const maxDirectoryProfileIDs = 50

// handleResolveUserProfiles is the mTLS-only batch endpoint used by the Gateway (ADR-0214).
// Its response is an allowlist projection: IDs and non-empty display names only.
type resolveUserProfilesRequest struct {
	IDs []string `json:"ids"`
}

type resolveUserProfilesResponse struct {
	Users []resolveUserProfile `json:"users"`
}

type resolveUserProfile struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
}

func (s *HTTPServer) handleResolveUserProfiles(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req resolveUserProfilesRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "invalid directory profile request", http.StatusBadRequest)
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF || len(req.IDs) < 1 || len(req.IDs) > maxDirectoryProfileIDs {
		http.Error(w, "invalid directory profile request", http.StatusBadRequest)
		return
	}
	seen := make(map[string]struct{}, len(req.IDs))
	for _, id := range req.IDs {
		if !validDirectoryUserID(id) {
			http.Error(w, "invalid directory profile request", http.StatusBadRequest)
			return
		}
		if _, exists := seen[id]; exists {
			http.Error(w, "invalid directory profile request", http.StatusBadRequest)
			return
		}
		seen[id] = struct{}{}
	}
	profiles, err := s.svc.ResolveDirectoryProfiles(r.Context(), req.IDs)
	if err != nil {
		log.Printf("authentication: directory profile resolution unavailable: %v", err)
		http.Error(w, "directory profiles unavailable", http.StatusServiceUnavailable)
		return
	}
	out := resolveUserProfilesResponse{Users: make([]resolveUserProfile, 0, len(profiles))}
	for _, profile := range profiles {
		out.Users = append(out.Users, resolveUserProfile{ID: profile.ID, DisplayName: profile.DisplayName})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func validDirectoryUserID(value string) bool {
	if len(value) == 0 || len(value) > 256 {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}
