package interfaces

import (
	"net/http"

	"github.com/openbastion/openbastion/pkg/mtls"
)

// CallerRules says which services may call which route of the Authentication
// Service (ADR-0010). A route not listed here is refused to everyone.
func CallerRules() []mtls.Rule {
	return []mtls.Rule{
		// The Gateway is the only door for users: it forwards the login and asks
		// whether a bearer token is valid.
		{Method: http.MethodPost, Path: "/auth/v1/login", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/auth/v1/verify", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodGet, Path: "/auth/v1/internal/users/{user_id}/authorization-context", Template: true, Callers: []string{mtls.WorkflowService, mtls.SessionBroker}},
		// A user's own profile (ADR-0163): the Gateway alone, with the verified token's sub.
		{Method: http.MethodGet, Path: "/auth/v1/internal/users/{user_id}/profile", Template: true, Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/auth/v1/internal/users/profiles/resolve", Callers: []string{mtls.APIGateway}}, // ADR-0214
		// A user's own means of signing in, and their names (ADR-0175): the Gateway alone, with the
		// verified token's sub.
		{Method: http.MethodGet, Path: "/auth/v1/internal/users/{user_id}/devices", Template: true, Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPatch, Path: "/auth/v1/internal/users/{user_id}/devices/{device_id}", Template: true, Callers: []string{mtls.APIGateway}},
		{Method: http.MethodDelete, Path: "/auth/v1/internal/users/{user_id}/devices/{device_id}", Template: true, Callers: []string{mtls.APIGateway}}, // ADR-0178
		// ADR-0177: the holder's recovery codes, through the Gateway only.
		{Method: http.MethodPost, Path: "/auth/v1/internal/users/{user_id}/recovery-codes/start", Template: true, Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/auth/v1/internal/users/{user_id}/recovery-codes", Template: true, Callers: []string{mtls.APIGateway}},
		// Federated login (ADR-0035): the Gateway forwards both ends of it.
		{Method: http.MethodGet, Path: "/auth/v1/oidc", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/auth/v1/oidc/start", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/auth/v1/discover", Callers: []string{mtls.APIGateway}}, // ADR-0180
		{Method: http.MethodPost, Path: "/auth/v1/oidc/callback", Callers: []string{mtls.APIGateway}},
		// Login with a SAML provider (ADR-0243): the Gateway forwards every step.
		{Method: http.MethodGet, Path: "/auth/v1/saml", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/auth/v1/saml/start", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/auth/v1/saml/response", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/auth/v1/saml/finish", Callers: []string{mtls.APIGateway}},
		// SCIM (ADR-0244): the Gateway forwards it, and the provider's secret opens it; the secrets are
		// the operator's.
		{Method: http.MethodGet, Path: "/auth/v1/scim/v2/ServiceProviderConfig", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodGet, Path: "/auth/v1/scim/v2/ResourceTypes", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodGet, Path: "/auth/v1/scim/v2/Schemas", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodGet, Path: "/auth/v1/scim/v2/Users", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/auth/v1/scim/v2/Users", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodGet, Path: "/auth/v1/scim/v2/Users/{id}", Template: true, Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPut, Path: "/auth/v1/scim/v2/Users/{id}", Template: true, Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPatch, Path: "/auth/v1/scim/v2/Users/{id}", Template: true, Callers: []string{mtls.APIGateway}},
		{Method: http.MethodDelete, Path: "/auth/v1/scim/v2/Users/{id}", Template: true, Callers: []string{mtls.APIGateway}},
		{Method: http.MethodGet, Path: "/auth/v1/scim/v2/Groups", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/auth/v1/scim/v2/Groups", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodGet, Path: "/auth/v1/scim/v2/Groups/{id}", Template: true, Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPut, Path: "/auth/v1/scim/v2/Groups/{id}", Template: true, Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPatch, Path: "/auth/v1/scim/v2/Groups/{id}", Template: true, Callers: []string{mtls.APIGateway}},
		{Method: http.MethodDelete, Path: "/auth/v1/scim/v2/Groups/{id}", Template: true, Callers: []string{mtls.APIGateway}},
		{Method: http.MethodGet, Path: "/auth/v1/internal/scim-status", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/auth/v1/scim-departures/confirm", Callers: []string{mtls.AdminCLI}},
		{Method: http.MethodGet, Path: "/auth/v1/scim-tokens", Callers: []string{mtls.AdminCLI}},
		{Method: http.MethodPost, Path: "/auth/v1/scim-tokens", Callers: []string{mtls.AdminCLI}},
		{Method: http.MethodPost, Path: "/auth/v1/scim-tokens/revoke", Callers: []string{mtls.AdminCLI}},
		// Directory login (ADR-0061): the Gateway forwards it, and asks whether it is on.
		{Method: http.MethodGet, Path: "/auth/v1/ldap", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/auth/v1/ldap/login", Callers: []string{mtls.APIGateway}},
		// The second factor (ADR-0062): the user's steps through the Gateway; the administrator's
		// gestures from the CLI only.
		{Method: http.MethodPost, Path: "/auth/v1/mfa/verify", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/auth/v1/mfa/push/start", Callers: []string{mtls.APIGateway}},                                                         // ADR-0179
		{Method: http.MethodPost, Path: "/auth/v1/mfa/push/poll", Callers: []string{mtls.APIGateway}},                                                          // ADR-0179
		{Method: http.MethodGet, Path: "/auth/v1/internal/users/{user_id}/login-approvals", Template: true, Callers: []string{mtls.APIGateway}},                // ADR-0179
		{Method: http.MethodPost, Path: "/auth/v1/internal/users/{user_id}/login-approvals/{approval_id}", Template: true, Callers: []string{mtls.APIGateway}}, // ADR-0179
		{Method: http.MethodPost, Path: "/auth/v1/mfa/recovery/verify", Callers: []string{mtls.APIGateway}},                                                    // ADR-0177
		{Method: http.MethodPost, Path: "/auth/v1/mfa/enroll", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/auth/v1/mfa/enroll/confirm", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/auth/v1/mfa/webauthn/verify", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/auth/v1/mfa/webauthn/enroll/confirm", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/auth/v1/mfa/webauthn/keys/add", Callers: []string{mtls.APIGateway}}, // ADR-0066
		// A passkey signs in without a password (ADR-0176): the Gateway forwards both steps.
		{Method: http.MethodGet, Path: "/auth/v1/passkey", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/auth/v1/passkey/start", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/auth/v1/passkey/verify", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/auth/v1/mfa/keys", Callers: []string{mtls.AdminCLI}},
		{Method: http.MethodPost, Path: "/auth/v1/mfa/revoke-key", Callers: []string{mtls.AdminCLI}},
		{Method: http.MethodPost, Path: "/auth/v1/mfa/enrollment-codes", Callers: []string{mtls.AdminCLI}},
		{Method: http.MethodPost, Path: "/auth/v1/lockout/clear", Callers: []string{mtls.AdminCLI}}, // ADR-0181
		{Method: http.MethodPost, Path: "/auth/v1/mfa/reset", Callers: []string{mtls.AdminCLI}},
		// ADR-0097: action-bound step-up is internal to the Session Broker; never public.
		{Method: http.MethodPost, Path: "/auth/v1/internal/action-step-up/start", Callers: []string{mtls.SessionBroker}},
		{Method: http.MethodPost, Path: "/auth/v1/internal/action-step-up/verify", Callers: []string{mtls.SessionBroker}},
		{Method: http.MethodPost, Path: "/auth/v1/internal/action-step-up/consume", Callers: []string{mtls.SessionBroker}},
		// Creating a local user has no public surface yet: it is operator tooling.
		{Method: http.MethodPost, Path: "/auth/v1/users", Callers: []string{mtls.AdminCLI}},
		{Method: http.MethodPost, Path: "/auth/v1/users/disable", Callers: []string{mtls.AdminCLI}}, // ADR-0229
		{Method: http.MethodPost, Path: "/auth/v1/users/enable", Callers: []string{mtls.AdminCLI}},  // ADR-0229
		{Method: http.MethodPost, Path: "/auth/v1/users/roles", Callers: []string{mtls.AdminCLI}},   // ADR-0229
		{Method: http.MethodPost, Path: "/auth/v1/users/activation-code", Callers: []string{mtls.AdminCLI}},
		// ADR-0229 §3: the accounts through the public API, whose rights the Gateway checks.
		{Method: http.MethodPost, Path: "/auth/v1/internal/accounts", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/auth/v1/internal/accounts/search", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodGet, Path: "/auth/v1/internal/accounts/{user_id}", Template: true, Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/auth/v1/internal/accounts/{user_id}/roles", Template: true, Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/auth/v1/internal/accounts/{user_id}/disable", Template: true, Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/auth/v1/internal/accounts/{user_id}/enable", Template: true, Callers: []string{mtls.APIGateway}},
		{Method: http.MethodPost, Path: "/auth/v1/internal/accounts/{user_id}/activation-code", Template: true, Callers: []string{mtls.APIGateway}},
		// ADR-0231 §7: the second factor of a withdrawal is asked by the service that does it. The
		// Gateway cannot answer in its place.
		{Method: http.MethodPost, Path: "/auth/v1/internal/policy-proof", Callers: []string{mtls.Authorization}},
		{Method: http.MethodPost, Path: "/auth/v1/activate", Callers: []string{mtls.APIGateway}},
		{Method: http.MethodGet, Path: "/metrics", Callers: []string{mtls.Any}}, // ADR-0135: pool telemetry
		{Path: "/healthz", Callers: []string{mtls.Any}},
	}
}
