package interfaces

import (
	"testing"

	"github.com/openbastion/openbastion/pkg/mtls/mtlstest"
)

func TestCallerRules(t *testing.T) {
	mtlstest.Check(t, CallerRules(), []mtlstest.Case{
		mtlstest.Allow("session-broker", "POST", "/internal/v1/establish-session"),
		mtlstest.Allow("session-broker", "POST", "/internal/v1/revoke-session"),
		mtlstest.Allow("api-gateway", "GET", "/internal/v1/terminal"),
		mtlstest.Deny("api-gateway", "POST", "/internal/v1/establish-session"),
		mtlstest.Deny("session-broker", "GET", "/internal/v1/terminal"),
		mtlstest.Deny("ssh-proxy", "GET", "/internal/v1/terminal"),
		mtlstest.Deny("database-proxy", "POST", "/internal/v1/revoke-session"),
		mtlstest.Deny("admin-cli", "POST", "/internal/v1/establish-session"),
	})
}
