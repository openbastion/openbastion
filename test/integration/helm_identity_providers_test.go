package integration_test

// ADR-0241, addendum of 31 December 2026: what IDENTITY_PROVIDERS_FILE names reaches the Authentication
// Service, without which neither SAML nor SCIM could be turned on in a cluster.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// providersValues are the values of docs/deployment/kubernetes.md, for the files of this test.
func providersValues(corpRoles string) object {
	return object{"services": object{"authentication": object{"configMap": "identity-providers", "files": []string{"IDENTITY_PROVIDERS_FILE"},
		"identityProviders": object{"files": []string{"corp-saml.pem", corpRoles, "labs-ca.pem", "labs-roles.json"}, "secrets": []string{"labs-bind-password"}}}}}
}

func TestHelmChart_WhatTheProvidersFileNamesIsMounted(t *testing.T) {
	enable := []string{"--set", "services.authentication.configMap=idp,services.authentication.files={IDENTITY_PROVIDERS_FILE}"}
	named := append(enable, "--set-json", `services.authentication.identityProviders={"files":["corp-saml.pem","true"],"secrets":["corp-oidc-secret","1"]}`)
	for _, optional := range []string{"", "LDAP_BIND_PASSWORD_FILE"} { // alone, then beside a key of the chart's table
		args := named
		if optional != "" {
			args = append(named, "--set", "services.authentication.optionalSecretKeys={"+optional+"}")
		}
		all := workloads(mustRender(t, args...))
		items := func(service, volume, kind string) string {
			for _, v := range all[service].list("spec", "template", "spec", "volumes") {
				if v.str("name") == volume {
					var keys []string
					for _, i := range v.list(kind, "items") {
						if i.str("key") != i.str("path") {
							t.Errorf("%s is read under another name, %s", i.str("key"), i.str("path"))
						}
						keys = append(keys, i.str("key"))
					}
					return strings.Join(keys, " ")
				}
			}
			return "no volume"
		}
		if got := items("authentication", "files", "configMap"); got != "IDENTITY_PROVIDERS_FILE corp-saml.pem true" {
			t.Errorf("the public files are %q", got)
		}
		if got := items("authentication", "secret", "secret"); got != strings.TrimSpace(optional+" corp-oidc-secret 1") {
			t.Errorf("the private files are %q", got)
		}
		mounted := map[string]string{}
		for _, m := range all["authentication"].list("spec", "template", "spec", "containers", 0, "volumeMounts") {
			mounted[m.str("name")] = m.str("mountPath")
		}
		if mounted["files"] != "/files" || mounted["keys"] != "/keys" || len(all["authentication"].list("spec", "template", "spec", "initContainers")) != 1 {
			t.Errorf("mounted at %v", mounted)
		}
		for service := range all {
			if service != "authentication" && (items(service, "files", "configMap") != "no volume" || strings.Contains(items(service, "secret", "secret"), "corp")) {
				t.Errorf("%s has files of the identity providers", service)
			}
		}
	}

	for _, tc := range []struct{ name, want, set string }{
		{"files that nothing names", "identityProviders needs IDENTITY_PROVIDERS_FILE", `services.authentication.identityProviders={"files":["a.pem"]}`},
		{"secrets that nothing names", "identityProviders needs IDENTITY_PROVIDERS_FILE", `services.authentication.identityProviders={"secrets":["a"]}`},
		{"a key of the service as a file", "identityProviders/secrets/0", `services.authentication.identityProviders={"secrets":["DATABASE_URL"]}`},
		{"a path", "identityProviders/files/0", `services.authentication.identityProviders={"files":["../tls.key"]}`},
		{"the same file twice", "identityProviders/files", `services.authentication.identityProviders={"files":["a.pem","a.pem"]}`},
		{"a misspelt list", "identityProviders", `services.authentication.identityProviders={"file":["a.pem"]}`},
		{"another service", "identityProviders", `services.password-vault.identityProviders={"files":["a.pem"]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if out, err := renderChart(t, "--set-json", tc.set); err == nil || !strings.Contains(out, tc.want) {
				t.Fatalf("the refusal does not say %q: %v\n%s", tc.want, err, out)
			}
		})
	}
}

// turnOnProviders gives an installation a SAML provider that announces departures by SCIM, and a directory:
// a certificate, two role maps, an authority and a password, none of which has a variable of its own.
func (l *helmLab) turnOnProviders(t *testing.T, j *helmJourney) {
	t.Helper()
	const providers = `{"saml": [{"id": "corp", "label": "Corp", "entity_id": "https://idp.test/corp", "sso_url": "https://idp.test/corp/saml", "certificate_file": "/files/corp-saml.pem",
  "sp_entity_id": "https://bastion.test", "acs_url": "https://bastion.test/auth/saml/corp/acs", "groups_attribute": "groups", "role_map_file": "/files/corp-roles.json", "scim": {"require_provisioned": true}}],
 "directories": [{"id": "labs", "label": "Labs", "url": "ldaps://%s:636", "ca_file": "/files/labs-ca.pem", "schema": "rfc", "bind_dn": "cn=svc,dc=labs", "bind_password_file": "/keys/labs-bind-password",
  "user_base_dn": "ou=people,dc=labs", "group_base_dn": "ou=groups,dc=labs", "role_map_file": "/files/labs-roles.json"}]}`
	l.secrets["openbastion-authentication"]["labs-bind-password"] = randomHex(t, 16)
	l.apply(t,
		object{"apiVersion": "v1", "kind": "Secret", "metadata": object{"name": "openbastion-authentication", "namespace": helmNamespace}, "stringData": l.secrets["openbastion-authentication"]},
		object{"apiVersion": "v1", "kind": "ConfigMap", "metadata": object{"name": "identity-providers", "namespace": helmNamespace}, "data": object{
			"IDENTITY_PROVIDERS_FILE": fmt.Sprintf(providers, l.ip(labTarget)), "corp-saml.pem": string(l.public.CertPEM()), "corp-roles.json": `{"dbas": ["dba"]}`,
			"labs-ca.pem": string(l.public.CertPEM()), "labs-roles.json": `{"cn=dbas,ou=groups,dc=labs": ["dba"]}`}})
	update := func() {
		t.Helper()
		l.install(t, "upgrade", l.values(1, providersValues("corp-roles.json")))
		waitUntil(t, time.Minute, "the pod of before to be gone", func() bool { // it still answers for a few seconds
			return strings.Count(l.kube(t, "get", "pods", "-l", "app.kubernetes.io/component=authentication", "-o", "name"), "pod/") == 1
		})
	}
	update()

	for path, want := range map[string]string{"/auth/saml": `"corp"`, "/auth/ldap": `"labs"`} {
		if status, body := l.request(j, "", http.MethodGet, path, nil); status != http.StatusOK || !strings.Contains(body, want) {
			t.Fatalf("%s: %d %s", path, status, body)
		}
	}
	// A name with no key behind it, the likeliest mistake: the new pod waits, and the one that runs goes on.
	raw, _ := json.Marshal(l.values(1, providersValues("corp-role.json")))
	if out, err := l.try("", helmBinary(t), "upgrade", "openbastion", chartDir(t), "-n", helmNamespace, "-f", l.write(t, "wrong.json", raw)); err != nil {
		t.Fatalf("helm upgrade: %v\n%s", err, out)
	}
	waitUntil(t, time.Minute, "the cluster to say which key is missing", func() bool {
		return strings.Contains(l.kube(t, "get", "events", "--field-selector", "reason=FailedMount"), "corp-role.json")
	})
	if status, body := l.request(j, "", http.MethodGet, "/auth/saml", nil); status != http.StatusOK || !strings.Contains(body, `"corp"`) {
		t.Fatalf("a mistake in the values stopped what ran: %d %s", status, body)
	}
	update()

	challenge := strings.Repeat("A", 43)
	if status, body := l.request(j, "", http.MethodPost, "/auth/saml/start", object{"provider": "corp", "application": "admin-ui", "browserChallenge": challenge}); status != http.StatusOK ||
		!strings.HasPrefix(jsonField(t, body, "authorizationUrl"), "https://idp.test/corp/saml?SAMLRequest=") {
		t.Fatalf("a SAML login does not begin: %d %s", status, body)
	}

	// The provider's administrator has the address of the Gateway and this secret, and nothing else.
	secret := shownSecret.FindString(l.cli(t, "", "scim", "create-token", "-provider", "corp", "-days", "30"))
	if secret == "" {
		t.Fatal("no SCIM secret shown")
	}
	l.secrets["scim"] = map[string]string{"secret": secret}
	status, body := l.request(j, secret, http.MethodPost, "/scim/v2/Users", object{"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:User"}, "externalId": "alice", "userName": "alice@corp.test", "active": true})
	if status != http.StatusCreated {
		t.Fatalf("announcing a person: %d %s", status, body)
	}
	person := "/scim/v2/Users/" + jsonField(t, body, "id")
	leaves := object{"schemas": []string{"urn:ietf:params:scim:api:messages:2.0:PatchOp"}, "Operations": []object{{"op": "replace", "path": "active", "value": false}}}
	if status, body = l.request(j, secret, http.MethodPatch, person, leaves); status != http.StatusOK || !strings.Contains(body, `"active":false`) {
		t.Fatalf("announcing a departure: %d %s", status, body)
	}
	if status, _ = l.request(j, j.admin, http.MethodPatch, person, leaves); status != http.StatusUnauthorized {
		t.Fatalf("a user's token on SCIM: %d", status)
	}
}
