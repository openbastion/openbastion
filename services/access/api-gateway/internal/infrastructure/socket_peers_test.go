//go:build unix

package infrastructure

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/mtls/pki"
	"github.com/openbastion/openbastion/pkg/sftpstream"
	"github.com/openbastion/openbastion/pkg/terminalstream"
	recordingv1 "github.com/openbastion/openbastion/proto/recording/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

// socketMachine is one machine's services: their identities, and where their sockets are.
type socketMachine struct {
	t          *testing.T
	ca         *pki.CA
	pkiDir     string
	socketsDir string
}

func newSocketMachine(t *testing.T) *socketMachine {
	t.Helper()
	// Not t.TempDir: the path of a socket holds 107 bytes at most.
	sockets, err := os.MkdirTemp("", "ob")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockets) })
	m := &socketMachine{t: t, pkiDir: t.TempDir(), socketsDir: sockets}
	if m.ca, err = pki.InitDir(m.pkiDir, "gateway-sockets.integration", 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	return m
}

func (m *socketMachine) runtime(service string, names ...string) *mtls.Runtime {
	m.t.Helper()
	if _, err := pki.IssueToDir(m.ca, m.pkiDir, service, pki.IssueOptions{TTL: time.Hour, DNSNames: names}); err != nil {
		m.t.Fatal(err)
	}
	rt, err := mtls.SetupWith(service, mtls.Settings{Mode: mtls.Required, TrustDomain: "gateway-sockets.integration", SocketDir: m.socketsDir,
		CertFile: pki.CertFile(m.pkiDir, service), KeyFile: pki.KeyFile(m.pkiDir, service), CAFile: pki.CAFile(m.pkiDir)})
	if err != nil {
		m.t.Fatal(err)
	}
	return rt
}

// listen is the socket name of service, open, and its address.
func (m *socketMachine) listen(rt *mtls.Runtime, name string) (mtls.Listen, string) {
	m.t.Helper()
	address := "unix://" + filepath.Join(m.socketsDir, name)
	m.t.Setenv("PORT", "")
	m.t.Setenv("INTERNAL_LISTEN", address)
	l, err := rt.ListenFromEnv("")
	if err != nil {
		m.t.Fatal(err)
	}
	return l, address
}

// Every channel the Gateway opens to a proxy goes through the proxy's socket when the Broker names
// it, with the same route, ticket and pinned identity as through its port (ADR-0235).
func TestGatewayReachesTheProxiesThroughTheirSockets(t *testing.T) {
	m := newSocketMachine(t)
	const ticket = "opaque-proxy-ticket"
	addresses := map[string]string{}
	for service, routes := range map[string]map[string]string{
		mtls.SSHProxy: {"/internal/v1/terminal": terminalstream.ProxySubprotocol, "/internal/v1/sftp": sftpstream.ProxySubprotocol},
		mtls.RDPVNCProxy: {"/internal/v1/screen": "openbastion.screen.v1", "/internal/v1/shadow-screen": "openbastion.shadow.v1",
			"/internal/v1/takeover-screen": "openbastion.screen.v1"},
	} {
		mux := http.NewServeMux()
		var rules []mtls.Rule
		for path, subprotocol := range routes {
			rules = append(rules, mtls.Rule{Method: http.MethodGet, Path: path, Callers: []string{mtls.APIGateway}})
			mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer "+ticket || r.Header.Get("Sec-WebSocket-Protocol") != subprotocol {
					http.Error(w, "invalid private handshake", http.StatusBadRequest)
					return
				}
				conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{subprotocol}})
				if err != nil {
					return
				}
				_ = conn.Write(r.Context(), websocket.MessageText, []byte(r.URL.Path))
				_ = conn.Close(websocket.StatusNormalClosure, "")
			})
		}
		rt := m.runtime(service)
		listen, address := m.listen(rt, service+".sock")
		addresses[service] = address
		listeners, err := listen.Open()
		if err != nil {
			t.Fatal(err)
		}
		srv := rt.Server("", mux, rules)
		go func() { _ = rt.Serve(srv, listeners) }()
		t.Cleanup(func() { _ = srv.Close() })
	}

	gateway := m.runtime(mtls.APIGateway)
	terminals, screens := &SSHTerminalWebSocketDialer{Runtime: gateway}, &ScreenWebSocketDialer{Runtime: gateway}
	ssh, screen := addresses[mtls.SSHProxy], addresses[mtls.RDPVNCProxy]
	for path, c := range map[string]struct {
		dial               func(ctx context.Context, endpoint, ticket string) (*websocket.Conn, error)
		endpoint, impostor string
		refusal            error
	}{
		"/internal/v1/terminal": {terminals.Dial, ssh, screen, ErrSSHTerminalDialInvalid},
		"/internal/v1/sftp": {func(ctx context.Context, endpoint, ticket string) (*websocket.Conn, error) {
			return terminals.DialChannel(ctx, endpoint, ticket, "sftp")
		}, ssh, screen, ErrSSHTerminalDialInvalid},
		"/internal/v1/screen":          {screens.Dial, screen, ssh, ErrScreenAttachInvalid},
		"/internal/v1/shadow-screen":   {screens.DialShadow, screen, ssh, ErrScreenAttachInvalid},
		"/internal/v1/takeover-screen": {screens.DialTakeover, screen, ssh, ErrScreenAttachInvalid},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		conn, err := c.dial(ctx, c.endpoint, ticket)
		if err != nil {
			t.Errorf("%s through %s: %v", path, c.endpoint, err)
			cancel()
			continue
		}
		if _, said, err := conn.Read(ctx); err != nil || string(said) != path {
			t.Errorf("%s was answered %q, %v", path, said, err)
		}
		_ = conn.CloseNow()
		for what, endpoint := range map[string]string{"another service's socket": c.impostor, "a socket nobody has": c.endpoint + ".other"} {
			if conn, err := c.dial(ctx, endpoint, ticket); err == nil {
				_ = conn.CloseNow()
				t.Errorf("%s through %s was accepted", path, what)
			}
		}
		for _, endpoint := range []string{"unix:///run/docker.sock", "unix://" + m.socketsDir + "/../x.sock", "unix://" + m.socketsDir, "https://ssh-proxy:8085", ""} {
			if _, err := c.dial(ctx, endpoint, ticket); !errors.Is(err, c.refusal) {
				t.Errorf("%s at %q: %v, want it refused before any call", path, endpoint, err)
			}
		}
		cancel()
	}
}

// The Video Recorder's gRPC through its socket: a real call, whatever the machine's proxy for
// outgoing calls is, and none to another service in its place.
func TestVideoRecorderGRPCClient_ThroughASocket(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	m := newSocketMachine(t)
	gateway := m.runtime(mtls.APIGateway)
	for service, reached := range map[string]bool{mtls.VideoRecorder: true, mtls.CommandRecorder: false} {
		// A name good for both: only the identity tells them apart.
		rt := m.runtime(service, mtls.VideoRecorder)
		listen, address := m.listen(rt, service+".sock")
		listeners, err := listen.Open()
		if err != nil {
			t.Fatal(err)
		}
		server := grpc.NewServer(grpc.Creds(credentials.NewTLS(rt.GRPCServerTLS())))
		recordingv1.RegisterVideoRecordingServer(server, boundRecorder{answer: &recordingv1.GetVideoSegmentResponse{SessionId: "s-socket", LastSequence: 7}})
		go func() { _ = server.Serve(listeners[0]) }()
		t.Cleanup(server.Stop)

		client, err := NewVideoRecorderGRPCClient(gateway, address)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		got, err := client.GetVideoSegment(ctx, "s-socket", 1, "auditor-1", []string{"session-auditor"})
		cancel()
		if (err == nil) != reached || (reached && got.GetLastSequence() != 7) {
			t.Errorf("%s on the socket: %v, %v; want an answer %t", service, got, err, reached)
		}
		_ = client.Close()
	}
}
