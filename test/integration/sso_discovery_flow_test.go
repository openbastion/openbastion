package integration_test

// ADR-0180 on real processes: an Authentication Service whose OIDC provider declares a domain,
// behind a real Gateway. An identifier of that domain is oriented to the provider, any other to
// the password — the same whether an account holds the name or not; the start passes the
// identifier on as login_hint; the identifier typed is written nowhere; a declaration that is not
// one stops the service.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSSODiscovery_ADeclaredDomainIsOrientedToItsProvider_ThroughTheGateway(t *testing.T) {
	root := repoRoot(t)
	authnBin := buildBinary(t, root, "./services/access/authentication/cmd/authentication", "authentication-discover")
	gatewayBin := buildBinary(t, root, "./services/access/api-gateway/cmd/api-gateway", "api-gateway-discover")
	const clientID, secret = "openbastion-it", "client-secret-it-0123456789"
	idp := startTestIdP(t, clientID, secret)
	conf := t.TempDir()
	roleMap := filepath.Join(conf, "roles.json")
	if err := os.WriteFile(roleMap, []byte(`{"dbas": ["dba"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	base := []string{"SKIP_DEMO_SEED=1", "AUDIT_URL=" + auditSinkURL()}
	oidc := []string{"OIDC_ISSUER=" + idp.srv.URL, "OIDC_CLIENT_ID=" + clientID, "OIDC_CLIENT_SECRET=" + secret,
		"OIDC_REDIRECT_URL=http://127.0.0.1:5173/oidc/callback", "OIDC_ROLE_MAP_FILE=" + roleMap}
	with := func(parts ...[]string) []string {
		var out []string
		for _, p := range parts {
			out = append(out, p...)
		}
		return out
	}

	t.Run("a declaration that is not one stops the service", func(t *testing.T) {
		entry := func(id, issuer, domains string) string {
			return fmt.Sprintf(`{"id": %q, "label": %q, "issuer": %q, "client_id": "c", "client_secret_file": "/s", "redirect_url": "https://ob.example/ui/", "role_map_file": %q, "domains": [%s]}`,
				id, id, issuer, roleMap, domains)
		}
		file := writeFile(t, conf, "providers.json", `{"oidc": [`+entry("a", "https://a.example", `"example.com"`)+`, `+entry("b", "https://b.example", `"example.com"`)+`]}`, 0o644)
		for name, c := range map[string]struct {
			env  []string
			want string
		}{
			"OIDC_DOMAINS, OIDC off":         {[]string{"OIDC_DOMAINS=example.com"}, "OIDC_DOMAINS is set, and OIDC is off"},
			"a wildcard":                     {with(oidc, []string{"OIDC_DOMAINS=*.example.com"}), "OIDC_DOMAINS"},
			"an empty item":                  {with(oidc, []string{"OIDC_DOMAINS=example.com,,example.org"}), "OIDC_DOMAINS"},
			"the same domain, two providers": {[]string{"IDENTITY_PROVIDERS_FILE=" + file}, "declared twice"},
			"OIDC_DOMAINS beside the file":   {[]string{"IDENTITY_PROVIDERS_FILE=" + file, "OIDC_DOMAINS=example.com"}, "OIDC_DOMAINS"},
		} {
			out := runUntilExit(t, root, authnBin, with(base, []string{"PORT=19687"}, c.env)...)
			if !strings.Contains(out, c.want) || !strings.Contains(out, "refusing to start") {
				t.Fatalf("%s: want a refusal saying %q, got:\n%s", name, c.want, out)
			}
		}
	})

	authn := startService(t, root, authnBin, "19685", with(base, oidc, []string{"OIDC_DOMAINS=example.com, example.org"})...)
	gateway := startService(t, root, gatewayBin, "19686", "AUTHENTICATION_URL="+authn.baseURL, "CLIENT_LOGIN_BURST=100")
	if !strings.Contains(authn.out.String(), "2 domain(s) oriented to it") {
		t.Fatalf("the start does not say the domains:\n%s", authn.out.String())
	}
	local := fmt.Sprintf("alice-%d@example.com", time.Now().UnixNano())
	if s, out := postJSONTo(t, authn.baseURL+"/auth/v1/users", map[string]any{"username": local, "displayName": "Alice", "password": "pw-right-0123", "roles": []string{"dba"}}); s != http.StatusCreated {
		t.Fatalf("create: %d %v", s, out)
	}
	discover := func(identifier string) (int, string) {
		t.Helper()
		raw, _ := json.Marshal(map[string]string{"identifier": identifier})
		resp, err := http.Post(gateway.baseURL+"/auth/discover", "application/json", strings.NewReader(string(raw)))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ = io.ReadAll(resp.Body)
		return resp.StatusCode, strings.TrimSpace(string(raw))
	}

	oriented := `{"method":"oidc","provider":""}`
	for identifier, want := range map[string]string{
		local:                     oriented, // an account holds this name
		"nobody@example.com":      oriented, // none does: the same answer
		"Bob@EXAMPLE.ORG":         oriented,
		"alice@sub.example.com":   `{"method":"password"}`,
		"alice@elsewhere.example": `{"method":"password"}`,
		"alice":                   `{"method":"password"}`,
	} {
		if s, got := discover(identifier); s != http.StatusOK || got != want {
			t.Errorf("%s: %d %s, want %s", identifier, s, got, want)
		}
	}
	if s, _ := discover(strings.Repeat("a", 245) + "@example.com"); s != http.StatusBadRequest {
		t.Errorf("257 bytes: %d, want 400", s)
	}
	// Nothing imposed: the local account named like a declared address still logs in by password.
	if s, out := postJSONTo(t, gateway.baseURL+"/auth/login", map[string]any{"username": local, "password": "pw-right-0123"}); s != http.StatusOK {
		t.Fatalf("password login of %s: %d %v", local, s, out)
	}

	// The start carries the identifier to the provider as login_hint, bounded.
	s, started := postJSONTo(t, gateway.baseURL+"/auth/oidc/start", map[string]any{"loginHint": "nobody@example.com"})
	authorize, _ := started["authorizationUrl"].(string)
	u, err := url.Parse(authorize)
	if s != http.StatusOK || err != nil || u.Query().Get("login_hint") != "nobody@example.com" || !strings.HasPrefix(authorize, idp.srv.URL+"/authorize?") {
		t.Fatalf("start: %d %q", s, authorize)
	}
	if s, _ := postJSONTo(t, gateway.baseURL+"/auth/oidc/start", map[string]any{"loginHint": strings.Repeat("a", 257)}); s != http.StatusBadRequest {
		t.Fatalf("a hint of 257 bytes: %d, want 400", s)
	}

	// The identifier typed is written in no journal (it may be a password in the wrong field).
	const typed = "Correct-Horse-Battery-Staple@example.com"
	if s, got := discover(typed); s != http.StatusOK || got != oriented {
		t.Fatalf("%d %s", s, got)
	}
	if s, _ := discover("Correct-Horse-Battery-Staple-" + strings.Repeat("x", 250)); s != http.StatusBadRequest {
		t.Fatalf("a refused discovery: %d", s)
	}
	for name, out := range map[string]string{"authentication": authn.out.String(), "gateway": gateway.out.String()} {
		if strings.Contains(out, "Correct-Horse-Battery-Staple") {
			t.Fatalf("the %s journal holds the identifier typed:\n%s", name, out)
		}
	}
}
