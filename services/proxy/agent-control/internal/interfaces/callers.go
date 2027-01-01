package interfaces

import (
	"net/http"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/mtls"
)

// CallerRules says which services may call which internal route of Agent Control (ADR-0010). An agent is
// not one of them: its key opens the other port, and nothing here.
func CallerRules() []mtls.Rule {
	return []mtls.Rule{
		// The administration of sites, on behalf of the user the Gateway authenticated.
		{Method: http.MethodGet, Path: "/agents/v1/sites", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/agents/v1/sites", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/agents/v1/sites/{site}/agents", Template: true, Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/agents/v1/sites/{site}/agents/{agent}/enrollment", Template: true, Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/agents/v1/sites/{site}/agents/{agent}/revocation", Template: true, Callers: []string{mtls.APIGateway}},
		// Whether the site an account to be created names exists.
		{Method: http.MethodGet, Path: "/agents/v1/sites/{site}", Template: true, Callers: []string{mtls.APIGateway}},
		// A connection to a target of a site (ADR-0250 § 19): whoever holds a secret for it, and nobody else.
		{Method: http.MethodPost, Path: agentlink.TunnelPath, Callers: []string{mtls.SSHProxy, mtls.RDPVNCProxy, mtls.DatabaseProxy, mtls.KubernetesProxy, mtls.PasswordVault}},
		{Path: "/healthz", Callers: []string{mtls.Any}},
	}
}
