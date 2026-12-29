package application

// Rotation reaches the target (ADR-0037): through the account's reconciliation account, as a
// pending version first, made current only once set and verified on the target.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

// TargetChanger is the port to the targets themselves.
type TargetChanger interface {
	// SetPassword logs in to host as admin with adminSecret and sets user's password to
	// newSecret. An error says what is known of the change: domain.ErrTargetUnreached,
	// domain.ErrTargetCommandFailed, or neither — then nothing is (ADR-0127).
	// The target must present hostKey (ADR-0039).
	SetPassword(ctx context.Context, host, hostKey, admin string, adminSecret []byte, user string, newSecret []byte) error
	// Verify logs in to host as user with secret, and says whether the target took it.
	Verify(ctx context.Context, host, hostKey, user string, secret []byte) error
}

// AuditEmitter writes to the audit trail.
type AuditEmitter interface {
	EmitEvent(ctx context.Context, actorID, action, resourceType, resourceID string, success bool) error
	EmitEventWithDetails(ctx context.Context, actorID, action, resourceType, resourceID string, details map[string]string, success bool) error
}

// AddressRefusal is a TargetChanger's error when it did not connect because of the target's address
// (ADR-0222): nothing was sent, and nothing was learned of either secret.
type AddressRefusal interface {
	error
	RefusalDetails() map[string]string
}

var (
	// ErrNoReconciliation: the account names no usable reconciliation account — it cannot be
	// rotated (a rotation that changes the Vault only is not a rotation).
	ErrNoReconciliation = errors.New("the account has no usable reconciliation account: it cannot be rotated")
	// ErrRotationRefused: the target did not take the new secret; nothing changed.
	ErrRotationRefused = errors.New("the target refused the new secret: nothing changed")
	// ErrRotationUnverified: the new secret was set and could not be verified, or neither
	// secret opens the target any more; it is kept pending for a human or the next rotation.
	ErrRotationUnverified = errors.New("the rotation could not be verified on the target")
	// ErrRotationOff: no way to reach the targets is configured.
	ErrRotationOff = errors.New("rotation is not configured (no way to reach the targets)")
)

// rotationTimeout bounds a rotation, well under the time it holds its pending version: past it, the
// version is another's to settle.
const rotationTimeout = domain.RotationLease - 30*time.Second

// WithRotation lets the Vault reach the targets and write its rotations to the audit trail.
func (s *VaultService) WithRotation(targets TargetChanger, audit AuditEmitter) *VaultService {
	s.targets, s.audit = targets, audit
	return s
}

// OnboardAccountWithReconciliation onboards an account that names its reconciliation account.
func (s *VaultService) OnboardAccountWithReconciliation(ctx context.Context, actorRoles []string, id, name, username, targetHost, protocol string, policy domain.RotationPolicy, initialSecret []byte, reconciliationID string) error {
	if reconciliationID != "" {
		if err := s.checkReconciliation(ctx, id, targetHost, reconciliationID); err != nil {
			return err
		}
	}
	if err := s.OnboardAccount(ctx, actorRoles, id, name, username, targetHost, protocol, policy, initialSecret); err != nil {
		return err
	}
	if reconciliationID == "" {
		return nil
	}
	return s.accounts.SetReconciliation(ctx, id, reconciliationID)
}

// SetReconciliationAccount names (or changes) the reconciliation account of accountID.
func (s *VaultService) SetReconciliationAccount(ctx context.Context, actorRoles []string, accountID, reconciliationID string) error {
	if err := s.requireAdminAccess(ctx, actorRoles, accountID, "vault:account:onboard"); err != nil {
		return err
	}
	a, err := s.accounts.Get(ctx, accountID)
	if err != nil {
		return err
	}
	if a.SSHAuthentication == domain.SSHCertificate {
		return ErrNoStoredSecret
	}
	if err := s.checkReconciliation(ctx, accountID, a.TargetHost, reconciliationID); err != nil {
		return err
	}
	return s.accounts.SetReconciliation(ctx, accountID, reconciliationID)
}

// checkReconciliation: another account, enabled, of the same target.
func (s *VaultService) checkReconciliation(ctx context.Context, accountID, targetHost, reconciliationID string) error {
	if reconciliationID == accountID {
		return fmt.Errorf("%w: an account cannot be its own reconciliation account", ErrNoReconciliation)
	}
	r, err := s.accounts.Get(ctx, reconciliationID)
	if err != nil || r.DisabledAt != nil {
		return fmt.Errorf("%w: %s is not an account of the Vault", ErrNoReconciliation, reconciliationID)
	}
	if r.SSHAuthentication == domain.SSHCertificate {
		return fmt.Errorf("%w: %s opens with a certificate, it has no stored secret", ErrNoReconciliation, reconciliationID)
	}
	if r.TargetHost != targetHost {
		return fmt.Errorf("%w: %s is an account of another target", ErrNoReconciliation, reconciliationID)
	}
	return nil
}

// Rotate rotates accountID for whoever holds actorRoles (ADR-0037); see RotateAs.
func (s *VaultService) Rotate(ctx context.Context, actorRoles []string, accountID string, newSecret []byte) error {
	return s.RotateAs(ctx, "", actorRoles, accountID, newSecret)
}

// RotateAs rotates accountID on its target, for actorID holding actorRoles. newSecret is
// generated when empty.
func (s *VaultService) RotateAs(ctx context.Context, actorID string, actorRoles []string, accountID string, newSecret []byte) error {
	if err := s.requireAdminAccess(ctx, actorRoles, accountID, "vault:account:rotate"); err != nil {
		return err
	}
	return s.rotate(ctx, actorID, accountID, newSecret)
}

// AfterUse is what a rotation after use came to (ADR-0044).
type AfterUse struct {
	// Owed: the account owes a rotation for this use — recorded, so the Vault pays it, now or at
	// a sweep. False for an account that is not post_use, or already rotated since endedAt.
	Owed bool
	// Rotated: it was paid at once.
	Rotated bool
}

// RotateAfterUse is told that a session on accountID ended at endedAt. A post_use account owes a
// rotation for it — unless it has rotated since, which makes a repeated notice (two Brokers, a
// resend) harmless (ADR-0044). The debt is recorded BEFORE it is paid: once this returns
// without error, the Vault — not the Broker — sees it through. A failed rotation is not an
// error here: it is retried by RotateDue, counted and alerted on (ADR-0041). A system action:
// no actor.
func (s *VaultService) RotateAfterUse(ctx context.Context, accountID string, endedAt time.Time) (AfterUse, error) {
	a, err := s.accounts.Get(ctx, accountID)
	if err != nil {
		return AfterUse{}, err
	}
	if a.DisabledAt != nil || a.RotationPolicy != domain.RotationPostUse {
		return AfterUse{}, nil
	}
	if a.LastRotatedAt != nil && !a.LastRotatedAt.Before(endedAt) {
		return AfterUse{}, nil // already rotated since that use
	}
	now := s.now()
	if err := s.accounts.MarkRotationOwed(ctx, accountID, now); err != nil {
		return AfterUse{}, fmt.Errorf("recording the rotation owed: %w", err)
	}
	taken, err := s.accounts.ClaimRotation(ctx, accountID, now, RotationRetryAfter)
	if err != nil || !taken {
		return AfterUse{Owed: true}, nil // recorded; a sweep — or whoever holds it — pays it
	}
	if err := s.rotate(ctx, "", accountID, nil); err != nil {
		log.Printf("password-vault: rotation after use of account %s failed, tried again in %s: %v", accountID, RotationRetryAfter, err)
		s.countFailure(ctx, accountID)
		return AfterUse{Owed: true}, nil
	}
	return AfterUse{Owed: true, Rotated: true}, nil
}

func (s *VaultService) rotate(ctx context.Context, actorID, accountID string, newSecret []byte) error {
	if s.targets == nil || s.audit == nil {
		return ErrRotationOff
	}
	account, err := s.accounts.Get(ctx, accountID)
	if err != nil {
		return err
	}
	if account.DisabledAt != nil {
		return domain.ErrNotFound
	}
	if account.Protocol != "ssh" {
		return ErrUnsupportedProtocol
	}
	if account.SSHAuthentication == domain.SSHCertificate {
		return ErrNoStoredSecret
	}
	if account.ReconciliationAccountID == "" {
		return ErrNoReconciliation
	}
	if account.HostKey == "" {
		return ErrNoHostKey
	}
	if err := s.checkReconciliation(ctx, accountID, account.TargetHost, account.ReconciliationAccountID); err != nil {
		return err
	}
	if len(newSecret) == 0 {
		if newSecret, err = generateRandomSecret(32); err != nil {
			return err
		}
	}
	if strings.ContainsAny(string(newSecret), ":\r\n") || strings.ContainsAny(account.Username, ":\r\n") {
		return fmt.Errorf("a secret or a user name for a target may not hold ':' or a line break")
	}

	// Once begun, a rotation does not stop because whoever asked for it left.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rotationTimeout)
	defer cancel()

	// A pending version left by an earlier rotation is settled first, by the target itself.
	if _, err := s.settlePending(ctx, actorID, account); err != nil {
		return err
	}
	current, err := s.secrets.CurrentVersion(ctx, accountID)
	if err != nil {
		return err
	}
	currentSecret, err := s.kms.Open(current.EncryptionKeyID, current.EncryptedMaterial)
	if err != nil {
		return err
	}
	admin, err := s.accounts.Get(ctx, account.ReconciliationAccountID)
	if err != nil {
		return err
	}
	adminSecret, err := s.currentSecret(ctx, admin.ID)
	if err != nil {
		return err
	}

	// Fail-closed: nothing touches the target unless the trail says it was asked.
	if err := s.audit.EmitEvent(ctx, actorID, "vault.rotate_requested", "account", accountID, true); err != nil {
		return fmt.Errorf("%w (nothing was rotated): %w", ErrAuditUnavailable, err)
	}
	sealed, err := s.kms.Seal(newSecret)
	if err != nil {
		return err
	}
	pending := &domain.SecretVersion{ID: randomID("secret"), PrivilegedAccountID: accountID, EncryptedMaterial: sealed,
		EncryptionKeyID: s.kms.KeyID(), Version: current.Version + 1}
	if err := s.secrets.AddPending(ctx, pending); err != nil {
		return err
	}
	setErr := s.targets.SetPassword(ctx, account.TargetHost, account.HostKey, admin.Username, adminSecret, account.Username, newSecret)
	refused := s.auditAddressRefusal(ctx, actorID, accountID, setErr)
	if refused || errors.Is(setErr, domain.ErrTargetUnreached) {
		_ = s.secrets.DiscardPending(ctx, accountID, pending.Version)
		s.auditOutcome(ctx, actorID, accountID, false)
		return fmt.Errorf("%w: %v", ErrRotationRefused, setErr)
	}
	// The command ran, or may have: only the target knows what it took (ADR-0127).
	if err := s.targets.Verify(ctx, account.TargetHost, account.HostKey, account.Username, newSecret); err != nil {
		s.auditAddressRefusal(ctx, actorID, accountID, err)
		if errors.Is(setErr, domain.ErrTargetCommandFailed) &&
			s.targets.Verify(ctx, account.TargetHost, account.HostKey, account.Username, currentSecret) == nil {
			_ = s.secrets.DiscardPending(ctx, accountID, pending.Version)
			s.auditOutcome(ctx, actorID, accountID, false)
			return fmt.Errorf("%w: %v", ErrRotationRefused, setErr)
		}
		// Unknown: the new secret is kept, and the sweep asks the target again. When the answer was
		// lost, the command may still be running: the version stays held until its lease ends, so
		// that nobody concludes from the old secret still opening the target.
		if setErr == nil || errors.Is(setErr, domain.ErrTargetCommandFailed) {
			_ = s.secrets.ReleasePending(ctx, accountID, pending.Version)
		}
		s.auditUnknown(ctx, actorID, accountID)
		if setErr != nil {
			err = setErr
		}
		return fmt.Errorf("%w: %v", ErrRotationUnverified, err)
	}
	if err := s.secrets.PromotePending(ctx, accountID, pending.Version); err != nil {
		return err
	}
	_ = s.accounts.MarkRotated(ctx, accountID)
	s.auditOutcome(ctx, actorID, accountID, true)
	return nil
}

// settlePending decides a pending version by asking the target: the new secret opens it — it
// becomes current; the old one still does — the pending one is forgotten; neither — nobody
// decides for a human. It says whether the pending secret became current. A version another rotation
// holds is ErrRotationInProgress: asking the target in the middle of it would settle nothing.
func (s *VaultService) settlePending(ctx context.Context, actorID string, account *domain.PrivilegedAccount) (applied bool, err error) {
	pending, err := s.secrets.TakePending(ctx, account.ID)
	if err != nil || pending == nil {
		return false, err
	}
	settled := false
	defer func() {
		if !settled {
			_ = s.secrets.ReleasePending(ctx, account.ID, pending.Version)
		}
	}()
	newSecret, err := s.kms.Open(pending.EncryptionKeyID, pending.EncryptedMaterial)
	if err != nil {
		return false, err
	}
	err = s.targets.Verify(ctx, account.TargetHost, account.HostKey, account.Username, newSecret)
	if s.auditAddressRefusal(ctx, actorID, account.ID, err) {
		// The target was not asked: neither secret is known to be wrong, and the pending one stays.
		return false, fmt.Errorf("%w: %v", ErrRotationUnverified, err)
	}
	if err == nil {
		if err := s.secrets.PromotePending(ctx, account.ID, pending.Version); err != nil {
			return false, err
		}
		settled = true
		_ = s.accounts.MarkRotated(ctx, account.ID)
		s.auditOutcome(ctx, actorID, account.ID, true)
		return true, nil
	}
	old, err := s.currentSecret(ctx, account.ID)
	if err != nil {
		return false, err
	}
	if s.targets.Verify(ctx, account.TargetHost, account.HostKey, account.Username, old) == nil {
		if err := s.secrets.DiscardPending(ctx, account.ID, pending.Version); err != nil {
			return false, err
		}
		settled = true
		_ = s.audit.EmitEventWithDetails(ctx, actorID, "vault.rotate", "account", account.ID, map[string]string{"outcome": "not_applied"}, false)
		return false, nil
	}
	return false, fmt.Errorf("%w: neither the current nor the pending secret opens the target — a human must look", ErrRotationUnverified)
}

func (s *VaultService) currentSecret(ctx context.Context, accountID string) ([]byte, error) {
	v, err := s.secrets.CurrentVersion(ctx, accountID)
	if err != nil {
		return nil, err
	}
	return s.kms.Open(v.EncryptionKeyID, v.EncryptedMaterial)
}

// auditAddressRefusal writes vault.target_refused when err is one, and says whether it was. Best
// effort: the refusal stands whatever the trail answers.
func (s *VaultService) auditAddressRefusal(ctx context.Context, actorID, accountID string, err error) bool {
	var refused AddressRefusal
	if !errors.As(err, &refused) {
		return false
	}
	_ = s.audit.EmitEventWithDetails(ctx, actorID, "vault.target_refused", "account", accountID, refused.RefusalDetails(), false)
	return true
}

// auditOutcome writes how a rotation ended. Best effort: the outcome has happened on the
// target whatever the trail answers now; the request before it was fail-closed.
func (s *VaultService) auditOutcome(ctx context.Context, actorID, accountID string, success bool) {
	_ = s.audit.EmitEvent(ctx, actorID, "vault.rotate", "account", accountID, success)
}

// auditUnknown writes that a rotation ended without anyone knowing what the target took (ADR-0127).
func (s *VaultService) auditUnknown(ctx context.Context, actorID, accountID string) {
	_ = s.audit.EmitEventWithDetails(ctx, actorID, "vault.rotate", "account", accountID, map[string]string{"outcome": "unknown"}, false)
}

// reconcile settles the unknown outcome of accountID's last rotation, and changes nothing on the
// target (ADR-0127): what an account owes when only that is due.
func (s *VaultService) reconcile(ctx context.Context, account *domain.PrivilegedAccount) (applied bool, err error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rotationTimeout)
	defer cancel()
	return s.settlePending(ctx, "", account)
}
