package domain

import (
	"context"
	"time"
)

// TrustedDevice is a browser profile trusted for a fixed, bounded period (ADR-0178).
// TokenHash is never returned by the repository's listing methods.
type TrustedDevice struct {
	ID         []byte
	UserID     string
	TokenHash  []byte
	Name       string
	CreatedAt  time.Time
	ExpiresAt  time.Time
	LastUsedAt time.Time
}

// TrustedDeviceRepository keeps only the digest of the opaque bearer cookie.
type TrustedDeviceRepository interface {
	// CreateTrustedDevice atomically keeps at most max devices for userID, evicting the oldest.
	CreateTrustedDevice(ctx context.Context, d TrustedDevice, max int) error
	// UseTrustedDevice validates account binding and fixed expiry, then updates last use.
	UseTrustedDevice(ctx context.Context, userID string, tokenHash []byte, now time.Time) (TrustedDevice, bool, error)
	// TrustedDeviceOwner finds the live device a token hash names, whatever its account, without
	// using it. ADR-0181 §5: a locked identifier is passed only when this device is the account's.
	TrustedDeviceOwner(ctx context.Context, tokenHash []byte, now time.Time) (TrustedDevice, bool, error)
	ListTrustedDevices(ctx context.Context, userID string, now time.Time) ([]TrustedDevice, error)
	RevokeTrustedDevice(ctx context.Context, userID string, id []byte) (bool, error)
	ResetTrustedDevices(ctx context.Context, userID string) error
	ResetAllTrustedDevices(ctx context.Context) error
}
