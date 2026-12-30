package application

// An identity provider announces its persons by SCIM (ADR-0244): one that is inactive or removed loses
// every access here at once, and may not sign in. Nothing announced gives an access: a role comes from
// a login, which the provider signs.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

const (
	ActionSCIMUserRevoked   = "auth.scim_user_revoked"
	ActionSCIMTokenCreated  = "auth.scim_token_created"
	ActionSCIMTokenRevoked  = "auth.scim_token_revoked"
	ActionSCIMTokenExpiring = "auth.scim_token_expiring" // pushed as an alert (ADR-0045)

	// MaxSCIMTokens is how many secrets of a provider are in force at once: one, and the next.
	MaxSCIMTokens = 2
	// MaxSCIMTokenDays is the longest life of a secret.
	MaxSCIMTokenDays = 365
	// SCIMTokenWarning is how long before its end a secret is said to end.
	SCIMTokenWarning = 30 * 24 * time.Hour

	// MaxSCIMValue bounds, in bytes, each value kept of a person.
	MaxSCIMValue = 256

	// scimTokenPrefix lets a secret scanner know the secret for what it is.
	scimTokenPrefix = "obscim_"

	scimTokenTick = 30 * time.Second
)

var (
	// ErrSCIMOff: no provider declares SCIM, or not this one.
	ErrSCIMOff = errors.New("SCIM is not declared")
	// ErrSCIMUnauthorized: the secret is unknown, revoked, expired, or of a provider without SCIM.
	ErrSCIMUnauthorized  = errors.New("the SCIM secret is refused")
	ErrInvalidSCIMValue  = errors.New("invalid value")
	ErrInvalidSCIMToken  = errors.New("invalid SCIM secret request")
	ErrPersonNotFound    = domain.ErrPersonNotFound
	ErrPersonExists      = domain.ErrPersonExists
	ErrTooManySCIMTokens = domain.ErrTooManySCIMTokens
	ErrSCIMTokenNotFound = domain.ErrSCIMTokenNotFound

	errNoAnnouncedID = errors.New("the login does not say who the provider announces")
)

// SCIMOptions is what a provider declares of SCIM.
type SCIMOptions struct {
	// RequireProvisioned refuses whoever was not announced.
	RequireProvisioned bool
}

// scimProvider is a provider that declares SCIM.
type scimProvider struct {
	domain.SCIMRealm
	SCIMOptions
}

// WithSCIM turns SCIM on for the providers that declare it, after WithOIDCProviders and WithSAML.
func (s *AuthenticationService) WithSCIM(repo domain.SCIMRepository) *AuthenticationService {
	s.scim, s.scimProviders = repo, nil
	for _, e := range s.oidcProviders {
		if e.scim != nil {
			s.scimProviders = append(s.scimProviders, scimProvider{domain.SCIMRealm{Provider: e.info.ID, Source: domain.SourceOIDC, Accounts: e.accounts}, *e.scim})
		}
	}
	for _, e := range s.samlProviders {
		if e.scim != nil {
			s.scimProviders = append(s.scimProviders, scimProvider{domain.SCIMRealm{Provider: e.info.ID, Source: domain.SourceSAML, Accounts: e.info.ID}, *e.scim})
		}
	}
	return s
}

// SCIMEnabled: one provider at least declares SCIM.
func (s *AuthenticationService) SCIMEnabled() bool { return len(s.scimProviders) > 0 }

// SCIMProviders are the providers that declare SCIM.
func (s *AuthenticationService) SCIMProviders() []string {
	var out []string
	for _, p := range s.scimProviders {
		out = append(out, p.Provider)
	}
	return out
}

func (s *AuthenticationService) scimProvider(id string) *scimProvider {
	for i := range s.scimProviders {
		if s.scimProviders[i].Provider == id {
			return &s.scimProviders[i]
		}
	}
	return nil
}

// federatedIdentity is who a provider vouches for at a login.
type federatedIdentity struct {
	source, accounts, subject, display string
	// announced is what the provider signs of them that its SCIM announces as externalId.
	announced string
}

// signedIn gives the account of id today's roles, or makes it, unless the SCIM of provider refuses
// them. Its refusals are those of loginRefusal.
func (s *AuthenticationService) signedIn(ctx context.Context, provider string, id federatedIdentity, roles []string) (*domain.User, error) {
	if id.display == "" {
		id.display = id.subject
	}
	p := s.scimProvider(provider)
	if p == nil {
		return s.externalUser(ctx, id.source, id.accounts, id.subject, id.display, roles)
	}
	if id.announced == "" {
		return nil, errNoAnnouncedID
	}
	u, err := s.scim.SignInAnnounced(ctx, p.SCIMRealm, id.announced, p.RequireProvisioned, domain.User{
		ID: randomID("user"), Username: externalName(id.source, id.accounts, id.subject), DisplayName: id.display, Roles: roles,
		IdentitySource: id.source, IdentityProvider: id.accounts, ExternalSubject: id.subject})
	if err != nil {
		return nil, err
	}
	if u.DisabledAt != nil {
		return nil, ErrAccountDisabled
	}
	return u, nil
}

// loginRefusal is why err refuses a login the provider vouched for, for the audit; "" when it does not.
func loginRefusal(err error) string {
	for _, r := range []struct {
		err    error
		reason string
	}{
		{ErrAccountDisabled, reasonAccountDisabled}, // disabled here, whatever its provider says (ADR-0229 §1)
		{domain.ErrPersonInactive, "scim_inactive"},
		{domain.ErrPersonDeleted, "scim_deleted"},
		{domain.ErrPersonNotAnnounced, "scim_not_announced"},
		{errNoAnnouncedID, "scim_no_identifier"},
	} {
		if errors.Is(err, r.err) {
			return r.reason
		}
	}
	return ""
}

// AuthenticateSCIM gives the provider whose secret this is.
func (s *AuthenticationService) AuthenticateSCIM(ctx context.Context, secret string) (provider string, err error) {
	if !s.SCIMEnabled() {
		return "", ErrSCIMOff
	}
	if !strings.HasPrefix(secret, scimTokenPrefix) || len(secret) > 128 {
		return "", ErrSCIMUnauthorized
	}
	t, err := s.scim.SCIMTokenByHash(ctx, digest(secret))
	if errors.Is(err, domain.ErrSCIMTokenNotFound) {
		return "", ErrSCIMUnauthorized
	}
	if err != nil {
		return "", err
	}
	why := ""
	switch {
	case t.RevokedAt != nil:
		why = "it is revoked"
	case !s.clock().Before(t.ExpiresAt):
		why = "it has expired"
	case s.scimProvider(t.Provider) == nil:
		why = "its provider no longer declares SCIM"
	default:
		return t.Provider, nil
	}
	log.Printf("authentication: the SCIM secret %s of %q is refused: %s", t.ID, t.Provider, why)
	return "", ErrSCIMUnauthorized
}

// CreatePerson keeps a person the provider announces. It makes no account and gives no role.
func (s *AuthenticationService) CreatePerson(ctx context.Context, provider string, c domain.SCIMPersonChange) (domain.SCIMPerson, error) {
	p := s.scimProvider(provider)
	if p == nil {
		return domain.SCIMPerson{}, ErrSCIMOff
	}
	if err := cleanPerson(&c); err != nil {
		return domain.SCIMPerson{}, err
	}
	switch {
	case c.UserName == nil:
		return domain.SCIMPerson{}, fmt.Errorf("%w: userName is required", ErrInvalidSCIMValue)
	case c.ExternalID == nil: // nothing would ever link this person to an account
		return domain.SCIMPerson{}, fmt.Errorf("%w: externalId is required, and is what the provider signs of this person at a login", ErrInvalidSCIMValue)
	}
	person := c.Of(domain.SCIMPerson{ID: randomID("person"), Active: true})
	return s.scim.CreateSCIMPerson(ctx, p.SCIMRealm, person, s.revokedBySCIM(p, "inactive"))
}

// Person is a person the provider announced.
func (s *AuthenticationService) Person(ctx context.Context, provider, id string) (domain.SCIMPerson, error) {
	return s.scim.SCIMPerson(ctx, provider, id)
}

// Persons are those the provider announced that filter keeps.
func (s *AuthenticationService) Persons(ctx context.Context, provider string, filter domain.SCIMFilter, offset, limit int) ([]domain.SCIMPerson, int, error) {
	return s.scim.SCIMPersons(ctx, provider, filter, offset, limit)
}

// ChangePerson changes what is known of a person. One that is then inactive loses every access.
func (s *AuthenticationService) ChangePerson(ctx context.Context, provider, id string, c domain.SCIMPersonChange) (domain.SCIMPerson, error) {
	p := s.scimProvider(provider)
	if p == nil {
		return domain.SCIMPerson{}, ErrSCIMOff
	}
	if err := cleanPerson(&c); err != nil {
		return domain.SCIMPerson{}, err
	}
	return s.scim.ChangeSCIMPerson(ctx, p.SCIMRealm, id, c, s.revokedBySCIM(p, "inactive"))
}

// DeletePerson takes every access from a person, who may not sign in until announced again.
func (s *AuthenticationService) DeletePerson(ctx context.Context, provider, id string) error {
	p := s.scimProvider(provider)
	if p == nil {
		return ErrSCIMOff
	}
	return s.scim.DeleteSCIMPerson(ctx, p.SCIMRealm, id, s.revokedBySCIM(p, "deleted"))
}

// revokedBySCIM is the event owed for each account that loses its roles.
func (s *AuthenticationService) revokedBySCIM(p *scimProvider, reason string) func(domain.User) domain.AuditEvent {
	at := s.clock().UTC().Format(time.RFC3339)
	return func(u domain.User) domain.AuditEvent {
		details := map[string]string{"reason": reason, "changed_at": at}
		directoryRoleDetails(details, "roles_removed", u.Roles)
		return s.userEvent("scim:"+p.Provider, ActionSCIMUserRevoked, &u, details)
	}
}

// cleanPerson refuses an identifier that cannot be one. A display name is only shown: it is made to
// fit, so that it never holds back a departure sent with it.
func cleanPerson(c *domain.SCIMPersonChange) error {
	for name, v := range map[string]*string{"userName": c.UserName, "externalId": c.ExternalID} {
		if v != nil && (strings.TrimSpace(*v) == "" || len(*v) > MaxSCIMValue || !utf8.ValidString(*v) || strings.IndexFunc(*v, unicode.IsControl) >= 0) {
			return fmt.Errorf("%w: %s is 1 to %d bytes, without control characters", ErrInvalidSCIMValue, name, MaxSCIMValue)
		}
	}
	if c.DisplayName != nil {
		name := strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, strings.ToValidUTF8(*c.DisplayName, "?"))
		if len(name) > MaxSCIMValue {
			name = strings.ToValidUTF8(name[:MaxSCIMValue], "")
		}
		c.DisplayName = &name
	}
	return nil
}

// CreateSCIMToken draws a secret for provider, written to the audit first. It is shown once: only its
// digest is kept.
func (s *AuthenticationService) CreateSCIMToken(ctx context.Context, actor, provider string, days int) (secret string, t domain.SCIMToken, err error) {
	p := s.scimProvider(provider)
	if p == nil {
		return "", t, ErrSCIMOff
	}
	if days < 1 || days > MaxSCIMTokenDays {
		return "", t, fmt.Errorf("%w: a secret lasts 1 to %d days", ErrInvalidSCIMToken, MaxSCIMTokenDays)
	}
	all, err := s.scim.SCIMTokens(ctx)
	if err != nil {
		return "", t, err
	}
	now := s.clock().UTC()
	if n := len(slices.DeleteFunc(all, func(o domain.SCIMToken) bool {
		return o.Provider != provider || o.RevokedAt != nil || !now.Before(o.ExpiresAt)
	})); n >= MaxSCIMTokens {
		return "", t, ErrTooManySCIMTokens
	}
	secret, err = random32()
	if err != nil {
		return "", t, err
	}
	secret = scimTokenPrefix + secret
	t = domain.SCIMToken{ID: randomID("scim"), Provider: provider, Hash: digest(secret), CreatedAt: now, ExpiresAt: now.AddDate(0, 0, days)}
	e := s.scimTokenEvent(actor, ActionSCIMTokenCreated)(t)
	if err := s.recordWith(ctx, e.ActorID, e.Action, e.ResourceType, e.ResourceID, e.Details); err != nil {
		return "", t, err
	}
	if err := s.scim.SaveSCIMToken(ctx, t, MaxSCIMTokens); err != nil {
		return "", t, err
	}
	return secret, t, nil
}

// SCIMTokens are the secrets, of every provider, without their digest.
func (s *AuthenticationService) SCIMTokens(ctx context.Context) ([]domain.SCIMToken, error) {
	if s.scim == nil {
		return nil, ErrSCIMOff
	}
	all, err := s.scim.SCIMTokens(ctx)
	for i := range all {
		all[i].Hash = nil
	}
	return all, err
}

// RevokeSCIMToken ends a secret at once. It does not wait for the audit: its event is owed.
func (s *AuthenticationService) RevokeSCIMToken(ctx context.Context, actor, id string) error {
	if s.scim == nil {
		return ErrSCIMOff
	}
	return s.scim.RevokeSCIMToken(ctx, id, s.scimTokenEvent(actor, ActionSCIMTokenRevoked))
}

func (s *AuthenticationService) scimTokenEvent(actor, action string) func(domain.SCIMToken) domain.AuditEvent {
	return func(t domain.SCIMToken) domain.AuditEvent {
		return domain.AuditEvent{ActorID: actor, Action: action, ResourceType: "scim_token", ResourceID: t.ID,
			Details: map[string]string{"identity_provider": t.Provider, "expires_at": t.ExpiresAt.UTC().Format(time.RFC3339)}}
	}
}

// WarnSCIMTokens says, once for each, the secrets that end within SCIMTokenWarning: after its end a
// departure is no longer seen here.
func (s *AuthenticationService) WarnSCIMTokens(ctx context.Context) error {
	return s.scim.TellSCIMTokensEnding(ctx, s.SCIMProviders(), s.clock().Add(SCIMTokenWarning), func(t domain.SCIMToken) domain.AuditEvent {
		log.Printf("authentication: WARNING: the SCIM secret %s of %q ends on %s: create the next one (openbastion-cli scim create-token), or its departures will no longer be seen", t.ID, t.Provider, t.ExpiresAt.UTC().Format(time.DateOnly))
		e := s.scimTokenEvent("", ActionSCIMTokenExpiring)(t)
		// The alert names its resource only: the provider says more than the secret's identifier.
		e.ResourceType, e.ResourceID, e.Details["scim_token"] = "identity_provider", t.Provider, t.ID
		return e
	})
}

// RunSCIMTokenWarnings is WarnSCIMTokens from time to time, until ctx is done.
func (s *AuthenticationService) RunSCIMTokenWarnings(ctx context.Context) {
	ticker := time.NewTicker(scimTokenTick)
	defer ticker.Stop()
	for {
		if err := s.WarnSCIMTokens(ctx); err != nil && ctx.Err() == nil {
			log.Printf("authentication: the SCIM secrets about to end could not be read: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
