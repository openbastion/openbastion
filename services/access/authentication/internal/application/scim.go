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
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

const (
	ActionSCIMUserRevoked   = "auth.scim_user_revoked"
	ActionSCIMRolesReduced  = "auth.scim_roles_reduced"
	ActionSCIMTokenCreated  = "auth.scim_token_created"
	ActionSCIMTokenRevoked  = "auth.scim_token_revoked"
	ActionSCIMTokenExpiring = "auth.scim_token_expiring" // pushed as an alert (ADR-0045)

	// Departures so many that they wait for an administrator (ADR-0244 §7), and the administrator's word.
	ActionSCIMDeparturesHeld      = "auth.scim_departures_held" // pushed as an alert
	ActionSCIMDeparturesConfirmed = "auth.scim_departures_confirmed"

	// MaxSCIMConfirmHours is how long an administrator lifts the guard for at most.
	MaxSCIMConfirmHours = 24

	scimHeldRepeat = 24 * time.Hour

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
	ErrGroupNotFound     = domain.ErrGroupNotFound
	ErrGroupExists       = domain.ErrGroupExists
	ErrGroupTooBig       = domain.ErrGroupTooBig
	ErrTooManySCIMTokens = domain.ErrTooManySCIMTokens
	ErrSCIMTokenNotFound = domain.ErrSCIMTokenNotFound

	errNoAnnouncedID = errors.New("the login does not say who the provider announces")
)

// SCIMOptions is what a provider declares of SCIM.
type SCIMOptions struct {
	// RequireProvisioned refuses whoever was not announced.
	RequireProvisioned bool
	// SilenceAlertHours is how long the provider may say nothing before that is told; 0: for ever.
	SilenceAlertHours int
}

// scimProvider is a provider that declares SCIM.
type scimProvider struct {
	domain.SCIMRealm
	SCIMOptions
	label string
	roles RoleMap
}

// worth is a domain.SCIMWorth. A group is known by its name or its externalId, as a login names it by
// either: Entra ID by its identifier, others by its name.
func (p *scimProvider) worth(names ...string) []string { return p.roles.Roles(names) }

// WithSCIM turns SCIM on for the providers that declare it, after WithOIDCProviders and WithSAML.
func (s *AuthenticationService) WithSCIM(repo domain.SCIMRepository) *AuthenticationService {
	s.scim, s.scimProviders = repo, nil
	for _, e := range s.oidcProviders {
		if e.scim != nil {
			s.scimProviders = append(s.scimProviders, scimProvider{domain.SCIMRealm{Provider: e.info.ID, Source: domain.SourceOIDC, Accounts: e.accounts}, *e.scim, e.info.Label, e.roles})
		}
	}
	for _, e := range s.samlProviders {
		if e.scim != nil {
			s.scimProviders = append(s.scimProviders, scimProvider{domain.SCIMRealm{Provider: e.info.ID, Source: domain.SourceSAML, Accounts: e.info.ID}, *e.scim, e.info.Label, e.roles})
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
		{domain.ErrRolesWithheld, "scim_roles_withheld"},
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
		s.noteSCIMUse(ctx, t)
		return t.Provider, nil
	}
	s.noteSCIMRefused(ctx, t)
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
	person, err := s.scim.CreateSCIMPerson(ctx, p.SCIMRealm, person, s.takenBySCIM(p, "inactive"))
	return person, s.sayHeld(ctx, p, err)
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
	person, err := s.scim.ChangeSCIMPerson(ctx, p.SCIMRealm, id, c, s.takenBySCIM(p, "inactive"))
	return person, s.sayHeld(ctx, p, err)
}

// DeletePerson takes every access from a person, who may not sign in until announced again.
func (s *AuthenticationService) DeletePerson(ctx context.Context, provider, id string) error {
	p := s.scimProvider(provider)
	if p == nil {
		return ErrSCIMOff
	}
	return s.sayHeld(ctx, p, s.scim.DeleteSCIMPerson(ctx, p.SCIMRealm, id, s.takenBySCIM(p, "deleted")))
}

// takenBySCIM is the event owed for each account that loses roles; reason is why, when it loses all.
func (s *AuthenticationService) takenBySCIM(p *scimProvider, reason string) domain.SCIMOwed {
	at := s.clock().UTC().Format(time.RFC3339)
	return func(u domain.User, left []string) domain.AuditEvent {
		details := map[string]string{"changed_at": at}
		action := ActionSCIMRolesReduced
		if len(left) == 0 {
			action, details["reason"] = ActionSCIMUserRevoked, reason
		} else {
			directoryRoleDetails(details, "roles_left", left)
		}
		directoryRoleDetails(details, "roles_removed", without(u.Roles, left))
		return s.userEvent("scim:"+p.Provider, action, &u, details)
	}
}

// sayHeld says that departures wait for an administrator, when that is what err is, and gives err.
func (s *AuthenticationService) sayHeld(ctx context.Context, p *scimProvider, err error) error {
	var held *domain.SCIMHeldError
	if !errors.As(err, &held) {
		return err
	}
	log.Printf("authentication: WARNING: departures announced by %q wait for an administrator: %v (openbastion-cli scim confirm-departures)", p.Provider, held)
	if e := s.scim.TellSCIMHeld(ctx, p.Provider, scimHeldRepeat, domain.AuditEvent{ActorID: "scim:" + p.Provider, Action: ActionSCIMDeparturesHeld,
		ResourceType: "identity_provider", ResourceID: p.Provider, Details: map[string]string{
			"accounts": strconv.Itoa(held.Accounts), "cut": strconv.Itoa(held.Cut), "would_cut": strconv.Itoa(held.Would)}}); e != nil {
		log.Printf("authentication: the departures held of %q could not be told: %v", p.Provider, e)
	}
	return err
}

// ConfirmSCIMDepartures lets the departures of provider through for that many hours, however many;
// 0 keeps the guard, which counts again from none. It is written to the audit first.
func (s *AuthenticationService) ConfirmSCIMDepartures(ctx context.Context, actor, provider string, hours int) (until time.Time, err error) {
	if s.scimProvider(provider) == nil {
		return until, ErrSCIMOff
	}
	if hours < 0 || hours > MaxSCIMConfirmHours {
		return until, fmt.Errorf("%w: 0 to %d hours", ErrInvalidSCIMValue, MaxSCIMConfirmHours)
	}
	until = s.clock().UTC().Add(time.Duration(hours) * time.Hour)
	if err := s.recordWith(ctx, actor, ActionSCIMDeparturesConfirmed, "identity_provider", provider, map[string]string{"until": until.Format(time.RFC3339)}); err != nil {
		return until, err
	}
	return until, s.scim.ConfirmSCIMDepartures(ctx, provider, until)
}

// CreateGroup keeps a group the provider announces. It gives no role.
func (s *AuthenticationService) CreateGroup(ctx context.Context, provider string, c domain.SCIMGroupChange) (domain.SCIMGroup, error) {
	p := s.scimProvider(provider)
	if p == nil {
		return domain.SCIMGroup{}, ErrSCIMOff
	}
	if err := cleanGroup(c); err != nil {
		return domain.SCIMGroup{}, err
	}
	if c.DisplayName == nil {
		return domain.SCIMGroup{}, fmt.Errorf("%w: displayName is required", ErrInvalidSCIMValue)
	}
	g := c.Of(domain.SCIMGroup{ID: randomID("group")})
	if c.Members != nil {
		for id, in := range c.Members.Member {
			if in {
				g.Members = append(g.Members, id)
			}
		}
	}
	g, err := s.scim.CreateSCIMGroup(ctx, provider, g, p.worth)
	if err == nil && len(p.worth(g.ExternalID, g.DisplayName)) == 0 {
		log.Printf("authentication: the group %s announced by %q is worth no role: neither its externalId nor its displayName is in role_map, and leaving it takes nothing away", g.ID, provider)
	}
	return g, err
}

// Group is a group the provider announced, with its members if asked.
func (s *AuthenticationService) Group(ctx context.Context, provider, id string, members bool) (domain.SCIMGroup, error) {
	return s.scim.SCIMGroup(ctx, provider, id, members)
}

// Groups are those the provider announced that filter keeps, without their members.
func (s *AuthenticationService) Groups(ctx context.Context, provider string, filter domain.SCIMFilter, offset, limit int) ([]domain.SCIMGroup, int, error) {
	return s.scim.SCIMGroups(ctx, provider, filter, offset, limit)
}

// ChangeGroup changes a group. Whoever loses a role by it loses it at once; nobody gains one.
func (s *AuthenticationService) ChangeGroup(ctx context.Context, provider, id string, c domain.SCIMGroupChange) (domain.SCIMGroup, error) {
	p := s.scimProvider(provider)
	if p == nil {
		return domain.SCIMGroup{}, ErrSCIMOff
	}
	if err := cleanGroup(c); err != nil {
		return domain.SCIMGroup{}, err
	}
	g, err := s.scim.ChangeSCIMGroup(ctx, p.SCIMRealm, id, c, p.worth, s.takenBySCIM(p, "no_mapped_group"))
	return g, s.sayHeld(ctx, p, err)
}

// DeleteGroup removes a group: all its members have left it.
func (s *AuthenticationService) DeleteGroup(ctx context.Context, provider, id string) error {
	p := s.scimProvider(provider)
	if p == nil {
		return ErrSCIMOff
	}
	return s.sayHeld(ctx, p, s.scim.DeleteSCIMGroup(ctx, p.SCIMRealm, id, p.worth, s.takenBySCIM(p, "no_mapped_group")))
}

func scimIdentifier(name, v string) error {
	if strings.TrimSpace(v) == "" || len(v) > MaxSCIMValue || !utf8.ValidString(v) || strings.IndexFunc(v, unicode.IsControl) >= 0 {
		return fmt.Errorf("%w: %s is 1 to %d bytes, without control characters", ErrInvalidSCIMValue, name, MaxSCIMValue)
	}
	return nil
}

// cleanGroup refuses names that cannot be: either says what the group is worth. No externalId is "".
func cleanGroup(c domain.SCIMGroupChange) error {
	if c.DisplayName != nil {
		if err := scimIdentifier("displayName", *c.DisplayName); err != nil {
			return err
		}
	}
	if c.ExternalID != nil && *c.ExternalID != "" {
		return scimIdentifier("externalId", *c.ExternalID)
	}
	return nil
}

// cleanPerson refuses an identifier that cannot be one. A display name is only shown: it is made to
// fit, so that it never holds back a departure sent with it.
func cleanPerson(c *domain.SCIMPersonChange) error {
	for name, v := range map[string]*string{"userName": c.UserName, "externalId": c.ExternalID} {
		if v != nil {
			if err := scimIdentifier(name, *v); err != nil {
				return err
			}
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

// RunSCIMWarnings is WarnSCIMTokens and TellSCIMSilences from time to time, until ctx is done.
func (s *AuthenticationService) RunSCIMWarnings(ctx context.Context) {
	ticker := time.NewTicker(scimTokenTick)
	defer ticker.Stop()
	heardSince := s.clock()
	for {
		if err := s.WarnSCIMTokens(ctx); err != nil && ctx.Err() == nil {
			log.Printf("authentication: the SCIM secrets about to end could not be read: %v", err)
		}
		if err := s.TellSCIMSilences(ctx, heardSince); err != nil && ctx.Err() == nil {
			log.Printf("authentication: whether the SCIM providers still call could not be read: %v", err)
			heardSince = s.clock() // without its database, this service hears nobody
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
