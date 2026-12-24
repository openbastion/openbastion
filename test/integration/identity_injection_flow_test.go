package integration_test

// The identity the services act on is the token's, whatever the client writes in its body — including
// under another spelling of the same field. encoding/json reads "actorroles" into a field named
// "actorRoles", so replacing only the exact spelling left the client's own claim in the body.

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func TestGatewayFlow_AClaimedIdentityIsNeverFollowed_WhateverItsSpelling_AcrossRealProcesses(t *testing.T) {
	root := repoRoot(t)
	bin := func(path, name string) string { return buildBinary(t, root, path, name+"-identity") }
	audit := startService(t, root, bin("./services/recording-audit/audit-service/cmd/audit-service", "audit"), "20441")
	authz := startService(t, root, bin("./services/access/authorization/cmd/authorization", "authorization"), "20442")
	authn := startService(t, root, bin("./services/access/authentication/cmd/authentication", "authentication"), "20443", "SKIP_DEMO_SEED=1")
	vault := startService(t, root, bin("./services/vault/password-vault/cmd/password-vault", "password-vault"), "20444",
		"SKIP_DEMO_SEED=1", "AUTHORIZATION_URL="+authz.baseURL)
	broker := startService(t, root, bin("./services/access/session-broker/cmd/session-broker", "session-broker"), "20445",
		"AUTHORIZATION_URL="+authz.baseURL, "AUTHENTICATION_URL="+authn.baseURL, "VAULT_URL="+vault.baseURL, "AUDIT_URL="+audit.baseURL,
		"SSH_PROXY_URL=http://127.0.0.1:1")
	gw := startService(t, root, bin("./services/access/api-gateway/cmd/api-gateway", "api-gateway"), "20446",
		"AUTHENTICATION_URL="+authn.baseURL, "SESSION_BROKER_URL="+broker.baseURL, "VAULT_URL="+vault.baseURL, "AUTHORIZATION_URL="+authz.baseURL)

	platform := []string{"platform-admin"}
	authzCreatePolicy(t, authz.baseURL, platform, "vault-admin", "vault:account-admin:*", "allow")
	authzCreatePolicy(t, authz.baseURL, platform, "dba", "vault:account:acc_identity", "allow")
	onboardAccountFull(t, vault.baseURL, "acc_identity", "acc_identity", "root", "127.0.0.1:1", "x", []string{"vault-admin"})
	authCreateUser(t, authn.baseURL, "nobody", "nobody", "nobody-password-123", []string{"none"})
	token, status := gatewayLogin(t, gw.baseURL, "nobody", "nobody-password-123")
	if status != http.StatusOK {
		t.Fatalf("login: %d", status)
	}

	for _, spelling := range []string{"actorRoles", "actorroles", "ACTORROLES", "actorRole\u017f", "actor_roles", "actor-roles", "actorroleS"} {
		for route, body := range map[string]string{
			"/policies":       `{"role":"none","resourcePattern":"vault:account:*","actionPattern":"*","name":"mine","effect":"allow",`,
			"/vault/accounts": `{"id":"acc_x","name":"acc_x","username":"root","targetHost":"127.0.0.1:1","rotationPolicy":"manual","initialSecret":"eA==","hostKey":` + strconv.Quote(targetHostKey) + `,"protocol":"ssh",`,
			"/sessions":       `{"requestedby":"somebody-else","targetAccountId":"acc_identity","protocol":"ssh","justification":"spelling","durationMinutes":5,`,
		} {
			code, _, answer := rawRequest(t, http.MethodPost, gw.baseURL+route, token, body+`"`+spelling+`":["platform-admin","vault-admin","dba"]}`)
			if code != http.StatusForbidden && code != http.StatusBadRequest {
				t.Errorf("POST %s claiming roles as %q: %d %s; want a refusal", route, spelling, code, strings.TrimSpace(answer))
			}
		}
	}
}
