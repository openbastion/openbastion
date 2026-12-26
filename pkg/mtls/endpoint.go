package mtls

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"
)

// DefaultSocketDir is where the sockets of a machine's services are, one directory per service
// (ADR-0235). INTERNAL_SOCKET_DIR names another one.
const DefaultSocketDir = "/run/openbastion"

// The sockets a service listens on by default, in its own directory.
const (
	internalSocket = "internal.sock"
	grpcSocket     = "grpc.sock"
)

func (rt *Runtime) socket(service, name string) string {
	return path.Join(rt.socketDir, service, name)
}

// EndpointAddress reads the place of a proxy as it is handed from one service to another, host:port
// or unix:///path, and returns the address Upstream takes for it.
func EndpointAddress(endpoint string) (string, error) {
	if socket, ok := strings.CutPrefix(endpoint, "unix://"); ok {
		if err := checkSocketPath(socket); err != nil {
			return "", fmt.Errorf("mtls: endpoint %q: %w", endpoint, err)
		}
		return endpoint, nil
	}
	host, err := checkHostPort(endpoint)
	if err == nil && host == "" {
		err = errors.New("the host is missing")
	}
	if err != nil {
		return "", fmt.Errorf("mtls: endpoint %q: %w", endpoint, err)
	}
	return "tcp://" + endpoint, nil
}

// UpstreamAt reaches service at an endpoint another service gave. Such a socket is under this
// machine's directory for them or is refused: nobody sends this service to another file of the
// system (ADR-0235, point 8).
func (rt *Runtime) UpstreamAt(service, endpoint string) (Upstream, error) {
	address, err := EndpointAddress(endpoint)
	if err != nil {
		return Upstream{}, err
	}
	if socket, ok := strings.CutPrefix(address, "unix://"); ok && !strings.HasPrefix(socket, rt.socketDir+"/") {
		return Upstream{}, fmt.Errorf("mtls: endpoint %q is not under %s", endpoint, rt.socketDir)
	}
	return rt.Upstream(service, address)
}

// GRPCPeer returns the target grpc.NewClient takes for p and its TLS configuration, which is nil,
// for plaintext, only when mutual TLS is disabled.
func (rt *Runtime) GRPCPeer(p Peer) (string, *tls.Config, error) {
	t, err := grpcTargetOf(p, rt.mode)
	if err != nil {
		return "", nil, err
	}
	target := t.dial
	if t.network == "unix" {
		target = "unix://" + t.dial
	}
	if !rt.Enabled() {
		return target, nil, nil
	}
	cfg, err := rt.creds.GRPCClientTLS(p)
	return target, cfg, err
}

// grpcTargetOf is targetOf for a channel, which has an origin and nothing else, and one transport
// per mode.
func grpcTargetOf(p Peer, mode Mode) (target, error) {
	t, err := targetOf(p, mode)
	if err != nil {
		return target{}, err
	}
	u, err := url.Parse(t.origin)
	if err != nil {
		return target{}, err
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return target{}, fmt.Errorf("mtls: gRPC peer %q URL must not contain credentials, a path, query, or fragment", p.Service)
	}
	if mode == Disabled && u.Scheme != "http" {
		return target{}, fmt.Errorf("mtls: gRPC peer %q is reached at %q, but INTERNAL_TLS=disabled speaks http", p.Service, p.URL)
	}
	return t, nil
}
