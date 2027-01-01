package proxycore

import (
	"context"
	"errors"

	"github.com/openbastion/openbastion/pkg/securemem"
)

// Credential is the proxy's session-scoped handle to secret material from the Vault (ADR-0003).
// Its backing byte slice is owned by the proxy and must be purged as soon as protocol
// authentication no longer needs it; control-plane services never receive this value.
//
// Purge overwrites the backing byte slice before the Credential becomes unusable. Protocol
// adapters must not retain copies of the material beyond the authentication operation.
type Credential struct {
	Type     string // e.g. "password", "ssh-certificate"
	material []byte
	// privateKey is the key of an SSH certificate (ADR-0226): made in this process for this session.
	privateKey []byte
	purged     bool

	// TargetHost and HostKey are the target the Vault gave the secret for (ADR-0039): its
	// address and pinned SSH host key. TargetUser, TLSCertificateSHA256 and TargetDomain carry
	// the target account and trust metadata for graphical protocols (ADR-0071).
	TargetHost string
	// Site whose agents reach TargetHost (ADR-0250); empty: the proxy reaches it itself.
	Site string
	// SessionID, ActorID and AccountID are the session's it was fetched for, as the Listener knows them:
	// what the connections to the target are made for.
	SessionID, ActorID, AccountID string

	HostKey    string
	TargetUser string
	// ClientUser is what a native client of a database calls itself, when the Vault made TargetUser for
	// this session (ADR-0240); empty: TargetUser.
	ClientUser           string
	TargetDatabase       string
	DatabaseMode         string
	TLSCertificateSHA256 string
	TargetDomain         string
	// TargetSpec is what the Vault says of a target that an address does not describe, for the proxy
	// that reads it: the cluster and the container of a Kubernetes account (ADR-0238).
	TargetSpec []byte
	// KerberosRealm and KerberosKDCs, set by the Vault on an RDP account, make the session
	// authenticate with Kerberos alone, never NTLM (ADR-0100); empty: NTLMv2.
	KerberosRealm      string
	WindowsLogonDomain string
	KerberosKDCs       []string
}

// Fetched is what the Vault delivers for one session (ADR-0039, ADR-0071).
type Fetched struct {
	Type                 string
	Material             []byte
	TargetHost           string
	Site                 string
	HostKey              string
	TargetUser           string
	ClientUser           string
	TargetDatabase       string
	DatabaseMode         string
	TLSCertificateSHA256 string
	TargetDomain         string
	TargetSpec           []byte
	KerberosRealm        string
	WindowsLogonDomain   string
	KerberosKDCs         []string
	// PrivateKey goes with an SSH certificate (ADR-0226): the client made it, the Vault never saw it.
	PrivateKey []byte
}

func newCredential(credType string, material []byte) *Credential {
	return &Credential{Type: credType, material: material}
}

// Material returns the raw secret bytes. It panics if called after Purge:
// a use-after-purge is exactly the class of bug this type exists to make
// loud and immediate rather than a silent, hard-to-trace leak.
func (c *Credential) Material() []byte {
	if c.purged {
		panic("proxycore: credential accessed after purge")
	}
	return c.material
}

// PrivateKey is the key that goes with an SSH certificate, or nil. Like Material, it panics after Purge.
func (c *Credential) PrivateKey() []byte {
	if c.purged {
		panic("proxycore: credential accessed after purge")
	}
	return c.privateKey
}

// Purge overwrites the credential material with zero bytes and marks the
// credential unusable. It is idempotent and safe to call from multiple
// cleanup paths (normal completion and deferred/error handling both).
func (c *Credential) Purge() {
	if c.purged {
		return
	}
	securemem.Zero(c.material)
	c.material = nil
	securemem.Zero(c.privateKey)
	c.privateKey = nil
	c.TargetHost, c.Site, c.HostKey = "", "", ""
	c.TargetUser, c.TargetDatabase, c.DatabaseMode = "", "", ""
	c.TLSCertificateSHA256 = ""
	c.TargetDomain, c.TargetSpec = "", nil
	c.KerberosRealm, c.WindowsLogonDomain, c.KerberosKDCs = "", "", nil
	c.purged = true
}

// Purged reports whether Purge has run. It never panics, unlike Material,
// so callers (including cross-process integration tests that cannot see
// the zeroed bytes directly) can confirm cleanup happened.
func (c *Credential) Purged() bool {
	return c.purged
}

// VaultClient is the minimal interface the Credential Fetcher needs
// against the Vault. In production this is backed by the
// VaultCredentialIssuance gRPC client (proto/vault/v1/vault.proto); it is
// abstracted here so pkg/proxycore has zero dependency on transport, or
// on the Vault service itself — only on this contract.
type VaultClient interface {
	FetchCredential(ctx context.Context, scopeToken, callingProxyID string) (Fetched, error)
}

// CredentialFetcher retrieves an ephemeral credential directly from the
// Vault, over the calling proxy's own mTLS identity — never via the
// Session Broker or any other control-plane component (ADR-0003).
type CredentialFetcher struct {
	vault          VaultClient
	callingProxyID string
}

func NewCredentialFetcher(vault VaultClient, callingProxyID string) *CredentialFetcher {
	return &CredentialFetcher{vault: vault, callingProxyID: callingProxyID}
}

// Fetch exchanges a scope token — issued by the Broker via
// VaultAuthorization.AuthorizeScope, never by this component — for the
// actual credential material. The scope token is single-use; a replayed
// call is expected to be rejected by the Vault.
func (f *CredentialFetcher) Fetch(ctx context.Context, scopeToken string) (*Credential, error) {
	got, err := f.vault.FetchCredential(ctx, scopeToken, f.callingProxyID)
	if err != nil {
		return nil, err
	}
	c := newCredential(got.Type, got.Material)
	c.privateKey = got.PrivateKey
	c.TargetHost, c.Site, c.HostKey = got.TargetHost, got.Site, got.HostKey
	c.TargetUser, c.ClientUser, c.TargetDatabase, c.DatabaseMode = got.TargetUser, got.ClientUser, got.TargetDatabase, got.DatabaseMode
	c.TLSCertificateSHA256, c.TargetDomain = got.TLSCertificateSHA256, got.TargetDomain
	c.TargetSpec = got.TargetSpec
	c.KerberosRealm, c.WindowsLogonDomain, c.KerberosKDCs = got.KerberosRealm, got.WindowsLogonDomain, append([]string(nil), got.KerberosKDCs...)
	return c, nil
}

// ErrHostKeyMismatch: the target is not the one the Vault pinned for the secret (ADR-0039) —
// another host key, no pinned key, or another address. A codec returns it (wrapped) before
// it sends anything of the secret; the Listener audits it as session.host_key_mismatch.
var ErrHostKeyMismatch = errors.New("the target did not present its pinned host key")

// ErrNoStoredSecret: the account opens with a certificate (ADR-0226); there is no secret to type into
// a session.
var ErrNoStoredSecret = errors.New("the account has no stored secret")
