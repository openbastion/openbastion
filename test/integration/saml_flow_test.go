package integration_test

// ADR-0243 across real processes: a real Keycloak (pinned by digest), the Authentication Service
// under PostgreSQL, a real Gateway, and a browser reduced to its cookies and its forms. The answer
// Keycloak signs signs its user in, once, in the tab that began; and each way to use it otherwise is
// refused and written to the audit.

import (
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// keycloakImage is Keycloak 26.5, pinned by the digest of its index.
const keycloakImage = "keycloak/keycloak:26.5@sha256:45ae20191531eb608ddb0b775d012b40d3e4f942697f3214694887dd7c108d13"

const samlGateway = "http://127.0.0.1:19953"

// samlRealm is a realm with one SAML client per provider entry, as its administrator would make it:
// Keycloak's own defaults, but for what the guide asks for. Its people have several roles, so that
// it writes the attribute Role once for each, as it does by default.
func samlRealm(realm string, entries ...string) string {
	var clients []string
	for _, id := range entries {
		clients = append(clients, fmt.Sprintf(`{"clientId": "%[1]s/%[2]s", "protocol": "saml", "enabled": true, "redirectUris": ["%[1]s/auth/saml/%[2]s/acs"], "frontchannelLogout": true,
"attributes": {"saml.assertion.signature": "true", "saml.server.signature": "true", "saml.client.signature": "false", "saml.signature.algorithm": "RSA_SHA256", "saml.authnstatement": "true",
 "saml.force.post.binding": "true", "saml_force_name_id_format": "true", "saml_name_id_format": "persistent", "saml_assertion_consumer_url_post": "%[1]s/auth/saml/%[2]s/acs"},
"protocolMappers": [{"name": "groups", "protocol": "saml", "protocolMapper": "saml-group-membership-mapper", "config": {"attribute.name": "groups", "attribute.nameformat": "Basic", "single": "true", "full.path": "false"}},
 {"name": "name", "protocol": "saml", "protocolMapper": "saml-user-property-mapper", "config": {"user.attribute": "firstName", "attribute.name": "displayName", "attribute.nameformat": "Basic"}}]}`, samlGateway, id))
	}
	user := func(name, first, group string) string {
		return fmt.Sprintf(`{"username": %q, "enabled": true, "firstName": %q, "lastName": "Test", "email": "%s@example.test", "emailVerified": true, "groups": [%q], "realmRoles": ["offline_access", "uma_authorization", "engineer"], "credentials": [{"type": "password", "value": "kc-password-1", "temporary": false}]}`, name, first, name, group)
	}
	return fmt.Sprintf(`{"realm": %q, "enabled": true, "sslRequired": "none", "roles": {"realm": [{"name": "engineer"}, {"name": "offline_access"}, {"name": "uma_authorization"}]}, "groups": [{"name": "dbas"}, {"name": "others"}], "users": [%s, %s], "clients": [%s]}`,
		realm, user("alice", "Alice", "/dbas"), user("bob", "Bob", "/others"), strings.Join(clients, ","))
}

// startKeycloak runs one Keycloak with the realms given, and returns its address.
func startKeycloak(t *testing.T, port string, realms map[string]string) string {
	t.Helper()
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not installed — skipping the test against a real SAML provider")
	}
	name := fmt.Sprintf("ob-test-keycloak-%s-%d", port, time.Now().UnixNano())
	args := []string{"run", "-d", "--rm", "--name", name, "-p", "127.0.0.1:" + port + ":8080"}
	dir := t.TempDir()
	for realm, content := range realms {
		args = append(args, "-v", writeFile(t, dir, realm+".json", content, 0o644)+":/opt/keycloak/data/import/"+realm+".json:ro")
	}
	if out, err := exec.Command("docker", append(args, keycloakImage, "start-dev", "--import-realm")...).CombinedOutput(); err != nil {
		t.Fatalf("docker run keycloak: %v\n%s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", name).Run() })
	base := "http://127.0.0.1:" + port
	for realm := range realms {
		waitUntil(t, 180*time.Second, "Keycloak realm "+realm, func() bool {
			resp, err := http.Get(base + "/realms/" + realm + "/protocol/saml/descriptor")
			if err != nil {
				return false
			}
			resp.Body.Close()
			return resp.StatusCode == http.StatusOK
		})
	}
	return base
}

var (
	descriptorCertificate = regexp.MustCompile(`<ds:X509Certificate>([^<]+)</ds:X509Certificate>`)
	formAction            = regexp.MustCompile(`(?i)<form[^>]*action="([^"]+)"`)
	samlResponseField     = regexp.MustCompile(`(?i)name="SAMLResponse"\s+value="([^"]+)"`)
)

// realmCertificate is the signing certificate a realm publishes, in PEM.
func realmCertificate(t *testing.T, keycloak, realm string) string {
	t.Helper()
	resp, err := http.Get(keycloak + "/realms/" + realm + "/protocol/saml/descriptor")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	m := descriptorCertificate.FindSubmatch(body)
	if m == nil {
		t.Fatalf("no certificate in the descriptor:\n%s", body)
	}
	return "-----BEGIN CERTIFICATE-----\n" + string(m[1]) + "\n-----END CERTIFICATE-----\n"
}

// samlTab is one tab: its secret, and the cookies of its browser.
type samlTab struct {
	secret string
	client *http.Client
}

func newSAMLTab(t *testing.T, secret string) samlTab {
	jar, _ := cookiejar.New(nil)
	return samlTab{secret, &http.Client{Jar: jar, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// signIn begins at the Gateway, signs in at Keycloak, and returns the form it has the browser post.
func (tab samlTab) signIn(t *testing.T, provider, application, user string) (action, response string) {
	t.Helper()
	sum := sha256.Sum256([]byte(tab.secret))
	status, out := postJSONTo(t, samlGateway+"/auth/saml/start", map[string]string{"provider": provider, "application": application, "browserChallenge": base64.RawURLEncoding.EncodeToString(sum[:])})
	if status != http.StatusOK {
		t.Fatalf("start: %d %v", status, out)
	}
	page := tab.read(t, func() (*http.Response, error) { return tab.client.Get(out["authorizationUrl"].(string)) })
	m := formAction.FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("no login form at Keycloak:\n%s", page)
	}
	page = tab.read(t, func() (*http.Response, error) {
		return tab.client.PostForm(html.UnescapeString(m[1]), url.Values{"username": {user}, "password": {"kc-password-1"}})
	})
	a, r := formAction.FindStringSubmatch(page), samlResponseField.FindStringSubmatch(page)
	if a == nil || r == nil {
		t.Fatalf("Keycloak answered no SAML form:\n%s", page)
	}
	return html.UnescapeString(a[1]), html.UnescapeString(r[1])
}

func (tab samlTab) read(t *testing.T, do func() (*http.Response, error)) string {
	t.Helper()
	resp, err := do()
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("Keycloak: %s\n%s", resp.Status, body)
	}
	return string(body)
}

// post is the browser posting the form: the page it is sent back to, its code and its error.
func (tab samlTab) post(t *testing.T, action, response string) (page, code, refused string) {
	t.Helper()
	resp, err := tab.client.PostForm(action, url.Values{"SAMLResponse": {response}, "RelayState": {"https://evil.example/"}})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("the Gateway answered %s: %s", resp.Status, body)
	}
	if strings.Contains(string(body), "evil") || strings.Contains(resp.Header.Get("Location"), "evil") {
		t.Fatal("the return address came from the request")
	}
	loc, err := resp.Location()
	if err != nil {
		t.Fatal(err)
	}
	return loc.Path, loc.Query().Get("code"), loc.Query().Get("error")
}

func finishSAML(t *testing.T, code, application, secret string) (int, string) {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"code": code, "application": application, "browserSecret": secret})
	resp, err := http.Post(samlGateway+"/auth/saml/finish", "application/json", strings.NewReader(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func TestPostgresFlow_SAMLLoginWithARealKeycloak(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set — skipping PostgreSQL-backed integration test (see /NOTES_SANDBOX.md)")
	}
	run := fmt.Sprint(time.Now().UnixNano())
	corp, partner := "corp-"+run, "partner-"+run
	keycloak := startKeycloak(t, "19950", map[string]string{"corp": samlRealm("corp", corp), "partner": samlRealm("partner", partner)})
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	t.Cleanup(func() { forgetIssuerBindings(t, db, corp, partner) })

	root := repoRoot(t)
	auditBin := buildBinary(t, root, "./services/recording-audit/audit-service/cmd/audit-service", "audit-service-243")
	authnBin := buildBinary(t, root, "./services/access/authentication/cmd/authentication", "authentication-243")
	gatewayBin := buildBinary(t, root, "./services/access/api-gateway/cmd/api-gateway", "api-gateway-243")
	conf := t.TempDir()
	roles := writeFile(t, conf, "roles.json", `{"dbas": ["dba"]}`, 0o644)
	entry := func(id, realm string, portal bool) string {
		return fmt.Sprintf(`{"id": %q, "label": %q, "entity_id": "%s/realms/%s", "sso_url": "%[3]s/realms/%[4]s/protocol/saml", "certificate_file": %[5]q, "sp_entity_id": "%[6]s/%[1]s", "acs_url": "%[6]s/auth/saml/%[1]s/acs", "groups_attribute": "groups", "name_attribute": "displayName", "role_map_file": %[7]q, "user_portal": %[8]v}`,
			id, realm, keycloak, realm, writeFile(t, conf, realm+".pem", realmCertificate(t, keycloak, realm), 0o644), samlGateway, roles, portal)
	}
	providers := writeFile(t, conf, "providers.json", `{"saml": [`+entry(corp, "corp", true)+`, `+entry(partner, "partner", false)+`]}`, 0o644)
	audit := startService(t, root, auditBin, "19951")
	spy := startAuditSpy(t, audit.baseURL)
	authn := startService(t, root, authnBin, "19952", "DATABASE_URL="+dsn, "TOKEN_SIGNING_KEY_HEX="+testKMSKeyHex(t), "SKIP_DEMO_SEED=1", "AUDIT_URL="+spy.baseURL, "IDENTITY_PROVIDERS_FILE="+providers)
	gatewayEnv := []string{"AUTHENTICATION_URL=" + authn.baseURL, "CLIENT_LOGIN_BURST=100", "CLIENT_REQUEST_BURST=1000"}
	adminUI, portal, chrome := filepath.Join(root, "web", "admin-ui", "dist"), filepath.Join(root, "web", "user-portal", "dist"), findChrome()
	built := fileExists(filepath.Join(adminUI, "index.html")) && fileExists(filepath.Join(portal, "index.html"))
	if built {
		gatewayEnv = append(gatewayEnv, "ADMIN_UI_DIR="+adminUI, "USER_PORTAL_DIR="+portal)
	}
	startService(t, root, gatewayBin, "19953", gatewayEnv...)

	refusedFor := func(t *testing.T, reason string) {
		t.Helper()
		waitUntil(t, 10*time.Second, "the refusal "+reason+" in the audit", func() bool {
			spy.mu.Lock()
			defer spy.mu.Unlock()
			for _, e := range spy.events {
				if e.Action == "auth.login_refused" && e.Details["identity_source"] == "saml" && e.Details["reason"] == reason {
					return true
				}
			}
			return false
		})
	}

	t.Run("each application signs in, and the account is the same", func(t *testing.T) {
		var accounts []string
		for application, page := range map[string]string{"admin-ui": "/ui/saml/callback", "user-portal": "/portal/saml/callback"} {
			tab := newSAMLTab(t, "secret-of-tab-"+application+"-0123456789")
			action, response := tab.signIn(t, corp, application, "alice")
			got, code, refused := tab.post(t, action, response)
			if got != page || code == "" || refused != "" {
				t.Fatalf("%s: sent to %s, code %q, error %q\n%s", application, got, code, refused, authn.out.String())
			}
			status, body := finishSAML(t, code, application, tab.secret)
			if status != http.StatusOK {
				t.Fatalf("finish: %d %s", status, body)
			}
			name, roles := tokenClaims(t, body)
			if len(roles) != 1 || roles[0] != "dba" {
				t.Fatalf("roles %v", roles)
			}
			accounts = append(accounts, name)
			if status, _ := finishSAML(t, code, application, tab.secret); status != http.StatusUnauthorized {
				t.Fatalf("the code served twice: %d", status)
			}
		}
		if accounts[0] != accounts[1] {
			t.Fatalf("two accounts for one person: %v", accounts)
		}
	})

	t.Run("a genuine answer used otherwise", func(t *testing.T) {
		tab := newSAMLTab(t, "secret-of-the-victims-tab-0123456789")
		action, response := tab.signIn(t, corp, "admin-ui", "alice")
		// Changed on the way.
		raw, _ := base64.StdEncoding.DecodeString(response)
		changed := strings.Replace(string(raw), ">Alice<", ">Mallo<", 1)
		if changed == string(raw) {
			t.Fatal("the test found nothing to change")
		}
		if _, code, refused := tab.post(t, action, base64.StdEncoding.EncodeToString([]byte(changed))); code != "" || refused != "refused" {
			t.Fatalf("changed: code %q, error %q", code, refused)
		}
		refusedFor(t, "signature_refused")
		// Posted to the other provider.
		if _, code, refused := tab.post(t, strings.Replace(action, corp, partner, 1), response); code != "" || refused != "refused" {
			t.Fatalf("to the other provider: code %q, error %q", code, refused)
		}
		// Neither burnt the request: the genuine one still passes, once.
		_, code, refused := tab.post(t, action, response)
		if code == "" {
			t.Fatalf("the genuine answer no longer passes: %q", refused)
		}
		if _, again, refused := tab.post(t, action, response); again != "" || refused != "refused" {
			t.Fatalf("replayed: code %q, error %q", again, refused)
		}
		refusedFor(t, "unknown_attempt")
		// Its code, in a link opened by someone else.
		if status, _ := finishSAML(t, code, "admin-ui", "secret-of-another-tab-0123456789"); status != http.StatusUnauthorized {
			t.Fatalf("another tab: %d", status)
		}
		refusedFor(t, "wrong_browser")
	})

	t.Run("nobody without a role", func(t *testing.T) {
		tab := newSAMLTab(t, "secret-of-bobs-tab-0123456789-0123")
		action, response := tab.signIn(t, corp, "user-portal", "bob")
		if page, code, refused := tab.post(t, action, response); page != "/portal/saml/callback" || code != "" || refused != "no_role" {
			t.Fatalf("%s code %q error %q", page, code, refused)
		}
		refusedFor(t, "no_role")
	})

	t.Run("a provider not offered to the portal", func(t *testing.T) {
		if status, out := postJSONTo(t, samlGateway+"/auth/saml/start", map[string]string{"provider": partner, "application": "user-portal", "browserChallenge": strings.Repeat("A", 43)}); status != http.StatusNotFound {
			t.Fatalf("%d %v", status, out)
		}
	})

	// The tab's secret lives in the page: only a browser shows that it survives the way to the provider.
	t.Run("in a real browser, from the button to the application", func(t *testing.T) {
		if chrome == "" || !built {
			t.Skip("no Chrome, or the applications are not built (make ui-build) — skipping the browser part")
		}
		says := func(text string) string {
			b, _ := json.Marshal(text)
			return fmt.Sprintf(`!!document.body && document.body.innerText.includes(%s)`, b)
		}
		offers := func(label string) string {
			return fmt.Sprintf(`[...document.querySelectorAll("button")].some((b) => b.innerText.trim() === "Se connecter avec %s")`, label)
		}
		through := func(t *testing.T, page *cdpPage, address, user string) {
			t.Helper()
			page.call("Page.navigate", map[string]any{"url": samlGateway + address})
			page.waitTrue("the provider's button", offers("corp"), 30*time.Second)
			if string(page.eval(offers("partner"))) == "true" && address == "/portal/" {
				t.Fatal("the portal offers a provider that is not its own")
			}
			page.clickButton("Se connecter avec corp")
			page.waitTrue("Keycloak's form", `!!document.querySelector("#username") && !!document.querySelector("#password")`, 30*time.Second)
			page.eval(fmt.Sprintf(`(() => { document.querySelector("#username").value = %q; document.querySelector("#password").value = "kc-password-1"; document.querySelector("#kc-login").click(); return true; })()`, user))
		}
		for address, inside := range map[string]string{"/ui/": `!!document.querySelector("nav button")`, "/portal/": says("Mon espace")} {
			t.Run(address, func(t *testing.T) {
				page := startHeadlessChrome(t, chrome)
				page.call("Emulation.setLocaleOverride", map[string]any{"locale": "fr-FR"})
				through(t, page, address, "alice")
				page.waitTrue("the application", inside, 30*time.Second)
				if left := string(page.eval(`location.search + JSON.stringify(sessionStorage) + JSON.stringify(localStorage)`)); strings.Contains(left, "code=") || strings.Contains(left, "federated-login") {
					t.Fatalf("left behind: %s", left)
				}

				bob := startHeadlessChrome(t, chrome)
				bob.call("Emulation.setLocaleOverride", map[string]any{"locale": "fr-FR"})
				through(t, bob, address, "bob")
				bob.waitTrue("why bob is refused", says("aucun de vos groupes"), 30*time.Second)
			})
		}
		t.Run("a return link sent to somebody else", func(t *testing.T) {
			tab := newSAMLTab(t, "secret-of-the-senders-tab-0123456789")
			action, response := tab.signIn(t, corp, "admin-ui", "alice")
			page, code, refused := tab.post(t, action, response)
			if code == "" {
				t.Fatalf("no code: %q", refused)
			}
			victim := startHeadlessChrome(t, chrome)
			victim.call("Page.navigate", map[string]any{"url": samlGateway + page + "?code=" + url.QueryEscape(code)})
			victim.waitTrue("the refusal", says("commencée dans cet onglet"), 30*time.Second)
			// Nothing was sent: the code still serves the tab that began.
			if status, body := finishSAML(t, code, "admin-ui", tab.secret); status != http.StatusOK {
				t.Fatalf("finish: %d %s", status, body)
			}
		})
	})
}
