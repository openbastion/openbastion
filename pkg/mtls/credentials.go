package mtls

import (
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// material is one consistent snapshot of a service's identity: certificate,
// key and trusted authorities, validated together. Credentials swaps whole
// snapshots, so a handshake never sees a certificate from one rotation and an
// authority bundle from another.
type material struct {
	cert     tls.Certificate
	leaf     *x509.Certificate
	cas      *x509.CertPool
	identity string
	digest   [sha256.Size]byte // of the three files, to notice a change
}

// Credentials is a service's identity, kept fresh. It re-reads its files every
// ReloadInterval (at the next handshake after the delay), so rotating a
// certificate or the authority bundle needs no restart (ADR-0010).
//
// A reload that fails — a torn write, an expired replacement, a certificate for
// another service — keeps the previous snapshot and is logged once. A service
// is never taken down by a bad file; it is only never trusted *less* carefully.
type Credentials struct {
	settings Settings
	files    []string // what a reload watches
	load     func(Settings, time.Time) (*material, error)
	now      func() time.Time
	logf     func(format string, args ...any)

	cur       atomic.Pointer[material]
	lastCheck atomic.Int64 // unix nanoseconds
	mu        sync.Mutex   // serialises reloads
	lastBad   [sha256.Size]byte
	warned    atomic.Int32 // 0 none, 1 expiring, 2 expired
}

// NewCredentials loads and validates a service's identity now. It fails if the
// files cannot be read, do not belong together, do not chain to the CA, carry no
// valid identity of the trust domain, or are outside their validity period.
func NewCredentials(s Settings) (*Credentials, error) {
	return newCredentials(s, time.Now, log.Printf)
}

func newCredentials(s Settings, now func() time.Time, logf func(string, ...any)) (*Credentials, error) {
	return newReloading(s, loadMaterial, []string{s.CertFile, s.KeyFile, s.CAFile}, now, logf)
}

func newReloading(s Settings, load func(Settings, time.Time) (*material, error), files []string, now func() time.Time, logf func(string, ...any)) (*Credentials, error) {
	if s.Mode == Disabled {
		return nil, errors.New("mtls: credentials requested while INTERNAL_TLS=disabled")
	}
	if s.ReloadInterval <= 0 {
		s.ReloadInterval = DefaultReloadInterval
	}
	c := &Credentials{settings: s, files: files, load: load, now: now, logf: logf}
	m, err := load(s, now())
	if err != nil {
		return nil, err
	}
	c.cur.Store(m)
	c.lastCheck.Store(now().UnixNano())
	return c, nil
}

// Identity is the service name this process's certificate vouches for.
func (c *Credentials) Identity() string { return c.cur.Load().identity }

// TrustDomain is the trust domain peers must belong to.
func (c *Credentials) TrustDomain() string { return c.settings.TrustDomain }

// ClientCertificate returns the current identity for TLS clients that use a
// transport other than the built-in HTTP and gRPC clients.
func (c *Credentials) ClientCertificate() *tls.Certificate { return &c.current().cert }

// NotAfter is when the certificate currently in use expires.
func (c *Credentials) NotAfter() time.Time { return c.cur.Load().leaf.NotAfter }

func loadMaterial(s Settings, now time.Time) (*material, error) {
	certPEM, err := os.ReadFile(s.CertFile)
	if err != nil {
		return nil, fmt.Errorf("mtls: reading certificate: %w", err)
	}
	keyPEM, err := os.ReadFile(s.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("mtls: reading key: %w", err)
	}
	caPEM, err := os.ReadFile(s.CAFile)
	if err != nil {
		return nil, fmt.Errorf("mtls: reading CA bundle: %w", err)
	}

	pair, leaf, err := parsePair(certPEM, keyPEM)
	if err != nil {
		return nil, err
	}

	cas := x509.NewCertPool()
	if !cas.AppendCertsFromPEM(caPEM) {
		return nil, errors.New("mtls: the CA bundle holds no certificate")
	}

	identity, err := ServiceFromCertificate(leaf, s.TrustDomain)
	if err != nil {
		return nil, err
	}
	if err := usableLeaf(leaf, identity, now); err != nil {
		return nil, err
	}

	// A certificate peers would refuse is refused here, where the operator is
	// looking, rather than as a stream of handshake failures later.
	inter := x509.NewCertPool()
	for _, der := range pair.Certificate[1:] {
		if ic, err := x509.ParseCertificate(der); err == nil {
			inter.AddCert(ic)
		}
	}
	for _, usage := range []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth} {
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: cas, Intermediates: inter, KeyUsages: []x509.ExtKeyUsage{usage}, CurrentTime: now}); err != nil {
			return nil, fmt.Errorf("mtls: certificate for %q does not chain to the CA bundle for use as %s: %w", identity, usageName(usage), err)
		}
	}

	return &material{cert: pair, leaf: leaf, cas: cas, identity: identity, digest: digestOf(certPEM, keyPEM, caPEM)}, nil
}

func parsePair(certPEM, keyPEM []byte) (tls.Certificate, *x509.Certificate, error) {
	pair, err := tls.X509KeyPair(certPEM, keyPEM) // fails if the key is not the certificate's
	if err != nil {
		return pair, nil, fmt.Errorf("mtls: certificate and key: %w", err)
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return pair, nil, fmt.Errorf("mtls: parsing certificate: %w", err)
	}
	pair.Leaf = leaf
	return pair, leaf, nil
}

// usableLeaf refuses a certificate out of its validity period, or whose key is too short.
func usableLeaf(leaf *x509.Certificate, name string, now time.Time) error {
	if now.Before(leaf.NotBefore) {
		return fmt.Errorf("mtls: certificate for %q is not valid before %s", name, leaf.NotBefore.UTC().Format(time.RFC3339))
	}
	if now.After(leaf.NotAfter) {
		return fmt.Errorf("mtls: certificate for %q expired at %s", name, leaf.NotAfter.UTC().Format(time.RFC3339))
	}
	if pub, ok := leaf.PublicKey.(*rsa.PublicKey); ok && pub.N.BitLen() < 2048 {
		return fmt.Errorf("mtls: certificate for %q has a %d-bit RSA key; 2048 is the minimum", name, pub.N.BitLen())
	}
	return nil
}

func digestOf(files ...[]byte) (d [sha256.Size]byte) {
	h := sha256.New()
	for _, b := range files {
		_, _ = h.Write(b)
		_, _ = h.Write([]byte{0})
	}
	copy(d[:], h.Sum(nil))
	return d
}

func usageName(u x509.ExtKeyUsage) string {
	if u == x509.ExtKeyUsageServerAuth {
		return "a server"
	}
	return "a client"
}

// fileDigest is the digest the material of these files would have, without validating —
// the cheap "did anything change" test run on each check.
func fileDigest(files []string) ([sha256.Size]byte, bool) {
	var contents [][]byte
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return [sha256.Size]byte{}, false
		}
		contents = append(contents, b)
	}
	return digestOf(contents...), true
}

// current returns the snapshot to use for a handshake, refreshing it first if
// the reload interval has elapsed.
func (c *Credentials) current() *material {
	if c.now().UnixNano()-c.lastCheck.Load() >= int64(c.settings.ReloadInterval) {
		c.refresh()
	}
	return c.cur.Load()
}

func (c *Credentials) refresh() {
	if !c.mu.TryLock() { // someone is already looking
		return
	}
	defer c.mu.Unlock()
	now := c.now()
	c.lastCheck.Store(now.UnixNano())

	old := c.cur.Load()
	if d, ok := fileDigest(c.files); ok && d != old.digest && d != c.lastBad {
		m, err := c.load(c.settings, now)
		switch {
		case err != nil:
			c.lastBad = d // say it once per distinct content, not at every check
			c.logf("mtls: NOT reloading the identity of %s, keeping the current one: %v", old.identity, err)
		case m.identity != old.identity:
			c.lastBad = d
			c.logf("mtls: NOT reloading: the new certificate is for %q but this process is %q", m.identity, old.identity)
		default:
			c.cur.Store(m)
			c.warned.Store(0)
			old = m
			c.logf("mtls: reloaded the identity of %s (valid until %s)", m.identity, m.leaf.NotAfter.UTC().Format(time.RFC3339))
		}
	}

	// Expiry is an outage for a Tier-0 component (docs/deployment/high-availability.md): say so before and when it happens.
	lifetime := old.leaf.NotAfter.Sub(old.leaf.NotBefore)
	left := old.leaf.NotAfter.Sub(now)
	switch {
	case left <= 0 && c.warned.Swap(2) != 2:
		c.logf("mtls: the certificate of %s EXPIRED at %s — peers will refuse this service until it is renewed", old.identity, old.leaf.NotAfter.UTC().Format(time.RFC3339))
	case left > 0 && left < lifetime/5 && c.warned.CompareAndSwap(0, 1):
		c.logf("mtls: the certificate of %s expires at %s (%s left) — renew it", old.identity, old.leaf.NotAfter.UTC().Format(time.RFC3339), left.Round(time.Second))
	}
}

// ServerTLS is the configuration for an http.Server: TLS 1.3, a client
// certificate that chains to the CA bundle and carries a valid identity of this
// trust domain — or no connection at all. The configuration is rebuilt per
// handshake from the current snapshot, so rotation takes effect without a restart.
func (c *Credentials) ServerTLS() *tls.Config {
	return c.serverTLS("http/1.1")
}

// GRPCServerTLS is the configuration for a gRPC server: TLS 1.3, a client
// certificate that chains to the CA bundle and carries a valid identity of this
// trust domain, and HTTP/2 ALPN.
func (c *Credentials) GRPCServerTLS() *tls.Config {
	return c.serverTLS("h2")
}

func (c *Credentials) serverTLS(alpn string) *tls.Config {
	td := c.settings.TrustDomain
	return &tls.Config{
		// If GetConfigForClient were ever to fail, this fallback still demands a
		// client certificate and has none to give: closed, not open.
		MinVersion: tls.VersionTLS13,
		ClientAuth: tls.RequireAndVerifyClientCert,
		GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
			m := c.current()
			return &tls.Config{
				MinVersion:   tls.VersionTLS13,
				Certificates: []tls.Certificate{m.cert},
				ClientAuth:   tls.RequireAndVerifyClientCert,
				ClientCAs:    m.cas,
				NextProtos:   []string{alpn},
				VerifyConnection: func(cs tls.ConnectionState) error {
					if len(cs.PeerCertificates) == 0 {
						return ErrNoIdentity
					}
					_, err := ServiceFromCertificate(cs.PeerCertificates[0], td)
					return err
				},
			}, nil
		},
	}
}

// Peer names a service a client will talk to and the identity it must prove.
type Peer struct {
	URL     string // https://host:port, tcp://host:port or unix:///path (ADR-0235)
	Service string // the identity the server must present
}

// Client returns an http.Client that can reach exactly the given peers, over
// mutual TLS, and verifies that each answers with the identity it is supposed
// to have. Beyond a valid certificate for the right name or address, the peer's
// *service* identity must match: a compromised service cannot stand in for
// another one, and the Vault never hands a scope token to the wrong party.
//
// It refuses plaintext and any address that is not a registered peer, and it
// ignores HTTP(S)_PROXY — internal traffic never goes through an egress proxy.
func (c *Credentials) Client(peers ...Peer) (*http.Client, error) {
	byAddr := make(map[string]target, len(peers))
	for _, p := range peers {
		t, err := targetOf(p, Required)
		if err != nil {
			return nil, err
		}
		if prev, dup := byAddr[t.addr]; dup && (prev.service != t.service || prev.dial != t.dial) {
			return nil, fmt.Errorf("mtls: %s is registered as both %q at %s and %q at %s", t.addr, prev.service, prev.dial, t.service, t.dial)
		}
		byAddr[t.addr] = t
	}

	tr := &http.Transport{
		Proxy: nil,
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return nil, errors.New("mtls: refusing a plaintext connection between services")
		},
		DialTLSContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			peer, ok := byAddr[addr]
			if !ok {
				return nil, fmt.Errorf("mtls: %s is not a registered peer of this service", addr)
			}
			return c.dial(ctx, peer)
		},
		TLSHandshakeTimeout: 5 * time.Second,
		IdleConnTimeout:     30 * time.Second,
		MaxIdleConnsPerHost: 4,
	}
	return &http.Client{Transport: tr}, nil
}

// dial opens one connection to peer, which must answer with the identity it is supposed to have.
func (c *Credentials) dial(ctx context.Context, peer target) (net.Conn, error) {
	host, _, err := net.SplitHostPort(peer.addr)
	if err != nil {
		return nil, err
	}
	td, m := c.settings.TrustDomain, c.current()
	cfg := &tls.Config{
		MinVersion:   tls.VersionTLS13,
		ServerName:   host,
		RootCAs:      m.cas,
		Certificates: []tls.Certificate{m.cert},
		NextProtos:   []string{"http/1.1"},
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return ErrNoIdentity
			}
			got, err := ServiceFromCertificate(cs.PeerCertificates[0], td)
			if err != nil {
				return err
			}
			if got != peer.service {
				return fmt.Errorf("mtls: %s answered as %q, expected %q", peer.dial, got, peer.service)
			}
			return nil
		},
	}
	return (&tls.Dialer{NetDialer: &net.Dialer{Timeout: 5 * time.Second}, Config: cfg}).DialContext(ctx, peer.network, peer.dial)
}

// GRPCClientTLS returns a TLS 1.3 configuration for one registered gRPC peer.
// The peer's certificate must name the dialled host and carry the expected
// OpenBastion service identity. The client certificate is refreshed at each
// handshake, so service certificate rotation does not require a process restart.
func (c *Credentials) GRPCClientTLS(peer Peer) (*tls.Config, error) {
	t, err := grpcTargetOf(peer, Required)
	if err != nil {
		return nil, err
	}
	host, _, err := net.SplitHostPort(t.addr)
	if err != nil || host == "" {
		return nil, fmt.Errorf("mtls: peer %q has no host", peer.Service)
	}
	m := c.current()
	td := c.settings.TrustDomain
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		ServerName: host,
		RootCAs:    m.cas,
		NextProtos: []string{"h2"},
		GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			return &c.current().cert, nil
		},
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return ErrNoIdentity
			}
			got, err := ServiceFromCertificate(cs.PeerCertificates[0], td)
			if err != nil {
				return err
			}
			if got != peer.Service {
				return fmt.Errorf("mtls: %s answered as %q, expected %q", t.dial, got, peer.Service)
			}
			return nil
		},
	}, nil
}
