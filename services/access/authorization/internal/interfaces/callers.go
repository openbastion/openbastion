package interfaces

import (
	"net/http"

	"github.com/openbastion/openbastion/pkg/mtls"
)

// CallerRules says which services may call which route of the Authorization
// Service (ADR-0010). A route not listed here is refused to everyone.
//
// Callers supply the roles they are asking about (check-access) or acting with
// (policies). The Gateway's roles come from its verified end-user token; other
// workloads may ask only on behalf of identities they received through their
// authenticated internal contracts. The caller table prevents arbitrary network
// clients and unrelated workloads from claiming platform-admin.
func CallerRules() []mtls.Rule {
	return []mtls.Rule{
		// Creating a policy is an administrative act, made on behalf of a user the
		// Gateway has authenticated.
		{Method: http.MethodPost, Path: "/authz/v1/policies", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/authz/v1/policies/conditional", Callers: []string{mtls.APIGateway}}, // ADR-0236
		// ADR-0225: the policies, and why a decision is what it is. Nobody else needs that detail:
		// the others have check-access.
		{Method: http.MethodPost, Path: "/authz/v1/policies/list", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/authz/v1/policies/explain", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/authz/v1/policies/simulate", Callers: []string{mtls.APIGateway}},
		// ADR-0231: taking a policy out of force.
		{Method: http.MethodPost, Path: "/authz/v1/policies/{policy_id}/withdraw", Template: true, Callers: []string{mtls.APIGateway}},
		// Every service that enforces RBAC on its own routes asks here.
		{Method: http.MethodPost, Path: "/authz/v1/check-access",
			Callers: []string{mtls.APIGateway, mtls.SessionBroker, mtls.WorkflowService, mtls.PasswordVault, mtls.CommandRecorder, mtls.VideoRecorder, mtls.AgentControl, mtls.HostTelemetry}},
		// ADR-0131: the Admin UI's capabilities, asked by the Gateway for the caller it verified.
		// ADR-0161: the Vault asks the same exact questions, in batches, for an operator's
		// catalogue of accounts — the decision session:create is granted on, never re-evaluated.
		{Method: http.MethodPost, Path: "/authz/v1/capabilities", Callers: []string{mtls.APIGateway, mtls.PasswordVault}},
		{Method: http.MethodGet, Path: "/metrics", Callers: []string{mtls.Any}}, // ADR-0135: pool telemetry
		{Path: "/healthz", Callers: []string{mtls.Any}},
	}
}
