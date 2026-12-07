package interfaces

// ADR-0180: the internal discovery route answers 200 with the method, the provider present with
// "oidc" only (even the empty ID of the OIDC_* variables), 400 beyond 256 bytes; the start passes
// loginHint to the provider and refuses a hint that is not one.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
)

type hintProvider struct{ hint string }

func (p *hintProvider) AuthorizeURL(state, _, _, _, loginHint string) string {
	p.hint = loginHint
	return "https://idp.example/authorize?" + url.Values{"state": {state}}.Encode()
}
func (p *hintProvider) Exchange(context.Context, string, string, string) (string, error) {
	return "", application.ErrOIDCRejected
}
func (p *hintProvider) VerifyIDToken(context.Context, string, string) (application.OIDCIdentity, error) {
	return application.OIDCIdentity{}, application.ErrOIDCRejected
}
func (p *hintProvider) Applications() []string { return []string{application.ApplicationAdminUI} }

func discoverServer(t *testing.T, id string) (*hintProvider, *httptest.Server) {
	t.Helper()
	store := infrastructure.NewInMemoryStore()
	key, _ := infrastructure.GenerateSigningKey()
	p := &hintProvider{}
	svc := application.NewAuthenticationService(store, infrastructure.Argon2Hasher{}, infrastructure.NewTokenIssuer(key), time.Hour).
		WithOIDCProviders([]application.OIDCEntry{{ID: id, Provider: p, Roles: application.RoleMap{"g": {"r"}}, Domains: []string{"example.com"}}}, store)
	ts := httptest.NewServer(NewHTTPServer(svc).Routes())
	t.Cleanup(ts.Close)
	return p, ts
}

func TestDiscoverHTTP_TheMethodAndOnlyWithOIDCTheProvider(t *testing.T) {
	_, base := discoverServer(t, "corp")
	for body, want := range map[string]string{
		`{"identifier":"alice@example.com"}`:                             `{"method":"oidc","provider":"corp"}`,
		`{"identifier":"alice@example.org"}`:                             `{"method":"password"}`,
		`{"identifier":"alice"}`:                                         `{"method":"password"}`,
		`{"identifier":"alice@example.com","application":"user-portal"}`: `{"method":"password"}`, // not offered there
	} {
		resp, got := post(t, base, "/auth/v1/discover", body)
		if resp.StatusCode != http.StatusOK || strings.TrimSpace(got) != want || resp.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %d %s (Cache-Control %q), want 200 %s", body, resp.StatusCode, got, resp.Header.Get("Cache-Control"), want)
		}
	}
	for _, body := range []string{`{"identifier":"` + strings.Repeat("a", 257) + `"}`, `{"identifier":"a","application":"console"}`, `not json`} {
		if resp, _ := post(t, base, "/auth/v1/discover", body); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%.40s: %d, want 400", body, resp.StatusCode)
		}
	}
}

// The provider of the OIDC_* variables has the ID "": the answer still names it, so the page
// starts at it.
func TestDiscoverHTTP_TheVariablesProviderIsNamedByItsEmptyID(t *testing.T) {
	_, base := discoverServer(t, "")
	resp, got := post(t, base, "/auth/v1/discover", `{"identifier":"alice@example.com"}`)
	var out map[string]any
	_ = json.Unmarshal([]byte(got), &out)
	if p, present := out["provider"]; resp.StatusCode != http.StatusOK || out["method"] != "oidc" || !present || p != "" {
		t.Fatalf("%d %s", resp.StatusCode, got)
	}
}

func TestOIDCStartHTTP_TheLoginHintReachesTheProvider_AndABadOneIs400(t *testing.T) {
	p, base := discoverServer(t, "corp")
	if resp, got := post(t, base, "/auth/v1/oidc/start", `{"provider":"corp","loginHint":"alice@example.com"}`); resp.StatusCode != http.StatusOK || p.hint != "alice@example.com" {
		t.Fatalf("%d %s, hint %q", resp.StatusCode, got, p.hint)
	}
	p.hint = "untouched"
	if resp, _ := post(t, base, "/auth/v1/oidc/start", `{"provider":"corp","loginHint":"`+strings.Repeat("a", 257)+`"}`); resp.StatusCode != http.StatusBadRequest || p.hint != "untouched" {
		t.Fatalf("a 257-byte hint: %d, provider reached with %q", resp.StatusCode, p.hint)
	}
}
