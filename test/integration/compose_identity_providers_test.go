package integration_test

// An identity provider on a Docker Compose installation, as deploy/docker-compose/README.md adds it: the rehearsal of
// docs/administration/identity-provider-trial.md, with a real Keycloak to sign in and SCIM requests in the form that
// Entra ID documents.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
)

var scimPerson = regexp.MustCompile(`person_[0-9a-f]{16}`)

func TestCompose_AnIdentityProviderAddedToAnInstallation(t *testing.T) {
	if os.Getenv("COMPOSE_TEST") == "" {
		t.Skip("COMPOSE_TEST not set — skipping the docker-compose test (it builds and starts the whole stack)")
	}
	s := newComposeStack(t, "obcompose-identity", 19953, 18925, "identity-providers", "none") // the port of samlGateway
	s.up()
	public := func(method, path, bearer, body string) (int, string) {
		t.Helper()
		req, err := http.NewRequest(method, samlGateway+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/scim+json")
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(raw)
	}
	if status, answer := public(http.MethodGet, "/auth/saml", "", ""); strings.Contains(answer, "corp") {
		t.Fatalf("a provider before its file: %d %s", status, answer)
	}

	keycloak := startKeycloak(t, "19954", map[string]string{"corp": samlRealm("corp", "corp")})
	const inside = "/etc/openbastion/identity/"
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil { // read by the user of the container
		t.Fatal(err)
	}
	writeFile(t, dir, "idp.pem", realmCertificate(t, keycloak, "corp"), 0o644)
	writeFile(t, dir, "roles.json", `{"dbas": ["dba"]}`, 0o644)
	writeFile(t, dir, "providers.json", fmt.Sprintf(`{"saml": [{"id": "corp", "label": "Corp", "entity_id": "%[1]s/realms/corp", "sso_url": "%[1]s/realms/corp/protocol/saml",
 "certificate_file": "%[2]sidp.pem", "sp_entity_id": "%[3]s/corp", "acs_url": "%[3]s/auth/saml/corp/acs", "groups_attribute": "groups", "role_map_file": "%[2]sroles.json", "scim": {}}]}`, keycloak, inside, samlGateway), 0o644)
	s.addFile("IDENTITY_PROVIDERS_DIR=" + dir + "\n")

	secret := shownSecret.FindString(s.run("", "run", "--rm", "-T", "cli", "scim", "create-token", "-authn", "unix:///run/openbastion/authentication/internal.sock", "-provider", "corp", "-days", "7"))
	if secret == "" {
		t.Fatal("no SCIM secret shown")
	}
	tab := newSAMLTab(t, "secret-of-tab-compose-0123456789-0123")
	action, response := tab.signIn(t, "corp", "admin-ui", "alice")
	_, code, refused := tab.post(t, action, response)
	if code == "" {
		t.Fatalf("the login is refused: %q", refused)
	}
	status, answer := finishSAML(t, code, "admin-ui", tab.secret)
	if status != http.StatusOK {
		t.Fatalf("finish: %d %s", status, answer)
	}
	account, roles := tokenClaims(t, answer)
	subject, ok := strings.CutPrefix(account, "saml:corp:")
	if !ok || len(roles) != 1 || roles[0] != "dba" {
		t.Fatalf("account %q, roles %v", account, roles)
	}
	var signedIn struct{ AccessToken string }
	_ = json.Unmarshal([]byte(answer), &signedIn)
	token := signedIn.AccessToken
	if status, answer := public(http.MethodGet, "/me/accounts", token, ""); status != http.StatusOK {
		t.Fatalf("/me/accounts: %d %s", status, answer)
	}

	status, answer = public(http.MethodPost, "/scim/v2/Users", secret, fmt.Sprintf(`{"schemas": ["urn:ietf:params:scim:schemas:core:2.0:User"], "externalId": %q, "userName": "alice@example.test", "active": true}`, subject))
	id := scimPerson.FindString(answer)
	if status != http.StatusCreated || id == "" {
		t.Fatalf("announced: %d %s", status, answer)
	}
	if status, _ := public(http.MethodGet, "/me/accounts", token, ""); status != http.StatusOK {
		t.Fatalf("an announcement cut her: %d", status)
	}
	if status, answer := public(http.MethodPatch, "/scim/v2/Users/"+id, secret, `{"schemas": ["urn:ietf:params:scim:api:messages:2.0:PatchOp"], "Operations": [{"op": "Replace", "path": "active", "value": "False"}]}`); status >= 300 {
		t.Fatalf("her departure: %d %s", status, answer)
	}
	if status, answer := public(http.MethodGet, "/me/accounts", token, ""); status != http.StatusUnauthorized {
		t.Fatalf("gone, and still in: %d %s", status, answer)
	}
}
