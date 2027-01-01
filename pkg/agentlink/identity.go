package agentlink

import (
	"crypto"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"errors"
	"math/big"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
)

// A Port is a public port of the installation that agents connect to: the identity its service answers with,
// and its two TLS protocols (ALPN). A connection of Link needs a registered key, one of Enroll a token.
type Port struct{ Service, Link, Enroll string }

var (
	// Control is the port of the agents of remote sites (ADR-0250).
	Control = Port{mtls.AgentControl, LinkProtocol, EnrollProtocol}
	// Telemetry is the port of the Security Agents (ADR-0251). Neither agent can knock at the other's.
	Telemetry = Port{mtls.HostTelemetry, "openbastion-security-agent/1", "openbastion-security-agent-enroll/1"}
)

// KeyOf is what a service keeps of an agent: the SHA-256 of its public key, in hexadecimal.
func KeyOf(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return hex.EncodeToString(sum[:])
}

// SelfSigned wraps key in the certificate TLS needs to carry it. Only the key counts: nobody reads the
// rest, dates included.
func SelfSigned(key crypto.Signer) (tls.Certificate, error) {
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "openbastion-agent"},
		NotBefore:    time.Unix(0, 0),
		NotAfter:     time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		return tls.Certificate{}, err
	}
	leaf, err := x509.ParseCertificate(der)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, err
}

var (
	errNoKey      = errors.New("agentlink: the agent showed no key")
	errProtocol   = errors.New("agentlink: neither a link nor an enrolment was asked for")
	errNotControl = errors.New("agentlink: the server is not the service this agent works for")
)

// ServerTLS is the public port of Agent Control.
func ServerTLS(own *mtls.Credentials, known func(key string) bool) *tls.Config {
	return Control.ServerTLS(own, known)
}

// ClientTLS is how the agent of a remote site connects: to Agent Control and to nothing else.
func ClientTLS(protocol string, own tls.Certificate, authority *x509.CertPool, trustDomain string) *tls.Config {
	return Control.ClientTLS(protocol, own, authority, trustDomain)
}

// ServerTLS is the configuration of the port. known says whether a key may open a link; it is asked at
// every connection, in VerifyConnection, and no session is resumed: a key taken off the register opens
// nothing, whatever it opened before. An enrolment shows a key nobody knows yet, and is worth its token.
func (p Port) ServerTLS(own *mtls.Credentials, known func(key string) bool) *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
			return &tls.Config{
				MinVersion:             tls.VersionTLS13,
				Certificates:           []tls.Certificate{*own.ClientCertificate()},
				ClientAuth:             tls.RequireAnyClientCert,
				SessionTicketsDisabled: true,
				NextProtos:             []string{p.Link, p.Enroll},
				VerifyConnection: func(cs tls.ConnectionState) error {
					if len(cs.PeerCertificates) == 0 {
						return errNoKey
					}
					switch cs.NegotiatedProtocol {
					case p.Enroll:
						return nil
					case p.Link:
						if !known(KeyOf(cs.PeerCertificates[0])) {
							return errors.New("agentlink: the key is not on the register")
						}
						return nil
					}
					return errProtocol
				},
			}, nil
		},
	}
}

// ClientTLS is how an agent connects: to the service of that port and to nothing else. The certificate must come
// from the installation's own authority and carry that identity. Its host name is not asked: the agent
// may reach it through any address or load balancer, and the identity is the stricter question.
func (p Port) ClientTLS(protocol string, own tls.Certificate, authority *x509.CertPool, trustDomain string) *tls.Config {
	return &tls.Config{
		MinVersion:             tls.VersionTLS13,
		Certificates:           []tls.Certificate{own},
		NextProtos:             []string{protocol},
		SessionTicketsDisabled: true,
		InsecureSkipVerify:     true, // the whole verification is VerifyConnection's, below
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 || cs.NegotiatedProtocol != protocol {
				return errNotControl
			}
			intermediates := x509.NewCertPool()
			for _, c := range cs.PeerCertificates[1:] {
				intermediates.AddCert(c)
			}
			if _, err := cs.PeerCertificates[0].Verify(x509.VerifyOptions{Roots: authority, Intermediates: intermediates,
				KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err != nil {
				return err
			}
			service, err := mtls.ServiceFromCertificate(cs.PeerCertificates[0], trustDomain)
			if err != nil {
				return err
			}
			if service != p.Service {
				return errNotControl
			}
			return nil
		},
	}
}
