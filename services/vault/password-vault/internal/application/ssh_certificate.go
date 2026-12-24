package application

// An SSH account that opens with a short-lived certificate has no stored secret (ADR-0226).

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openbastion/openbastion/pkg/hostkey/sshcert"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

const (
	DefaultSSHCertificateTTL = 60 * time.Second
	MinSSHCertificateTTL     = 30 * time.Second
	MaxSSHCertificateTTL     = 5 * time.Minute
)

var (
	// ErrBadSSHAuthentication: the account asked for cannot open with a certificate as described.
	ErrBadSSHAuthentication = errors.New("sshAuthentication is \"password\" or \"certificate\"; \"certificate\" is for an SSH account, with rotationPolicy manual, no initial secret and no reconciliation account")
	// ErrNoSSHAuthority: nothing signs certificates here.
	ErrNoSSHAuthority = errors.New("no SSH certificate authority is configured (SSH_CA_MOUNT, SSH_CA_ROLE, SSH_CA_PUBLIC_KEY_FILE)")
	// ErrNoStoredSecret: the account opens with a certificate; there is nothing to rotate, nor to type.
	ErrNoStoredSecret = domain.ErrNoStoredSecret
	// ErrErasureNotConfirmed: converting an account erases its password for good; it is asked for in so many words.
	ErrErasureNotConfirmed = errors.New("an existing account goes from \"password\" to \"certificate\" only, and its stored password is erased for good: send {\"sshAuthentication\": \"certificate\", \"eraseStoredPassword\": true}")
	// ErrSSHPublicKeyRequired: whoever redeems the scope of such an account must send a public key.
	ErrSSHPublicKeyRequired = errors.New("the account opens with a certificate: the scope is redeemed with an Ed25519 public key")
	// ErrSSHAuthorityUnavailable: no certificate, or not the one asked for; nothing was delivered.
	ErrSSHAuthorityUnavailable = errors.New("the SSH certificate authority did not give the certificate asked for")
)

// SSHSigner is the port to the authority. What it returns is checked, never trusted.
type SSHSigner interface {
	SignSSHKey(ctx context.Context, asked sshcert.Request) (certificate string, err error)
}

// SSHAuthority is the authority of the certificate accounts.
type SSHAuthority struct {
	Signer SSHSigner
	// PublicKey is pinned by the administrator: a certificate of any other key is refused.
	PublicKey ssh.PublicKey
	TTL       time.Duration
	// SourceAddress, if set, is the source-address option of every certificate.
	SourceAddress string
}

// WithSSHAuthority signs a throw-away key and checks the answer before the Vault uses the authority.
func (s *VaultService) WithSSHAuthority(ctx context.Context, a SSHAuthority) error {
	if a.TTL < MinSSHCertificateTTL || a.TTL > MaxSSHCertificateTTL {
		return fmt.Errorf("the certificates must live from %s to %s", MinSSHCertificateTTL, MaxSSHCertificateTTL)
	}
	probe, err := throwAwayKey()
	if err != nil {
		return err
	}
	if _, _, err := a.sign(ctx, probe, "startup-probe", "startup-probe", a.TTL, time.Now); err != nil {
		return err
	}
	s.sshAuthority = &a
	return nil
}

func (a *SSHAuthority) sign(ctx context.Context, key ssh.PublicKey, accountID, sessionID string, ttl time.Duration, now func() time.Time) (string, *ssh.Certificate, error) {
	principal, err := sshcert.Principal(accountID)
	if err != nil {
		return "", nil, err
	}
	asked := sshcert.Request{Key: key, Principal: principal, KeyID: sessionID, TTL: ttl, SourceAddress: a.SourceAddress}
	line, err := a.Signer.SignSSHKey(ctx, asked)
	if err != nil {
		return "", nil, fmt.Errorf("%w: %w", ErrSSHAuthorityUnavailable, err)
	}
	cert, err := sshcert.Check(line, a.PublicKey, asked, now())
	if err != nil {
		return "", nil, fmt.Errorf("%w: %w", ErrSSHAuthorityUnavailable, err)
	}
	return strings.TrimSpace(line), cert, nil
}

// checkSSHAuthentication completes and checks what in says of how the account opens.
func (s *VaultService) checkSSHAuthentication(in *OnboardInput) error {
	switch in.SSHAuthentication {
	case "", domain.SSHPassword:
		in.SSHAuthentication = domain.SSHPassword
		return nil
	case domain.SSHCertificate:
	default:
		return ErrBadSSHAuthentication
	}
	if in.Protocol != "ssh" || in.Policy != domain.RotationManual || in.RotationIntervalDays != 0 || in.ReconciliationAccountID != "" || len(in.InitialSecret) != 0 {
		return ErrBadSSHAuthentication
	}
	if _, err := sshcert.Principal(in.ID); err != nil {
		return err
	}
	if s.sshAuthority == nil {
		return ErrNoSSHAuthority
	}
	return nil
}

// SSHAuthorityLine is the line to install on the target of an SSH account that opens with a
// certificate, or is about to: it goes on the target before the conversion. "" for any other account,
// for an identifier no certificate can carry, or without an authority.
func (s *VaultService) SSHAuthorityLine(a *domain.PrivilegedAccount) string {
	if s.sshAuthority == nil || a.Protocol != "ssh" {
		return ""
	}
	principal, err := sshcert.Principal(a.ID)
	if err != nil {
		return ""
	}
	return sshcert.AuthorizedKeysLine(principal, s.sshAuthority.PublicKey)
}

// ConvertToSSHCertificate makes accountID open with a certificate and erases its stored password for
// good, for an administrator of the account who said so (erase), audited before the change
// (ADR-0226). The authority signs once for the account first: a password is not erased for an
// authority that does not answer. The password stays valid on the target, which is not touched.
func (s *VaultService) ConvertToSSHCertificate(ctx context.Context, actorID string, actorRoles []string, accountID, authentication string, erase bool) error {
	const action = "vault.ssh_authentication_set"
	if authentication != domain.SSHCertificate || !erase {
		return ErrErasureNotConfirmed
	}
	if s.audit == nil {
		return ErrRotationOff
	}
	if err := s.requireAdminAccess(ctx, actorRoles, accountID, "vault:account:ssh-authentication"); err != nil {
		if errors.Is(err, ErrAccessDenied) {
			if auditErr := s.audit.EmitEvent(ctx, actorID, action, "account", accountID, false); auditErr != nil {
				return fmt.Errorf("%w: cannot audit the refused conversion: %w", ErrAuditUnavailable, auditErr)
			}
		}
		return err
	}
	a, err := s.accounts.Get(ctx, accountID)
	if err != nil {
		return err
	}
	if a.DisabledAt != nil {
		return domain.ErrNotFound
	}
	if a.Protocol != "ssh" {
		return ErrBadSSHAuthentication
	}
	if a.SSHAuthentication == domain.SSHCertificate {
		return nil // a request sent twice
	}
	if s.sshAuthority == nil {
		return ErrNoSSHAuthority
	}
	if a.HostKey == "" {
		return ErrNoHostKey
	}
	probe, err := throwAwayKey()
	if err != nil {
		return err
	}
	if _, _, err := s.sshAuthority.sign(ctx, probe, accountID, "conversion-probe", s.sshAuthority.TTL, s.now); err != nil {
		return err
	}
	converted, err := s.accounts.ConvertToSSHCertificate(ctx, accountID, func() error {
		if err := s.audit.EmitEvent(ctx, actorID, action, "account", accountID, true); err != nil {
			return fmt.Errorf("%w (the account was not converted): %w", ErrAuditUnavailable, err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if converted {
		log.Printf("password-vault: account %s now opens with a certificate and its stored password is erased (asked by %s)", accountID, actorID)
	}
	return nil
}

// issueSSHCertificate signs publicKey for one session. The certificate is on the record before it is
// delivered: without the audit, nothing is.
func (s *VaultService) issueSSHCertificate(ctx context.Context, account *domain.PrivilegedAccount, grant *domain.ScopeGrant, publicKey string) (string, error) {
	if s.sshAuthority == nil {
		return "", ErrNoSSHAuthority
	}
	if s.audit == nil {
		return "", ErrAuditUnavailable
	}
	key, err := sshcert.ParsePublicKey(publicKey)
	if err != nil {
		return "", ErrSSHPublicKeyRequired
	}
	ttl := s.sshAuthority.TTL
	if left := grant.ExpiresAt.Sub(s.now()).Truncate(time.Second); left < ttl {
		ttl = left // never past the end of the session
	}
	if ttl < time.Second {
		return "", fmt.Errorf("%w: the session ends now", ErrSSHAuthorityUnavailable)
	}
	line, cert, err := s.sshAuthority.sign(ctx, key, account.ID, grant.SessionID, ttl, s.now)
	if err != nil {
		if auditErr := s.audit.EmitEventWithDetails(ctx, "", "vault.ssh_certificate_issued", "account", account.ID, map[string]string{"session_id": grant.SessionID}, false); auditErr != nil {
			log.Printf("password-vault: the refused certificate of session %s was not written to the audit: %v", grant.SessionID, auditErr)
		}
		return "", err
	}
	if err := s.audit.EmitEventWithDetails(ctx, "", "vault.ssh_certificate_issued", "account", account.ID, map[string]string{
		"session_id": grant.SessionID, "serial": strconv.FormatUint(cert.Serial, 10),
		"expires_at": time.Unix(int64(cert.ValidBefore), 0).UTC().Format(time.RFC3339),
	}, true); err != nil {
		return "", fmt.Errorf("%w: %w", ErrAuditUnavailable, err)
	}
	return line, nil
}

// throwAwayKey is a public key whose private half is never kept.
func throwAwayKey() (ssh.PublicKey, error) {
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	return ssh.NewPublicKey(public)
}

// NormalizeSourceAddresses reads a comma-separated list of addresses and networks, as sshd compares it.
func NormalizeSourceAddresses(list string) (string, error) {
	if strings.TrimSpace(list) == "" {
		return "", nil
	}
	var out []string
	for _, item := range strings.Split(list, ",") {
		item = strings.TrimSpace(item)
		if a, err := netip.ParseAddr(item); err == nil && a.Zone() == "" {
			out = append(out, a.String())
			continue
		}
		p, err := netip.ParsePrefix(item)
		if err != nil || p != p.Masked() {
			return "", errors.New("a list of IP addresses and networks is expected, such as \"10.0.0.5,10.1.0.0/24\"")
		}
		out = append(out, p.String())
	}
	return strings.Join(out, ","), nil
}
