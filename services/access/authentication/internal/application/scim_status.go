package application

// What an administrator sees of SCIM (ADR-0244 c): whether each provider still calls, and what it
// says of the holder of an account.

import (
	"context"
	"log"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

// scimUseNoted is how often the use of a secret is written at most: a synchronisation is thousands of
// requests.
const scimUseNoted = time.Minute

// noteSCIMUse keeps that the secret t was used. A departure does not wait for it, nor fail with it.
func (s *AuthenticationService) noteSCIMUse(ctx context.Context, t domain.SCIMToken) {
	if t.LastUsedAt != nil && s.clock().Sub(*t.LastUsedAt) < scimUseNoted {
		return
	}
	if err := s.scim.NoteSCIMTokenUsed(ctx, t.ID, scimUseNoted); err != nil {
		log.Printf("authentication: the last use of the SCIM secret %s could not be kept: %v", t.ID, err)
	}
}

// SCIMProviderStatus is a provider that declares SCIM, and where it stands.
type SCIMProviderStatus struct {
	ID, Label, Source  string
	RequireProvisioned bool
	domain.SCIMStatus
}

// SCIMStatus is where each provider that declares SCIM stands; there may be none.
func (s *AuthenticationService) SCIMStatus(ctx context.Context) ([]SCIMProviderStatus, error) {
	out := []SCIMProviderStatus{}
	if !s.SCIMEnabled() {
		return out, nil
	}
	found, err := s.scim.SCIMStatuses(ctx, s.SCIMProviders())
	if err != nil {
		return nil, err
	}
	for _, p := range s.scimProviders {
		out = append(out, SCIMProviderStatus{ID: p.Provider, Label: p.label, Source: p.Source, RequireProvisioned: p.RequireProvisioned, SCIMStatus: found[p.Provider]})
	}
	return out, nil
}

// AnnouncedAccount is what its provider announces of the holder of an account; nil when it declares
// no SCIM.
func (s *AuthenticationService) AnnouncedAccount(ctx context.Context, a domain.Account) (*domain.SCIMAnnounced, error) {
	for _, p := range s.scimProviders {
		if p.Source == a.IdentitySource && p.Accounts == a.IdentityProvider {
			found, err := s.scim.SCIMAnnounced(ctx, p.Provider, a.ID)
			if err != nil {
				return nil, err
			}
			return &found, nil
		}
	}
	return nil, nil
}
