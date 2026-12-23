package application_test

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
)

// discoverService: two providers, "corp" (example.com, example.org; Admin UI and portal) and
// "partners" (partner.example; Admin UI only), and a local account named like a corp address.
func discoverService(t *testing.T) (*application.AuthenticationService, *fakeProvider, *infrastructure.InMemoryStore) {
	t.Helper()
	key, _ := infrastructure.GenerateSigningKey()
	store := infrastructure.NewInMemoryStore()
	corp := &fakeProvider{attempts: map[string][2]string{}, portal: true}
	partners := &fakeProvider{attempts: map[string][2]string{}}
	entries := []application.OIDCEntry{
		{ID: "corp", Label: "Corp", Provider: corp, Roles: application.RoleMap{"g": {"r"}}, Domains: []string{"example.com", "example.org"}},
		{ID: "partners", Label: "Partners", Provider: partners, Roles: application.RoleMap{"g": {"r"}}, Domains: []string{"partner.example", "work.example"}},
	}
	if err := application.ValidateOIDCDomains(entries); err != nil {
		t.Fatal(err)
	}
	svc := application.NewAuthenticationService(store, infrastructure.Argon2Hasher{}, infrastructure.NewTokenIssuer(key), time.Hour).
		WithOIDCProviders(entries, store)
	return svc, corp, store
}

func TestDiscover_ADeclaredDomainIsOrientedToItsProvider_AnythingElseToThePassword(t *testing.T) {
	svc, _, _ := discoverService(t)
	for _, c := range []struct {
		identifier, app, method, provider string
	}{
		{"alice@example.com", application.ApplicationAdminUI, "oidc", "corp"},
		{"Alice@EXAMPLE.ORG", application.ApplicationAdminUI, "oidc", "corp"}, // the domain in lowercase
		{"bob@partner.example", application.ApplicationAdminUI, "oidc", "partners"},
		{"a@b@example.com", application.ApplicationAdminUI, "oidc", "corp"},       // the last @ separates
		{"alice@sub.example.com", application.ApplicationAdminUI, "password", ""}, // no implicit subdomain
		{"alice@example.com.evil", application.ApplicationAdminUI, "password", ""},
		{"alice@xample.com", application.ApplicationAdminUI, "password", ""},
		{"alice", application.ApplicationAdminUI, "password", ""},
		{"@example.com", application.ApplicationAdminUI, "password", ""}, // no local part
		{"alice@", application.ApplicationAdminUI, "password", ""},
		{"", application.ApplicationAdminUI, "password", ""},
		{"bob@WORK.example", application.ApplicationAdminUI, "oidc", "partners"},
		{"bob@wor\u212a.example", application.ApplicationAdminUI, "password", ""}, // U+212A KELVIN SIGN is not 'k'
		// partners has no return URL for the portal: starting there would be a 404.
		{"bob@partner.example", application.ApplicationUserPortal, "password", ""},
		{"alice@example.com", application.ApplicationUserPortal, "oidc", "corp"},
	} {
		got, err := svc.Discover(c.identifier, c.app)
		if err != nil || got.Method != c.method || got.Provider != c.provider {
			t.Errorf("Discover(%q, %s) = %+v %v, want %s %q", c.identifier, c.app, got, err, c.method, c.provider)
		}
	}
}

// The answer never depends on an account (ADR-0180 §2): a name that exists and one that does
// not are answered alike. Discover takes no context: it has no store to read.
func TestDiscover_TheAnswerDoesNotDependOnAnyAccount(t *testing.T) {
	svc, _, _ := discoverService(t)
	for _, name := range []string{"alice@example.com", "alice@elsewhere.example"} {
		if _, err := svc.CreateUser(context.Background(), "admin-cli", name, "", "a-long-enough-passphrase", []string{"r"}); err != nil {
			t.Fatal(err)
		}
	}
	exists, _ := svc.Discover("alice@example.com", application.ApplicationAdminUI)
	absent, _ := svc.Discover("nobody@example.com", application.ApplicationAdminUI)
	if exists != absent {
		t.Fatalf("an account that exists is answered %+v, one that does not %+v", exists, absent)
	}
	localExists, _ := svc.Discover("alice@elsewhere.example", application.ApplicationAdminUI)
	localAbsent, _ := svc.Discover("nobody@elsewhere.example", application.ApplicationAdminUI)
	if localExists != localAbsent {
		t.Fatalf("outside the declared domains too: %+v and %+v", localExists, localAbsent)
	}
}

func TestDiscover_TooLongAnIdentifierOrAnUnknownApplicationIsRefused(t *testing.T) {
	svc, _, _ := discoverService(t)
	long := strings.Repeat("a", 245) + "@example.com" // 257 bytes
	if _, err := svc.Discover(long, application.ApplicationAdminUI); !errors.Is(err, application.ErrIdentifierTooLong) {
		t.Fatalf("257 bytes: %v", err)
	}
	if got, err := svc.Discover(long[1:], application.ApplicationAdminUI); err != nil || got.Method != "oidc" {
		t.Fatalf("256 bytes: %+v %v", got, err)
	}
	if _, err := svc.Discover("alice@example.com", "console"); !errors.Is(err, application.ErrUnknownApplication) {
		t.Fatalf("unknown application: %v", err)
	}
}

func TestDiscover_WithoutDeclaredDomainsEverythingIsPassword(t *testing.T) {
	svc, _, _, _, _ := oidcService(t)
	if got, err := svc.Discover("alice@example.com", application.ApplicationAdminUI); err != nil || got.Method != "password" {
		t.Fatalf("%+v %v", got, err)
	}
	key, _ := infrastructure.GenerateSigningKey()
	off := application.NewAuthenticationService(infrastructure.NewInMemoryStore(), infrastructure.Argon2Hasher{}, infrastructure.NewTokenIssuer(key), time.Hour)
	if got, err := off.Discover("alice@example.com", application.ApplicationAdminUI); err != nil || got.Method != "password" {
		t.Fatalf("no provider at all: %+v %v", got, err)
	}
}

func TestValidateOIDCDomains_RefusesWhatCouldOrientTheWrongUsers(t *testing.T) {
	ok := func(id string, d ...string) application.OIDCEntry { return application.OIDCEntry{ID: id, Domains: d} }
	if err := application.ValidateOIDCDomains([]application.OIDCEntry{ok("a", "example.com", "xn--bcher-kva.example"), ok("b", "a-b.example.org")}); err != nil {
		t.Fatalf("valid domains refused: %v", err)
	}
	many := make([]string, 33)
	for i := range many {
		many[i] = strings.Repeat("a", i+1) + ".example"
	}
	for name, entries := range map[string][]application.OIDCEntry{
		"wildcard":          {ok("a", "*.example.com")},
		"uppercase":         {ok("a", "Example.com")},
		"unicode":           {ok("a", "bücher.example")},
		"single label":      {ok("a", "localhost")},
		"trailing dot":      {ok("a", "example.com.")},
		"empty label":       {ok("a", "example..com")},
		"leading hyphen":    {ok("a", "-example.com")},
		"empty":             {ok("a", "")},
		"blank":             {ok("a", " example.com")},
		"at sign":           {ok("a", "alice@example.com")},
		"twice, one":        {ok("a", "example.com", "example.com")},
		"twice, two":        {ok("a", "example.com"), ok("b", "example.com")},
		"33 for a provider": {ok("a", many...)},
		"label of 64 bytes": {ok("a", strings.Repeat("a", 64)+".example")},
	} {
		if err := application.ValidateOIDCDomains(entries); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := application.ValidateOIDCDomains([]application.OIDCEntry{ok("a", many[:32]...)}); err != nil {
		t.Fatalf("32 domains refused: %v", err)
	}
}

func TestParseDomainList(t *testing.T) {
	got, err := application.ParseDomainList(" example.com , example.org")
	if err != nil || strings.Join(got, "|") != "example.com|example.org" {
		t.Fatalf("%v %v", got, err)
	}
	if got, err := application.ParseDomainList(""); err != nil || got != nil {
		t.Fatalf("unset: %v %v", got, err)
	}
	if _, err := application.ParseDomainList("example.com,,example.org"); err == nil {
		t.Fatal("an empty item accepted")
	}
}

// The hint goes to the provider as typed; a hint over 256 bytes or with a control character is
// refused before an attempt is kept.
func TestStartOIDCHinted_TheHintReachesTheProvider_BoundedAndClean(t *testing.T) {
	svc, corp, _ := discoverService(t)
	u, err := svc.StartOIDCHinted(context.Background(), "corp", application.ApplicationAdminUI, "alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ := url.Parse(u)
	if got := corp.hints[parsed.Query().Get("state")]; got != "alice@example.com" {
		t.Fatalf("hint %q", got)
	}
	if _, err := svc.StartOIDCFor(context.Background(), "corp", application.ApplicationAdminUI); err != nil {
		t.Fatal(err)
	}
	before := len(corp.attempts)
	for _, bad := range []string{strings.Repeat("a", 257), "alice\n@example.com", "alice\x00", "alice\x7f"} {
		if _, err := svc.StartOIDCHinted(context.Background(), "corp", application.ApplicationAdminUI, bad); !errors.Is(err, application.ErrBadLoginHint) {
			t.Errorf("hint %q: %v", bad, err)
		}
	}
	if len(corp.attempts) != before {
		t.Fatal("a refused hint reached the provider")
	}
	if _, err := svc.StartOIDCHinted(context.Background(), "corp", application.ApplicationAdminUI, strings.Repeat("a", 256)); err != nil {
		t.Fatalf("256 bytes refused: %v", err)
	}
}
