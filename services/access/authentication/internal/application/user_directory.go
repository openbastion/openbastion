package application

import (
	"context"
	"errors"
	"strings"
	"unicode"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

// AuthorizationContext is the minimal, current identity state another trusted
// service needs to ask Authorization for a decision. It deliberately excludes
// profile and credential material.
type AuthorizationContext struct {
	UserID string
	Exists bool
	Active bool
	Roles  []string
}

// GetAuthorizationContext returns current roles, never token-cached roles.
// Missing and disabled identities carry no roles; repository failures are not
// converted into an inactive identity because callers must fail closed.
func (s *AuthenticationService) GetAuthorizationContext(ctx context.Context, userID string) (AuthorizationContext, error) {
	u, err := s.users.GetByID(ctx, userID)
	if errors.Is(err, domain.ErrUserNotFound) {
		return AuthorizationContext{UserID: userID, Roles: []string{}}, nil
	}
	if err != nil {
		return AuthorizationContext{}, err
	}
	if u.DisabledAt != nil {
		return AuthorizationContext{UserID: userID, Exists: true, Roles: []string{}}, nil
	}
	return AuthorizationContext{UserID: userID, Exists: true, Active: true, Roles: append([]string{}, u.Roles...)}, nil
}

// DirectoryProfile is the minimal display projection exposed only to the API Gateway over mTLS.
type DirectoryProfile struct {
	ID          string
	DisplayName string
}

// ResolveDirectoryProfiles resolves a bounded set of IDs with one repository operation.
// A repository without the batch contract fails closed rather than falling back to N+1 reads.
func (s *AuthenticationService) ResolveDirectoryProfiles(ctx context.Context, ids []string) ([]DirectoryProfile, error) {
	reader, ok := s.users.(domain.UserDirectoryReader)
	if !ok {
		return nil, errors.New("user repository does not support batch directory reads")
	}
	profiles, err := reader.GetActiveDisplayNames(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]DirectoryProfile, 0, len(profiles))
	for _, profile := range profiles {
		if profile.ID == "" {
			return nil, errors.New("user repository returned an invalid directory profile ID")
		}
		name := strings.TrimSpace(profile.DisplayName)
		if name == "" || len(name) > 1024 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			continue
		}
		out = append(out, DirectoryProfile{ID: profile.ID, DisplayName: name})
	}
	return out, nil
}
