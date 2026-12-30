package interfaces

import (
	"testing"

	"github.com/openbastion/openbastion/pkg/mtls/mtlstest"
)

func TestCallerRules(t *testing.T) {
	mtlstest.Check(t, CallerRules(), []mtlstest.Case{
		// ADR-0003, as a table: whoever authorizes a scope cannot redeem it...
		mtlstest.Allow("session-broker", "POST", "/vault/v1/authorize-scope"),
		mtlstest.Allow("session-broker", "GET", "/vault/v1/shadow-policy/rdp-1"),
		mtlstest.Deny("api-gateway", "GET", "/vault/v1/shadow-policy/rdp-1"),
		mtlstest.Deny("ssh-proxy", "GET", "/vault/v1/shadow-policy/rdp-1"),
		mtlstest.Deny("session-broker", "PUT", "/vault/v1/accounts/rdp-1/shadow-policy"),
		mtlstest.Allow("api-gateway", "PUT", "/vault/v1/accounts/rdp-1/shadow-policy"),
		mtlstest.Deny("session-broker", "POST", "/vault/v1/fetch-credential"),
		// ...and whoever redeems it cannot authorize one.
		mtlstest.Allow("ssh-proxy", "POST", "/vault/v1/fetch-credential"),
		mtlstest.Allow("rdp-vnc-proxy", "POST", "/vault/v1/fetch-credential"),
		mtlstest.Deny("rdp-vnc-proxy", "POST", "/vault/v1/authorize-scope"),
		mtlstest.Allow("database-proxy", "POST", "/vault/v1/fetch-credential"),
		mtlstest.Deny("database-proxy", "POST", "/vault/v1/authorize-scope"),
		mtlstest.Allow("kubernetes-proxy", "POST", "/vault/v1/fetch-credential"),
		mtlstest.Deny("kubernetes-proxy", "POST", "/vault/v1/authorize-scope"),
		mtlstest.Deny("kubernetes-proxy", "PUT", "/vault/v1/accounts/pod/kubernetes-node-access"),
		mtlstest.Deny("ssh-proxy", "POST", "/vault/v1/authorize-scope"),
		// the Gateway, the control plane's front door, is neither
		mtlstest.Deny("api-gateway", "POST", "/vault/v1/fetch-credential"),
		mtlstest.Deny("api-gateway", "POST", "/vault/v1/authorize-scope"),
		mtlstest.Deny("admin-cli", "POST", "/vault/v1/fetch-credential"),
		mtlstest.Deny("command-recorder", "POST", "/vault/v1/fetch-credential"),
		// Future or compromised agents are not credential consumers (ADR-0003).
		mtlstest.Deny("agent", "POST", "/vault/v1/fetch-credential"),
		mtlstest.Deny("agent", "POST", "/vault/v1/authorize-scope"),
		mtlstest.Deny("rdp-vnc-proxy", "POST", "/vault/v1/authorize-scope"),

		mtlstest.Allow("api-gateway", "POST", "/vault/v1/onboard-account"),
		mtlstest.Allow("api-gateway", "POST", "/vault/v1/rotate"),
		mtlstest.Allow("api-gateway", "GET", "/vault/v1/accounts"),
		// ADR-0161: an operator's catalogue, asked by the Gateway alone.
		mtlstest.Allow("api-gateway", "GET", "/vault/v1/usable-accounts"),
		mtlstest.Deny("session-broker", "GET", "/vault/v1/usable-accounts"),
		mtlstest.Deny("ssh-proxy", "GET", "/vault/v1/usable-accounts"),
		mtlstest.Deny("admin-cli", "GET", "/vault/v1/usable-accounts"),
		mtlstest.Allow("api-gateway", "GET", "/vault/v1/accounts/acc_1"),
		mtlstest.Allow("api-gateway", "GET", "/vault/v1/accounts/acc_1/shadow-policy"),
		mtlstest.Deny("session-broker", "GET", "/vault/v1/accounts/acc_1/shadow-policy"),
		mtlstest.Allow("api-gateway", "DELETE", "/vault/v1/accounts/acc_1"),
		mtlstest.Deny("session-broker", "POST", "/vault/v1/onboard-account"),
		mtlstest.Deny("session-broker", "POST", "/vault/v1/rotate"),
		mtlstest.Deny("ssh-proxy", "POST", "/vault/v1/onboard-account"),

		// ADR-0242: target-discovery says what is declared, and can do nothing else here; nobody else can say it.
		mtlstest.Allow("target-discovery", "PUT", "/vault/v1/declared-targets"),
		mtlstest.Deny("target-discovery", "GET", "/vault/v1/declared-targets"),
		mtlstest.Deny("api-gateway", "PUT", "/vault/v1/declared-targets"),
		mtlstest.Deny("session-broker", "PUT", "/vault/v1/declared-targets"),
		mtlstest.Deny("kubernetes-proxy", "PUT", "/vault/v1/declared-targets"),
		mtlstest.Deny("admin-cli", "PUT", "/vault/v1/declared-targets"),
		mtlstest.Allow("api-gateway", "GET", "/vault/v1/target-declarations"),
		mtlstest.Allow("api-gateway", "POST", "/vault/v1/target-declarations/billing/web/adoption"),
		mtlstest.Allow("api-gateway", "POST", "/vault/v1/target-declarations/billing/web/dismissal"),
		mtlstest.Deny("target-discovery", "GET", "/vault/v1/target-declarations"),
		mtlstest.Deny("target-discovery", "POST", "/vault/v1/target-declarations/billing/web/adoption"),
		mtlstest.Deny("target-discovery", "POST", "/vault/v1/target-declarations/billing/web/dismissal"),
		mtlstest.Deny("target-discovery", "POST", "/vault/v1/onboard-account"),
		mtlstest.Deny("target-discovery", "GET", "/vault/v1/accounts"),
		mtlstest.Deny("target-discovery", "GET", "/vault/v1/accounts/acc_1"),
		mtlstest.Deny("target-discovery", "PUT", "/vault/v1/accounts/acc_1/host-key"),
		mtlstest.Deny("target-discovery", "DELETE", "/vault/v1/accounts/acc_1"),
		mtlstest.Deny("target-discovery", "POST", "/vault/v1/fetch-credential"),
		mtlstest.Deny("target-discovery", "POST", "/vault/v1/authorize-scope"),
		mtlstest.Deny("ssh-proxy", "GET", "/vault/v1/accounts"),

		// the Broker may read an account's metadata, never change or list them
		mtlstest.Allow("session-broker", "GET", "/vault/v1/accounts/acc_1"),
		mtlstest.Deny("session-broker", "DELETE", "/vault/v1/accounts/acc_1"),
		mtlstest.Deny("session-broker", "GET", "/vault/v1/accounts"),
		mtlstest.Deny("ssh-proxy", "GET", "/vault/v1/accounts/acc_1"),

		mtlstest.Allow("command-recorder", "GET", "/healthz"),
		mtlstest.Allow("admin-cli", "GET", "/metrics"),
	})
}

func TestEveryRegisteredRouteHasACaller(t *testing.T) {
	mtlstest.CheckRoutes(t, NewHTTPServer(nil).Routes(), CallerRules(), []mtlstest.Route{
		{Method: "GET", Path: "/metrics"},
		{Method: "POST", Path: "/vault/v1/authorize-scope"}, {Method: "POST", Path: "/vault/v1/fetch-credential"},
		{Method: "POST", Path: "/vault/v1/onboard-account"}, {Method: "POST", Path: "/vault/v1/rotate"},
		{Method: "GET", Path: "/vault/v1/accounts"}, {Method: "GET", Path: "/vault/v1/accounts/acc_1"},
		{Method: "GET", Path: "/vault/v1/accounts/acc_1/shadow-policy"},
		{Method: "GET", Path: "/vault/v1/shadow-policy/rdp-1"},
		{Method: "PUT", Path: "/vault/v1/accounts/rdp-1/shadow-policy"},
		{Method: "GET", Path: "/vault/v1/usable-accounts"},
		{Method: "DELETE", Path: "/vault/v1/accounts/acc_1"}, {Method: "GET", Path: "/healthz"},
	})
}
