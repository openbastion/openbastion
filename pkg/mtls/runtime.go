package mtls

import (
	"context"
	"crypto/tls"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"time"
)

// Runtime is what a service's main needs: its mode, and when mutual TLS is
// required, its identity, a listener that authenticates and authorizes callers,
// and clients that authenticate the services they call.
type Runtime struct {
	service string
	mode    Mode
	creds   *Credentials
	// socketDir is where another service may send this one to a socket (UpstreamAt).
	socketDir string
}

// Setup reads the environment (INTERNAL_TLS, TLS_*) and establishes the
// identity of the named service. In Required mode it also insists that the
// certificate is that service's own: the Vault must not start with the broker's
// certificate, however valid.
func Setup(service string) (*Runtime, error) {
	s, err := SettingsFromEnv(os.Getenv)
	if err != nil {
		return nil, err
	}
	return SetupWith(service, s)
}

// SetupWith is Setup with explicit settings.
func SetupWith(service string, s Settings) (*Runtime, error) {
	if !ValidServiceName(service) {
		return nil, fmt.Errorf("mtls: %q is not a valid service name", service)
	}
	rt := &Runtime{service: service, mode: s.Mode, socketDir: s.SocketDir}
	if rt.socketDir == "" {
		rt.socketDir = DefaultSocketDir
	}
	if err := checkSocketPath(rt.socketDir); err != nil {
		return nil, fmt.Errorf("%s: INTERNAL_SOCKET_DIR=%q: %w", service, rt.socketDir, err)
	}
	if s.Mode == Disabled {
		log.Printf("%s: WARNING INTERNAL_TLS=disabled — calls between services are neither encrypted nor authenticated, and any caller may claim any identity. Development only; never in production", service)
		return rt, nil
	}
	creds, err := NewCredentials(s)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", service, err)
	}
	if creds.Identity() != service {
		return nil, fmt.Errorf("%s: %s holds the certificate of %q, not of %q — refusing to start with another service's identity",
			service, s.CertFile, creds.Identity(), service)
	}
	log.Printf("%s: internal mTLS on as %s (trust domain %s, certificate valid until %s)",
		service, creds.Identity(), s.TrustDomain, creds.NotAfter().UTC().Format(time.RFC3339))
	rt.creds = creds
	return rt, nil
}

// Enabled reports whether internal traffic is mutually authenticated.
func (rt *Runtime) Enabled() bool { return rt.mode == Required }

// Credentials exposes the identity (nil when disabled), for tests and diagnostics.
func (rt *Runtime) Credentials() *Credentials { return rt.creds }

// DefaultAddress is where service is reached when no environment variable says otherwise: the
// socket it listens on by default under mutual TLS (ADR-0235), hostPort in plain HTTP otherwise.
func (rt *Runtime) DefaultAddress(service, hostPort string) string {
	return rt.defaultAddress(service, internalSocket, hostPort)
}

// DefaultGRPCAddress is DefaultAddress for a service's gRPC listener.
func (rt *Runtime) DefaultGRPCAddress(service, hostPort string) string {
	return rt.defaultAddress(service, grpcSocket, hostPort)
}

func (rt *Runtime) defaultAddress(service, socket, hostPort string) string {
	if rt.Enabled() {
		return "unix://" + rt.socket(service, socket)
	}
	return "http://" + hostPort
}

// Client returns the HTTP client for reaching the given peers, whose URLs begin with their Origin.
// When mutual TLS is disabled it is http.DefaultClient, as before.
func (rt *Runtime) Client(peers ...Peer) (*http.Client, error) {
	if !rt.Enabled() {
		for _, p := range peers {
			if _, err := targetOf(p, rt.mode); err != nil {
				return nil, err
			}
		}
		return http.DefaultClient, nil
	}
	return rt.creds.Client(peers...)
}

// Origin is the base of the URLs a Client uses for p: https://<service> when p is on a Unix socket,
// its own https://host:port otherwise (http:// when mutual TLS is disabled).
func (rt *Runtime) Origin(p Peer) (string, error) {
	t, err := targetOf(p, rt.mode)
	return t.origin, err
}

// Upstream is one peer, ready to be called.
type Upstream struct {
	Address string // as configured: what to say in a log
	BaseURL string // what the URLs of its requests begin with
	Client  *http.Client
}

// Upstream reaches one service at the address it was configured with.
func (rt *Runtime) Upstream(service, address string) (Upstream, error) {
	p := Peer{URL: address, Service: service}
	origin, err := rt.Origin(p)
	if err != nil {
		return Upstream{}, err
	}
	client, err := rt.Client(p)
	return Upstream{Address: address, BaseURL: origin, Client: client}, err
}

// Dial opens one connection to p, under the same terms as Client, for a request whose connection
// outlives its answer (an HTTP Upgrade).
func (rt *Runtime) Dial(ctx context.Context, p Peer) (net.Conn, error) {
	t, err := targetOf(p, rt.mode)
	if err != nil {
		return nil, err
	}
	if !rt.Enabled() {
		return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, t.network, t.dial)
	}
	return rt.creds.dial(ctx, t)
}

// GRPCServerTLS returns the TLS configuration for an internal gRPC listener.
// A caller must use it only when Enabled is true.
func (rt *Runtime) GRPCServerTLS() *tls.Config {
	if !rt.Enabled() {
		return nil
	}
	return rt.creds.GRPCServerTLS()
}

// GRPCClientTLS returns the TLS configuration for one internal gRPC peer.
// Plaintext gRPC is intentionally not produced by this helper.
func (rt *Runtime) GRPCClientTLS(peer Peer) (*tls.Config, error) {
	if !rt.Enabled() {
		return nil, fmt.Errorf("mtls: gRPC peer %q requested while INTERNAL_TLS=disabled", peer.Service)
	}
	return rt.creds.GRPCClientTLS(peer)
}

// Handler wraps h so that only the services the rules allow can call it. When
// mutual TLS is disabled there is no caller identity to check and h is returned
// as it is.
func (rt *Runtime) Handler(rules []Rule, h http.Handler) http.Handler {
	if !rt.Enabled() {
		return h
	}
	return Guard(rt.creds.TrustDomain(), rules, h)
}

// Server builds the service's HTTP server for addr.
func (rt *Runtime) Server(addr string, h http.Handler, rules []Rule) *http.Server {
	srv := &http.Server{
		Addr:              addr,
		Handler:           rt.Handler(rules, h),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	if rt.Enabled() {
		srv.TLSConfig = rt.creds.ServerTLS()
	}
	return srv
}

// ServePublic serves h on addr, whatever the mode: over TLS with cert, in plain HTTP if it is nil. It is
// for the one service that faces users — the API Gateway — whose callers are people with
// bearer tokens, not services with certificates: none is asked of them. In plain HTTP, TLS for them ends
// at the edge (the reverse proxy). Such a service still has an identity for its own outbound
// calls, through Client. Never use it for an internal listener.
func (rt *Runtime) ServePublic(addr string, h http.Handler, cert *PublicCertificate) error {
	srv := &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	if cert != nil {
		srv.TLSConfig = cert.ServerTLS()
		return srv.ListenAndServeTLS("", "")
	}
	return srv.ListenAndServe()
}
