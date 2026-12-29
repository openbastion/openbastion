package interfaces

import (
	"net/http"

	"github.com/openbastion/openbastion/pkg/mtls"
)

// CallerRules says which services may call which route of the Kubernetes Proxy (ADR-0010). A route not
// listed here is refused to everyone. The Session Broker alone establishes and cuts a session; the
// Gateway alone relays a terminal.
func CallerRules() []mtls.Rule {
	return []mtls.Rule{
		{Method: http.MethodPost, Path: "/internal/v1/establish-session", Callers: []string{mtls.SessionBroker}},
		{Method: http.MethodPost, Path: "/internal/v1/revoke-session", Callers: []string{mtls.SessionBroker}},
		{Method: http.MethodGet, Path: "/internal/v1/terminal", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodGet, Path: "/healthz", Callers: []string{mtls.Any}},
	}
}
