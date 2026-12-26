package application_test

import (
	"strings"
	"testing"

	"github.com/openbastion/openbastion/services/access/api-gateway/internal/application"
)

// ADR-0236 §5: the address the conditions of access are judged on is the client's own, whole, or none:
// never the edge's, and never one the client wrote.
func TestClientAddress(t *testing.T) {
	const edge = "10.0.0.2:4000"
	for name, c := range map[string]struct {
		trust, peer string
		xff         []string
		want        string // empty: not sure
	}{
		"nobody said what is in front":        {"", "192.168.1.9:1", nil, ""},
		"nor with a header":                   {"", "192.168.1.9:1", []string{"10.0.0.7"}, ""},
		"no reverse proxy: the peer":          {"none", "192.168.1.9:1", nil, "192.168.1.9"},
		"no reverse proxy: a forged header":   {" none ", "203.0.113.9:1", []string{"10.0.0.7"}, "203.0.113.9"},
		"through the edge":                    {"10.0.0.0/24", edge, []string{"203.0.113.9"}, "203.0.113.9"},
		"a client that forges behind it":      {"10.0.0.0/24", edge, []string{"192.168.1.1, 203.0.113.9"}, "203.0.113.9"},
		"in two lines":                        {"10.0.0.0/24", edge, []string{"192.168.1.1", "203.0.113.9"}, "203.0.113.9"},
		"past two edges":                      {"10.0.0.0/24", edge, []string{"203.0.113.9, 10.0.0.3"}, "203.0.113.9"},
		"around the edge":                     {"10.0.0.0/24", "203.0.113.9:1", []string{"10.0.0.7"}, "203.0.113.9"},
		"the edge says nothing":               {"10.0.0.0/24", edge, nil, ""},
		"only edges":                          {"10.0.0.0/24", edge, []string{"10.0.0.3, 10.0.0.4"}, ""},
		"what the edge wrote cannot be read":  {"10.0.0.0/24", edge, []string{"203.0.113.9, unknown"}, ""},
		"a chain too long":                    {"10.0.0.0/24", edge, []string{"203.0.113.9" + strings.Repeat(",10.0.0.3", application.MaxForwardedHops)}, ""},
		"no address at all":                   {"none", "@", nil, ""},
		"IPv6, whole: not the /64 of a limit": {"none", "[2001:db8:1:2::9]:1", nil, "2001:db8:1:2::9"},
		"IPv4 written in IPv6":                {"none", "[::ffff:192.168.1.9]:1", nil, "192.168.1.9"},
		"without its zone":                    {"none", "[fe80::1%eth0]:1", nil, "fe80::1"},
	} {
		trust, err := application.ParseTrustedProxies(c.trust)
		if err != nil {
			t.Fatal(err)
		}
		got := trust.ClientAddress(c.peer, c.xff)
		if c.want == "" && got.IsValid() || c.want != "" && got.String() != c.want {
			t.Errorf("%s: %v, want %q", name, got, c.want)
		}
	}
	if (*application.ProxyTrust)(nil).ClientAddress("10.0.0.7:1", nil).IsValid() {
		t.Error("a Gateway built by hand is sure of an address")
	}
	for _, bad := range []string{"none,10.0.0.2", "None", "no", "none none"} {
		if _, err := application.ParseTrustedProxies(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}
