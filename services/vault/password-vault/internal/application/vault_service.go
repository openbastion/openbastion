// Package application implements the Password Vault's use cases against
// the domain ports. It knows nothing about HTTP/gRPC (see interfaces/) or
// about a specific storage/crypto engine (see infrastructure/).
package application

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/openbastion/openbastion/pkg/accesscontext"
	"github.com/openbastion/openbastion/pkg/hostkey/sshcert"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

// Encryptor seals secrets under the current key, and opens each under the key that sealed it
// (ADR-0049): keyID is what the version stored next to its material. A key the encryptor does
// not hold is an error, never a guess.
type Encryptor interface {
	KeyID() string
	Seal(plaintext []byte) ([]byte, error)
	Open(keyID string, ciphertext []byte) ([]byte, error)
}

// AuthorizationClient is the port to Authorization.CheckAccess. Write
// operations on privileged accounts — onboarding and rotation — are
// gated on it: this project deliberately does not rely on the Gateway
// alone to keep unauthorized callers out (NOTES_SANDBOX.md). Fail-closed:
// if Authorization cannot be reached, the write is refused.
// ErrAccessDenied: Authorization refused the administrative write (ADR-0043: its message, the
// refusal's reason, is what a client reads). ErrAuditUnavailable: a write that must be on the
// record first was not made, the audit being unreachable.
var (
	ErrAccessDenied     = errors.New("access denied")
	ErrAuditUnavailable = errors.New("the audit is unavailable: nothing was changed")
)

type AuthorizationClient interface {
	CheckAccess(ctx context.Context, actorRoles []string, resource, action string) (allowed bool, reason string, err error)
	// AllowedExact asks CheckAccess's own question — action on each resource, exactly — for many
	// resources at once (ADR-0161): one decision per resource, in order. An answer of another
	// length is an error, never a partial answer. unmet, when it is not nil, is parallel: the kinds of
	// conditions whose lack alone refuses each (ADR-0236), judged on known, or on nothing if it is nil.
	AllowedExact(ctx context.Context, known *accesscontext.Facts, actorRoles []string, action string, resources []string) (allowed []bool, unmet [][]string, err error)
}

type VaultService struct {
	// now is the clock of the scheduled rotations (ADR-0040); time.Now unless a test sets it.
	now func() time.Time

	accounts domain.AccountRepository
	secrets  domain.SecretRepository
	scopes   domain.ScopeRepository
	kms      Encryptor
	authz    AuthorizationClient

	// targets and audit make rotation reach the target (ADR-0037); nil: no rotation.
	targets TargetChanger
	// creators makes the accounts of sessions on their target, and made keeps them (ADR-0240); nil:
	// none is made.
	creators SessionAccounts
	made     domain.SessionAccountRepository
	audit    AuditEmitter

	// window and alertAfter shape the scheduled rotations (ADR-0041); zero values: any time,
	// an alert every DefaultRotationAlertAfter failures.
	window     RotationWindow
	alertAfter int

	// discovery is what may be declared from Kubernetes (ADR-0242); zero: nothing.
	discovery TargetDiscovery

	// sshAuthority signs the certificates of the accounts that open with one (ADR-0226); nil: none can.
	sshAuthority *SSHAuthority
	// sites: the targets of remote sites are reached by what rotates and makes accounts (ADR-0250).
	sites bool
}

func NewVaultService(accounts domain.AccountRepository, secrets domain.SecretRepository, scopes domain.ScopeRepository, kms Encryptor, authz AuthorizationClient) *VaultService {
	return &VaultService{now: time.Now, accounts: accounts, secrets: secrets, scopes: scopes, kms: kms, authz: authz}
}

// adminResource is deliberately distinct from "vault:account:<id>" (what
// session creation checks) — a role needs an explicit policy on
// "vault:account-admin:*" to onboard or rotate accounts.
func adminResource(accountID string) string {
	return "vault:account-admin:" + accountID
}

func (s *VaultService) requireAdminAccess(ctx context.Context, actorRoles []string, accountID, action string) error {
	allowed, reason, err := s.authz.CheckAccess(ctx, actorRoles, adminResource(accountID), action)
	if err != nil {
		return fmt.Errorf("checking access (fail-closed): %w", err) // a dependency: never shown to a client
	}
	if !allowed {
		return fmt.Errorf("%w: %s", ErrAccessDenied, reason)
	}
	return nil
}

// ErrBadAccountID: what no audit event could name.
var ErrBadAccountID = errors.New("the identifier of an account is 1 to 256 bytes, without control characters")

func checkAccountID(id string) error {
	if id == "" || len(id) > 256 || !utf8.ValidString(id) || strings.ContainsFunc(id, unicode.IsControl) {
		return ErrBadAccountID
	}
	return nil
}

// GetAccount returns domain.ErrNotFound for a disabled account exactly as
// it would for an unknown one — a disabled account no longer exists from
// any caller's point of view, admin UI and Session Broker's account
// lookup (AccountLookupHTTPClient.GetAccount, same endpoint) alike. This
// is what makes DisableAccount actually block new session creation
// without touching Session Broker's own code: AuthorizeScope below
// performs the identical check as defense in depth, since it must not
// depend on this method's behavior to stay correct.
func (s *VaultService) GetAccount(ctx context.Context, id string) (*domain.PrivilegedAccount, error) {
	account, err := s.accounts.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if account.DisabledAt != nil {
		return nil, domain.ErrNotFound
	}
	return account, nil
}

// minPage, minPageSize, maxPageSize, and defaultPageSize mirror docs/api/rest/openapi.yaml
// §2's Page/PageSize parameter definitions (page: min 1, default 1;
// pageSize: min 1, max 100, default 20) — enforced here, not at the HTTP
// layer, so every caller of ListAccounts (today: password-vault's own
// HTTP handler) gets the same clamping regardless of what it received.
const (
	minPage         = 1
	minPageSize     = 1
	maxPageSize     = 100
	defaultPageSize = 20
)

// ListAccounts requires the same "vault:account-admin:*" access as
// onboarding/rotation (resource "*" — a list is not scoped to one
// account) — unlike GetAccount, which has never been RBAC-gated (an
// existing, unexamined gap this increment does not expand: see
// NOTES_SANDBOX.md). Disabled accounts are excluded by
// domain.AccountRepository.List itself, not filtered here.
func (s *VaultService) ListAccounts(ctx context.Context, actorRoles []string, page, pageSize int) (accounts []*domain.PrivilegedAccount, totalItems int, err error) {
	if err := s.requireAdminAccess(ctx, actorRoles, "*", "vault:account:list"); err != nil {
		return nil, 0, err
	}
	page, pageSize = ClampPage(page, pageSize)
	return s.accounts.List(ctx, page, pageSize)
}

// ClampPage is the pagination rule ListAccounts applies (page < 1 → 1;
// pageSize < 1 → the default 20; pageSize > 100 → 100, docs/api/rest/openapi.yaml's bounds). It
// is exported so the HTTP layer can report the page and page size actually
// SERVED rather than the ones the caller asked for — without it the list
// response said "page 0, pageSize 0" for a request that sent neither.
func ClampPage(page, pageSize int) (int, int) {
	if page < minPage {
		page = minPage
	}
	if pageSize < minPageSize {
		pageSize = defaultPageSize
	}
	if pageSize > maxPageSize {
		pageSize = maxPageSize
	}
	return page, pageSize
}

// DisableAccount soft-deletes via domain.AccountRepository.Disable — see
// its doc comment for why not a hard delete. Returns domain.ErrNotFound
// if the account is unknown or already disabled, matching Rotate's
// existing not-found semantics (checked via Get, which itself now
// excludes disabled accounts — see GetAccount above).
// The audit has it before it is done (ADR-0242).
func (s *VaultService) DisableAccount(ctx context.Context, actorID string, actorRoles []string, id string) error {
	if err := s.requireAdminAccess(ctx, actorRoles, id, "vault:account:delete"); err != nil {
		return err
	}
	if _, err := s.GetAccount(ctx, id); err != nil {
		return err
	}
	if s.audit == nil {
		return ErrAuditUnavailable
	}
	if err := s.audit.EmitEvent(ctx, actorID, "vault.account_withdrawn", "account", id, true); err != nil {
		return fmt.Errorf("%w (the account was not withdrawn): %w", ErrAuditUnavailable, err)
	}
	return s.accounts.Disable(ctx, id)
}

func (s *VaultService) storeVersion(ctx context.Context, accountID string, secret []byte, version int) error {
	sealed, err := s.kms.Seal(secret)
	if err != nil {
		return err
	}
	return s.secrets.AddVersion(ctx, &domain.SecretVersion{
		ID: randomID("secret"), PrivilegedAccountID: accountID,
		EncryptedMaterial: sealed, EncryptionKeyID: s.kms.KeyID(), Version: version,
	})
}

// AuthorizeScope is AuthorizeSessionScope for a session of which nothing more is said: enough for every
// account but one that makes an account for each session.
func (s *VaultService) AuthorizeScope(ctx context.Context, sessionID, accountID, proxyServiceID string, ttl time.Duration) (token string, expiresAt time.Time, err error) {
	return s.AuthorizeSessionScope(ctx, ScopeRequest{SessionID: sessionID, AccountID: accountID, ProxyServiceID: proxyServiceID, TTL: ttl})
}

// ScopeRequest is what the Broker asks a scope for.
type ScopeRequest struct {
	SessionID, AccountID, ProxyServiceID string
	TTL                                  time.Duration
	// OperatorID and SessionEndsAt are needed by an account that makes one for each session (ADR-0240).
	OperatorID    string
	SessionEndsAt time.Time
	// Site the session will go through. A Broker older than the sites names none, and gets no scope on an
	// account that has one (ADR-0250): its proxy would connect directly.
	Site string
}

// AuthorizeSessionScope gives the proxy of the account's protocol a one-use scope on its credential.
func (s *VaultService) AuthorizeSessionScope(ctx context.Context, req ScopeRequest) (token string, expiresAt time.Time, err error) {
	// Checks DisabledAt itself (rather than calling GetAccount) so this
	// stays correct even if GetAccount's own disabled-check were ever
	// changed or removed — a disabled account must never be able to
	// issue a usable credential scope, independent of the account-detail
	// read path.
	account, err := s.accounts.Get(ctx, req.AccountID)
	if err != nil {
		return "", time.Time{}, err
	}
	if account.DisabledAt != nil {
		return "", time.Time{}, domain.ErrNotFound
	}
	// A scope is issued only to the proxy family that terminates the stored account protocol.
	// The Broker selects the family, but the Vault independently binds its one-use scope to it.
	expectedProxy := ""
	switch account.Protocol {
	case "ssh":
		expectedProxy = "ssh-proxy"
	case "vnc", "rdp":
		expectedProxy = "rdp-vnc-proxy"
	case domain.ProtocolPostgreSQL, domain.ProtocolMySQL, domain.ProtocolRedis, domain.ProtocolMongoDB, domain.ProtocolSQLServer:
		expectedProxy = "database-proxy"
	case domain.ProtocolKubernetes:
		expectedProxy = "kubernetes-proxy"
	}
	if expectedProxy == "" {
		return "", time.Time{}, ErrUnsupportedProtocol
	}
	if req.ProxyServiceID != expectedProxy {
		return "", time.Time{}, ErrProxyProtocolMismatch
	}
	if req.Site != account.Site {
		return "", time.Time{}, ErrSiteMismatch
	}
	// The target identity must also be pinned: SSH host key, or the TLS leaf and name.
	switch account.Protocol {
	case "ssh":
		if account.HostKey == "" {
			return "", time.Time{}, ErrNoHostKey
		}
	case "vnc", "rdp", domain.ProtocolPostgreSQL, domain.ProtocolMySQL, domain.ProtocolRedis, domain.ProtocolMongoDB, domain.ProtocolSQLServer:
		if account.TLSCertificateSHA256 == "" || account.TargetDomain == "" {
			return "", time.Time{}, ErrNoTLSPin
		}
	case domain.ProtocolKubernetes:
		if account.Kubernetes == nil { // its authority is part of it, and the store refuses one without
			return "", time.Time{}, ErrNoTLSPin
		}
	default:
		return "", time.Time{}, ErrUnsupportedProtocol
	}
	grant := &domain.ScopeGrant{SessionID: req.SessionID, PrivilegedAccountID: req.AccountID, ProxyServiceID: req.ProxyServiceID}
	if account.DatabaseIdentity == domain.DatabasePerSession && s.creators != nil && req.OperatorID != "" && !req.SessionEndsAt.IsZero() {
		if !req.SessionEndsAt.After(s.now()) {
			return "", time.Time{}, domain.ErrSessionEnded
		}
		grant.OperatorID, grant.SessionEndsAt = req.OperatorID, req.SessionEndsAt // the creator stays here
	} else if err := s.refuseCreator(ctx, account); err != nil {
		return "", time.Time{}, err
	}
	token = randomID("scope")
	expiresAt = time.Now().UTC().Add(req.TTL)
	grant.Token, grant.ExpiresAt = token, expiresAt
	if err := s.scopes.Save(ctx, grant); err != nil {
		return "", time.Time{}, err
	}
	return token, expiresAt, nil
}

// FetchCredential redeems a scope: the stored secret, or — for an account that opens with a
// certificate (ADR-0226) — a certificate of sshPublicKey, which is ignored for any other.
func (s *VaultService) FetchCredential(ctx context.Context, scopeToken, callingProxyID, sshPublicKey string) (Delivered, error) {
	grant, err := s.scopes.ConsumeIfValid(ctx, scopeToken, callingProxyID)
	if err != nil {
		return Delivered{}, err
	}
	// The secret goes only with a target whose protocol-specific identity is pinned.
	account, err := s.accounts.Get(ctx, grant.PrivilegedAccountID)
	if err != nil {
		return Delivered{}, err
	}
	if account.DisabledAt != nil {
		return Delivered{}, domain.ErrNotFound
	}
	switch account.Protocol {
	case "ssh":
		if account.HostKey == "" {
			return Delivered{}, ErrNoHostKey
		}
	case "vnc", "rdp", domain.ProtocolPostgreSQL, domain.ProtocolMySQL, domain.ProtocolRedis, domain.ProtocolMongoDB, domain.ProtocolSQLServer:
		if account.TLSCertificateSHA256 == "" || account.TargetDomain == "" {
			return Delivered{}, ErrNoTLSPin
		}
	case domain.ProtocolKubernetes:
		if account.Kubernetes == nil {
			return Delivered{}, ErrNoTLSPin
		}
	default:
		return Delivered{}, ErrUnsupportedProtocol
	}
	// A Kerberos ticket names the target's host: an account pinned to an IP address since its
	// Kerberos settings were set gets no secret, rather than a ticket for another name.
	if account.Kerberos != nil && net.ParseIP(account.TargetDomain) != nil {
		return Delivered{}, ErrKerberosNeedsName
	}
	if account.SSHAuthentication == domain.SSHCertificate {
		certificate, err := s.issueSSHCertificate(ctx, account, grant, sshPublicKey)
		if err != nil {
			return Delivered{}, err
		}
		return Delivered{Type: sshcert.CredentialType, Material: []byte(certificate), TargetHost: account.TargetHost, Site: account.Site, HostKey: account.HostKey, TargetUser: account.Username}, nil
	}
	if account.DatabaseIdentity == domain.DatabasePerSession {
		return s.deliverSessionAccount(ctx, account, grant)
	}
	// Again: the account may have become a creator since the scope was given.
	if err := s.refuseCreator(ctx, account); err != nil {
		return Delivered{}, err
	}
	version, err := s.secrets.CurrentVersion(ctx, grant.PrivilegedAccountID)
	if err != nil {
		return Delivered{}, err
	}
	plaintext, err := s.kms.Open(version.EncryptionKeyID, version.EncryptedMaterial)
	if err != nil {
		return Delivered{}, err
	}
	if account.Protocol == domain.ProtocolKubernetes {
		return Delivered{Type: KubernetesCredentialType, Material: plaintext, TargetHost: account.TargetHost, Site: account.Site, TargetUser: account.Username, Kubernetes: account.Kubernetes}, nil
	}
	return Delivered{Type: "password", Material: plaintext, TargetHost: account.TargetHost, Site: account.Site, HostKey: account.HostKey, TargetUser: account.Username, TLSCertificateSHA256: account.TLSCertificateSHA256, TargetDomain: account.TargetDomain, DatabaseName: account.DatabaseName, DatabaseMode: account.DatabaseMode, Kerberos: account.Kerberos}, nil
}

func randomID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}

func generateRandomSecret(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return []byte(hex.EncodeToString(b)), nil
}
