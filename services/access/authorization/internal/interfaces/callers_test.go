package interfaces

import (
	"testing"

	"github.com/openbastion/openbastion/pkg/mtls/mtlstest"
)

func TestCallerRules(t *testing.T) {
	mtlstest.Check(t, CallerRules(), []mtlstest.Case{
		mtlstest.Allow("api-gateway", "POST", "/authz/v1/policies"),
		// a forged admin claim from anyone else never reaches the handler
		mtlstest.Deny("session-broker", "POST", "/authz/v1/policies"),
		mtlstest.Deny("ssh-proxy", "POST", "/authz/v1/policies"),
		mtlstest.Deny("command-recorder", "POST", "/authz/v1/policies"),
		mtlstest.Deny("admin-cli", "POST", "/authz/v1/policies"),

		mtlstest.Allow("api-gateway", "POST", "/authz/v1/policies/conditional"), // ADR-0236
		mtlstest.Deny("session-broker", "POST", "/authz/v1/policies/conditional"),
		mtlstest.Deny("admin-cli", "POST", "/authz/v1/policies/conditional"),

		// ADR-0225: the detail of the rights is for the Gateway's caller, not for a service.
		mtlstest.Allow("api-gateway", "POST", "/authz/v1/policies/list"),
		mtlstest.Allow("api-gateway", "POST", "/authz/v1/policies/explain"),
		mtlstest.Allow("api-gateway", "POST", "/authz/v1/policies/simulate"),
		mtlstest.Deny("session-broker", "POST", "/authz/v1/policies/explain"),
		mtlstest.Deny("password-vault", "POST", "/authz/v1/policies/list"),
		mtlstest.Deny("admin-cli", "POST", "/authz/v1/policies/simulate"),
		mtlstest.Allow("api-gateway", "POST", "/authz/v1/policies/policy_1/withdraw"), // ADR-0231
		mtlstest.Deny("session-broker", "POST", "/authz/v1/policies/policy_1/withdraw"),
		mtlstest.Deny("authentication", "POST", "/authz/v1/policies/policy_1/withdraw"),
		mtlstest.Deny("admin-cli", "POST", "/authz/v1/policies/policy_1/withdraw"),
		mtlstest.Deny("api-gateway", "DELETE", "/authz/v1/policies/policy_1"),

		mtlstest.Allow("session-broker", "POST", "/authz/v1/check-access"),
		mtlstest.Allow("workflow-service", "POST", "/authz/v1/check-access"),
		mtlstest.Allow("password-vault", "POST", "/authz/v1/check-access"),
		mtlstest.Allow("host-telemetry", "POST", "/authz/v1/check-access"), // ADR-0251
		mtlstest.Deny("host-telemetry", "POST", "/authz/v1/capabilities"),
		mtlstest.Allow("command-recorder", "POST", "/authz/v1/check-access"),
		mtlstest.Allow("video-recorder", "POST", "/authz/v1/check-access"),
		mtlstest.Deny("rdp-vnc-proxy", "POST", "/authz/v1/check-access"),
		mtlstest.Deny("ssh-proxy", "POST", "/authz/v1/check-access"),
		mtlstest.Allow("api-gateway", "POST", "/authz/v1/check-access"),
		mtlstest.Deny("session-broker", "GET", "/authz/v1/check-access"),

		// ADR-0131: the Gateway asks the Admin UI's capabilities; ADR-0161: the Vault asks an
		// operator's accounts. Nobody else.
		mtlstest.Allow("api-gateway", "POST", "/authz/v1/capabilities"),
		mtlstest.Allow("password-vault", "POST", "/authz/v1/capabilities"),
		mtlstest.Deny("session-broker", "POST", "/authz/v1/capabilities"),
		mtlstest.Deny("command-recorder", "POST", "/authz/v1/capabilities"),
		mtlstest.Deny("admin-cli", "POST", "/authz/v1/capabilities"),
		mtlstest.Deny("api-gateway", "GET", "/authz/v1/capabilities"),

		mtlstest.Allow("ssh-proxy", "GET", "/healthz"),
		mtlstest.Allow("admin-cli", "GET", "/metrics"),
	})
}

func TestEveryRegisteredRouteHasACaller(t *testing.T) {
	mtlstest.CheckRoutes(t, NewHTTPServer(nil).Routes(), CallerRules(), []mtlstest.Route{
		{Method: "GET", Path: "/metrics"},
		{Method: "POST", Path: "/authz/v1/policies"}, {Method: "POST", Path: "/authz/v1/check-access"}, {Method: "POST", Path: "/authz/v1/capabilities"}, {Method: "GET", Path: "/healthz"},
	})
}
