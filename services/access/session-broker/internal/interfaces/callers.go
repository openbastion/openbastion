package interfaces

import (
	"net/http"

	"github.com/openbastion/openbastion/pkg/mtls"
)

// CallerRules says which services may call which route of the Session Broker
// (ADR-0010). A route not listed here is refused to everyone.
//
// Sessions are requested, connected to and ended by users, who reach the Broker
// through the Gateway only. The Gateway states who the user is (requestedBy,
// actorRoles); the Broker believes it because nobody else may say it.
func CallerRules() []mtls.Rule {
	return []mtls.Rule{
		{Path: "/sessions", Callers: []string{mtls.APIGateway}},
		{Path: "/sessions/", Prefix: true, Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/internal/v1/shadow-ended", Callers: []string{mtls.RDPVNCProxy}},
		{Method: http.MethodPost, Path: "/internal/v1/takeover-ended", Callers: []string{mtls.RDPVNCProxy}},
		// ADR-0223 §4: each of the three may report its own kind of change only, see the handler.
		{Method: http.MethodPost, Path: reevaluatePath, Callers: []string{mtls.Authorization, mtls.Authentication, mtls.PasswordVault}},
		{Method: http.MethodGet, Path: "/metrics", Callers: []string{mtls.Any}}, // ADR-0135: pool telemetry
		{Path: "/healthz", Callers: []string{mtls.Any}},
	}
}
