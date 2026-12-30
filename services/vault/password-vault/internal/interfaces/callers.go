package interfaces

import (
	"net/http"

	"github.com/openbastion/openbastion/pkg/mtls"
)

// CallerRules says which services may call which route of the Password Vault
// (ADR-0010). A route not listed here is refused to everyone.
//
// The two halves of ADR-0003 are separate callers: the Session Broker authorizes
// a scope and may never redeem it; each protocol proxy redeems only its own scope.
func CallerRules() []mtls.Rule {
	return []mtls.Rule{
		{Method: http.MethodPost, Path: "/vault/v1/authorize-scope", Callers: []string{mtls.SessionBroker}},
		{Method: http.MethodPost, Path: "/vault/v1/fetch-credential", Callers: []string{mtls.SSHProxy, mtls.RDPVNCProxy, mtls.DatabaseProxy, mtls.KubernetesProxy}},

		// Administration of accounts goes through the Gateway, on behalf of an
		// authenticated user whose roles the Vault then checks with Authorization.
		{Method: http.MethodPost, Path: "/vault/v1/onboard-account", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/vault/v1/rotate", Callers: []string{mtls.APIGateway}},
		// A session ended: the Broker asks for a rotation after use (ADR-0037).
		{Method: http.MethodPost, Path: "/vault/v1/rotate-after-use", Callers: []string{mtls.SessionBroker}},
		// Runtime Shadow policy is deliberately readable only by the Session Broker (ADR-0205).
		{Method: http.MethodGet, Path: "/vault/v1/shadow-policy/", Prefix: true, Callers: []string{mtls.SessionBroker}},
		{Method: http.MethodGet, Path: "/vault/v1/accounts", Callers: []string{mtls.APIGateway}},
		// An operator's catalogue (ADR-0161): the Gateway, for the roles of the token it verified.
		{Method: http.MethodGet, Path: "/vault/v1/usable-accounts", Callers: []string{mtls.APIGateway}},
		// Shadow policy administration is Gateway-only; the Broker uses its separate runtime route.
		{Method: http.MethodGet, Path: "/vault/v1/accounts/{account_id}/shadow-policy", Template: true, Callers: []string{mtls.APIGateway}},
		// Account metadata: the Broker resolves where and as whom to connect.
		{Method: http.MethodGet, Path: "/vault/v1/accounts/", Prefix: true, Callers: []string{mtls.APIGateway, mtls.SessionBroker}},
		{Method: http.MethodDelete, Path: "/vault/v1/accounts/", Prefix: true, Callers: []string{mtls.APIGateway}},
		// Pinning a target's host key (ADR-0039): an administrator, through the Gateway.
		{Method: http.MethodPut, Path: "/vault/v1/accounts/", Prefix: true, Callers: []string{mtls.APIGateway}},

		// What Kubernetes declares (ADR-0242): target-discovery reports it and reads nothing back; an
		// administrator reads, adopts or sets aside, through the Gateway.
		{Method: http.MethodPut, Path: "/vault/v1/declared-targets", Callers: []string{mtls.TargetDiscovery}},
		{Method: http.MethodGet, Path: "/vault/v1/target-declarations", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/vault/v1/target-declarations/{namespace}/{name}/adoption", Template: true, Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/vault/v1/target-declarations/{namespace}/{name}/dismissal", Template: true, Callers: []string{mtls.APIGateway}},

		{Method: http.MethodGet, Path: "/metrics", Callers: []string{mtls.Any}}, // ADR-0135: pool telemetry
		{Path: "/healthz", Callers: []string{mtls.Any}},
	}
}
