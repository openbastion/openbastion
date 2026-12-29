package infrastructure

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/mtls/pki"
	"github.com/openbastion/openbastion/pkg/sftpstream"
	"github.com/openbastion/openbastion/pkg/terminalstream"
)

func TestSSHTerminalDialerRejectsMissingRuntimeOrTicket(t *testing.T) {
	for _, tc := range []struct {
		name             string
		dialer           *SSHTerminalWebSocketDialer
		endpoint, ticket string
	}{
		{name: "nil dialer"},
		{name: "nil runtime", dialer: &SSHTerminalWebSocketDialer{}, endpoint: "ssh-proxy:8085", ticket: "secret"},
		{name: "missing ticket", dialer: &SSHTerminalWebSocketDialer{}, endpoint: "ssh-proxy:8085"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var d *SSHTerminalWebSocketDialer
			if tc.dialer != nil {
				d = tc.dialer
			}
			_, err := d.Dial(context.Background(), tc.endpoint, tc.ticket)
			if !errors.Is(err, ErrSSHTerminalDialInvalid) {
				t.Fatalf("error=%v", err)
			}
		})
	}
}

func TestSSHTerminalDialerRejectsUntrustedEndpointShapes(t *testing.T) {
	d := &SSHTerminalWebSocketDialer{}
	for _, endpoint := range []string{"", "ssh-proxy", "ssh-proxy:8085/path", "user@ssh-proxy:8085", "ssh-proxy:8085?x=y", "ssh-proxy:8085#fragment", "https://ssh-proxy:8085"} {
		t.Run(endpoint, func(t *testing.T) {
			_, err := d.Dial(context.Background(), endpoint, "secret-ticket")
			if !errors.Is(err, ErrSSHTerminalDialInvalid) {
				t.Fatalf("endpoint %q error=%v", endpoint, err)
			}
		})
	}
}

func TestSSHTerminalDialerUsesAuthenticatedPeerAndPrivateBearerHeader(t *testing.T) {
	const trustDomain = "gateway-terminal.integration"
	pkiDir := t.TempDir()
	ca, err := pki.InitDir(pkiDir, trustDomain, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, service := range []string{mtls.SSHProxy, mtls.APIGateway} {
		if _, err := pki.IssueToDir(ca, pkiDir, service, pki.IssueOptions{TTL: time.Hour}); err != nil {
			t.Fatal(err)
		}
	}
	identity := func(service string) *mtls.Runtime {
		t.Helper()
		rt, err := mtls.SetupWith(service, mtls.Settings{Mode: mtls.Required, TrustDomain: trustDomain, CertFile: pki.CertFile(pkiDir, service), KeyFile: pki.KeyFile(pkiDir, service), CAFile: pki.CAFile(pkiDir)})
		if err != nil {
			t.Fatal(err)
		}
		return rt
	}
	proxyIdentity := identity(mtls.SSHProxy)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	seen := make(chan struct{}, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/internal/v1/terminal", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" || r.Header.Get("Authorization") != "Bearer opaque-proxy-ticket" || r.Header.Get("Sec-WebSocket-Protocol") != terminalstream.ProxySubprotocol {
			http.Error(w, "invalid private handshake", http.StatusBadRequest)
			return
		}
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{terminalstream.ProxySubprotocol}})
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "")
		seen <- struct{}{}
		_ = conn.Write(r.Context(), websocket.MessageText, []byte(`{"type":"ready","protocol":"ssh","channel":"terminal"}`))
	})
	rules := []mtls.Rule{{Method: http.MethodGet, Path: "/internal/v1/terminal", Callers: []string{mtls.APIGateway}}}
	srv := proxyIdentity.Server(ln.Addr().String(), mux, rules)
	go func() { _ = srv.ServeTLS(ln, "", "") }()
	t.Cleanup(func() { _ = srv.Close() })
	gateway := identity(mtls.APIGateway)
	d := &SSHTerminalWebSocketDialer{Runtime: gateway}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := d.Dial(ctx, ln.Addr().String(), "opaque-proxy-ticket")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	select {
	case <-seen:
	case <-ctx.Done():
		t.Fatal("SSH Proxy did not receive the authenticated WebSocket handshake")
	}
	typ, payload, err := conn.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if typ != websocket.MessageText || string(payload) != `{"type":"ready","protocol":"ssh","channel":"terminal"}` {
		t.Fatalf("ready frame type=%v payload=%q", typ, payload)
	}
}

func TestSSHTerminalDialerUsesDedicatedSFTPPathAndSubprotocol(t *testing.T) {
	const trustDomain = "gateway-sftp.integration"
	pkiDir := t.TempDir()
	ca, err := pki.InitDir(pkiDir, trustDomain, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, service := range []string{mtls.SSHProxy, mtls.APIGateway} {
		if _, err := pki.IssueToDir(ca, pkiDir, service, pki.IssueOptions{TTL: time.Hour}); err != nil {
			t.Fatal(err)
		}
	}
	identity := func(service string) *mtls.Runtime {
		t.Helper()
		rt, err := mtls.SetupWith(service, mtls.Settings{Mode: mtls.Required, TrustDomain: trustDomain, CertFile: pki.CertFile(pkiDir, service), KeyFile: pki.KeyFile(pkiDir, service), CAFile: pki.CAFile(pkiDir)})
		if err != nil {
			t.Fatal(err)
		}
		return rt
	}
	proxyIdentity := identity(mtls.SSHProxy)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	seen := make(chan struct{}, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/internal/v1/sftp", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" || r.Header.Get("Authorization") != "Bearer opaque-sftp-proxy-ticket" || r.Header.Get("Sec-WebSocket-Protocol") != sftpstream.ProxySubprotocol {
			http.Error(w, "invalid private SFTP handshake", http.StatusBadRequest)
			return
		}
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{sftpstream.ProxySubprotocol}})
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "")
		seen <- struct{}{}
		_ = conn.Write(r.Context(), websocket.MessageText, []byte(`{"type":"ready","protocol":"ssh","channel":"sftp"}`))
	})
	rules := []mtls.Rule{{Method: http.MethodGet, Path: "/internal/v1/sftp", Callers: []string{mtls.APIGateway}}}
	srv := proxyIdentity.Server(ln.Addr().String(), mux, rules)
	go func() { _ = srv.ServeTLS(ln, "", "") }()
	t.Cleanup(func() { _ = srv.Close() })
	d := &SSHTerminalWebSocketDialer{Runtime: identity(mtls.APIGateway)}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := d.DialChannel(ctx, ln.Addr().String(), "opaque-sftp-proxy-ticket", "sftp")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	select {
	case <-seen:
	case <-ctx.Done():
		t.Fatal("SSH Proxy did not receive SFTP handshake")
	}
	typ, payload, err := conn.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if typ != websocket.MessageText || string(payload) != `{"type":"ready","protocol":"ssh","channel":"sftp"}` {
		t.Fatalf("ready frame type=%v payload=%q", typ, payload)
	}
	if _, err := d.DialChannel(ctx, ln.Addr().String(), "ticket", "unsupported"); !errors.Is(err, ErrSSHTerminalDialInvalid) {
		t.Fatalf("unsupported channel error=%v", err)
	}
}

// The ticket of a pod goes to the Kubernetes Proxy and to nobody else: a service that answers at its
// address under another certificate never sees it (ADR-0238 §3).
func TestTerminalDialer_ATicketOfAPodGoesToTheKubernetesProxyOnly(t *testing.T) {
	const trustDomain = "gateway-kubernetes.integration"
	pkiDir := t.TempDir()
	ca, err := pki.InitDir(pkiDir, trustDomain, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	identity := func(service string) *mtls.Runtime {
		t.Helper()
		if _, err := pki.IssueToDir(ca, pkiDir, service, pki.IssueOptions{TTL: time.Hour}); err != nil {
			t.Fatal(err)
		}
		rt, err := mtls.SetupWith(service, mtls.Settings{Mode: mtls.Required, TrustDomain: trustDomain, CertFile: pki.CertFile(pkiDir, service), KeyFile: pki.KeyFile(pkiDir, service), CAFile: pki.CAFile(pkiDir)})
		if err != nil {
			t.Fatal(err)
		}
		return rt
	}
	seen := make(chan string, 4)
	serve := func(service string) string {
		t.Helper()
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		srv := identity(service).Server(ln.Addr().String(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			seen <- service + " " + r.URL.String() + " " + r.Header.Get("Authorization") + " " + r.Header.Get("Sec-WebSocket-Protocol")
			if conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{terminalstream.KubernetesProxySubprotocol}}); err == nil {
				_ = conn.Close(websocket.StatusNormalClosure, "")
			}
		}), []mtls.Rule{{Method: http.MethodGet, Path: "/internal/v1/terminal", Callers: []string{mtls.APIGateway}}})
		go func() { _ = srv.ServeTLS(ln, "", "") }()
		t.Cleanup(func() { _ = srv.Close() })
		return ln.Addr().String()
	}
	d := &SSHTerminalWebSocketDialer{Runtime: identity(mtls.APIGateway)}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, other := range []string{mtls.SSHProxy, mtls.DatabaseProxy} {
		if _, err := d.DialChannel(ctx, serve(other), "ticket", KubernetesAttachChannel); !errors.Is(err, ErrSSHTerminalDialInvalid) {
			t.Errorf("%s: %v", other, err)
		}
	}
	conn, err := d.DialChannel(ctx, serve(mtls.KubernetesProxy), "ticket", KubernetesAttachChannel)
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.CloseNow()
	if got := <-seen; got != "kubernetes-proxy /internal/v1/terminal Bearer ticket "+terminalstream.KubernetesProxySubprotocol || len(seen) != 0 {
		t.Fatalf("%s, and %d more", got, len(seen))
	}
}
