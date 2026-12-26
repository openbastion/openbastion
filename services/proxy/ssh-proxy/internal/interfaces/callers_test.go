package interfaces

import (
	"os"
	"regexp"
	"testing"

	"github.com/openbastion/openbastion/pkg/mtls/mtlstest"
)

func TestCallerRules(t *testing.T) {
	mtlstest.Check(t, CallerRules(), []mtlstest.Case{
		mtlstest.Allow("session-broker", "POST", "/internal/v1/establish-session"),
		// none of these may open a session, and so none may ask for break-glass
		mtlstest.Deny("api-gateway", "POST", "/internal/v1/establish-session"),
		mtlstest.Deny("command-recorder", "POST", "/internal/v1/establish-session"),
		mtlstest.Deny("password-vault", "POST", "/internal/v1/establish-session"),
		mtlstest.Deny("admin-cli", "POST", "/internal/v1/establish-session"),
		mtlstest.Deny("ssh-proxy", "POST", "/internal/v1/establish-session"),
		mtlstest.Deny("session-broker", "GET", "/internal/v1/establish-session"),
		mtlstest.Allow("session-broker", "GET", "/healthz"),
		// Cutting a session is the Broker's decision alone (ADR-0018): none of these may
		// end somebody's session, and the Broker's own route does not answer a GET.
		mtlstest.Allow("session-broker", "POST", "/internal/v1/revoke-session"),
		mtlstest.Allow("session-broker", "POST", "/internal/v1/inject-vault-secret"),
		mtlstest.Allow("api-gateway", "GET", "/internal/v1/terminal"),
		mtlstest.Deny("session-broker", "GET", "/internal/v1/terminal"),
		mtlstest.Deny("command-recorder", "GET", "/internal/v1/terminal"),
		mtlstest.Deny("api-gateway", "POST", "/internal/v1/terminal"),
		// Browser SFTP (ADR-0202) is the Gateway's alone, like the terminal.
		mtlstest.Allow("api-gateway", "GET", "/internal/v1/sftp"),
		mtlstest.Deny("session-broker", "GET", "/internal/v1/sftp"),
		mtlstest.Deny("command-recorder", "GET", "/internal/v1/sftp"),
		mtlstest.Deny("rdp-vnc-proxy", "GET", "/internal/v1/sftp"),
		mtlstest.Deny("api-gateway", "POST", "/internal/v1/sftp"),
		mtlstest.Deny("api-gateway", "POST", "/internal/v1/inject-vault-secret"),
		mtlstest.Deny("command-recorder", "POST", "/internal/v1/inject-vault-secret"),
		mtlstest.Deny("password-vault", "POST", "/internal/v1/inject-vault-secret"),
		mtlstest.Deny("ssh-proxy", "POST", "/internal/v1/inject-vault-secret"),
		mtlstest.Deny("api-gateway", "POST", "/internal/v1/revoke-session"),
		mtlstest.Deny("command-recorder", "POST", "/internal/v1/revoke-session"),
		mtlstest.Deny("password-vault", "POST", "/internal/v1/revoke-session"),
		mtlstest.Deny("authorization", "POST", "/internal/v1/revoke-session"),
		mtlstest.Deny("admin-cli", "POST", "/internal/v1/revoke-session"),
		mtlstest.Deny("ssh-proxy", "POST", "/internal/v1/revoke-session"),
		mtlstest.Deny("session-broker", "GET", "/internal/v1/revoke-session"),
		mtlstest.Deny("session-broker", "DELETE", "/internal/v1/revoke-session"),
	})
}

// The routes are read from the source, not only listed here: /internal/v1/sftp was registered with no
// rule and missing from the list, so the test passed while the Gateway got 403 under mutual TLS.
func TestEveryRegisteredRouteHasACaller(t *testing.T) {
	routes := []mtlstest.Route{
		{Method: "POST", Path: "/internal/v1/establish-session"}, {Method: "POST", Path: "/internal/v1/revoke-session"},
		{Method: "POST", Path: "/internal/v1/inject-vault-secret"},
		{Method: "GET", Path: "/internal/v1/terminal"},
		{Method: "GET", Path: "/internal/v1/sftp"},
		{Method: "GET", Path: "/healthz"},
	}
	mtlstest.CheckRoutes(t, NewHTTPServer(nil, "").Routes(), CallerRules(), routes)

	listed := map[string]bool{}
	for _, r := range routes {
		listed[r.Path] = true
	}
	source, err := os.ReadFile("http.go")
	if err != nil {
		t.Fatal(err)
	}
	registered := regexp.MustCompile(`mux\.Handle(?:Func)?\("([^"]+)"`).FindAllSubmatch(source, -1)
	if len(registered) != len(routes) {
		t.Errorf("http.go registers %d routes, this test lists %d", len(registered), len(routes))
	}
	for _, m := range registered {
		if !listed[string(m[1])] {
			t.Errorf("%s is registered in http.go but missing from this test", m[1])
		}
	}
}
