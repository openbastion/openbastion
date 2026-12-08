package application

import (
	"context"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

// VerifyMFAWithTrustedDevice optionally establishes a fixed-lived trusted browser after TOTP
// succeeds. The existing VerifyMFA contract remains unchanged for callers that do not opt in.
func (s *AuthenticationService) VerifyMFAWithTrustedDevice(ctx context.Context, challenge, code string, trust bool, name string) (string, time.Duration, string, error) {
	var c domain.MFAChallenge
	if trust {
		if s.trustedDevices == nil || s.trustedDeviceDays == 0 {
			return "", 0, "", ErrTrustedDevicesOff
		}
		if _, err := NormalizeDeviceName(name); err != nil {
			return "", 0, "", err
		}
		var err error
		c, err = s.liveChallenge(ctx, challenge, domain.MFAVerify)
		if err != nil {
			return "", 0, "", err
		}
	}
	token, ttl, err := s.VerifyMFA(ctx, challenge, code)
	if err != nil || !trust {
		return token, ttl, "", err
	}
	cookie, err := s.CreateTrustedDevice(ctx, c.UserID, name)
	if err != nil {
		return "", 0, "", err
	}
	return token, ttl, cookie, nil
}

// VerifyWebAuthnWithTrustedDevice optionally establishes a trusted browser after a security-key
// assertion succeeds. Strict roles cannot reach this grant: CreateTrustedDevice checks current roles.
func (s *AuthenticationService) VerifyWebAuthnWithTrustedDevice(ctx context.Context, challenge string, response []byte, trust bool, name string) (string, time.Duration, string, error) {
	var c domain.MFAChallenge
	if trust {
		if s.trustedDevices == nil || s.trustedDeviceDays == 0 {
			return "", 0, "", ErrTrustedDevicesOff
		}
		if _, err := NormalizeDeviceName(name); err != nil {
			return "", 0, "", err
		}
		var err error
		c, err = s.liveChallenge(ctx, challenge, domain.MFAVerify)
		if err != nil {
			return "", 0, "", err
		}
	}
	token, ttl, err := s.VerifyWebAuthn(ctx, challenge, response)
	if err != nil || !trust || s.strict(c.Roles) {
		return token, ttl, "", err
	}
	cookie, err := s.CreateTrustedDevice(ctx, c.UserID, name)
	if err != nil {
		return "", 0, "", err
	}
	return token, ttl, cookie, nil
}
