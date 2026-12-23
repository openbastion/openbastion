package interfaces

import (
	"testing"

	"github.com/openbastion/openbastion/pkg/mtls/mtlstest"
)

func TestCallerRules(t *testing.T) {
	mtlstest.Check(t, CallerRules(), []mtlstest.Case{
		mtlstest.Allow("api-gateway", "POST", "/auth/v1/login"),
		mtlstest.Allow("api-gateway", "POST", "/auth/v1/verify"),
		mtlstest.Allow("workflow-service", "GET", "/auth/v1/internal/users/user_123/authorization-context"),
		mtlstest.Deny("api-gateway", "GET", "/auth/v1/internal/users/user_123/authorization-context"),
		mtlstest.Allow("session-broker", "GET", "/auth/v1/internal/users/user_123/authorization-context"), // ADR-0223
		// A user's own profile (ADR-0163): the Gateway alone.
		mtlstest.Allow("api-gateway", "GET", "/auth/v1/internal/users/user_123/profile"),
		mtlstest.Allow("api-gateway", "POST", "/auth/v1/internal/users/profiles/resolve"),
		mtlstest.Deny("admin-cli", "POST", "/auth/v1/internal/users/profiles/resolve"),
		mtlstest.Deny("api-gateway", "POST", "/auth/v1/internal/users/user_123/profile"),
		mtlstest.Deny("admin-cli", "GET", "/auth/v1/internal/users/user_123/profile"),
		mtlstest.Deny("workflow-service", "GET", "/auth/v1/internal/users/user_123/profile"),
		mtlstest.Deny("session-broker", "GET", "/auth/v1/internal/users/user_123/profile"),
		mtlstest.Deny("api-gateway", "GET", "/auth/v1/internal/users/user_123/profile/extra"),
		// A user's own means of signing in (ADR-0175, ADR-0178): the Gateway alone.
		mtlstest.Allow("api-gateway", "GET", "/auth/v1/internal/users/user_123/devices"),
		mtlstest.Allow("api-gateway", "PATCH", "/auth/v1/internal/users/user_123/devices/k_AAAAAAAAAAAAAAAAAAAAAA"),
		mtlstest.Allow("api-gateway", "DELETE", "/auth/v1/internal/users/user_123/devices/t_AAAAAAAAAAAAAAAAAAAAAA"),
		mtlstest.Deny("admin-cli", "DELETE", "/auth/v1/internal/users/user_123/devices/t_AAAAAAAAAAAAAAAAAAAAAA"),
		mtlstest.Deny("api-gateway", "PATCH", "/auth/v1/internal/users/user_123/devices"),
		mtlstest.Deny("api-gateway", "GET", "/auth/v1/internal/users/user_123/devices/k_AAAAAAAAAAAAAAAAAAAAAA/extra"),
		mtlstest.Deny("admin-cli", "GET", "/auth/v1/internal/users/user_123/devices"),
		mtlstest.Deny("admin-cli", "PATCH", "/auth/v1/internal/users/user_123/devices/k_AAAAAAAAAAAAAAAAAAAAAA"),
		mtlstest.Deny("workflow-service", "GET", "/auth/v1/internal/users/user_123/devices"),
		mtlstest.Deny("session-broker", "PATCH", "/auth/v1/internal/users/user_123/devices/k_AAAAAAAAAAAAAAAAAAAAAA"),
		mtlstest.Deny("workflow-service", "GET", "/auth/v1/internal/users/user_123/secrets"),
		mtlstest.Deny("workflow-service", "GET", "/auth/v1/internal/users/user_123/authorization-context/extra"),
		mtlstest.Allow("admin-cli", "POST", "/auth/v1/users"),
		// the Gateway cannot mint users, and nobody but the Gateway can verify tokens
		mtlstest.Deny("api-gateway", "POST", "/auth/v1/users"),
		mtlstest.Deny("session-broker", "POST", "/auth/v1/verify"),
		mtlstest.Allow("session-broker", "POST", "/auth/v1/internal/action-step-up/start"),
		mtlstest.Allow("session-broker", "POST", "/auth/v1/internal/action-step-up/verify"),
		mtlstest.Allow("session-broker", "POST", "/auth/v1/internal/action-step-up/consume"),
		mtlstest.Deny("api-gateway", "POST", "/auth/v1/internal/action-step-up/consume"),
		mtlstest.Deny("api-gateway", "POST", "/auth/v1/internal/action-step-up/start"),
		mtlstest.Deny("ssh-proxy", "POST", "/auth/v1/internal/action-step-up/verify"),
		mtlstest.Deny("ssh-proxy", "POST", "/auth/v1/login"),
		mtlstest.Deny("admin-cli", "POST", "/auth/v1/login"),
		mtlstest.Deny("admin-cli", "POST", "/auth/v1/verify"),
		mtlstest.Deny("api-gateway", "GET", "/auth/v1/verify"),
		mtlstest.Allow("password-vault", "GET", "/healthz"),
		// ADR-0061: directory login through the Gateway only.
		mtlstest.Allow("api-gateway", "GET", "/auth/v1/ldap"),
		mtlstest.Allow("api-gateway", "POST", "/auth/v1/ldap/login"),
		mtlstest.Deny("admin-cli", "POST", "/auth/v1/ldap/login"),
		mtlstest.Deny("session-broker", "POST", "/auth/v1/ldap/login"),
		// ADR-0062: the user's steps through the Gateway; the administrator's gestures from the CLI
		// only — the Gateway, which anyone reaches, can neither issue an enrollment code nor reset.
		mtlstest.Allow("api-gateway", "POST", "/auth/v1/mfa/verify"),
		mtlstest.Allow("api-gateway", "POST", "/auth/v1/mfa/enroll"),
		mtlstest.Allow("api-gateway", "POST", "/auth/v1/mfa/enroll/confirm"),
		mtlstest.Allow("api-gateway", "POST", "/auth/v1/mfa/webauthn/verify"), // ADR-0065
		mtlstest.Allow("api-gateway", "POST", "/auth/v1/mfa/webauthn/enroll/confirm"),
		mtlstest.Deny("admin-cli", "POST", "/auth/v1/mfa/webauthn/verify"),
		// ADR-0176: the passkey login through the Gateway only.
		mtlstest.Allow("api-gateway", "GET", "/auth/v1/passkey"),
		mtlstest.Deny("admin-cli", "GET", "/auth/v1/passkey"),
		mtlstest.Allow("api-gateway", "POST", "/auth/v1/passkey/start"),
		mtlstest.Allow("api-gateway", "POST", "/auth/v1/passkey/verify"),
		mtlstest.Deny("admin-cli", "POST", "/auth/v1/passkey/verify"),
		mtlstest.Deny("session-broker", "POST", "/auth/v1/passkey/start"),
		// ADR-0066: the user adds a key through the Gateway; only the CLI lists and revokes.
		mtlstest.Allow("api-gateway", "POST", "/auth/v1/mfa/webauthn/keys/add"),
		mtlstest.Allow("admin-cli", "POST", "/auth/v1/mfa/keys"),
		mtlstest.Allow("admin-cli", "POST", "/auth/v1/mfa/revoke-key"),
		mtlstest.Deny("api-gateway", "POST", "/auth/v1/mfa/keys"),
		mtlstest.Deny("api-gateway", "POST", "/auth/v1/mfa/revoke-key"),
		mtlstest.Allow("admin-cli", "POST", "/auth/v1/mfa/enrollment-codes"),
		mtlstest.Allow("admin-cli", "POST", "/auth/v1/lockout/clear"),
		// ADR-0177: the login's code and the holder's generation, through the Gateway only.
		mtlstest.Allow("api-gateway", "POST", "/auth/v1/mfa/recovery/verify"),
		mtlstest.Deny("admin-cli", "POST", "/auth/v1/mfa/recovery/verify"),
		mtlstest.Allow("api-gateway", "POST", "/auth/v1/internal/users/user_123/recovery-codes/start"),
		mtlstest.Allow("api-gateway", "POST", "/auth/v1/internal/users/user_123/recovery-codes"),
		mtlstest.Deny("admin-cli", "POST", "/auth/v1/internal/users/user_123/recovery-codes"),
		mtlstest.Deny("session-broker", "POST", "/auth/v1/internal/users/user_123/recovery-codes/start"),
		// ADR-0180: only the login page asks, through the Gateway.
		mtlstest.Allow("api-gateway", "POST", "/auth/v1/discover"),
		mtlstest.Deny("admin-cli", "POST", "/auth/v1/discover"),
		mtlstest.Deny("session-broker", "POST", "/auth/v1/discover"),
		mtlstest.Deny("api-gateway", "POST", "/auth/v1/lockout/clear"),
		mtlstest.Deny("session-broker", "POST", "/auth/v1/lockout/clear"),
		mtlstest.Allow("admin-cli", "POST", "/auth/v1/mfa/reset"),
		mtlstest.Deny("api-gateway", "POST", "/auth/v1/mfa/enrollment-codes"),
		mtlstest.Deny("api-gateway", "POST", "/auth/v1/mfa/reset"),
		mtlstest.Deny("admin-cli", "POST", "/auth/v1/mfa/verify"),
		mtlstest.Deny("session-broker", "POST", "/auth/v1/mfa/enrollment-codes"),
		mtlstest.Deny("api-gateway", "GET", "/auth/v1/mfa/enrollment-codes"),
		mtlstest.Allow("admin-cli", "GET", "/metrics"),
	})
}

func TestEveryRegisteredRouteHasACaller(t *testing.T) {
	mtlstest.CheckRoutes(t, NewHTTPServer(nil).Routes(), CallerRules(), []mtlstest.Route{
		{Method: "GET", Path: "/metrics"},
		{Method: "POST", Path: "/auth/v1/users"},
		{Method: "POST", Path: "/auth/v1/login"},
		{Method: "POST", Path: "/auth/v1/verify"},
		{Method: "GET", Path: "/auth/v1/internal/users/user_123/authorization-context"},
		{Method: "GET", Path: "/auth/v1/internal/users/user_123/profile"},
		{Method: "POST", Path: "/auth/v1/internal/users/profiles/resolve"},
		{Method: "GET", Path: "/auth/v1/internal/users/user_123/devices"},
		{Method: "PATCH", Path: "/auth/v1/internal/users/user_123/devices/k_AAAAAAAAAAAAAAAAAAAAAA"},
		{Method: "DELETE", Path: "/auth/v1/internal/users/user_123/devices/t_AAAAAAAAAAAAAAAAAAAAAA"},
		{Method: "GET", Path: "/auth/v1/oidc"},
		{Method: "POST", Path: "/auth/v1/oidc/start"},
		{Method: "POST", Path: "/auth/v1/discover"},
		{Method: "POST", Path: "/auth/v1/oidc/callback"},
		{Method: "GET", Path: "/auth/v1/ldap"},
		{Method: "POST", Path: "/auth/v1/ldap/login"},
		{Method: "POST", Path: "/auth/v1/mfa/verify"},
		{Method: "POST", Path: "/auth/v1/mfa/recovery/verify"},
		{Method: "POST", Path: "/auth/v1/internal/users/user_123/recovery-codes/start"},
		{Method: "POST", Path: "/auth/v1/internal/users/user_123/recovery-codes"},
		{Method: "POST", Path: "/auth/v1/mfa/enroll"},
		{Method: "POST", Path: "/auth/v1/mfa/enroll/confirm"},
		{Method: "POST", Path: "/auth/v1/mfa/webauthn/verify"},
		{Method: "POST", Path: "/auth/v1/mfa/webauthn/enroll/confirm"},
		{Method: "POST", Path: "/auth/v1/mfa/webauthn/keys/add"},
		{Method: "GET", Path: "/auth/v1/passkey"},
		{Method: "POST", Path: "/auth/v1/passkey/start"},
		{Method: "POST", Path: "/auth/v1/passkey/verify"},
		{Method: "POST", Path: "/auth/v1/mfa/keys"},
		{Method: "POST", Path: "/auth/v1/mfa/revoke-key"},
		{Method: "POST", Path: "/auth/v1/mfa/enrollment-codes"},
		{Method: "POST", Path: "/auth/v1/lockout/clear"},
		{Method: "POST", Path: "/auth/v1/mfa/reset"},
		{Method: "POST", Path: "/auth/v1/internal/action-step-up/start"},
		{Method: "POST", Path: "/auth/v1/internal/action-step-up/verify"},
		{Method: "POST", Path: "/auth/v1/internal/action-step-up/consume"},
		{Method: "GET", Path: "/healthz"},
	})
}
