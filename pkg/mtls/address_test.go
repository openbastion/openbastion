package mtls_test

import (
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/mtls/pki"
)

const vaultSocket = "/run/openbastion/password-vault/internal.sock"

// runtimes is the same service with mutual TLS and without.
func runtimes(t *testing.T, service string) (required, disabled *mtls.Runtime) {
	t.Helper()
	required, err := mtls.SetupWith(service, newEnv(t).issue(service, pki.IssueOptions{}))
	must(t, err)
	disabled, err = mtls.SetupWith(service, mtls.Settings{Mode: mtls.Disabled})
	must(t, err)
	return required, disabled
}

// A peer's address picks the transport by its scheme (ADR-0235); what it cannot read stops the
// service instead of failing at the first request.
func TestOrigin_TheSchemePicksTheTransport(t *testing.T) {
	required, disabled := runtimes(t, mtls.SessionBroker)
	long := "/" + strings.Repeat("a", 106)
	for _, c := range []struct{ address, required, disabled string }{ // "" is refused
		{"https://password-vault:8081", "https://password-vault:8081", "https://password-vault:8081"},
		{"https://vault.example", "https://vault.example", "https://vault.example"},
		{"tcp://password-vault:8081", "https://password-vault:8081", "http://password-vault:8081"},
		{"tcp://[::1]:8081", "https://[::1]:8081", "http://[::1]:8081"},
		{"http://127.0.0.1:8081", "", "http://127.0.0.1:8081"},
		{"unix://" + vaultSocket, "https://password-vault", ""},
		{"unix://" + long, "https://password-vault", ""},
		{"unix://" + long + "a", "", ""},
		{"unix://run/openbastion/vault.sock", "", ""},
		{"unix:///", "", ""},
		{"unix:///run//vault.sock", "", ""},
		{"unix:///run/../vault.sock", "", ""},
		{"unix:///run/vault/", "", ""},
		{"unix:///run/vault%2esock", "", ""},
		{"unix:///run/vault.sock?x", "", ""},
		{"unix:///run/vault.sock#x", "", ""},
		{"unix:///run/a.sock,b.sock", "", ""},
		{"unix:///run/a b.sock", "", ""},
		{"unix:" + vaultSocket, "", ""},
		{vaultSocket, "", ""},
		{"tcp://password-vault", "", ""},
		{"tcp://:8081", "", ""},
		{"tcp://password-vault:0", "", ""},
		{"tcp://password-vault:65536", "", ""},
		{"tcp://password-vault:+81", "", ""},
		{"tcp://password-vault:8081/", "", ""},
		{"tcp://user@password-vault:8081", "", ""},
		{"ssh://password-vault", "", ""},
		{"npipe:////./pipe/vault", "", ""},
		{"fd://3", "", ""},
		{"password-vault:8081", "", ""},
		{"", "", ""},
	} {
		for want, rt := range map[*string]*mtls.Runtime{&c.required: required, &c.disabled: disabled} {
			peer := mtls.Peer{URL: c.address, Service: mtls.PasswordVault}
			got, err := rt.Origin(peer)
			if got != *want || (err == nil) != (*want != "") {
				t.Errorf("mutual TLS %t, %q: got %q, %v; want %q", rt.Enabled(), c.address, got, err, *want)
			}
			if _, cerr := rt.Client(peer); (cerr == nil) != (err == nil) {
				t.Errorf("mutual TLS %t, %q: the client says %v, the origin %v", rt.Enabled(), c.address, cerr, err)
			}
		}
	}
	if _, err := required.Origin(mtls.Peer{URL: "unix://" + vaultSocket, Service: "evil.example/x"}); err == nil {
		t.Error("a socket was given the name of something that is not a service")
	}
}

// Two sockets of one service have one origin: a client cannot tell them apart, so it takes one.
func TestClient_OneSocketPerServiceAndClient(t *testing.T) {
	rt, _ := runtimes(t, mtls.SessionBroker)
	one := mtls.Peer{URL: "unix:///run/a/internal.sock", Service: mtls.SSHProxy}
	other := mtls.Peer{URL: "unix:///run/b/internal.sock", Service: mtls.SSHProxy}
	if _, err := rt.Client(one, one); err != nil {
		t.Errorf("the same peer twice: %v", err)
	}
	if _, err := rt.Client(one, other); err == nil {
		t.Error("two sockets behind one name: one would silently get the other's calls")
	}
	if _, err := rt.Client(one, mtls.Peer{URL: "https://ssh-proxy", Service: mtls.SSHProxy}); err == nil {
		t.Error("a socket and a port behind one name")
	}
}

// Where a service listens: INTERNAL_LISTEN or PORT, never both, its socket with neither, and never a
// port by accident.
func TestListenFromEnv(t *testing.T) {
	required, disabled := runtimes(t, mtls.PasswordVault)
	socket := "unix://" + vaultSocket
	for _, c := range []struct{ listen, port, required, disabled string }{ // "" is refused
		{"", "", socket, "tcp://:8081"}, // a port only when asked, or without mutual TLS
		{"", "9000", "tcp://:9000", "tcp://:9000"},
		{socket, "", socket, ""},
		{socket + ", tcp://127.0.0.1:8081", "", socket + ", tcp://127.0.0.1:8081", ""},
		{"tcp://:8081", "", "tcp://:8081", "tcp://:8081"},
		{"tcp://:8081", "8081", "", ""},
		{socket, "8081", "", ""},
		{socket + "," + socket, "", "", ""},
		{socket + ",", "", "", ""},
		{"tcp://:0", "", "", ""},
		{"tcp://:08081", "", "", ""},
		{"tcp://8081", "", "", ""},
		{"https://:8081", "", "", ""},
		{"fd://", "", "", ""},
		{":8081", "", "", ""},
		{"8081", "", "", ""},
		{"unix://relative.sock", "", "", ""},
	} {
		t.Setenv("INTERNAL_LISTEN", c.listen)
		t.Setenv("PORT", c.port)
		for want, rt := range map[*string]*mtls.Runtime{&c.required: required, &c.disabled: disabled} {
			got, err := rt.ListenFromEnv("8081")
			if got.String() != *want || (err == nil) != (*want != "") {
				t.Errorf("mutual TLS %t, INTERNAL_LISTEN=%q PORT=%q: got %q, %v; want %q", rt.Enabled(), c.listen, c.port, got, err, *want)
			}
		}
	}
}
