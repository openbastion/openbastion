//go:build unix

package mtls_test

import (
	"crypto/tls"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/mtls/pki"
)

// The place of a proxy travels from the Broker to the Gateway: host:port or a socket, and nothing
// that says more than a place.
func TestEndpointAddress(t *testing.T) {
	for _, c := range []struct{ endpoint, want string }{ // "" is refused
		{"ssh-proxy:8085", "tcp://ssh-proxy:8085"},
		{"[::1]:8085", "tcp://[::1]:8085"},
		{"unix://" + vaultSocket, "unix://" + vaultSocket},
		{"unix:///run/../etc/x.sock", ""},
		{"unix://run/x.sock", ""},
		{"unix:" + vaultSocket, ""},
		{vaultSocket, ""},
		{"tcp://ssh-proxy:8085", ""},
		{"https://ssh-proxy:8085", ""},
		{"ssh-proxy", ""},
		{":8085", ""},
		{"ssh-proxy:0", ""},
		{"ssh-proxy:8085/path", ""},
		{"user@ssh-proxy:8085", ""},
		{"ssh-proxy:8085?x=y", ""},
		{"ssh-proxy:8085#x", ""},
		{"", ""},
	} {
		if got, err := mtls.EndpointAddress(c.endpoint); got != c.want || (err == nil) != (c.want != "") {
			t.Errorf("%q: got %q, %v; want %q", c.endpoint, got, err, c.want)
		}
	}
}

// A service follows another's word to a socket of this machine's directory for them, nowhere else.
func TestUpstreamAt_StaysInTheDirectoryOfTheSockets(t *testing.T) {
	settings := newEnv(t).issue(mtls.APIGateway, pki.IssueOptions{})
	byDefault, err := mtls.SetupWith(mtls.APIGateway, settings)
	must(t, err)
	settings.SocketDir = "/srv/sockets"
	elsewhere, err := mtls.SetupWith(mtls.APIGateway, settings)
	must(t, err)
	disabled, err := mtls.SetupWith(mtls.APIGateway, mtls.Settings{Mode: mtls.Disabled})
	must(t, err)
	for _, c := range []struct {
		rt             *mtls.Runtime
		endpoint, want string // the base URL, "" when refused
	}{
		{byDefault, "unix:///run/openbastion/ssh-proxy/internal.sock", "https://ssh-proxy"},
		{byDefault, "unix:///run/openbastion-other/internal.sock", ""},
		{byDefault, "unix:///run/openbastion", ""},
		{byDefault, "unix:///srv/sockets/ssh-proxy/internal.sock", ""},
		{byDefault, "unix:///run/docker.sock", ""},
		{byDefault, "ssh-proxy:8085", "https://ssh-proxy:8085"},
		{elsewhere, "unix:///srv/sockets/ssh-proxy/internal.sock", "https://ssh-proxy"},
		{elsewhere, "unix:///run/openbastion/ssh-proxy/internal.sock", ""},
		{disabled, "unix:///run/openbastion/ssh-proxy/internal.sock", ""},
		{disabled, "ssh-proxy:8085", "http://ssh-proxy:8085"},
	} {
		u, err := c.rt.UpstreamAt(mtls.SSHProxy, c.endpoint)
		if u.BaseURL != c.want || (err == nil) != (c.want != "") {
			t.Errorf("%q: got %q, %v; want %q", c.endpoint, u.BaseURL, err, c.want)
		}
	}
	// Any socket an operator names for a peer is good: only what another service says is held to it.
	if _, err := byDefault.Upstream(mtls.SSHProxy, "unix:///srv/sockets/ssh-proxy/internal.sock"); err != nil {
		t.Error(err)
	}
	for _, dir := range []string{"run/openbastion", "/run/openbastion/", "/run/../x", "/"} {
		settings.SocketDir = dir
		if _, err := mtls.SetupWith(mtls.APIGateway, settings); err == nil || !strings.Contains(err.Error(), "INTERNAL_SOCKET_DIR") {
			t.Errorf("INTERNAL_SOCKET_DIR=%q: %v", dir, err)
		}
	}
	s, err := mtls.SettingsFromEnv(envOf(map[string]string{"INTERNAL_TLS": "disabled", "INTERNAL_SOCKET_DIR": "/srv/sockets"}))
	if err != nil || s.SocketDir != "/srv/sockets" {
		t.Errorf("INTERNAL_SOCKET_DIR read as %q, %v", s.SocketDir, err)
	}
}

func TestGRPCPeer(t *testing.T) {
	required, disabled := runtimes(t, mtls.APIGateway)
	for _, c := range []struct{ address, required, disabled string }{ // "" is refused
		{"https://video-recorder:8089", "video-recorder:8089", ""},
		{"https://video-recorder:8089/", "video-recorder:8089", ""},
		{"tcp://video-recorder:8089", "video-recorder:8089", "video-recorder:8089"},
		{"http://video-recorder:8089", "", "video-recorder:8089"},
		{"unix:///run/openbastion/video-recorder/grpc.sock", "unix:///run/openbastion/video-recorder/grpc.sock", ""},
		{"https://video-recorder:8089/path", "", ""},
		{"https://user@video-recorder:8089", "", ""},
		{"https://video-recorder:8089?x=y", "", ""},
		{"https://video-recorder:8089#x", "", ""},
		{"video-recorder:8089", "", ""},
		{"", "", ""},
	} {
		for want, rt := range map[*string]*mtls.Runtime{&c.required: required, &c.disabled: disabled} {
			got, cfg, err := rt.GRPCPeer(mtls.Peer{URL: c.address, Service: mtls.VideoRecorder})
			if got != *want || (err == nil) != (*want != "") {
				t.Errorf("mutual TLS %t, %q: got %q, %v; want %q", rt.Enabled(), c.address, got, err, *want)
			}
			if (cfg != nil) != (err == nil && rt.Enabled()) {
				t.Errorf("mutual TLS %t, %q: TLS configured %t", rt.Enabled(), c.address, cfg != nil)
			}
		}
	}
	if _, _, err := required.GRPCPeer(mtls.Peer{URL: "https://video-recorder:8089", Service: "VideoRecorder"}); err == nil {
		t.Error("a name that is no service's was accepted")
	}
}

// A channel over a socket checks who answers, as over a port.
func TestGRPCPeer_AnImpostorOnTheSocketIsUnmasked(t *testing.T) {
	e := newEnv(t)
	for service, want := range map[string]string{mtls.VideoRecorder: "", mtls.CommandRecorder: `answered as "command-recorder", expected "video-recorder"`} {
		socket := filepath.Join(socketDir(t), "grpc.sock")
		rt, err := mtls.SetupWith(service, e.issue(service, pki.IssueOptions{DNSNames: []string{mtls.VideoRecorder}}))
		must(t, err)
		t.Setenv("GRPC_PORT", "")
		t.Setenv("GRPC_LISTEN", "unix://"+socket)
		listen, err := rt.GRPCListenFromEnv("8089")
		must(t, err)
		listeners, err := listen.Open()
		must(t, err)
		go func() {
			conn, err := listeners[0].Accept()
			if err == nil {
				_ = tls.Server(conn, rt.GRPCServerTLS()).Handshake()
				_ = conn.Close()
			}
		}()
		_, cfg, err := e.runtime(mtls.APIGateway).GRPCPeer(mtls.Peer{URL: "unix://" + socket, Service: mtls.VideoRecorder})
		must(t, err)
		conn, err := tls.Dial("unix", socket, cfg)
		if (err == nil) != (want == "") || (err != nil && !strings.Contains(err.Error(), want)) {
			t.Errorf("%s on the Video Recorder's socket: %v, want %q", service, err, want)
		}
		if err == nil {
			_ = conn.Close()
		}
		_ = listeners[0].Close()
	}
}

func TestGRPCListenFromEnv(t *testing.T) {
	rt, disabled := runtimes(t, mtls.VideoRecorder)
	t.Setenv("INTERNAL_LISTEN", "unix://"+vaultSocket)
	t.Setenv("PORT", "8088")
	for _, c := range []struct{ listen, port, want string }{ // "" is refused
		{"", "", "unix:///run/openbastion/video-recorder/grpc.sock"},
		{"", "9000", "tcp://:9000"},
		{"unix:///run/grpc.sock", "", "unix:///run/grpc.sock"},
		{"unix:///run/grpc.sock", "8089", ""},
		{"grpc.sock", "", ""},
	} {
		t.Setenv("GRPC_LISTEN", c.listen)
		t.Setenv("GRPC_PORT", c.port)
		got, err := rt.GRPCListenFromEnv("8089")
		if got.String() != c.want || (err == nil) != (c.want != "") {
			t.Errorf("GRPC_LISTEN=%q GRPC_PORT=%q: got %q, %v; want %q", c.listen, c.port, got, err, c.want)
		}
		if err != nil && (!strings.Contains(err.Error(), "GRPC_LISTEN") || strings.Contains(err.Error(), "INTERNAL_LISTEN")) {
			t.Errorf("the refusal does not name GRPC_LISTEN: %v", err)
		}
	}
	t.Setenv("GRPC_LISTEN", "")
	t.Setenv("GRPC_PORT", "")
	if got, err := disabled.GRPCListenFromEnv("8089"); err != nil || got.String() != "tcp://:8089" {
		t.Errorf("without mutual TLS: %q, %v", got, err)
	}
}

// What a proxy says of itself by default is an address its own machine can use.
func TestListen_Endpoint(t *testing.T) {
	rt, _ := runtimes(t, mtls.RDPVNCProxy)
	for listen, want := range map[string]string{
		"tcp://:8090":                            "127.0.0.1:8090",
		"tcp://0.0.0.0:8090":                     "127.0.0.1:8090",
		"tcp://[::]:8090":                        "127.0.0.1:8090",
		"tcp://10.0.0.7:8090":                    "10.0.0.7:8090",
		"unix://" + vaultSocket:                  "unix://" + vaultSocket,
		"unix://" + vaultSocket + ",tcp://:8090": "unix://" + vaultSocket,
		"tcp://:8090,unix://" + vaultSocket:      "127.0.0.1:8090",
	} {
		if got := listenOn(t, rt, listen).Endpoint(); got != want {
			t.Errorf("%s: %q, want %q", listen, got, want)
		}
	}
	if got := (mtls.Listen{}).Endpoint(); got != "" {
		t.Errorf("nowhere: %q", got)
	}
}
