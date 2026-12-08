package interfaces

import (
	"errors"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
)

const (
	trustedDeviceHeader       = "X-OpenBastion-Trusted-Device"
	trustedDeviceMaxAgeHeader = "X-OpenBastion-Trusted-Device-Max-Age"
)

// The token is passed to the Gateway only over the authenticated internal hop; it is never JSON.
func writeTokenWithTrustedCookie(w http.ResponseWriter, token string, ttl time.Duration, cookie string, maxAge int) {
	if cookie != "" && maxAge > 0 {
		w.Header().Set(trustedDeviceHeader, cookie)
		w.Header().Set(trustedDeviceMaxAgeHeader, strconv.Itoa(maxAge))
	}
	writeToken(w, token, ttl)
}

// DELETE /auth/v1/internal/users/{user_id}/devices/{device_id}; only the Gateway may call it,
// and the account id in the path is the verified token's subject.
func (s *HTTPServer) handleRevokeTrustedDevice(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	userID, deviceID := r.PathValue("user_id"), r.PathValue("device_id")
	if !validInternalUserID(userID) || len(deviceID) != 24 || deviceID[:2] != "t_" {
		http.Error(w, "no such device", http.StatusNotFound)
		return
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "no query is accepted", http.StatusBadRequest)
		return
	}
	if err := s.svc.RevokeTrustedDevice(r.Context(), userID, deviceID); err != nil {
		switch {
		case errors.Is(err, application.ErrUnknownDevice):
			http.Error(w, "no such device", http.StatusNotFound)
		case errors.Is(err, application.ErrTrustedDevicesOff):
			http.Error(w, "trusted devices are not enabled", http.StatusNotFound)
		default:
			log.Printf("authentication: trusted device revocation failed: %v", err)
			http.Error(w, "the device cannot be revoked now", http.StatusServiceUnavailable)
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
