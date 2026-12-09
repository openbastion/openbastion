package application

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

const (
	TrustedDeviceCookieName = "ob_trusted_device"
	MaxTrustedDevices       = 10
)

var (
	ErrTrustedDevicesOff = errors.New("trusted devices are not enabled")
	ErrTrustedDevice     = errors.New("trusted device is not available")
)

// WithTrustedDevices enables fixed-lifetime browser trust. Zero disables it; values above 30
// are rejected by configuration before the service starts.
func (s *AuthenticationService) WithTrustedDevices(repo domain.TrustedDeviceRepository, days int) error {
	if days < 0 || days > 30 || (days > 0 && repo == nil) {
		return errors.New("MFA_TRUST_DEVICE_DAYS must be between 0 and 30 and requires a repository")
	}
	s.trustedDevices, s.trustedDeviceDays = repo, days
	return nil
}

// CreateTrustedDevice grants a browser-profile cookie after a successful accepted factor.
// The cookie is returned only to the internal HTTP handler, never in a JSON response.
func (s *AuthenticationService) CreateTrustedDevice(ctx context.Context, userID, rawName string) (string, error) {
	if s.trustedDevices == nil || s.trustedDeviceDays == 0 {
		return "", ErrTrustedDevicesOff
	}
	u, err := s.activeUser(ctx, userID)
	if err != nil {
		return "", err
	}
	if u == nil || s.strict(u.Roles) {
		return "", ErrTrustedDevice
	}
	name, err := NormalizeDeviceName(rawName)
	if err != nil {
		return "", err
	}
	if name == "" {
		name = "Trusted browser"
	}
	raw := make([]byte, 32)
	id := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	if _, err := rand.Read(id); err != nil {
		return "", err
	}
	now := s.clock()
	expires := now.Add(time.Duration(s.trustedDeviceDays) * 24 * time.Hour)
	hash := sha256.Sum256(raw)
	device := domain.TrustedDevice{ID: id, UserID: userID, TokenHash: hash[:], Name: name, CreatedAt: now, ExpiresAt: expires}
	if err := s.trustedDevices.CreateTrustedDevice(ctx, device, MaxTrustedDevices); err != nil {
		return "", err
	}
	// Audit before the bearer is made valid to the browser or returned. If audit is unavailable,
	// best-effort revoke the just-created row; without the raw cookie it cannot be used either way.
	if err := s.recordWith(ctx, userID, "auth.device_trusted", "device", trustedDeviceID(id),
		map[string]string{"name": name, "expires_at": expires.Format(time.RFC3339)}); err != nil {
		_, _ = s.trustedDevices.RevokeTrustedDevice(ctx, userID, id)
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// UseTrustedDevice validates the cookie only after password authentication. Strict roles erase
// all prior browser trust at their next login and can never use this factor.
func (s *AuthenticationService) UseTrustedDevice(ctx context.Context, userID, cookie string) (domain.TrustedDevice, bool, error) {
	if s.trustedDevices == nil || s.trustedDeviceDays == 0 {
		return domain.TrustedDevice{}, false, nil
	}
	u, err := s.activeUser(ctx, userID)
	if err != nil {
		return domain.TrustedDevice{}, false, err
	}
	if u == nil {
		return domain.TrustedDevice{}, false, nil
	}
	if s.strict(u.Roles) {
		devices, err := s.trustedDevices.ListTrustedDevices(ctx, userID, s.clock())
		if err != nil {
			return domain.TrustedDevice{}, false, err
		}
		if len(devices) > 0 {
			if err := s.recordWith(ctx, userID, "auth.trusted_devices_cleared", "account", u.Username, nil); err != nil {
				return domain.TrustedDevice{}, false, err
			}
		}
		return domain.TrustedDevice{}, false, s.trustedDevices.ResetTrustedDevices(ctx, userID)
	}
	if cookie == "" || len(cookie) > 64 {
		return domain.TrustedDevice{}, false, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(cookie)
	if err != nil || len(raw) != 32 {
		return domain.TrustedDevice{}, false, nil
	}
	hash := sha256.Sum256(raw)
	return s.trustedDevices.UseTrustedDevice(ctx, userID, hash[:], s.clock())
}

func trustedDeviceID(id []byte) string {
	return "t_" + base64.RawURLEncoding.EncodeToString(id)
}

func parseTrustedDeviceID(value string) ([]byte, bool) {
	if len(value) != 24 || value[:2] != "t_" {
		return nil, false
	}
	id, err := base64.RawURLEncoding.DecodeString(value[2:])
	return id, err == nil && len(id) == 16
}

// RevokeTrustedDevice revokes only an identifier owned by userID; foreign and unknown ids are
// indistinguishable. Audit is written before the row is removed.
func (s *AuthenticationService) RevokeTrustedDevice(ctx context.Context, userID, value string) error {
	if s.trustedDevices == nil || s.trustedDeviceDays == 0 {
		return ErrTrustedDevicesOff
	}
	id, ok := parseTrustedDeviceID(value)
	if !ok {
		return ErrUnknownDevice
	}
	u, err := s.activeUser(ctx, userID)
	if err != nil {
		return err
	}
	if u == nil {
		return ErrUnknownDevice
	}
	devices, err := s.trustedDevices.ListTrustedDevices(ctx, userID, s.clock())
	if err != nil {
		return err
	}
	found := false
	for _, d := range devices {
		if trustedDeviceID(d.ID) == value {
			found = true
			break
		}
	}
	if !found {
		return ErrUnknownDevice
	}
	if err := s.recordWith(ctx, userID, "auth.device_revoked", "device", value, nil); err != nil {
		return err
	}
	removed, err := s.trustedDevices.RevokeTrustedDevice(ctx, userID, id)
	if err != nil {
		return err
	}
	if !removed {
		return ErrUnknownDevice
	}
	return nil
}

func trustedDeviceAsDevice(d domain.TrustedDevice) Device {
	return Device{ID: trustedDeviceID(d.ID), Kind: "trusted-device", Name: d.Name,
		CreatedAt: d.CreatedAt.UTC(), ExpiresAt: d.ExpiresAt.UTC(), LastUsedAt: d.LastUsedAt.UTC()}
}
