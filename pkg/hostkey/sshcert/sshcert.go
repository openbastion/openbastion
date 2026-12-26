// Package sshcert is what the Password Vault and the SSH proxy both know of the short-lived user
// certificate that opens an SSH target in place of a password (ADR-0226): the one name it carries,
// the line a target accepts it by, and the checks made before it is trusted.
package sshcert

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	// CredentialType is the credential_type of a certificate in the Vault's answer.
	CredentialType = "ssh-certificate"
	// principalPrefix keeps the name of an account apart from every Unix user name a target may hold.
	principalPrefix = "openbastion-"
	// ClockSkew is how far the authority's clock may be from ours, and how far in the past the
	// authority may start a certificate.
	ClockSkew = 30 * time.Second

	sourceAddress = "source-address"
	permitPTY     = "permit-pty"
)

var accountID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// ErrAccountID: the identifier cannot be written in a certificate. The authority reads the names as a
// comma-separated list: "acc_1,root" would be two names, and open the target as root.
var ErrAccountID = errors.New("an account that opens with a certificate needs an identifier of 1 to 64 letters, digits, '-' or '_'")

// Principal is the only name in the certificates of an account: the account's, never the Unix user's,
// which would open every target that trusts the authority.
func Principal(id string) (string, error) {
	if !accountID.MatchString(id) {
		return "", ErrAccountID
	}
	return principalPrefix + id, nil
}

// AuthorizedKeysLine is what an administrator installs on the target, for the account's Unix user.
func AuthorizedKeysLine(principal string, authority ssh.PublicKey) string {
	return fmt.Sprintf(`restrict,pty,cert-authority,principals="%s" %s`, principal, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(authority))))
}

// ParsePublicKey reads one plain Ed25519 public key, and nothing else around it.
func ParsePublicKey(line string) (ssh.PublicKey, error) {
	key, err := parseOne(line)
	if err != nil {
		return nil, err
	}
	if key.Type() != ssh.KeyAlgoED25519 {
		return nil, fmt.Errorf("the key is %s, not %s", key.Type(), ssh.KeyAlgoED25519)
	}
	return key, nil
}

func parseOne(line string) (ssh.PublicKey, error) {
	key, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		return nil, errors.New("not an SSH public key")
	}
	if len(options) != 0 || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("one SSH public key is expected, without options")
	}
	return key, nil
}

// Parse reads a certificate and checks what the one who uses it can check: a user certificate, for
// key, that names principal and nobody else.
func Parse(line string, key ssh.PublicKey, principal string) (*ssh.Certificate, error) {
	parsed, err := parseOne(line)
	if err != nil {
		return nil, err
	}
	cert, ok := parsed.(*ssh.Certificate)
	if !ok {
		return nil, errors.New("not a certificate")
	}
	if cert.CertType != ssh.UserCert {
		return nil, errors.New("not a user certificate")
	}
	if !bytes.Equal(cert.Key.Marshal(), key.Marshal()) {
		return nil, errors.New("the certificate is for another key")
	}
	if len(cert.ValidPrincipals) != 1 || cert.ValidPrincipals[0] != principal {
		return nil, errors.New("the certificate does not name this account, and it alone")
	}
	return cert, nil
}

// Request is what the authority was asked to sign.
type Request struct {
	Key           ssh.PublicKey
	Principal     string
	KeyID         string
	TTL           time.Duration
	SourceAddress string // "" for none
}

// Check says whether line is the certificate asked for, signed by authority: nothing more allowed,
// no longer than asked.
func Check(line string, authority ssh.PublicKey, asked Request, now time.Time) (*ssh.Certificate, error) {
	cert, err := Parse(line, asked.Key, asked.Principal)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(cert.SignatureKey.Marshal(), authority.Marshal()) {
		return nil, errors.New("the certificate is signed by another authority")
	}
	if cert.KeyId != asked.KeyID {
		return nil, errors.New("the certificate does not name the session")
	}
	if len(cert.Extensions) != 1 {
		return nil, errors.New("the certificate allows something else than a terminal")
	}
	if v, ok := cert.Extensions[permitPTY]; !ok || v != "" {
		return nil, errors.New("the certificate allows something else than a terminal")
	}
	wanted := 0
	if asked.SourceAddress != "" {
		wanted = 1
	}
	if len(cert.CriticalOptions) != wanted || cert.CriticalOptions[sourceAddress] != asked.SourceAddress {
		return nil, errors.New("the certificate does not carry the source addresses asked for, and them alone")
	}
	// Compared as seconds since the epoch: an endless certificate is the largest uint64.
	latest := uint64(now.Add(asked.TTL + ClockSkew).Unix())
	longest := uint64((asked.TTL + 2*ClockSkew) / time.Second)
	if cert.ValidBefore > latest || cert.ValidAfter > cert.ValidBefore || cert.ValidBefore-cert.ValidAfter > longest {
		return nil, errors.New("the certificate lives longer than asked")
	}
	// The signature and the period, by the library.
	checker := ssh.CertChecker{Clock: func() time.Time { return now }, SupportedCriticalOptions: []string{sourceAddress}}
	if err := checker.CheckCert(asked.Principal, cert); err != nil {
		return nil, err
	}
	return cert, nil
}
