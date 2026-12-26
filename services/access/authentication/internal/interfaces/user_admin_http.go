package interfaces

// The administrator's gestures on an account (ADR-0229): create, disable, enable, set roles. For
// openbastion-cli alone (callers.go).

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
)

type userChangeRequest struct {
	Username string `json:"username"`
	Reason   string `json:"reason"`
}

type enableUserResponse struct {
	Enabled bool `json:"enabled"` // false: it was not disabled
}

type setRolesRequest struct {
	Username string    `json:"username"`
	Roles    *[]string `json:"roles"` // required: a list forgotten is not an empty one
	Reason   string    `json:"reason"`
}

type setRolesResponse struct {
	Added   []string `json:"added"`
	Removed []string `json:"removed"`
}

// handleDisableUser is POST /auth/v1/users/disable.
func (s *HTTPServer) handleDisableUser(w http.ResponseWriter, r *http.Request) {
	var req userChangeRequest
	if !decodePost(w, r, &req) {
		return
	}
	if err := s.svc.DisableUser(r.Context(), caller(r), req.Username, req.Reason); err != nil {
		userAdminError(w, "disable", err)
		return
	}
	log.Printf("authentication: an account was disabled by an administrator")
	w.WriteHeader(http.StatusNoContent)
}

// handleEnableUser is POST /auth/v1/users/enable.
func (s *HTTPServer) handleEnableUser(w http.ResponseWriter, r *http.Request) {
	var req userChangeRequest
	if !decodePost(w, r, &req) {
		return
	}
	enabled, err := s.svc.EnableUser(r.Context(), caller(r), req.Username, req.Reason)
	if err != nil {
		userAdminError(w, "enable", err)
		return
	}
	writeUserAdmin(w, enableUserResponse{Enabled: enabled})
}

// handleSetRoles is POST /auth/v1/users/roles.
func (s *HTTPServer) handleSetRoles(w http.ResponseWriter, r *http.Request) {
	var req setRolesRequest
	if !decodePost(w, r, &req) {
		return
	}
	if req.Roles == nil {
		http.Error(w, "roles is required; an empty list takes every role away", http.StatusBadRequest)
		return
	}
	added, removed, err := s.svc.SetRoles(r.Context(), caller(r), req.Username, *req.Roles, req.Reason)
	if err != nil {
		userAdminError(w, "set the roles of", err)
		return
	}
	writeUserAdmin(w, setRolesResponse{Added: append([]string{}, added...), Removed: append([]string{}, removed...)})
}

func writeUserAdmin(w http.ResponseWriter, out any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(out)
}

func userAdminError(w http.ResponseWriter, what string, err error) {
	switch {
	case errors.Is(err, application.ErrInvalidUser), errors.Is(err, application.ErrInvalidUserChange):
		http.Error(w, err.Error(), http.StatusBadRequest) // names the rule, never the value
	case errors.Is(err, application.ErrUnknownAccount):
		http.Error(w, "no such account", http.StatusNotFound)
	case errors.Is(err, application.ErrRolesFromProvider), errors.Is(err, application.ErrUserChanged),
		errors.Is(err, application.ErrNotLocal), errors.Is(err, application.ErrCodeForDisabled):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, application.ErrAuditUnavailable):
		log.Printf("authentication: could not %s an account: %v", what, err)
		http.Error(w, "the change cannot be recorded now: nothing was done", http.StatusServiceUnavailable)
	default:
		log.Printf("authentication: could not %s an account: %v", what, err)
		http.Error(w, "the account cannot be changed now", http.StatusServiceUnavailable)
	}
}
