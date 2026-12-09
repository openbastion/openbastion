package application

// A holder's own means of signing in, and the names they give them (ADR-0175). A name is what its
// holder calls a key; it decides nothing, enters no WebAuthn ceremony, and is shown as text.

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

// MaxDeviceNameRunes bounds a name, after normalization (ADR-0175 §2).
const MaxDeviceNameRunes = 64

// ActionDeviceRenamed is written before a holder's rename is applied (ADR-0175 §6).
const ActionDeviceRenamed = "auth.device_renamed"

// DeviceKindSecurityKey is a WebAuthn key enrolled as a second factor (ADR-0065);
// DeviceKindPasskey, one that signs in alone too (ADR-0176).
const (
	DeviceKindSecurityKey = domain.KeySecurityKey
	DeviceKindPasskey     = domain.KeyPasskey
)

var (
	// ErrDeviceName: a name out of ADR-0175's bounds — empty where one is needed, longer than
	// MaxDeviceNameRunes, invalid UTF-8, or holding a control or line-separating character.
	ErrDeviceName = errors.New("device name out of bounds")
	// ErrUnknownDevice: the account has no means of this identifier — another account's included.
	ErrUnknownDevice = errors.New("no such device")
)

// NormalizeDeviceName is the name as kept: NFC, spaces at both ends removed, 1 to 64 characters,
// no control (Cc), format (Cf, which holds the bidirectional overrides) nor line or paragraph
// separator (Zl, Zp). An empty raw name is "" and no error: a name is optional at enrollment.
func NormalizeDeviceName(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	if !utf8.ValidString(raw) {
		return "", ErrDeviceName
	}
	name := strings.TrimFunc(norm.NFC.String(raw), unicode.IsSpace)
	if name == "" || utf8.RuneCountInString(name) > MaxDeviceNameRunes {
		return "", ErrDeviceName
	}
	for _, r := range name {
		if unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) {
			return "", ErrDeviceName
		}
	}
	return name, nil
}

// Device is one means of signing in, as its holder sees it (ADR-0175 §5): never a secret, a
// public key, nor the authenticator's own credential identifier.
type Device struct {
	ID         string // opaque, derived from the credential identifier
	Kind       string
	Name       string
	CreatedAt  time.Time
	LastUsedAt time.Time // zero: never used
	ExpiresAt  time.Time // trusted browser only; the fixed expiry is never extended by use
	// BackupEligible and BackedUp: its provider may copy it, or has copied it, to other devices
	// (a synced passkey, ADR-0176). Shown, never decisive.
	BackupEligible, BackedUp bool
}

// Devices is a holder's account and its means. An unknown or disabled account carries Exists and
// Active only, as GetUserProfile: the Gateway answers it as a token that no longer holds.
type Devices struct {
	UserID  string
	Exists  bool
	Active  bool
	Devices []Device
	// RecoveryCodes, when they are on and the account has had codes (ADR-0177): how many are left,
	// never a code.
	RecoveryCodes *domain.RecoveryCodeState
}

// deviceID is the opaque identifier of a credential: a digest, so that the list says nothing of
// the identifier the authenticator chose, and a rename names a key without carrying it.
func deviceID(credentialID []byte) string {
	h := sha256.Sum256(append([]byte("openbastion device id v1\x00"), credentialID...))
	return "k_" + base64.RawURLEncoding.EncodeToString(h[:16])
}

// activeUser is userID's account when it exists and is not disabled; nil, nil otherwise.
func (s *AuthenticationService) activeUser(ctx context.Context, userID string) (*domain.User, error) {
	u, err := s.users.GetByID(ctx, userID)
	if errors.Is(err, domain.ErrUserNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if u.DisabledAt != nil {
		return nil, nil
	}
	return u, nil
}

// MyDevices lists userID's means of signing in, oldest first. A repository failure is an error,
// never an empty list: the caller fails closed.
func (s *AuthenticationService) MyDevices(ctx context.Context, userID string) (Devices, error) {
	u, err := s.activeUser(ctx, userID)
	if err != nil {
		return Devices{}, err
	}
	if u == nil {
		exists, err := s.userExists(ctx, userID)
		if err != nil {
			return Devices{}, err
		}
		return Devices{UserID: userID, Exists: exists}, nil
	}
	out := Devices{UserID: userID, Exists: true, Active: true, Devices: []Device{}}
	if s.trustedDevices != nil && s.trustedDeviceDays > 0 {
		trusted, err := s.trustedDevices.ListTrustedDevices(ctx, userID, s.clock())
		if err != nil {
			return Devices{}, err
		}
		for _, d := range trusted {
			out.Devices = append(out.Devices, trustedDeviceAsDevice(d))
		}
	}
	if s.mfa == nil {
		sort.SliceStable(out.Devices, func(i, j int) bool { return out.Devices[i].CreatedAt.Before(out.Devices[j].CreatedAt) })
		return out, nil
	}
	keys, err := s.mfa.WebAuthnCredentials(ctx, userID)
	if err != nil {
		return Devices{}, err
	}
	for _, k := range keys {
		out.Devices = append(out.Devices, Device{ID: deviceID(k.ID), Kind: keyKind(k.Kind), Name: k.Name,
			CreatedAt: k.CreatedAt.UTC(), LastUsedAt: k.LastUsedAt.UTC(), BackupEligible: k.BackupEligible, BackedUp: k.BackedUp})
	}
	sort.SliceStable(out.Devices, func(i, j int) bool { return out.Devices[i].CreatedAt.Before(out.Devices[j].CreatedAt) })
	if s.recovery != nil {
		st, err := s.recovery.RecoveryCodes(ctx, userID)
		if err != nil {
			return Devices{}, err
		}
		if !st.CreatedAt.IsZero() {
			st.CreatedAt = st.CreatedAt.UTC()
			out.RecoveryCodes = &st
		}
	}
	return out, nil
}

func (s *AuthenticationService) userExists(ctx context.Context, userID string) (bool, error) {
	_, err := s.users.GetByID(ctx, userID)
	if errors.Is(err, domain.ErrUserNotFound) {
		return false, nil
	}
	return err == nil, err
}

// RenameDevice gives userID's means id the name raw (ADR-0175 §6): written to the audit first, with
// the old and the new name — no audit, no rename. An account unknown or disabled, or a means that
// is not the account's, is ErrUnknownDevice; a name out of bounds, ErrDeviceName.
func (s *AuthenticationService) RenameDevice(ctx context.Context, userID, id, raw string) error {
	name, err := NormalizeDeviceName(raw)
	if err != nil {
		return err
	}
	if name == "" {
		return ErrDeviceName
	}
	u, err := s.activeUser(ctx, userID)
	if err != nil {
		return err
	}
	if u == nil || s.mfa == nil {
		return ErrUnknownDevice
	}
	keys, err := s.mfa.WebAuthnCredentials(ctx, userID)
	if err != nil {
		return err
	}
	var key *domain.WebAuthnCredential
	for i := range keys {
		if deviceID(keys[i].ID) == id {
			key = &keys[i]
			break
		}
	}
	if key == nil {
		return ErrUnknownDevice
	}
	if err := s.recordWith(ctx, userID, ActionDeviceRenamed, "device", u.Username+"/"+id,
		map[string]string{"previous_name": key.Name, "name": name}); err != nil {
		return err
	}
	renamed, err := s.mfa.RenameWebAuthnCredential(ctx, userID, key.ID, name)
	if err != nil {
		return err
	}
	if !renamed { // revoked between the read and the rename
		return ErrUnknownDevice
	}
	return nil
}
