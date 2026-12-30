package mtls

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"time"
)

// The certificate of the public listener (ADR-0241 §10).
const (
	PublicCertVariable = "PUBLIC_TLS_CERT_FILE"
	PublicKeyVariable  = "PUBLIC_TLS_KEY_FILE"
)

// PublicCertificate is what the public listener proves itself with to browsers and to the reverse proxy.
// It is reloaded as an internal identity is, and is never one: it names a host, not a service.
type PublicCertificate struct{ c *Credentials }

// PublicFromEnv reads the certificate of the public listener: nil when neither variable is set, which
// leaves the listener in plain HTTP. One without the other, or an unusable certificate, is an error.
func PublicFromEnv(getenv func(string) string) (*PublicCertificate, error) {
	cert, key := getenv(PublicCertVariable), getenv(PublicKeyVariable)
	if cert == "" && key == "" {
		return nil, nil
	}
	if cert == "" || key == "" {
		return nil, fmt.Errorf("%s and %s go together: only one is set", PublicCertVariable, PublicKeyVariable)
	}
	interval, err := reloadInterval(getenv)
	if err != nil {
		return nil, err
	}
	return newPublic(cert, key, interval, time.Now, log.Printf)
}

func newPublic(cert, key string, interval time.Duration, now func() time.Time, logf func(string, ...any)) (*PublicCertificate, error) {
	c, err := newReloading(Settings{Mode: Required, CertFile: cert, KeyFile: key, ReloadInterval: interval}, loadPublic, []string{cert, key}, now, logf)
	if err != nil {
		return nil, fmt.Errorf("%s, %s: %w", PublicCertVariable, PublicKeyVariable, err)
	}
	return &PublicCertificate{c}, nil
}

// publicIdentity is what the log calls it.
const publicIdentity = "the public listener"

func loadPublic(s Settings, now time.Time) (*material, error) {
	certPEM, err := os.ReadFile(s.CertFile)
	if err != nil {
		return nil, fmt.Errorf("mtls: reading certificate: %w", err)
	}
	keyPEM, err := os.ReadFile(s.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("mtls: reading key: %w", err)
	}
	pair, leaf, err := parsePair(certPEM, keyPEM)
	if err != nil {
		return nil, err
	}
	if err := usableLeaf(leaf, publicIdentity, now); err != nil {
		return nil, err
	}
	// What a browser or a proxy would refuse is refused here, where the administrator is looking.
	if len(leaf.DNSNames) == 0 && len(leaf.IPAddresses) == 0 {
		return nil, errors.New("mtls: the certificate of the public listener names no host: it needs a DNS name or an IP address")
	}
	if len(leaf.ExtKeyUsage) > 0 && !slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageServerAuth) && !slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageAny) {
		return nil, errors.New("mtls: the certificate of the public listener is not for a server")
	}
	return &material{cert: pair, leaf: leaf, identity: publicIdentity, digest: digestOf(certPEM, keyPEM)}, nil
}

// NotAfter is when the certificate in use expires.
func (p *PublicCertificate) NotAfter() time.Time { return p.c.NotAfter() }

// ServerTLS asks no certificate of the client. TLS 1.2 stays, unlike between services: common reverse
// proxies speak no more than that to what is behind them. Its ciphers are the authenticated ones with
// forward secrecy. HTTP/1.1 only, as in plain HTTP: the screens and terminals are WebSockets.
func (p *PublicCertificate) ServerTLS() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		CipherSuites: []uint16{
			tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256, tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384, tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256, tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
		},
		NextProtos:     []string{"http/1.1"},
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return &p.c.current().cert, nil },
	}
}
