package application

// Login with a SAML 2.0 provider (ADR-0243). It has one step more than OIDC: the provider's answer
// comes to the server, posted by the browser, and not to a page. So AcceptSAML verifies it and keeps
// what it says for a minute, under a code the browser is sent back with; FinishSAML gives a token for
// that code, to the tab that began the login and to no other. A token is never in an address.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

// SAMLIdentity is what a verified assertion says.
type SAMLIdentity struct {
	Subject, Name string
	Groups        []string
	// InResponseTo is the request it answers, as signed.
	InResponseTo string
}

// SAMLProvider is the port to one SAML provider.
type SAMLProvider interface {
	// AuthnRequestURL is where to send the browser, for the request requestID.
	AuthnRequestURL(requestID string) (string, error)
	// VerifyResponse verifies response, the SAMLResponse posted, whole. Every error is a *SAMLRefusal.
	VerifyResponse(response string) (SAMLIdentity, error)
	// Applications are those it is offered to: the Admin UI always, the portal if declared.
	Applications() []string
}

// The reasons a response is refused for, in the audit: a fixed list (ADR-0186).
const (
	SAMLResponseMalformed  = "response_malformed"
	SAMLSignatureRefused   = "signature_refused"
	SAMLCertificateExpired = "certificate_expired"
	SAMLAssertionRefused   = "assertion_refused"
	SAMLProviderRefused    = "provider_refused"
)

// SAMLRefusal is a response refused. Reason goes to the audit; Detail, to the log only: the
// product's own words, never the response's.
type SAMLRefusal struct{ Reason, Detail string }

func (r *SAMLRefusal) Error() string { return r.Reason + ": " + r.Detail }

// SAMLEntry is one provider to turn on.
type SAMLEntry struct {
	ID, Label string
	Provider  SAMLProvider
	Roles     RoleMap
	SCIM      *SCIMOptions // nil: it announces nobody (ADR-0244)
}

type samlEntry struct {
	info     ProviderInfo
	provider SAMLProvider
	roles    RoleMap
	scim     *SCIMOptions
}

// SAMLLoginTTL is how long the browser has to come back from the provider's answer to a token.
const SAMLLoginTTL = time.Minute

// WithSAML turns login with entries on; cmd/authentication has checked them.
func (s *AuthenticationService) WithSAML(entries []SAMLEntry, attempts domain.LoginAttemptRepository, logins domain.SAMLLoginRepository) *AuthenticationService {
	s.samlProviders = nil
	for _, e := range entries {
		s.samlProviders = append(s.samlProviders, samlEntry{info: ProviderInfo{ID: e.ID, Label: e.Label, Applications: e.Provider.Applications()}, provider: e.Provider, roles: e.Roles, scim: e.SCIM})
	}
	s.attempts, s.samlLogins = attempts, logins
	return s
}

// SAMLProviders is what the login screen may show of the providers, in the declared order.
func (s *AuthenticationService) SAMLProviders() []ProviderInfo {
	out := make([]ProviderInfo, 0, len(s.samlProviders))
	for _, e := range s.samlProviders {
		out = append(out, e.info)
	}
	return out
}

func (s *AuthenticationService) samlProvider(id string) *samlEntry {
	for i := range s.samlProviders {
		if s.samlProviders[i].info.ID == id {
			return &s.samlProviders[i]
		}
	}
	return nil
}

// StartSAML begins a login at provider for application, in the tab that holds the secret of
// browserChallenge — required here: there is no client from before to spare. It returns where to
// send the browser.
func (s *AuthenticationService) StartSAML(ctx context.Context, provider, application, browserChallenge string) (string, error) {
	if len(s.samlProviders) == 0 {
		return "", ErrOIDCOff
	}
	if browserChallenge == "" || !validBrowserChallenge(browserChallenge) {
		return "", ErrBadBrowserChallenge
	}
	if !KnownApplication(application) {
		return "", ErrUnknownApplication
	}
	p := s.samlProvider(provider)
	if p == nil {
		return "", ErrUnknownProvider
	}
	if !(&oidcEntry{info: p.info}).offers(application) {
		return "", ErrNotOffered
	}
	id, err := random32()
	if err != nil {
		return "", err
	}
	// An XML identifier does not begin with a digit or a dash.
	a := domain.LoginAttempt{State: "_" + id, Provider: p.info.ID, Application: application, BrowserChallenge: browserChallenge, ExpiresAt: s.clock().Add(AttemptTTL)}
	if err := s.attempts.SaveAttempt(ctx, a); err != nil {
		return "", err
	}
	return p.provider.AuthnRequestURL(a.State)
}

// AcceptSAML verifies the answer posted to the address of provider, and returns the application to
// send the browser back to and the code that ends the login there. The request answered is the one
// the signed assertion names, taken once: an answer replayed, or to no request, is refused. On a
// refusal, application is the attempt's when it is known, the Admin UI otherwise.
func (s *AuthenticationService) AcceptSAML(ctx context.Context, provider, response string) (application, code string, err error) {
	application = ApplicationAdminUI
	if len(s.samlProviders) == 0 {
		return application, "", ErrOIDCOff
	}
	p := s.samlProvider(provider)
	if p == nil {
		return application, "", ErrUnknownProvider
	}
	refusal := oidcRefusal{source: domain.SourceSAML, provider: p.info.ID}
	id, err := p.provider.VerifyResponse(response)
	if err != nil {
		reason := SAMLResponseMalformed
		var r *SAMLRefusal
		if errors.As(err, &r) {
			reason = r.Reason
		}
		s.oidcRefused(ctx, refusal.because(reason))
		return application, "", fmt.Errorf("%w: %v", ErrOIDCRejected, err)
	}
	a, err := s.attempts.TakeAttempt(ctx, id.InResponseTo)
	if errors.Is(err, domain.ErrAttemptNotFound) {
		s.oidcRefused(ctx, refusal.because("unknown_attempt"))
		return application, "", ErrOIDCRejected
	}
	if err != nil {
		return application, "", err
	}
	if a.Provider != p.info.ID { // before anything else is read of it
		s.oidcRefused(ctx, refusal.because("wrong_provider"))
		return application, "", fmt.Errorf("%w: the request was made to another provider", ErrOIDCRejected)
	}
	application = a.Application
	refusal.application = application
	if !s.clock().Before(a.ExpiresAt) {
		s.oidcRefused(ctx, refusal.because("expired_attempt"))
		return application, "", ErrOIDCRejected
	}
	roles := p.roles.Roles(id.Groups)
	if len(roles) == 0 {
		r := refusal.because("no_role")
		r.name = externalName(domain.SourceSAML, p.info.ID, id.Subject)
		s.oidcRefused(ctx, r)
		return application, "", ErrNoRole
	}
	if code, err = random32(); err != nil {
		return application, "", err
	}
	if err := s.samlLogins.SaveSAMLLogin(ctx, domain.SAMLLogin{CodeHash: digest(code), Provider: p.info.ID, Application: a.Application, BrowserChallenge: a.BrowserChallenge,
		Subject: id.Subject, DisplayName: id.Name, Roles: roles, ExpiresAt: s.clock().Add(SAMLLoginTTL)}); err != nil {
		return application, "", err
	}
	return application, code, nil
}

// FinishSAML gives the token of the login code stands for, once, to the tab that began it.
func (s *AuthenticationService) FinishSAML(ctx context.Context, code, application, browserSecret string) (token string, expiresIn time.Duration, err error) {
	if len(s.samlProviders) == 0 {
		return "", 0, ErrOIDCOff
	}
	refusal := oidcRefusal{source: domain.SourceSAML}
	if code == "" || len(code) > 128 {
		s.oidcRefused(ctx, refusal.because("malformed_callback"))
		return "", 0, ErrOIDCRejected
	}
	l, err := s.samlLogins.TakeSAMLLogin(ctx, digest(code))
	if errors.Is(err, domain.ErrAttemptNotFound) {
		s.oidcRefused(ctx, refusal.because("unknown_attempt"))
		return "", 0, ErrOIDCRejected
	}
	if err != nil {
		return "", 0, err
	}
	refusal.provider, refusal.application, refusal.name = l.Provider, l.Application, externalName(domain.SourceSAML, l.Provider, l.Subject)
	reason := ""
	switch {
	case !s.clock().Before(l.ExpiresAt):
		reason = "expired_attempt"
	case l.BrowserChallenge == "" || !sameBrowser(l.BrowserChallenge, browserSecret):
		reason = "wrong_browser"
	case l.Application != application:
		reason = "wrong_application"
	case s.samlProvider(l.Provider) == nil:
		reason = "provider_removed"
	}
	if reason != "" {
		s.oidcRefused(ctx, refusal.because(reason))
		return "", 0, fmt.Errorf("%w: %s", ErrOIDCRejected, reason)
	}
	u, err := s.signedIn(ctx, l.Provider, federatedIdentity{source: domain.SourceSAML, accounts: l.Provider, subject: l.Subject, display: l.DisplayName, announced: l.Subject}, l.Roles)
	if err == nil {
		// The provider's second factor is its own, as in OIDC (ADR-0243 rule 11).
		token, expiresIn, err = s.issueWith(ctx, u, l.Roles, ActionLogin, false, map[string]string{"application": l.Application})
	}
	if reason := loginRefusal(err); reason != "" {
		s.oidcRefused(ctx, refusal.because(reason))
		return "", 0, ErrOIDCRejected
	}
	return token, expiresIn, err
}

// SAMLCertificateWarning is how long before its end a certificate is said to end.
const SAMLCertificateWarning = 30 * 24 * time.Hour

// WarnSAMLCertificate says when the last certificate of a provider is over, or nearly.
func WarnSAMLCertificate(id string, end, now time.Time) {
	switch {
	case !now.Before(end):
		log.Printf("authentication: WARNING saml %q: its last certificate ended on %s: every login with it is refused until certificate_file holds the new one", id, end.Format(time.DateOnly))
	case end.Sub(now) < SAMLCertificateWarning:
		log.Printf("authentication: WARNING saml %q: its last certificate ends on %s: put the provider's next one in next_certificate_file before then", id, end.Format(time.DateOnly))
	}
}
