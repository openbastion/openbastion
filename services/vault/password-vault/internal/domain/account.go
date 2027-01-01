// Package domain holds the Password Vault's entities and repository ports.
// It has no dependency on transport, storage engine, or crypto library —
// those live in infrastructure/. See docs/development/repository-structure.md §3.
package domain

import (
	"time"

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/kubetarget"
	"github.com/openbastion/openbastion/pkg/sshtunnel"
)

type RotationPolicy string

const (
	RotationManual    RotationPolicy = "manual"
	RotationPostUse   RotationPolicy = "post_use"
	RotationScheduled RotationPolicy = "scheduled"
)

// How an SSH account opens (ADR-0226).
const (
	SSHPassword    = "password"
	SSHCertificate = "certificate"
)

// PrivilegedAccount mirrors the privileged_accounts table
// (docs/architecture/data-architecture.md §3). Username was not part of the
// original table — a gap discovered while wiring the Session Broker to a
// real SSH proxy (an SSH connection needs a username, docs/architecture/data-architecture.md had no field
// for it) and added here directly rather than worked around again. docs/architecture/data-architecture.md
// and proto/proxy/v1/proxy_control.proto's EstablishSessionRequest have
// since been updated to formally carry it too — see NOTES_SANDBOX.md for
// the full history.
type PrivilegedAccount struct {
	ID         string
	Name       string
	Username   string
	TargetHost string
	// Site whose agents reach TargetHost (ADR-0250), given at creation and never changed; empty:
	// OpenBastion reaches it itself.
	Site           string
	Protocol       string
	RotationPolicy RotationPolicy
	LastRotatedAt  *time.Time
	CreatedAt      time.Time
	DisabledAt     *time.Time

	// ReconciliationAccountID names the account of the same target that can change this
	// one's password (ADR-0037): root, or an account allowed to `sudo chpasswd`. Empty: the
	// account cannot be rotated.
	ReconciliationAccountID string

	// HostKey is the target's SSH host key, pinned (ADR-0039): one normalized
	// authorized_keys line. Empty for an account onboarded before pinning — no session nor
	// rotation reaches its target until one is set.
	HostKey string

	// SSHAuthentication: SSHPassword, a stored secret; or SSHCertificate, a certificate signed for
	// each session and no stored secret (ADR-0226).
	SSHAuthentication string

	// TLSCertificateSHA256 and TargetDomain pin the target TLS leaf and its expected name (ADR-0071).
	// Both are empty for SSH accounts and both are required before VNC/RDP scope issuance.
	TLSCertificateSHA256 string
	TargetDomain         string

	// ApprovalRequired: a session on this account waits for another person's approval, with a
	// ticket (ADR-0067).
	ApprovalRequired bool

	// ScreenProfile is what a session on an RDP account may use for its screen (ADR-0132); nil:
	// everything, DefaultScreenProfile.
	ScreenProfile *ScreenProfile

	// BrowserSFTPPolicy controls browser uploads/downloads for SSH accounts (ADR-0202);
	// zero value disables both directions.
	BrowserSFTPPolicy BrowserSFTPPolicy

	// SSHTunnelPolicy is the explicit local-forwarding destination allowlist (ADR-0204); empty denies all.
	SSHTunnelPolicy sshtunnel.Policy

	// CommandPolicy says which commands of an SSH or Kubernetes session are permitted, signalled or refused
	// (ADR-0228); without rules, every command is permitted.
	CommandPolicy cmdpolicy.Policy

	// ShadowPolicy controls read-only observation of an existing RDP/VNC screen stream (ADR-0205).
	// The zero value is deliberately disabled; new accounts receive DefaultShadowPolicy.
	ShadowPolicy ShadowPolicy

	// DatabaseName and DatabaseMode of an account that opens a database (ADR-0237): the one it opens,
	// and DatabaseReadOnly or DatabaseReadWrite. The name is empty for any other account.
	DatabaseName string
	DatabaseMode string
	// DatabaseIdentity is who its sessions are on the target (ADR-0240): DatabaseShared, the account
	// itself; or DatabasePerSession, an account made for each of them by this one, which is never given,
	// with the rights of DatabaseProfile. The profile is empty for a shared account.
	DatabaseIdentity string
	DatabaseProfile  string

	// Kubernetes is the cluster and the container of a Kubernetes account (ADR-0238); nil for any other.
	Kubernetes *kubetarget.Target

	// Kerberos, set on an RDP account, makes its sessions authenticate with Kerberos alone, never
	// NTLM (ADR-0100); nil: NTLMv2, as before.
	Kerberos *KerberosSettings

	// RotationIntervalDays is how often a scheduled account rotates (ADR-0040): 1 to 365 for
	// RotationScheduled, 0 for any other policy.
	RotationIntervalDays int
	// RotationAttemptedAt is when the Vault last took this account for a scheduled rotation,
	// whatever came of it: an account is not tried again before RotationRetryAfter.
	RotationAttemptedAt *time.Time
	// RotationFailures counts the scheduled rotations that failed in a row (ADR-0041); any
	// rotation that succeeds sets it back to 0.
	RotationFailures int
	// RotationOwedSince is when a session on this account ended and left a rotation owed
	// (ADR-0044); nil: nothing is owed. Any rotation that succeeds clears it.
	RotationOwedSince *time.Time
	// RotationUnconfirmedSince is when the rotation whose outcome on the target is unknown began
	// (ADR-0127): its new secret is kept, not injected, until the target settles it. Nil: none is.
	RotationUnconfirmedSince *time.Time

	// Owner is who answers for the account, as its administrator wrote it (ADR-0127): shown, never
	// used to decide anything.
	Owner string
}

// RotationDue says whether the account is to be rotated at now (ADR-0040, ADR-0044): it owes a
// rotation, or — when scheduled is true — its schedule is due. Never for a disabled account.
// The second value orders the accounts that are: the longest waiting first.
func (a *PrivilegedAccount) RotationDue(now time.Time, scheduled bool) (bool, time.Time) {
	if a.DisabledAt != nil {
		return false, time.Time{}
	}
	if a.RotationOwedSince != nil {
		return true, *a.RotationOwedSince
	}
	if due := a.RotationDueAt(); scheduled && due != nil && !due.After(now) {
		return true, *due
	}
	return false, time.Time{}
}

// RotationDueAt is when a scheduled account is next due: its last rotation, or its creation
// if it never rotated, plus its interval. Nil for an account that is not scheduled.
func (a *PrivilegedAccount) RotationDueAt() *time.Time {
	if a.RotationPolicy != RotationScheduled || a.RotationIntervalDays <= 0 {
		return nil
	}
	from := a.CreatedAt
	if a.LastRotatedAt != nil {
		from = *a.LastRotatedAt
	}
	due := from.Add(time.Duration(a.RotationIntervalDays) * 24 * time.Hour)
	return &due
}

// SecretVersion mirrors the vault_secrets table. EncryptedMaterial is an
// AES-256-GCM envelope; the plaintext exists only transiently, inside
// application's Rotate/FetchCredential use cases (docs/architecture/data-architecture.md §3, Guide
// Sécurité §6).
type SecretVersion struct {
	ID                  string
	PrivilegedAccountID string
	EncryptedMaterial   []byte
	EncryptionKeyID     string
	Version             int
	CreatedAt           time.Time
	SupersededAt        *time.Time

	// Pending is a new secret written beside the current one during a rotation, not yet
	// set and verified on the target (ADR-0037): never injected until it becomes current.
	Pending bool
	// HeldUntil is until when one rotation alone may touch a pending version (ADR-0127); nil or past:
	// nobody is working on it, and what the target took is unknown.
	HeldUntil *time.Time
}

// RotationLease is how long one rotation holds a pending version. A rotation gives up well before:
// a Vault that dies during one leaves the version to the next sweep.
const RotationLease = 2 * time.Minute

// ScopeGrant mirrors the authorization issued by AuthorizeScope
// (proto/vault/v1/vault.proto) — single-use, tied to one proxy identity.
type ScopeGrant struct {
	Token               string
	SessionID           string
	PrivilegedAccountID string
	ProxyServiceID      string
	ExpiresAt           time.Time
	Consumed            bool

	// For an account that makes one for each session (ADR-0240): whose the session is, when it ends,
	// and whether it has. Empty for any other.
	OperatorID    string
	SessionEndsAt time.Time
	SessionEnded  bool
}

// AccountSummary is what an operator may know of an account it can open a session on
// (ADR-0161): no target address, no username, no pin, no secret. A type of its own, so that a
// field added to PrivilegedAccount never reaches the catalogue by accident.
type AccountSummary struct {
	ID               string
	Name             string
	Protocol         string
	ApprovalRequired bool
}

// ShadowPolicy is the account-scoped policy for read-only session observation (ADR-0205).
// MaxDurationMinutes is deliberately not configurable: the hard cap is enforced by the Broker.
type ShadowPolicy struct {
	Enabled                bool `json:"enabled"`
	ConsentRequired        bool `json:"consentRequired"`
	DefaultDurationMinutes int  `json:"defaultDurationMinutes"`
	// TakeoverMaxMinutes is the longest administrative takeover of a session on the account
	// (ADR-0206). In a change, zero keeps the stored value: a client that does not know the field
	// must not raise it.
	TakeoverMaxMinutes int `json:"takeoverMaxMinutes"`
}

const (
	ShadowMaxDurationMinutes = 60
	// TakeoverCeilingMinutes: no policy goes above it (ADR-0206).
	TakeoverCeilingMinutes = 15
)

func DefaultShadowPolicy() ShadowPolicy {
	return ShadowPolicy{Enabled: false, ConsentRequired: true, DefaultDurationMinutes: 30, TakeoverMaxMinutes: TakeoverCeilingMinutes}
}

func (p ShadowPolicy) Validate() error {
	if p.TakeoverMaxMinutes == 0 {
		return ErrInvalidShadowPolicy
	}
	return p.ValidateChange()
}

// ValidateChange is Validate for a policy to store, whose TakeoverMaxMinutes may be zero.
func (p ShadowPolicy) ValidateChange() error {
	if p.DefaultDurationMinutes < 1 || p.DefaultDurationMinutes > ShadowMaxDurationMinutes ||
		p.TakeoverMaxMinutes < 0 || p.TakeoverMaxMinutes > TakeoverCeilingMinutes {
		return ErrInvalidShadowPolicy
	}
	return nil
}
