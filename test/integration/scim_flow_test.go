package integration_test

// ADR-0244, on real processes over mutual TLS and PostgreSQL, through the public Gateway: a person
// their provider announces gone is out at the next request, with the Audit Service stopped, and their
// open session is cut; one who leaves a group loses what it was worth. And what a stolen secret is worth: it takes access away, and gives none.

import (
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/mtls/pki"
)

var shownSecret = regexp.MustCompile(`obscim_[A-Za-z0-9_-]{43}`)

func TestSCIM_ADepartureCutsEverything_WithTheAuditStopped_OverMutualTLS(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set — skipping PostgreSQL-backed integration test (see /NOTES_SANDBOX.md)")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	root, p := repoRoot(t), newTestPKI(t)
	bins := map[string]string{}
	for name, pkg := range map[string]string{
		"audit": "./services/recording-audit/audit-service/cmd/audit-service", "authz": "./services/access/authorization/cmd/authorization",
		"authn": "./services/access/authentication/cmd/authentication", "vault": "./services/vault/password-vault/cmd/password-vault",
		"broker": "./services/access/session-broker/cmd/session-broker", "gateway": "./services/access/api-gateway/cmd/api-gateway", "cli": "./cli/openbastion-cli",
	} {
		bins[name] = buildBinary(t, root, pkg, name+"-244")
	}
	const (
		auditURL  = "https://127.0.0.1:20361"
		authzURL  = "https://127.0.0.1:20362"
		authnURL  = "https://127.0.0.1:20363"
		vaultURL  = "https://127.0.0.1:20364"
		brokerURL = "https://127.0.0.1:20365"
	)
	run := fmt.Sprint(time.Now().UnixNano())
	corp, partner := "corp-"+run, "partner-"+run
	adminRole, vaultRole, dba, net, reader := "adm"+run, "vlt"+run, "dba"+run, "net"+run, "rdr"+run
	alice, accountID := "sub-alice-"+run, "acc_244"+run
	account, partnerAccount := "oidc:"+corp+":"+alice, "oidc:"+partner+":"+alice
	t.Cleanup(func() { forgetIssuerBindings(t, db, corp, partner) })

	cert, err := tls.LoadX509KeyPair(pki.CertFile(p.dir, mtls.SSHProxy), pki.KeyFile(p.dir, mtls.SSHProxy))
	if err != nil {
		t.Fatal(err)
	}
	proxy := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"tickets_revoked":0,"connections_cut":1}`))
	}))
	proxy.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	proxy.StartTLS()
	t.Cleanup(proxy.Close)

	const clientSecret = "client-secret-it-0123456789"
	conf := t.TempDir()
	entry := func(id string) (*testIdP, string) {
		idp := startTestIdP(t, id, clientSecret)
		return idp, fmt.Sprintf(`{"id": %q, "label": %q, "issuer": %q, "client_id": %q, "client_secret_file": %q, "redirect_url": "http://127.0.0.1:5173/oidc/callback", "role_map_file": %q, "scim": {}}`,
			id, id, idp.srv.URL, id, writeFile(t, conf, id+".secret", clientSecret, 0o600), writeFile(t, conf, "roles.json", `{"dbas": ["`+dba+`"], "nets": ["`+net+`"], "readers": ["`+reader+`"]}`, 0o644))
	}
	idp, corpEntry := entry(corp)
	partnerIdP, partnerEntry := entry(partner)
	idp.as(alice, "dbas")
	partnerIdP.as(alice, "dbas")
	providers := writeFile(t, conf, "providers.json", `{"oidc": [`+corpEntry+`, `+partnerEntry+`]}`, 0o644)

	truncateAuditEvents(t, db)
	t.Cleanup(func() { truncateAuditEvents(t, db) })
	auditEnv := []string{"DATABASE_URL=" + dsn, "AUDIT_CHAIN_KEY_HEX=" + testKMSKeyHex(t), "AUDIT_ANCHOR_FILE=" + t.TempDir() + "/anchors.jsonl"}
	audit := startMTLSService(t, root, bins["audit"], "20361", p, mtls.AuditService, auditEnv...)
	startMTLSService(t, root, bins["authz"], "20362", p, mtls.Authorization, "DATABASE_URL="+dsn, "SESSION_BROKER_URL="+brokerURL, "AUDIT_URL="+auditURL, "AUTHENTICATION_URL="+authnURL)
	authn := startMTLSService(t, root, bins["authn"], "20363", p, mtls.Authentication, "DATABASE_URL="+dsn, "SESSION_BROKER_URL="+brokerURL, "AUDIT_URL="+auditURL,
		"TOKEN_SIGNING_KEY_HEX="+testKMSKeyHex(t), "SKIP_DEMO_SEED=1", "IDENTITY_PROVIDERS_FILE="+providers)
	startMTLSService(t, root, bins["vault"], "20364", p, mtls.PasswordVault, "DATABASE_URL="+dsn, "SESSION_BROKER_URL="+brokerURL,
		"KMS_KEY_HEX="+testKMSKeyHex(t), "SKIP_DEMO_SEED=1", "AUTHORIZATION_URL="+authzURL, "AUDIT_URL="+auditURL)
	startMTLSService(t, root, bins["broker"], "20365", p, mtls.SessionBroker, "DATABASE_URL="+dsn, "AUTHORIZATION_URL="+authzURL, "AUTHENTICATION_URL="+authnURL,
		"VAULT_URL="+vaultURL, "AUDIT_URL="+auditURL, "SSH_PROXY_URL="+proxy.URL)
	if _, err := db.Exec(emptySessions); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec(emptySessions) })
	gateway := startService(t, root, bins["gateway"], "20366", p.env(mtls.APIGateway, "AUTHENTICATION_URL="+authnURL, "SESSION_BROKER_URL="+brokerURL,
		"VAULT_URL="+vaultURL, "AUTHORIZATION_URL="+authzURL, "CLIENT_LOGIN_BURST=100")...)

	cli := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(bins["cli"], append(args, "-authn", authnURL)...)
		cmd.Env = append(buildEnv(root), p.env(mtls.AdminCLI)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("openbastion-cli %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}
	count := func(query string, args ...any) (n int) {
		t.Helper()
		if err := db.QueryRow(query, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	public := func(method, path, authorization, body string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, gateway.baseURL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if authorization != "" {
			req.Header.Set("Authorization", "Bearer "+authorization)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(raw)
	}
	login := func(provider string) (int, string) {
		t.Helper()
		status, raw := public(http.MethodPost, "/auth/oidc/start", "", `{"provider": "`+provider+`"}`)
		if status != http.StatusOK {
			t.Fatalf("start: %d %s", status, raw)
		}
		resp, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Get(jsonField(t, raw, "authorizationUrl"))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		back, _ := url.Parse(resp.Header.Get("Location"))
		status, raw = oidcCallback(t, gateway.baseURL, back.Query().Get("code"), back.Query().Get("state"))
		if status != http.StatusOK {
			return status, raw
		}
		return status, jsonField(t, raw, "accessToken")
	}
	secretOf := func(provider string) string {
		t.Helper()
		secret := shownSecret.FindString(cli("scim", "create-token", "-provider", provider))
		if secret == "" {
			t.Fatal("no secret shown")
		}
		return secret
	}

	asGateway := p.clientAs(t, mtls.APIGateway)
	if _, err := db.Exec(`INSERT INTO policies (id, name, role, resource_pattern, action_pattern, effect) VALUES ($1, 'it', $1, 'authz:policy-admin', '*', 'allow')`, adminRole); err != nil {
		t.Fatal(err)
	}
	for role, resource := range map[string]string{vaultRole: "vault:account-admin:*", dba: "vault:account:" + accountID} {
		if status, raw := mustCall(t, asGateway, http.MethodPost, authzURL+"/authz/v1/policies", map[string]any{"name": "it", "role": role,
			"resourcePattern": resource, "actionPattern": "*", "effect": "allow", "createdBy": "it", "actorRoles": []string{adminRole}}); status != http.StatusCreated {
			t.Fatalf("policy: %d %s", status, raw)
		}
	}
	if status, raw := mustCall(t, asGateway, http.MethodPost, vaultURL+"/vault/v1/onboard-account", map[string]any{"id": accountID, "name": accountID, "username": "root",
		"targetHost": "10.0.0.9:22", "protocol": "ssh", "rotationPolicy": "manual", "initialSecret": []byte("s"), "actorRoles": []string{vaultRole},
		"hostKey": targetHostKey}); status != http.StatusCreated {
		t.Fatalf("onboard: %d %s", status, raw)
	}

	secret, partnerSecret := secretOf(corp), secretOf(partner)
	if strings.Contains(authn.out.String(), secret) || strings.Contains(cli("scim", "tokens"), secret) || count(`SELECT count(*) FROM audit_events WHERE details::text LIKE '%' || $1 || '%'`, secret) != 0 {
		t.Fatal("the secret is shown again")
	}

	// As Entra ID begins: it looks for the person, does not find them, creates them.
	filter := "/scim/v2/Users?filter=" + url.QueryEscape(`externalId eq "`+alice+`"`)
	if status, raw := public("GET", filter, secret, ""); status != 200 || !strings.Contains(raw, `"totalResults":0`) {
		t.Fatalf("%d %s", status, raw)
	}
	status, raw := public("POST", "/scim/v2/Users", secret, `{"schemas": ["urn:ietf:params:scim:schemas:core:2.0:User", "urn:ietf:params:scim:schemas:extension:enterprise:2.0:User"],
		"externalId": "`+alice+`", "userName": "alice@corp.test", "active": true, "displayName": "Alice", "emails": [{"primary": true, "type": "work", "value": "alice@corp.test"}],
		"meta": {"resourceType": "User"}, "name": {"formatted": "Alice A", "familyName": "A", "givenName": "Alice"}, "roles": []}`)
	if status != 201 {
		t.Fatalf("create: %d %s", status, raw)
	}
	person := "/scim/v2/Users/" + jsonField(t, raw, "id")
	if status, raw := public("GET", filter, secret, ""); status != 200 || !strings.Contains(raw, `"totalResults":1`) {
		t.Fatalf("%d %s", status, raw)
	}
	// What an administrator sees (ADR-0244 c): who calls, and whether this departure would be seen.
	if _, err := db.Exec(`INSERT INTO policies (id, name, role, resource_pattern, action_pattern, effect) VALUES ($1, 'it', $1, 'directory:user-admin', 'directory:user:read', 'allow')`, reader); err != nil {
		t.Fatal(err)
	}
	partnerIdP.as("sub-reader-"+run, "readers")
	status, readerToken := login(partner)
	if status != http.StatusOK {
		t.Fatalf("login of the reader: %d %s", status, readerToken)
	}
	partnerIdP.as(alice, "dbas")
	type seen struct {
		LastRequestAt, SecretExpiresAt, HeldSince, ConfirmedUntil *time.Time
		ActivePersons, InactivePersons, Groups                    int
	}
	scimSeen := func(provider string) seen {
		t.Helper()
		status, raw := public("GET", "/directory/scim", readerToken, "")
		var out struct {
			Providers []struct {
				ID string
				seen
			}
		}
		if status != 200 || json.Unmarshal([]byte(raw), &out) != nil || len(out.Providers) != 2 || strings.Contains(raw, alice) {
			t.Fatalf("where SCIM stands: %d %s", status, raw)
		}
		for _, p := range out.Providers {
			if p.ID == provider {
				return p.seen
			}
		}
		t.Fatalf("%s is not in %s", provider, raw)
		return seen{}
	}
	stateOf := func(username string) string {
		t.Helper()
		var id string
		if err := db.QueryRow(`SELECT id FROM users WHERE username = $1`, username).Scan(&id); err != nil {
			t.Fatal(err)
		}
		status, raw := public("GET", "/directory/users/"+id, readerToken, "")
		var out struct{ SCIM struct{ State string } }
		if status != 200 || json.Unmarshal([]byte(raw), &out) != nil {
			t.Fatalf("the account: %d %s", status, raw)
		}
		return out.SCIM.State
	}
	if got := scimSeen(corp); got.LastRequestAt == nil || got.ActivePersons != 1 || got.SecretExpiresAt == nil {
		t.Fatalf("the provider that calls: %+v", got)
	}
	if got := scimSeen(partner); got.LastRequestAt != nil || got.ActivePersons != 0 {
		t.Fatalf("the one that does not: %+v", got)
	}
	if n := count(`SELECT count(*) FROM users WHERE username = $1`, account); n != 0 {
		t.Fatal("announcing a person made an account")
	}

	status, token := login(corp)
	if status != http.StatusOK {
		t.Fatalf("login: %d %s", status, token)
	}
	status, partnerToken := login(partner)
	if status != http.StatusOK {
		t.Fatalf("login at the partner: %d %s", status, partnerToken)
	}
	if here, there := stateOf(account), stateOf(partnerAccount); here != "active" || there != "not_announced" {
		t.Fatalf("announced: %q, not announced: %q", here, there)
	}
	if status, raw := public("GET", "/directory/scim", token, ""); status != http.StatusForbidden {
		t.Fatalf("without the right: %d %s", status, raw)
	}
	status, raw = public(http.MethodPost, "/sessions", token, `{"targetAccountId": "`+accountID+`", "protocol": "ssh", "justification": "j", "durationMinutes": 30}`)
	if status != http.StatusCreated {
		t.Fatalf("session: %d %s", status, raw)
	}
	session := jsonField(t, raw, "id")
	waitUntil(t, 20*time.Second, "the session asked about, and not due", func() bool {
		return count(`SELECT count(*) FROM session_reevaluations WHERE session_id = $1 AND due_at > now() + interval '20 seconds'`, session) == 1
	})
	patch := func(v string) string {
		return `{"schemas": ["urn:ietf:params:scim:api:messages:2.0:PatchOp"], "Operations": [` + v + `]}`
	}
	leaves := patch(`{"op": "Replace", "path": "active", "value": "False"}`) // Entra ID's own words

	// What opens another door does not open this one, nor this one another; a provider sees its own.
	for name, c := range map[string]struct {
		method, path, auth string
		want               int
	}{
		"a user's token on SCIM":       {"PATCH", person, token, 401},
		"no secret":                    {"PATCH", person, "", 401},
		"the partner's secret":         {"PATCH", person, partnerSecret, 404},
		"the secret on the sessions":   {"GET", "/sessions/" + session, secret, 401},
		"the secret on the policies":   {"GET", "/policies", secret, 401},
		"the secrets, from the public": {"GET", "/scim/v2/tokens", secret, 404},
	} {
		if status, raw := public(c.method, c.path, c.auth, leaves); status != c.want {
			t.Errorf("%s: %d %s, want %d", name, status, raw, c.want)
		}
	}
	if status, raw := public("GET", "/sessions/"+session, token, ""); status != 200 {
		t.Fatalf("before the departure: %d %s", status, raw)
	}

	_ = audit.cmd.Process.Kill()
	_ = audit.cmd.Wait()
	since := time.Now()
	if status, raw := public("PATCH", person, secret, leaves); status != 200 || !strings.Contains(raw, `"active":false`) {
		t.Fatalf("the departure: %d %s", status, raw)
	}
	if status, raw := public("GET", "/sessions/"+session, token, ""); status != http.StatusUnauthorized {
		t.Fatalf("the token after the departure, the audit stopped: %d %s", status, raw)
	}
	waitUntil(t, 10*time.Second, "the cut of the session", func() bool {
		return count(`SELECT count(*) FROM sessions WHERE id = $1 AND status = 'terminated'`, session) == 1
	})
	t.Logf("cut %s after the request", time.Since(since).Round(100*time.Millisecond))
	if status, raw := public("PATCH", person, secret, leaves); status != 200 { // sent again, as providers do
		t.Fatalf("%d %s", status, raw)
	}

	startMTLSService(t, root, bins["audit"], "20361", p, mtls.AuditService, auditEnv...)
	const revoked = `SELECT count(*) FROM audit_events WHERE action = 'auth.scim_user_revoked' AND resource_type = 'account' AND resource_id = $1`
	waitUntil(t, 40*time.Second, "the owed event in the audit", func() bool {
		return count(revoked, account) > 0 && count(`SELECT count(*) FROM authentication_audit_owed WHERE resource_id = $1`, account) == 0
	})
	var actor string
	var details []byte
	if err := db.QueryRow(`SELECT COALESCE(actor_id, ''), details FROM audit_events WHERE action = 'auth.scim_user_revoked' AND resource_id = $1`, account).Scan(&actor, &details); err != nil {
		t.Fatal(err)
	}
	var d map[string]string
	if json.Unmarshal(details, &d) != nil || actor != "scim:"+corp || d["reason"] != "inactive" || d["roles_removed"] != dba || d["identity_provider"] != corp {
		t.Fatalf("%q %s", actor, details)
	}
	if n := count(revoked, account); n != 1 { // whatever its repetitions
		t.Fatalf("%d revocations in the audit, want one", n)
	}
	if status, raw := login(corp); status == http.StatusOK {
		t.Fatalf("a login after the departure: %s", raw)
	}
	if got := stateOf(account); got != "inactive" {
		t.Fatalf("after the departure: %q", got)
	}
	waitUntil(t, 20*time.Second, "the refused login in the audit", func() bool {
		return count(`SELECT count(*) FROM audit_events WHERE action = 'auth.login_refused' AND details->>'reason' = 'scim_inactive'`) == 1
	})
	if status, _ := public("GET", "/sessions", partnerToken, ""); status == http.StatusUnauthorized {
		t.Fatal("the same subject at the partner is out too")
	}

	// What a stolen secret gives: nothing. Every role there is, asked in every way; then active again.
	gives := patch(`{"op": "replace", "value": {"active": true, "roles": [{"value": "` + dba + `"}], "groups": [{"value": "dbas"}], "disabled_at": null}}, {"op": "add", "path": "roles", "value": "platform-admin"}`)
	if status, raw := public("PATCH", person, secret, gives); status != 200 || strings.Contains(raw, dba) {
		t.Fatalf("%d %s", status, raw)
	}
	if n := count(`SELECT count(*) FROM users WHERE username = $1 AND cardinality(roles) = 0`, account); n != 1 {
		t.Fatal("SCIM gave a role")
	}
	if status, _ := public("GET", "/sessions/"+session, token, ""); status != http.StatusUnauthorized {
		t.Fatalf("the token of before lives again: %d", status)
	}
	status, token = login(corp)
	if status != http.StatusOK {
		t.Fatalf("active again: %d %s", status, token)
	}

	// She is in two groups, and leaves the one that opens her session: it is cut, and she is not.
	idp.as(alice, "dbas", "nets")
	if status, token = login(corp); status != http.StatusOK {
		t.Fatalf("%d %s", status, token)
	}
	status, raw = public(http.MethodPost, "/sessions", token, `{"targetAccountId": "`+accountID+`", "protocol": "ssh", "justification": "j", "durationMinutes": 30}`)
	if status != http.StatusCreated {
		t.Fatalf("session: %d %s", status, raw)
	}
	session = jsonField(t, raw, "id")
	groupOf := func(name string, members ...string) string {
		t.Helper()
		status, raw := public("POST", "/scim/v2/Groups", secret, `{"schemas": ["urn:ietf:params:scim:schemas:core:2.0:Group"], "displayName": "`+name+`"}`)
		if status != 201 {
			t.Fatalf("group: %d %s", status, raw)
		}
		path := "/scim/v2/Groups/" + jsonField(t, raw, "id")
		for i, m := range members {
			members[i] = `{"$ref": null, "value": "` + strings.TrimPrefix(m, "/scim/v2/Users/") + `"}`
		}
		if status, raw := public("PATCH", path, secret, patch(`{"op": "Add", "path": "members", "value": [`+strings.Join(members, ",")+`]}`)); status != 204 {
			t.Fatalf("members: %d %s", status, raw)
		}
		return path
	}
	dbas := groupOf("dbas", person)
	groupOf("nets", person)
	outOf := patch(`{"op": "Remove", "path": "members", "value": [{"$ref": null, "value": "` + strings.TrimPrefix(person, "/scim/v2/Users/") + `"}]}`)
	if status, raw := public("PATCH", dbas, partnerSecret, outOf); status != 404 {
		t.Fatalf("the partner's secret on the group: %d %s", status, raw)
	}
	if status, raw := public("PATCH", dbas, secret, outOf); status != 204 {
		t.Fatalf("she leaves the group: %d %s", status, raw)
	}
	waitUntil(t, 10*time.Second, "the cut of the session she may no longer have", func() bool {
		return count(`SELECT count(*) FROM sessions WHERE id = $1 AND status = 'terminated'`, session) == 1
	})
	if status, raw := public("GET", "/sessions/"+session, token, ""); status != http.StatusOK {
		t.Fatalf("her other role: %d %s", status, raw)
	}
	waitUntil(t, 20*time.Second, "the lost role in the audit", func() bool {
		return count(`SELECT count(*) FROM audit_events WHERE action = 'auth.scim_roles_reduced' AND actor_id = $1 AND resource_id = $2 AND details->>'roles_removed' = $3 AND details->>'roles_left' = $4`,
			"scim:"+corp, account, dba, net) == 1
	})
	// Her provider still signs the group: what it had signed before does not give the role back.
	if status, token = login(corp); status != http.StatusOK {
		t.Fatalf("%d %s", status, token)
	}
	if status, raw = public(http.MethodPost, "/sessions", token, `{"targetAccountId": "`+accountID+`", "protocol": "ssh", "justification": "j", "durationMinutes": 30}`); status == http.StatusCreated {
		t.Fatalf("the role came back: %s", raw)
	}

	// A group of eleven taken away by mistake: nobody of it is out until an administrator says so.
	var team []string
	for i := range 11 {
		id := fmt.Sprintf("%s-%d", run, i)
		if _, err := db.Exec(`INSERT INTO users (id, username, display_name, password_hash, roles, identity_source, identity_provider, external_subject) VALUES ($1, $1, $1, '', $2, 'oidc', $3, $1)`, id, `{`+dba+`}`, corp); err != nil {
			t.Fatal(err)
		}
		status, raw := public("POST", "/scim/v2/Users", secret, `{"externalId": "`+id+`", "userName": "`+id+`"}`)
		if status != 201 {
			t.Fatalf("%d %s", status, raw)
		}
		team = append(team, jsonField(t, raw, "id"))
	}
	everyone := patch(`{"op": "Add", "path": "members", "value": [{"value": "` + strings.Join(team, `"}, {"value": "`) + `"}]}`)
	if status, raw := public("PATCH", dbas, secret, everyone); status != 204 {
		t.Fatalf("%d %s", status, raw)
	}
	const still = `SELECT count(*) FROM users WHERE identity_provider = $1 AND id LIKE $2 || '-%' AND cardinality(roles) = 1`
	for range 2 { // a provider tries again
		if status, raw := public("DELETE", dbas, secret, ""); status != 503 || !strings.Contains(raw, "administrator") {
			t.Fatalf("a mass departure: %d %s", status, raw)
		}
	}
	if n := count(still, corp, run); n != 11 {
		t.Fatalf("%d of 11 keep their role", n)
	}
	const heldEvents = `SELECT count(*) FROM audit_events WHERE action = 'auth.scim_departures_held' AND resource_id = $1 AND details->>'would_cut' = '11'`
	waitUntil(t, 20*time.Second, "the departures held in the audit", func() bool { return count(heldEvents, corp) == 1 })
	if got := scimSeen(corp); got.HeldSince == nil || got.ConfirmedUntil != nil {
		t.Fatalf("held: %+v", got)
	}
	cli("scim", "confirm-departures", "-provider", corp)
	if got := scimSeen(corp); got.HeldSince != nil || got.ConfirmedUntil == nil {
		t.Fatalf("confirmed: %+v", got)
	}
	if status, raw := public("DELETE", dbas, secret, ""); status != 204 {
		t.Fatalf("confirmed: %d %s", status, raw)
	}
	if n := count(still, corp, run); n != 0 {
		t.Fatalf("%d keep their role", n)
	}
	if n := count(heldEvents, corp); n != 1 {
		t.Fatalf("said %d times", n)
	}
	// Disabled here, active there: here wins.
	cli("user", "disable", "-username", account, "-reason", "under investigation")
	var before, after time.Time
	const disabledAt = `SELECT disabled_at FROM users WHERE username = $1`
	if err := db.QueryRow(disabledAt, account).Scan(&before); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{leaves, gives} {
		if status, raw := public("PATCH", person, secret, body); status != 200 {
			t.Fatalf("%d %s", status, raw)
		}
	}
	if err := db.QueryRow(disabledAt, account).Scan(&after); err != nil || !after.Equal(before) {
		t.Fatalf("disabled_at %v, was %v (%v)", after, before, err)
	}
	if status, _ := login(corp); status == http.StatusOK {
		t.Fatal("SCIM opened a disabled account")
	}

	// Revoked, then expired.
	for _, line := range strings.Split(cli("scim", "tokens"), "\n") {
		if f := strings.Fields(line); len(f) > 1 && f[1] == corp {
			cli("scim", "revoke-token", "-id", f[0])
		}
	}
	if status, _ := public("GET", person, secret, ""); status != http.StatusUnauthorized {
		t.Fatalf("a revoked secret: %d", status)
	}
	if status, _ := public("GET", "/scim/v2/Users", partnerSecret, ""); status != 200 {
		t.Fatalf("the partner's: %d", status)
	}
	if _, err := db.Exec(`UPDATE scim_tokens SET created_at = now() - interval '2 days', expires_at = now() - interval '1 second' WHERE provider = $1`, partner); err != nil {
		t.Fatal(err)
	}
	if status, _ := public("GET", "/scim/v2/Users", partnerSecret, ""); status != http.StatusUnauthorized {
		t.Fatalf("an expired secret: %d", status)
	}
	waitUntil(t, 60*time.Second, "the end of the partner's secret in the audit", func() bool {
		return count(`SELECT count(*) FROM audit_events WHERE action = 'auth.scim_token_expiring' AND resource_id = $1`, partner) == 1
	})
	for action, want := range map[string]int{"auth.scim_token_created": 2, "auth.scim_token_revoked": 1, "auth.scim_departures_confirmed": 1} {
		waitUntil(t, 20*time.Second, action, func() bool { return count(`SELECT count(*) FROM audit_events WHERE action = $1`, action) == want })
	}

	// ADR-0252: for three hours, nothing but that old secret: it is told, with the audit that owes it;
	// then that the provider calls again, with a new one. It goes through the Gateway both ways.
	if _, err := db.Exec(`UPDATE scim_tokens SET last_used_at = now() - interval '3 hours' WHERE provider = $1`, partner); err != nil {
		t.Fatal(err)
	}
	const silence = `SELECT count(*) FROM audit_events WHERE action = $1 AND resource_id = $2 AND details->>'reason' = 'secret_refused' AND details->>'since' <> ''`
	waitUntil(t, 60*time.Second, "the partner's silence in the audit", func() bool {
		return count(silence, "auth.scim_provider_silent", partner) == 1
	})
	next := shownSecret.FindString(cli("scim", "create-token", "-provider", partner))
	if status, _ := public("GET", "/scim/v2/Users", next, ""); status != 200 {
		t.Fatalf("the partner's next secret: %d", status)
	}
	waitUntil(t, 60*time.Second, "the partner's return in the audit", func() bool {
		return count(silence, "auth.scim_provider_heard", partner) == 1
	})
	if n := count(silence, "auth.scim_provider_silent", partner); n != 1 {
		t.Fatalf("the silence was told %d times", n)
	}

	// The second departure took its roles from the account disabled meanwhile: one event more, no other.
	if n := count(revoked, account); n != 2 {
		t.Fatalf("%d revocations in the audit, want two", n)
	}
}
