package interfaces

import (
	"net/http"

	"github.com/openbastion/openbastion/pkg/mtls"
)

// CallerRules says which services may call which internal route of Host Telemetry (ADR-0010). An agent is
// not one of them: its key opens the other port, and nothing here.
func CallerRules() []mtls.Rule {
	return []mtls.Rule{
		// All on behalf of the user the Gateway authenticated.
		{Method: http.MethodGet, Path: "/host-telemetry/v1/hosts", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/host-telemetry/v1/hosts", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/host-telemetry/v1/hosts/{host}/enrollment", Template: true, Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/host-telemetry/v1/hosts/{host}/revocation", Template: true, Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/host-telemetry/v1/events/search", Callers: []string{mtls.APIGateway}},
		{Path: "/healthz", Callers: []string{mtls.Any}},
	}
}
