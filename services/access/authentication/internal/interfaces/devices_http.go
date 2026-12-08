package interfaces

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
)

// The holder's own means of signing in (ADR-0175): routes for the Gateway alone (callers.go), the
// account always the verified token's sub that the Gateway puts in the path.

// userDevicesResponse is GET /auth/v1/internal/users/{user_id}/devices. An unknown or disabled
// account carries exists and active only.
type userDevicesResponse struct {
	UserID  string              `json:"user_id"`
	Exists  bool                `json:"exists"`
	Active  bool                `json:"active"`
	Devices *[]userDeviceRecord `json:"devices,omitempty"` // present, even empty, for an active account
	// RecoveryCodes, when they are on and the account has had codes (ADR-0177): never a code.
	RecoveryCodes *userRecoveryCodes `json:"recovery_codes,omitempty"`
}

type userRecoveryCodes struct {
	Remaining int       `json:"remaining"`
	CreatedAt time.Time `json:"created_at"`
}

type userDeviceRecord struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	// ADR-0176: the authenticator's BE and BS flags — a key its provider may copy, or has copied.
	BackupEligible bool `json:"backup_eligible"`
	BackedUp       bool `json:"backed_up"`
}

// validDeviceID is the form of application's opaque identifiers: "k_" and 22 base64url characters.
func validDeviceID(v string) bool {
	if len(v) != 24 || v[:2] != "k_" {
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

func (s *HTTPServer) handleGetUserDevices(w http.ResponseWriter, r *http.Request) {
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
	d, err := s.svc.MyDevices(r.Context(), userID)
	if err != nil {
		log.Printf("authentication: devices unavailable: %v", err)
		http.Error(w, "devices unavailable", http.StatusServiceUnavailable)
		return
	}
	out := userDevicesResponse{UserID: d.UserID, Exists: d.Exists, Active: d.Active}
	if d.Exists && d.Active {
		list := []userDeviceRecord{}
		for _, dev := range d.Devices {
			rec := userDeviceRecord{ID: dev.ID, Kind: dev.Kind, Name: dev.Name, CreatedAt: dev.CreatedAt,
				BackupEligible: dev.BackupEligible, BackedUp: dev.BackedUp}
			if !dev.LastUsedAt.IsZero() {
				last := dev.LastUsedAt
				rec.LastUsedAt = &last
			}
			if !dev.ExpiresAt.IsZero() {
				expires := dev.ExpiresAt
				rec.ExpiresAt = &expires
			}
			list = append(list, rec)
		}
		out.Devices = &list
		if d.RecoveryCodes != nil {
			out.RecoveryCodes = &userRecoveryCodes{Remaining: d.RecoveryCodes.Remaining, CreatedAt: d.RecoveryCodes.CreatedAt}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

type renameDeviceRequest struct {
	Name *string `json:"name"`
}

func (s *HTTPServer) handleRenameUserDevice(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	userID, deviceID := r.PathValue("user_id"), r.PathValue("device_id")
	if !validInternalUserID(userID) || !validDeviceID(deviceID) {
		http.Error(w, "invalid identifier", http.StatusBadRequest)
		return
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "no query is accepted", http.StatusBadRequest)
		return
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 4<<10))
	dec.DisallowUnknownFields()
	var req renameDeviceRequest
	if err := dec.Decode(&req); err != nil || dec.More() || req.Name == nil {
		http.Error(w, "the body must be {\"name\": \"…\"}", http.StatusBadRequest)
		return
	}
	switch err := s.svc.RenameDevice(r.Context(), userID, deviceID, *req.Name); {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, application.ErrDeviceName):
		http.Error(w, "the device name is out of bounds", http.StatusBadRequest)
	case errors.Is(err, application.ErrUnknownDevice):
		http.Error(w, "no such device", http.StatusNotFound)
	default:
		log.Printf("authentication: device rename failed: %v", err)
		http.Error(w, "the device cannot be renamed now", http.StatusServiceUnavailable)
	}
}
