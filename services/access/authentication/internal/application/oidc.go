package application

// Federated login with OpenID Connect (ADR-0035): the provider says who the user is and which
// groups they are in; only the role map declared here says what that is worth.

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

// OIDCIdentity is what a verified ID token says.
type OIDCIdentity struct {
	Subject string
	Name    string
	Groups  []string
}

// The applications a federated login returns to (ADR-0169): each has its own return URL at the
// provider, and the attempt keeps which one it was started for.
const (
	ApplicationAdminUI    = "admin-ui"
	ApplicationUserPortal = "user-portal"
)

// KnownApplication: one of the two applications, nothing else.
func KnownApplication(application string) bool {
	return application == ApplicationAdminUI || application == ApplicationUserPortal
}

// OIDCProvider is the port to one OpenID Connect provider. application picks its return URL, the
// same at the authorization and at the exchange (RFC 6749 § 4.1.3): the adapter knows them, the
// request never names one.
type OIDCProvider interface {
	// loginHint, when not empty, is passed as login_hint (OIDC Core §3.1.2.1, ADR-0180 §4).
	AuthorizeURL(state, nonce, verifier, application, loginHint string) string
	Exchange(ctx context.Context, code, verifier, application string) (idToken string, err error)
	VerifyIDToken(ctx context.Context, idToken, nonce string) (OIDCIdentity, error)
	// Applications are those it has a return URL for: the Admin UI always, the portal if declared.
	Applications() []string
}

var (
	// ErrOIDCRejected: the login cannot be trusted — an unknown or used state, a code the
	// provider refused, an ID token that does not verify. The client learns nothing more.
	ErrOIDCRejected = errors.New("the federated login was refused")
	// ErrNoRole: the identity is genuine, and the role map gives it no OpenBastion role.
	ErrNoRole = errors.New("this identity has no OpenBastion role")
	// ErrOIDCOff: no provider is configured.
	ErrOIDCOff = errors.New("federated login is not configured")
	// ErrProviderRequired: several providers are configured and the request names none (400).
	ErrProviderRequired = errors.New("several identity providers are configured: name one")
	// ErrUnknownProvider: the request names a provider that is not configured (400).
	ErrUnknownProvider = errors.New("no such identity provider")
	// ErrUnknownApplication: the request names an application other than the two (400).
	ErrUnknownApplication = errors.New("no such application")
	// ErrNotOffered: the provider has no return URL for this application (404, ADR-0169).
	ErrNotOffered = errors.New("this identity provider is not offered to this application")
)

// ProviderInfo is all the login screen may show of a provider or a directory (ADR-0076 §9): never
// its issuer, its URL or its base.
type ProviderInfo struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// Applications offering an OIDC provider (ADR-0169); a directory has none.
	Applications []string `json:"applications,omitempty"`
}

// OIDCEntry is one provider to turn on (ADR-0076). ID "" is the one of the OIDC_* variables.
// AdoptLegacyAccounts: this provider's accounts are those made before ADR-0076 (provider "").
type OIDCEntry struct {
	ID, Label           string
	Provider            OIDCProvider
	Roles               RoleMap
	AdoptLegacyAccounts bool
	// Domains are those whose identifiers Discover orients here (ADR-0180), checked by
	// ValidateOIDCDomains.
	Domains []string
}

type oidcEntry struct {
	info     ProviderInfo
	provider OIDCProvider
	roles    RoleMap
	accounts string // the identity_provider of its accounts
	domains  []string
}

// accountsKey is the identity_provider under which an entry's accounts are kept: "" for the
// variables' provider and the one that adopts the accounts made before ADR-0076, its ID otherwise.
func accountsKey(id string, adopt bool) string {
	if adopt {
		return ""
	}
	return id
}

// AttemptTTL is how long a login may take between start and callback.
const AttemptTTL = 10 * time.Minute

// RoleMap says what each group of the provider is worth: a group absent from it gives nothing.
type RoleMap map[string][]string

// LoadRoleMap reads the role map file: a JSON object of group to list of roles, each role a
// non-empty name of a-z, 0-9, - and _.
func LoadRoleMap(path string) (RoleMap, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var m RoleMap
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("the role map is not a JSON object of group to list of roles: %v", err)
	}
	if len(m) == 0 {
		return nil, errors.New("the role map is empty: no federated user could ever have a role")
	}
	for g, roles := range m {
		if g == "" || len(roles) == 0 {
			return nil, fmt.Errorf("the role map has an empty group or a group with no role")
		}
		for _, r := range roles {
			if !validRole(r) {
				return nil, fmt.Errorf("the role map gives group %q the role %q, which is not a role name (a-z, 0-9, - and _)", g, r)
			}
		}
	}
	return m, nil
}

func validRole(r string) bool {
	if r == "" || len(r) > 64 {
		return false
	}
	for _, c := range r {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// Roles is what groups are worth: the union of their roles, sorted, each once.
func (m RoleMap) Roles(groups []string) []string {
	set := map[string]bool{}
	for _, g := range groups {
		for _, r := range m[g] {
			set[r] = true
		}
	}
	out := make([]string, 0, len(set))
	for r := range set {
		out = append(out, r)
	}
	sort.Strings(out)
	return out
}

// WithOIDC turns federated login on with one provider, the one of the OIDC_* variables.
func (s *AuthenticationService) WithOIDC(p OIDCProvider, roles RoleMap, attempts domain.LoginAttemptRepository) *AuthenticationService {
	return s.WithOIDCProviders([]OIDCEntry{{Provider: p, Roles: roles}}, attempts)
}

// WithOIDCProviders turns federated login on with entries (ADR-0076); cmd/authentication has
// checked them: distinct IDs, at most one that adopts the accounts made before.
func (s *AuthenticationService) WithOIDCProviders(entries []OIDCEntry, attempts domain.LoginAttemptRepository) *AuthenticationService {
	s.oidcProviders = nil
	for _, e := range entries {
		s.oidcProviders = append(s.oidcProviders, oidcEntry{info: ProviderInfo{ID: e.ID, Label: e.Label, Applications: e.Provider.Applications()}, provider: e.Provider,
			roles: e.Roles, accounts: accountsKey(e.ID, e.AdoptLegacyAccounts || e.ID == ""), domains: e.Domains})
	}
	s.attempts = attempts
	return s
}

// OIDCProviders is what the login screen may show of the providers, in the declared order.
func (s *AuthenticationService) OIDCProviders() []ProviderInfo {
	out := make([]ProviderInfo, 0, len(s.oidcProviders))
	for _, e := range s.oidcProviders {
		out = append(out, e.info)
	}
	return out
}

// oidcProvider is the provider id names; with a single provider, id may be empty. Several and
// none named: ErrProviderRequired — never a default, which would send the user to a provider
// they did not choose.
func (s *AuthenticationService) oidcProvider(id string) (*oidcEntry, error) {
	if len(s.oidcProviders) == 0 {
		return nil, ErrOIDCOff
	}
	if id == "" && len(s.oidcProviders) == 1 {
		return &s.oidcProviders[0], nil
	}
	if id == "" {
		return nil, ErrProviderRequired
	}
	for i := range s.oidcProviders {
		if s.oidcProviders[i].info.ID == id {
			return &s.oidcProviders[i], nil
		}
	}
	return nil, ErrUnknownProvider
}

func random32() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// StartOIDC begins a federated login for the Admin UI: StartOIDCFor with its application, the one
// of a start that names none (ADR-0169).
func (s *AuthenticationService) StartOIDC(ctx context.Context, provider string) (string, error) {
	return s.StartOIDCFor(ctx, provider, ApplicationAdminUI)
}

// offers: provider has a return URL for application.
func (e *oidcEntry) offers(application string) bool {
	for _, a := range e.info.Applications {
		if a == application {
			return true
		}
	}
	return false
}

// StartOIDCFor begins a federated login at provider for application and returns where to send
// the browser. The attempt keeps the provider — its callback is exchanged there only (ADR-0076
// §7) — and the application, whose return URL the exchange repeats (ADR-0169). A provider with
// no return URL for it: ErrNotOffered, and nothing is kept.
func (s *AuthenticationService) StartOIDCFor(ctx context.Context, provider, application string) (string, error) {
	return s.StartOIDCHinted(ctx, provider, application, "")
}

// StartOIDCHinted is StartOIDCFor with the identifier the user typed passed to the provider as
// login_hint (ADR-0180 §4): a hint for its own login page, nothing more — the account is still the
// one of the issuer and sub the provider vouches for. A hint over 256 bytes or with a control
// character: ErrBadLoginHint, and nothing is kept.
func (s *AuthenticationService) StartOIDCHinted(ctx context.Context, provider, application, loginHint string) (string, error) {
	return s.StartOIDCBound(ctx, provider, application, loginHint, "")
}

// StartOIDCBound is StartOIDCHinted for the browser tab that holds the secret of browserChallenge
// (ADR-0243 rule 6): only a callback with that secret ends the login.
func (s *AuthenticationService) StartOIDCBound(ctx context.Context, provider, application, loginHint, browserChallenge string) (string, error) {
	if !validBrowserChallenge(browserChallenge) {
		return "", ErrBadBrowserChallenge
	}
	if !validLoginHint(loginHint) {
		return "", ErrBadLoginHint
	}
	if !KnownApplication(application) {
		return "", ErrUnknownApplication
	}
	p, err := s.oidcProvider(provider)
	if err != nil {
		return "", err
	}
	if !p.offers(application) {
		return "", ErrNotOffered
	}
	a := domain.LoginAttempt{Provider: p.info.ID, Application: application, BrowserChallenge: browserChallenge}
	for _, v := range []*string{&a.State, &a.Nonce, &a.Verifier} {
		if *v, err = random32(); err != nil {
			return "", err
		}
	}
	a.ExpiresAt = s.clock().Add(AttemptTTL)
	if err := s.attempts.SaveAttempt(ctx, a); err != nil {
		return "", err
	}
	return p.provider.AuthorizeURL(a.State, a.Nonce, a.Verifier, application, loginHint), nil
}

// FinishOIDC ends a federated login that returned to the Admin UI: FinishOIDCFor with its
// application, the one of a callback that names none (ADR-0169).
func (s *AuthenticationService) FinishOIDC(ctx context.Context, code, state string) (token string, expiresIn time.Duration, err error) {
	return s.FinishOIDCFor(ctx, code, state, ApplicationAdminUI)
}

// FinishOIDC ends a federated login: the attempt is taken (once), the code exchanged, the ID
// token verified, the roles computed from the map — none is a refusal — and the account
// found or made, its roles replaced by those of today.
//
// The provider is the attempt's, never one the callback names: a code or an ID token of another
// provider is exchanged and verified where it was not issued, and refused (the mix-up attack,
// RFC 9207). A provider no longer configured since the start: refused.
//
// The application is the attempt's too: a callback from the other application's page is refused,
// the attempt taken all the same (fail-closed); the code is exchanged with the attempt's return
// URL, so the provider itself refuses a code issued to the other (ADR-0169).
func (s *AuthenticationService) FinishOIDCFor(ctx context.Context, code, state, application string) (token string, expiresIn time.Duration, err error) {
	return s.FinishOIDCBound(ctx, code, state, application, "")
}

// FinishOIDCBound is FinishOIDCFor with the secret of the browser tab the callback came to: another
// tab's, or none where the attempt has one, is refused before the code is exchanged, the attempt
// taken all the same.
func (s *AuthenticationService) FinishOIDCBound(ctx context.Context, code, state, application, browserSecret string) (token string, expiresIn time.Duration, err error) {
	if len(s.oidcProviders) == 0 {
		return "", 0, ErrOIDCOff
	}
	if code == "" || state == "" {
		s.oidcRefused(ctx, oidcRefusal{reason: "malformed_callback"})
		return "", 0, ErrOIDCRejected
	}
	a, err := s.attempts.TakeAttempt(ctx, state)
	if err != nil {
		if errors.Is(err, domain.ErrAttemptNotFound) {
			s.oidcRefused(ctx, oidcRefusal{reason: "unknown_attempt"})
			return "", 0, ErrOIDCRejected
		}
		return "", 0, err
	}
	// Taken before these checks: a callback from the wrong page burns the attempt.
	if a.Application == "" {
		a.Application = ApplicationAdminUI // an attempt kept before ADR-0169
	}
	refusal := oidcRefusal{provider: a.Provider, application: a.Application}
	if !s.clock().Before(a.ExpiresAt) {
		s.oidcRefused(ctx, refusal.because("expired_attempt"))
		return "", 0, ErrOIDCRejected
	}
	if !sameBrowser(a.BrowserChallenge, browserSecret) {
		s.oidcRefused(ctx, refusal.because("wrong_browser"))
		return "", 0, fmt.Errorf("%w: the callback did not come to the browser tab that began the login", ErrOIDCRejected)
	}
	if a.Application != application {
		r := refusal.because("wrong_application")
		r.callbackApplication = application
		if !KnownApplication(application) {
			r.callbackApplication = "unknown" // the callback's words never reach the chain
		}
		s.oidcRefused(ctx, r)
		return "", 0, fmt.Errorf("%w: the attempt was started for %s, its callback came from %s", ErrOIDCRejected, a.Application, application)
	}
	var p *oidcEntry
	for i := range s.oidcProviders {
		if s.oidcProviders[i].info.ID == a.Provider {
			p = &s.oidcProviders[i]
		}
	}
	if p == nil {
		s.oidcRefused(ctx, refusal.because("provider_removed"))
		return "", 0, ErrOIDCRejected
	}
	raw, err := p.provider.Exchange(ctx, code, a.Verifier, a.Application)
	if err != nil {
		s.oidcRefused(ctx, refusal.because("exchange_refused"))
		return "", 0, fmt.Errorf("%w: %v", ErrOIDCRejected, err)
	}
	id, err := p.provider.VerifyIDToken(ctx, raw, a.Nonce)
	if err != nil {
		s.oidcRefused(ctx, refusal.because("id_token_refused"))
		if errors.Is(err, ErrOIDCRejected) {
			return "", 0, err
		}
		return "", 0, fmt.Errorf("%w: %v", ErrOIDCRejected, err)
	}
	roles := p.roles.Roles(id.Groups)
	if len(roles) == 0 {
		// The identity is the provider's, signed: its subject names the refusal, as its account.
		r := refusal.because("no_role")
		r.name = externalName(domain.SourceOIDC, p.accounts, id.Subject)
		s.oidcRefused(ctx, r)
		return "", 0, ErrNoRole
	}
	u, err := s.federatedUser(ctx, p.accounts, id, roles)
	if err == nil {
		// The provider's second factor is its own (ADR-0035): an auth.login, written first (ADR-0064),
		// which says the application it returned to (ADR-0169).
		token, expiresIn, err = s.issueWith(ctx, u, roles, ActionLogin, false, map[string]string{"application": a.Application})
	}
	if errors.Is(err, ErrAccountDisabled) { // disabled here, whatever its provider says (ADR-0229 §1)
		r := refusal.because(reasonAccountDisabled)
		r.name = externalName(domain.SourceOIDC, p.accounts, id.Subject)
		s.oidcRefused(ctx, r)
		return "", 0, ErrOIDCRejected
	}
	return token, expiresIn, err
}

// oidcRefusal is a refused federated callback as the audit keeps it (ADR-0186): never the code,
// the state, a token or what the provider answered — a reason from a fixed list, and the name of
// what is known. Before the attempt is found nothing is: the name is "oidc", whatever the callback
// claimed, so that forged callbacks share one refusal budget and choose no name in the chain.
type oidcRefusal struct {
	source                                             string // "saml" for its logins (ADR-0243); empty, "oidc"
	reason, provider, application, callbackApplication string
	name                                               string // the identity's account name, once the provider vouched for it
}

func (r oidcRefusal) because(reason string) oidcRefusal { r.reason = reason; return r }

// oidcRefused writes a refused federated login, at best and within the refusal budget, like any
// refused login (ADR-0064 §5): the answer does not depend on it.
func (s *AuthenticationService) oidcRefused(ctx context.Context, r oidcRefusal) {
	source := r.source
	if source == "" {
		source = domain.SourceOIDC
	}
	name := r.name
	if name == "" {
		name = source
		if r.provider != "" {
			name += ":" + r.provider
		}
	}
	details := map[string]string{"identity_source": source, "reason": r.reason}
	if r.provider != "" {
		details["identity_provider"] = r.provider
	}
	if r.application != "" {
		details["application"] = r.application
	}
	if r.callbackApplication != "" {
		details["callback_application"] = r.callbackApplication
	}
	s.refused(ctx, name, details)
}

// federatedUser finds the account of id's subject at the provider whose accounts are kept under
// accounts, and gives it today's roles, or makes it.
func (s *AuthenticationService) federatedUser(ctx context.Context, accounts string, id OIDCIdentity, roles []string) (*domain.User, error) {
	display := id.Name
	if display == "" {
		display = id.Subject
	}
	return s.externalUser(ctx, domain.SourceOIDC, accounts, id.Subject, display, roles)
}

// externalName is the name of the account that provider of source vouches for as subject.
func externalName(source, provider, subject string) string {
	if provider == "" {
		return source + ":" + subject
	}
	return source + ":" + provider + ":" + subject
}

// externalUser finds the account that provider of source vouches for as subject and gives it
// today's roles, or makes it. ErrAccountDisabled when it is disabled here (ADR-0229). Its name is
// <source>:<provider>:<subject>, or <source>:<subject> for the provider "" (the accounts made
// before ADR-0076 keep their name) — never a name the provider or the directory chooses. The
// account is found by its subject, never by its name: a name already taken (a subject holding ':'
// at the provider "", or a local account named so) makes Create fail, and the login is refused — a
// collision of names never joins two identities.
func (s *AuthenticationService) externalUser(ctx context.Context, source, provider, subject, display string, roles []string) (*domain.User, error) {
	u, err := s.users.GetByExternalSubject(ctx, source, provider, subject)
	if err == nil {
		if u.DisabledAt != nil {
			return nil, ErrAccountDisabled
		}
		if err := s.users.UpdateIdentity(ctx, u.ID, display, roles); err != nil {
			return nil, err
		}
		u.DisplayName, u.Roles = display, roles
		return u, nil
	}
	u = &domain.User{ID: randomID("user"), Username: externalName(source, provider, subject), DisplayName: display, Roles: roles,
		IdentitySource: source, IdentityProvider: provider, ExternalSubject: subject}
	if err := s.users.Create(ctx, u); err != nil {
		// Two first logins at once: the other made it.
		if again, err2 := s.users.GetByExternalSubject(ctx, source, provider, subject); err2 == nil {
			if err := s.users.UpdateIdentity(ctx, again.ID, display, roles); err != nil {
				return nil, err
			}
			again.DisplayName, again.Roles = display, roles
			return again, nil
		}
		return nil, err
	}
	return u, nil
}
