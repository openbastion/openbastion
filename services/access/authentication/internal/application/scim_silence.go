package application

// A provider that no longer calls is said (ADR-0252). Nobody loses an access for it: a silence is not
// a departure.

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

const (
	ActionSCIMProviderSilent = "auth.scim_provider_silent" // pushed as an alert (ADR-0045)
	ActionSCIMProviderHeard  = "auth.scim_provider_heard"  // pushed as an alert

	// DefaultSCIMSilenceHours is how long a provider may say nothing before it is suspected, and
	// the bounds of what it may declare; 0 turns the suspicion off.
	DefaultSCIMSilenceHours = 7 * 24
	MinSCIMSilenceHours     = 2
	MaxSCIMSilenceHours     = 90 * 24
)

// noteSCIMRefused keeps that t, which is no longer in force, is still used.
func (s *AuthenticationService) noteSCIMRefused(ctx context.Context, t domain.SCIMToken) {
	if s.scimProvider(t.Provider) == nil || t.RefusedAt != nil && s.clock().Sub(*t.RefusedAt) < scimUseNoted {
		return
	}
	if err := s.scim.NoteSCIMTokenRefused(ctx, t.ID, scimUseNoted); err != nil {
		log.Printf("authentication: that the SCIM secret %s was refused could not be kept: %v", t.ID, err)
	}
}

// TellSCIMSilences says, once for each silence, the providers that no longer call, and those that call
// again. heardSince is since when this service has been there to hear them.
func (s *AuthenticationService) TellSCIMSilences(ctx context.Context, heardSince time.Time) error {
	var failed error
	for _, p := range s.scimProviders {
		failed = errors.Join(failed, s.scim.TellSCIMSilence(ctx, domain.SCIMSilenceRule{
			Provider: p.Provider, Quiet: time.Duration(p.SilenceAlertHours) * time.Hour,
			TooSoon: s.clock().Sub(heardSince) < domain.SCIMSilenceGrace,
		}, scimSilenceEvent))
	}
	return failed
}

func scimSilenceEvent(q domain.SCIMSilence) domain.AuditEvent {
	e := domain.AuditEvent{Action: ActionSCIMProviderSilent, ResourceType: "identity_provider", ResourceID: q.Provider,
		Details: map[string]string{"reason": q.Reason}}
	if q.Since != nil {
		e.Details["since"] = q.Since.UTC().Format(time.RFC3339)
	}
	if q.RefusedToken != "" {
		e.Details["scim_token"] = q.RefusedToken
	}
	if q.HeardAt != nil {
		e.Action, e.Details["heard_at"] = ActionSCIMProviderHeard, q.HeardAt.UTC().Format(time.RFC3339)
		log.Printf("authentication: the identity provider %q calls by SCIM again: check there the departures of the time it did not", q.Provider)
	} else {
		log.Printf("authentication: WARNING: the identity provider %q no longer calls by SCIM (%s): its departures may not arrive", q.Provider, q.Reason)
	}
	return e
}
