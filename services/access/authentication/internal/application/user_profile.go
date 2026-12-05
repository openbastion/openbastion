package application

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

// UserProfile is what a user may read of their own account (ADR-0163 §4): their identity and
// the state of their second factor. Never a secret, a hash, an external subject, nor a key's
// identifier or public key.
type UserProfile struct {
	UserID string
	// Exists and Active, as for AuthorizationContext: an unknown or disabled account carries
	// nothing else, and the Gateway answers it as a token that no longer holds.
	Exists bool
	Active bool

	Username       string
	DisplayName    string
	IdentitySource string
	Roles          []string
	TOTP           bool
	SecurityKeys   []SecurityKeyState
}

// SecurityKeyState is one security key, as its owner sees it: when it was enrolled, and when it
// last signed a login (zero: never).
type SecurityKeyState struct {
	CreatedAt  time.Time
	LastUsedAt time.Time
}

// GetUserProfile reads user id's profile. A repository failure is an error, never an empty
// profile: the caller must fail closed (ADR-0163 §4, 503).
func (s *AuthenticationService) GetUserProfile(ctx context.Context, userID string) (UserProfile, error) {
	u, err := s.users.GetByID(ctx, userID)
	if errors.Is(err, domain.ErrUserNotFound) {
		return UserProfile{UserID: userID}, nil
	}
	if err != nil {
		return UserProfile{}, err
	}
	if u.DisabledAt != nil {
		return UserProfile{UserID: userID, Exists: true}, nil
	}
	source := u.IdentitySource
	if source == "" {
		source = domain.SourceLocal
	}
	p := UserProfile{
		UserID: userID, Exists: true, Active: true,
		Username: u.Username, DisplayName: u.DisplayName, IdentitySource: source,
		Roles: append([]string{}, u.Roles...), SecurityKeys: []SecurityKeyState{},
	}
	if s.mfa == nil { // the second factor is off: nothing enrolled can be in use
		return p, nil
	}
	sealed, _, err := s.mfa.TOTP(ctx, userID)
	if err != nil {
		return UserProfile{}, err
	}
	p.TOTP = len(sealed) > 0
	keys, err := s.mfa.WebAuthnCredentials(ctx, userID)
	if err != nil {
		return UserProfile{}, err
	}
	for _, k := range keys {
		p.SecurityKeys = append(p.SecurityKeys, SecurityKeyState{CreatedAt: k.CreatedAt.UTC(), LastUsedAt: k.LastUsedAt.UTC()})
	}
	// Oldest first, a stable order that says nothing of the keys' identifiers.
	sort.SliceStable(p.SecurityKeys, func(i, j int) bool { return p.SecurityKeys[i].CreatedAt.Before(p.SecurityKeys[j].CreatedAt) })
	return p, nil
}
