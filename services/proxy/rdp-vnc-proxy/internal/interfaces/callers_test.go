package interfaces

import (
	"github.com/openbastion/openbastion/pkg/mtls/mtlstest"
	"testing"
)

func TestCallerRules(t *testing.T) {
	mtlstest.Check(t, CallerRules(), []mtlstest.Case{
		mtlstest.Allow("session-broker", "POST", "/internal/v1/establish-session"),
		mtlstest.Deny("api-gateway", "POST", "/internal/v1/establish-session"),
		mtlstest.Deny("password-vault", "POST", "/internal/v1/establish-session"),
		mtlstest.Allow("session-broker", "POST", "/internal/v1/revoke-session"),
		mtlstest.Deny("api-gateway", "POST", "/internal/v1/revoke-session"),
		mtlstest.Allow("session-broker", "POST", "/internal/v1/inject-vault-secret"),
		mtlstest.Allow("session-broker", "POST", "/internal/v1/authorize-paste"),
		mtlstest.Allow("session-broker", "POST", "/internal/v1/establish-shadow"),
		mtlstest.Allow("session-broker", "POST", "/internal/v1/renew-shadow"),
		mtlstest.Allow("session-broker", "POST", "/internal/v1/revoke-shadow"),
		mtlstest.Allow("session-broker", "POST", "/internal/v1/prepare-takeover"),
		mtlstest.Allow("session-broker", "POST", "/internal/v1/activate-takeover"),
		mtlstest.Allow("session-broker", "POST", "/internal/v1/revoke-takeover"),
		mtlstest.Deny("api-gateway", "POST", "/internal/v1/prepare-takeover"),
		mtlstest.Allow("api-gateway", "GET", "/internal/v1/takeover-screen"),
		mtlstest.Deny("session-broker", "GET", "/internal/v1/takeover-screen"),
		mtlstest.Allow("api-gateway", "GET", "/internal/v1/shadow-screen"),
		mtlstest.Deny("api-gateway", "POST", "/internal/v1/establish-shadow"),
		mtlstest.Deny("api-gateway", "POST", "/internal/v1/renew-shadow"),
		mtlstest.Deny("password-vault", "POST", "/internal/v1/revoke-shadow"),
		mtlstest.Deny("session-broker", "GET", "/internal/v1/shadow-screen"),
		mtlstest.Deny("api-gateway", "POST", "/internal/v1/authorize-paste"),
		mtlstest.Deny("password-vault", "POST", "/internal/v1/authorize-paste"),
		mtlstest.Deny("ssh-proxy", "POST", "/internal/v1/authorize-paste"),
		mtlstest.Deny("api-gateway", "POST", "/internal/v1/inject-vault-secret"),
		mtlstest.Deny("password-vault", "POST", "/internal/v1/inject-vault-secret"),
		mtlstest.Deny("ssh-proxy", "POST", "/internal/v1/inject-vault-secret"),
		mtlstest.Deny("command-recorder", "POST", "/internal/v1/inject-vault-secret"),
		mtlstest.Allow("api-gateway", "GET", "/internal/v1/screen"),
		mtlstest.Deny("session-broker", "GET", "/internal/v1/screen"),
		mtlstest.Deny("admin-cli", "GET", "/internal/v1/screen"),
		mtlstest.Allow("session-broker", "GET", "/healthz"),
		mtlstest.Allow("admin-cli", "GET", "/readyz"),
		mtlstest.Deny("api-gateway", "POST", "/readyz"),
	})
}
func TestEveryRegisteredRouteHasCallerRule(t *testing.T) {
	mtlstest.CheckRoutes(t, NewHTTPServer(nil, nil, nil, nil, "", nil).Routes(), CallerRules(), []mtlstest.Route{
		{Method: "POST", Path: "/internal/v1/establish-session"},
		{Method: "POST", Path: "/internal/v1/revoke-session"},
		{Method: "POST", Path: "/internal/v1/inject-vault-secret"},
		{Method: "POST", Path: "/internal/v1/establish-shadow"},
		{Method: "POST", Path: "/internal/v1/revoke-shadow"},
		{Method: "POST", Path: "/internal/v1/prepare-takeover"},
		{Method: "POST", Path: "/internal/v1/activate-takeover"},
		{Method: "POST", Path: "/internal/v1/revoke-takeover"},
		{Method: "GET", Path: "/internal/v1/takeover-screen"},
		{Method: "GET", Path: "/internal/v1/shadow-screen"},
		{Method: "GET", Path: "/internal/v1/screen"},
		{Method: "GET", Path: "/healthz"},
		{Method: "GET", Path: "/readyz"},
	})
}
