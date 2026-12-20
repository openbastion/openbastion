package integration_test

import (
	"strings"
	"testing"
)

// screenAnswerLeak returns the first trace of the proxy ticket or of the proxy's address found in
// the answer of POST /sessions/{id}/connect for a screen session, or "" when there is none.
//
// The proxy listens on 127.0.0.1:18845 in TestScreenFlow. Its port is looked for with the colon
// that joins it to a host: the bare digits also occur by chance in the nanoseconds of expiresAt
// ("…22:48:00.188459964Z") or in a hexadecimal session identifier, and then failed the test
// without any leak. An RFC 3339 time puts a colon only before two-digit minutes and seconds.
func screenAnswerLeak(body string) string {
	for _, leak := range []string{"ticket", "proxyEndpoint", ":18845"} {
		if strings.Contains(body, leak) {
			return leak
		}
	}
	return ""
}

func TestScreenAnswerLeak_FindsTheProxyAddressButNotDigitsThatHappenToMatchItsPort(t *testing.T) {
	for _, c := range []struct{ name, body, want string }{
		{"the answer seen in CI, whose nanoseconds hold the port's digits",
			`{"protocol":"vnc","attach":"/sessions/session_20f65b41c4adb0c3/screen","expiresAt":"2026-12-19T22:48:00.188459964Z"}`, ""},
		{"a session identifier that holds the port's digits",
			`{"protocol":"vnc","attach":"/sessions/session_0188450000000000/screen","expiresAt":"2026-12-19T22:48:00Z"}`, ""},
		{"the proxy's address", `{"attach":"127.0.0.1:18845"}`, ":18845"},
		{"the proxy's URL", `{"attach":"https://127.0.0.1:18845/screen"}`, ":18845"},
		{"the port as a JSON number", `{"port":18845}`, ":18845"},
		{"the Broker's endpoint field", `{"proxyEndpoint":"rdp-vnc-proxy:8090"}`, "proxyEndpoint"},
		{"the Broker's ticket", `{"ticket":"opaque"}`, "ticket"},
	} {
		if got := screenAnswerLeak(c.body); got != c.want {
			t.Errorf("%s: screenAnswerLeak(%s) = %q, want %q", c.name, c.body, got, c.want)
		}
	}
}
