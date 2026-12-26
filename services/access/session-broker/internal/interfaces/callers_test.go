package interfaces

import (
	"testing"

	"github.com/openbastion/openbastion/pkg/mtls/mtlstest"
)

func TestCallerRules(t *testing.T) {
	mtlstest.Check(t, CallerRules(), []mtlstest.Case{
		mtlstest.Allow("api-gateway", "POST", "/sessions"),
		mtlstest.Allow("api-gateway", "GET", "/sessions/s1"),
		mtlstest.Allow("api-gateway", "GET", "/sessions/mine"), // ADR-0161
		mtlstest.Deny("password-vault", "GET", "/sessions/mine"),
		mtlstest.Deny("admin-cli", "GET", "/sessions/mine"),
		mtlstest.Allow("api-gateway", "DELETE", "/sessions/s1"),
		mtlstest.Allow("api-gateway", "POST", "/sessions/s1/connect"),
		mtlstest.Allow("api-gateway", "POST", "/sessions/s1/approve"),
		mtlstest.Allow("api-gateway", "POST", "/sessions/s1/reject"),
		mtlstest.Allow("api-gateway", "POST", "/sessions/s1/secret-injection-step-up"),
		mtlstest.Allow("api-gateway", "POST", "/sessions/s1/secret-injection"),
		mtlstest.Allow("api-gateway", "POST", "/sessions/s1/shadow-step-up"),
		mtlstest.Allow("api-gateway", "POST", "/sessions/s1/shadow-requests"),
		mtlstest.Allow("api-gateway", "POST", "/sessions/s1/shadow-attach-ticket"),
		// ADR-0228 (c)
		mtlstest.Allow("ssh-proxy", "POST", "/internal/v1/command-reviews"),
		mtlstest.Allow("ssh-proxy", "POST", "/internal/v1/command-reviews/r1/claim"),
		mtlstest.Allow("ssh-proxy", "POST", "/internal/v1/command-reviews/r1/cancel"),
		mtlstest.Deny("api-gateway", "POST", "/internal/v1/command-reviews"),
		mtlstest.Deny("api-gateway", "POST", "/internal/v1/command-reviews/r1/claim"),
		mtlstest.Deny("rdp-vnc-proxy", "POST", "/internal/v1/command-reviews/r1/claim"),
		mtlstest.Deny("workflow-service", "POST", "/internal/v1/command-reviews/r1/cancel"),
		mtlstest.Allow("api-gateway", "GET", "/command-reviews"),
		mtlstest.Allow("api-gateway", "GET", "/command-reviews/r1"),
		mtlstest.Allow("api-gateway", "POST", "/command-reviews/r1/approve"),
		mtlstest.Allow("api-gateway", "POST", "/command-reviews/r1/reject"),
		mtlstest.Deny("ssh-proxy", "GET", "/command-reviews"),
		mtlstest.Deny("ssh-proxy", "GET", "/command-reviews/r1"),
		mtlstest.Deny("ssh-proxy", "POST", "/command-reviews/r1/approve"),
		mtlstest.Deny("ssh-proxy", "POST", "/command-reviews/r1/reject"),
		mtlstest.Allow("rdp-vnc-proxy", "POST", "/internal/v1/shadow-ended"),
		mtlstest.Allow("rdp-vnc-proxy", "POST", "/internal/v1/takeover-ended"),
		mtlstest.Deny("api-gateway", "POST", "/internal/v1/takeover-ended"),
		mtlstest.Deny("api-gateway", "POST", "/internal/v1/shadow-ended"),
		mtlstest.Deny("ssh-proxy", "POST", "/internal/v1/shadow-ended"),
		mtlstest.Allow("authorization", "POST", "/internal/v1/reevaluate-sessions"),
		mtlstest.Allow("authentication", "POST", "/internal/v1/reevaluate-sessions"),
		mtlstest.Allow("password-vault", "POST", "/internal/v1/reevaluate-sessions"),
		mtlstest.Deny("api-gateway", "POST", "/internal/v1/reevaluate-sessions"),
		mtlstest.Deny("ssh-proxy", "POST", "/internal/v1/reevaluate-sessions"),
		mtlstest.Deny("rdp-vnc-proxy", "POST", "/internal/v1/reevaluate-sessions"),
		mtlstest.Deny("command-recorder", "POST", "/internal/v1/reevaluate-sessions"),
		mtlstest.Deny("audit-service", "POST", "/internal/v1/reevaluate-sessions"),
		mtlstest.Deny("workflow-service", "POST", "/internal/v1/reevaluate-sessions"),
		mtlstest.Deny("admin-cli", "POST", "/internal/v1/reevaluate-sessions"),
		mtlstest.Deny("session-broker", "POST", "/internal/v1/reevaluate-sessions"),
		mtlstest.Deny("authorization", "GET", "/internal/v1/reevaluate-sessions"),
		mtlstest.Allow("api-gateway", "GET", "/sessions/s1/shadow-requests"),
		mtlstest.Allow("api-gateway", "POST", "/sessions/s1/shadow-requests/shd_1/decision"),
		mtlstest.Deny("password-vault", "POST", "/sessions/s1/shadow-requests"),
		mtlstest.Deny("rdp-vnc-proxy", "POST", "/sessions/s1/shadow-requests/shd_1/decision"),
		// the listing of the requests that wait (ADR-0012): the Gateway states who is
		// asking and with which roles, so nobody else may ask
		mtlstest.Allow("api-gateway", "GET", "/sessions"),
		mtlstest.Deny("password-vault", "GET", "/sessions"),
		mtlstest.Deny("ssh-proxy", "GET", "/sessions"),
		mtlstest.Deny("authentication", "GET", "/sessions"),
		mtlstest.Deny("authorization", "GET", "/sessions"),
		mtlstest.Deny("command-recorder", "GET", "/sessions"),
		mtlstest.Deny("audit-service", "GET", "/sessions"),
		mtlstest.Deny("admin-cli", "GET", "/sessions"),
		mtlstest.Deny("session-broker", "GET", "/sessions"),
		// a decision on a break-glass request (ADR-0011): the Gateway states who decides,
		// so nobody else may — whatever identity they hold
		mtlstest.Deny("password-vault", "POST", "/sessions/s1/secret-injection-step-up"),
		mtlstest.Deny("ssh-proxy", "POST", "/sessions/s1/secret-injection"),
		mtlstest.Deny("authentication", "POST", "/sessions/s1/secret-injection"),
		mtlstest.Deny("password-vault", "POST", "/sessions/s1/approve"),
		mtlstest.Deny("ssh-proxy", "POST", "/sessions/s1/approve"),
		mtlstest.Deny("authentication", "POST", "/sessions/s1/approve"),
		mtlstest.Deny("authorization", "POST", "/sessions/s1/reject"),
		mtlstest.Deny("command-recorder", "POST", "/sessions/s1/reject"),
		mtlstest.Deny("admin-cli", "POST", "/sessions/s1/approve"),
		mtlstest.Deny("session-broker", "POST", "/sessions/s1/approve"),
		// a forged requestedBy/actorRoles or break-glass request from any other service
		mtlstest.Deny("ssh-proxy", "POST", "/sessions"),
		mtlstest.Deny("password-vault", "POST", "/sessions"),
		mtlstest.Deny("command-recorder", "POST", "/sessions/s1/connect"),
		mtlstest.Deny("admin-cli", "POST", "/sessions"),
		mtlstest.Deny("session-broker", "POST", "/sessions"),
		mtlstest.Allow("ssh-proxy", "GET", "/healthz"),
		mtlstest.Allow("admin-cli", "GET", "/metrics"),
	})
}

func TestEveryRegisteredRouteHasACaller(t *testing.T) {
	mtlstest.CheckRoutes(t, NewHTTPServer(nil).Routes(), CallerRules(), []mtlstest.Route{
		{Method: "GET", Path: "/metrics"},
		{Method: "POST", Path: "/internal/v1/command-reviews"}, {Method: "POST", Path: "/internal/v1/command-reviews/r1/claim"},
		{Method: "POST", Path: "/internal/v1/command-reviews/r1/cancel"}, {Method: "GET", Path: "/command-reviews"},
		{Method: "GET", Path: "/command-reviews/r1"}, {Method: "POST", Path: "/command-reviews/r1/approve"},
		{Method: "POST", Path: "/command-reviews/r1/reject"},
		{Method: "POST", Path: "/sessions"}, {Method: "GET", Path: "/sessions"}, {Method: "GET", Path: "/sessions/s1"},
		{Method: "GET", Path: "/sessions/mine"},
		{Method: "POST", Path: "/sessions/s1/connect"}, {Method: "POST", Path: "/sessions/s1/approve"},
		{Method: "POST", Path: "/sessions/s1/reject"},
		{Method: "POST", Path: "/sessions/s1/secret-injection-step-up"},
		{Method: "POST", Path: "/sessions/s1/secret-injection"},
		{Method: "POST", Path: "/sessions/s1/shadow-step-up"},
		{Method: "POST", Path: "/sessions/s1/shadow-requests"},
		{Method: "POST", Path: "/sessions/s1/shadow-attach-ticket"},
		{Method: "POST", Path: "/internal/v1/shadow-ended"},
		{Method: "POST", Path: "/internal/v1/takeover-ended"},
		{Method: "GET", Path: "/sessions/s1/shadow-requests"},
		{Method: "POST", Path: "/sessions/s1/shadow-requests/shd_1/decision"},
		{Method: "GET", Path: "/healthz"},
	})
}
