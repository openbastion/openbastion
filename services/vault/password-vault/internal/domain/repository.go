package domain

import (
	"context"
	"errors"
	"time"

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/sshtunnel"
)

// ErrNotFound is returned by any repository when the requested entity does
// not exist. Concrete infrastructure implementations map their own
// not-found conditions onto this sentinel so application/ never depends
// on a specific storage engine's error type.
var ErrNotFound = errors.New("not found")

// ErrInvalidShadowPolicy: durations must be between 1 and the immutable 60-minute cap.
var ErrInvalidShadowPolicy = errors.New("invalid Shadow observation policy")

// ErrKeysUnavailable: the keys that seal the secrets cannot be reached (Transit, ADR-0049) — a
// failure of a dependency, never a refusal: nothing was sealed nor opened, and the same call may
// succeed once they are back.
var ErrKeysUnavailable = errors.New("the keys that seal the secrets are unavailable")

// ErrAlreadyExists: an account with this id — or this name on this target — exists already
// (ADR-0043). Both stores return it; the database's own message never reaches a client.
var ErrAlreadyExists = errors.New("an account with this id, or with this name on this target, already exists")

type AccountRepository interface {
	Get(ctx context.Context, id string) (*PrivilegedAccount, error)
	Create(ctx context.Context, a *PrivilegedAccount) error

	// List returns accounts ordered deterministically by id, one page at
	// a time (page is 1-based; pageSize is validated/capped by the
	// caller — application.VaultService.ListAccounts), plus the total
	// count across all pages. Mirrors GET /vault/accounts (docs/api/rest/openapi.yaml).
	// Excludes disabled accounts — see Disable's doc comment for why
	// that symmetry matters.
	List(ctx context.Context, page, pageSize int) (accounts []*PrivilegedAccount, totalItems int, err error)

	// ActiveSummaries returns at most limit active accounts, ordered by id, with only what an
	// operator's catalogue shows (ADR-0161): never a target, a username or a pin.
	ActiveSummaries(ctx context.Context, limit int) ([]AccountSummary, error)

	// Disable soft-deletes an account by setting DisabledAt rather than
	// removing the row — mirrors DELETE /vault/accounts/{id} (docs/api/rest/openapi.yaml
	// §2). A hard delete would cascade (vault_secrets references
	// privileged_accounts ON DELETE CASCADE, migrations/001_init.sql),
	// destroying the exact secret-version history a PAM system exists
	// to preserve for audit. DisabledAt already existed on
	// PrivilegedAccount and in the DDL before this method did —
	// populated by nothing until now; see NOTES_SANDBOX.md. Disabling
	// an already-disabled (or unknown) account's existence is checked
	// by the caller, not here; Disable itself is idempotent.
	Disable(ctx context.Context, id string) error

	// MarkRotated sets LastRotatedAt to now — the same
	// previously-unpopulated-field shape as Disable/DisabledAt above,
	// found while wiring lastRotatedAt into the HTTP response
	// (interfaces/http.go's accountResponse): the column has existed in
	// the DDL since migrations/001_init.sql and PostgresStore.Get has
	// always scanned it, but nothing ever wrote to it — Rotate
	// (application.VaultService) created new secret versions without
	// ever touching the account row itself. Called by Rotate only after
	// the new version has been stored successfully, so a failed
	// rotation never falsely claims to have rotated. Idempotent, like
	// Disable; existence is checked by the caller. It also sets the
	// count of failed scheduled rotations back to 0 (ADR-0041), and
	// clears a rotation owed (ADR-0044).
	MarkRotated(ctx context.Context, id string) error

	// SetReconciliation names the reconciliation account of id (ADR-0037).
	SetReconciliation(ctx context.Context, id, reconciliationID string) error

	// SetHostKey pins the host key of id's target (ADR-0039).
	SetHostKey(ctx context.Context, id, hostKey string) error
	// ConvertToSSHCertificate makes id, an SSH account with a password, open with a certificate and
	// deletes every version of its secret (ADR-0226), in ONE step that no rotation can enter: a
	// secret added meanwhile is refused with ErrNoStoredSecret. Its rotation settings go with it.
	// It refuses a pending rotation (ErrRotationInProgress) and an account that reconciles another
	// (ErrReconcilesOthers). recorded is called once nothing refuses any more and before anything
	// changes; its error leaves everything as it was. False: the account opened so already.
	ConvertToSSHCertificate(ctx context.Context, id string, recorded func() error) (bool, error)
	// SetTLSPin atomically pins the target TLS leaf and expected DNS/IP name (ADR-0071).
	SetTLSPin(ctx context.Context, id, fingerprint, targetDomain string) error
	// SetApprovalRequired says whether a session on id waits for an approval (ADR-0067).
	SetApprovalRequired(ctx context.Context, id string, required bool) error
	// SetScreenProfile sets the screen profile of an RDP account (ADR-0132); nil removes it.
	SetScreenProfile(ctx context.Context, id string, profile *ScreenProfile) error
	// SetBrowserSFTPPolicy sets the two independently controlled browser SFTP directions (ADR-0202).
	SetBrowserSFTPPolicy(ctx context.Context, id string, policy BrowserSFTPPolicy) error
	// SetSSHTunnelPolicy sets the account-scoped SSH local-forwarding allowlist (ADR-0204).
	SetSSHTunnelPolicy(ctx context.Context, id string, policy sshtunnel.Policy) error
	// SetCommandPolicy sets the command policy of an SSH or Kubernetes account (ADR-0228).
	SetCommandPolicy(ctx context.Context, id string, policy cmdpolicy.Policy) error
	// SetDatabaseMode says whether the sessions of a database account may write (ADR-0237).
	SetDatabaseMode(ctx context.Context, id, mode string) error
	// SetDatabasePerSession makes id, a PostgreSQL account, the creator of an account for each session,
	// with the rights of profile (ADR-0240). Nothing makes it shared again.
	SetDatabasePerSession(ctx context.Context, id, profile string) error
	// IsDatabaseCreator says whether a creates the accounts of sessions, under its own record or another
	// one: the same user on the same server, known by its address or its certificate.
	// A disabled record counts: what its account may do on the target has not changed.
	IsDatabaseCreator(ctx context.Context, a *PrivilegedAccount) (bool, error)
	// What changes in the target of a Kubernetes account (ADR-0238). Each touches its own fields only: two
	// administrators at once never undo each other.
	SetKubernetesAuthority(ctx context.Context, id, authority, serverName string) error
	SetKubernetesNodeAccess(ctx context.Context, id string, allowed bool) error
	// GetShadowPolicy is the runtime-only read port used by Session Broker (ADR-0205).
	GetShadowPolicy(ctx context.Context, id string) (ShadowPolicy, error)
	// SetShadowPolicy persists the explicitly administered Shadow policy (ADR-0205).
	// A zero TakeoverMaxMinutes keeps the stored one; the policy returned is the one stored.
	SetShadowPolicy(ctx context.Context, id string, policy ShadowPolicy) (ShadowPolicy, error)
	// SetKerberos sets the Kerberos settings of an RDP account (ADR-0100); nil removes them.
	SetKerberos(ctx context.Context, id string, settings *KerberosSettings) error

	// SetOwner writes who answers for id (ADR-0127); empty: nobody is named.
	SetOwner(ctx context.Context, id, owner string) error

	// ListDueForRotation is at most limit enabled accounts to be rotated at now and not taken
	// since now-retryAfter, the longest waiting first: those that owe a rotation (ADR-0044), those
	// whose last one has an unknown outcome (ADR-0127, whatever their policy) and, when scheduled
	// is true, those whose schedule is due (ADR-0040).
	ListDueForRotation(ctx context.Context, now time.Time, retryAfter time.Duration, limit int, scheduled bool) ([]*PrivilegedAccount, error)
	// MarkRotationOwed records that id owes a rotation since at (ADR-0044); an earlier date
	// already recorded is kept. A NEW debt lifts the delay after an attempt (that delay is for
	// failures); a debt already owed keeps it. MarkRotated clears it. ErrNotFound for an account that
	// opens with a certificate: it owes nothing (ADR-0226).
	MarkRotationOwed(ctx context.Context, id string, at time.Time) error
	// ClaimRotation takes id for a scheduled rotation at now — compare-and-swap: false when it
	// is no longer due, or another taker had it since now-retryAfter.
	ClaimRotation(ctx context.Context, id string, now time.Time, retryAfter time.Duration) (bool, error)
	// RecordRotationFailure counts one more scheduled rotation of id that failed, and returns
	// how many have failed in a row (ADR-0041). MarkRotated sets the count back to 0.
	RecordRotationFailure(ctx context.Context, id string) (int, error)
}

// ErrRotationInProgress: the account already has a pending rotation (ADR-0037).
var ErrRotationInProgress = errors.New("a rotation of this account is already in progress")

// What a target may say of a change of password, besides nil (ADR-0127). An error that wraps neither
// is an answer that was lost: the target may have taken the new secret, or be taking it still.
var (
	// ErrTargetUnreached: nothing was sent, so nothing changed.
	ErrTargetUnreached = errors.New("nothing was sent to the target")
	// ErrTargetCommandFailed: the target's command ended, with a failure.
	ErrTargetCommandFailed = errors.New("the target's command failed")
)

var (
	// ErrNoStoredSecret: the account opens with a certificate; there is nothing to rotate, nor to
	// type, and no secret may be stored for it (ADR-0226).
	ErrNoStoredSecret = errors.New("the account opens with a certificate: it has no stored secret")
	// ErrReconcilesOthers: other accounts are rotated with this one's secret (ADR-0037).
	ErrReconcilesOthers = errors.New("the account is the reconciliation account of another one, whose rotation needs its secret")
)

type SecretRepository interface {
	// CurrentVersion is the secret injected: never a pending one.
	CurrentVersion(ctx context.Context, accountID string) (*SecretVersion, error)
	// AddVersion stores a secret; ErrNoStoredSecret for an account that opens with a certificate.
	AddVersion(ctx context.Context, s *SecretVersion) error
	SupersedeCurrent(ctx context.Context, accountID string) error

	// AddPending writes a rotation's new secret beside the current one (ADR-0037), held by the caller
	// for RotationLease; a second pending version for the same account is ErrRotationInProgress.
	AddPending(ctx context.Context, s *SecretVersion) error
	// PendingVersion is the account's pending version, or nil.
	PendingVersion(ctx context.Context, accountID string) (*SecretVersion, error)
	// TakePending is PendingVersion for whoever is about to settle it: the caller holds it for
	// RotationLease. ErrRotationInProgress while another does (ADR-0127).
	TakePending(ctx context.Context, accountID string) (*SecretVersion, error)
	// ReleasePending gives a held pending version back, its outcome unknown.
	ReleasePending(ctx context.Context, accountID string, version int) error
	// PromotePending makes the pending version current and supersedes the old one, in ONE
	// step: there is no moment without a current secret.
	PromotePending(ctx context.Context, accountID string, version int) error
	// DiscardPending forgets a pending version the target never took.
	DiscardPending(ctx context.Context, accountID string, version int) error

	// SealedUnder lists, by id, up to limit versions — current, pending or superseded — whose id
	// comes after afterID and that are sealed under one of keyIDs (ADR-0055): what an earlier key
	// still protects, a page at a time.
	SealedUnder(ctx context.Context, keyIDs []string, afterID string, limit int) ([]*SecretVersion, error)
	// ResealIf replaces a version's material and key, only if it is still sealed under oldKeyID:
	// a compare-and-swap, so that nothing written meanwhile is overwritten. It says whether it did.
	ResealIf(ctx context.Context, versionID, oldKeyID string, material []byte, newKeyID string) (bool, error)
}

type ScopeRepository interface {
	Save(ctx context.Context, g *ScopeGrant) error
	// ConsumeIfValid atomically checks and marks a scope token consumed —
	// it must reject an unknown, expired, already-consumed, or wrong-proxy
	// token in a single operation, so there is no window for a race
	// between "check" and "consume" (ADR-0003).
	ConsumeIfValid(ctx context.Context, token, callingProxyID string) (*ScopeGrant, error)
}
