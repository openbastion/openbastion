// Package infrastructure — this file implements domain.AccountRepository,
// domain.SecretRepository, and domain.ScopeRepository against a real
// PostgreSQL database (github.com/lib/pq — hosted directly on GitHub, no
// vanity-import resolution needed, unlike golang.org/x/*; see
// /NOTES_SANDBOX.md).
package infrastructure

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/lib/pq"

	"github.com/openbastion/openbastion/pkg/accesschange"
	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/dbpool"
	"github.com/openbastion/openbastion/pkg/kubetarget"
	"github.com/openbastion/openbastion/pkg/migrate"
	"github.com/openbastion/openbastion/pkg/sshtunnel"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
	"github.com/openbastion/openbastion/services/vault/password-vault/migrations"
)

func OpenPostgres(ctx context.Context, dsn string) (*sql.DB, error) {
	return OpenPostgresWithPoolConfig(ctx, dsn, dbpool.Defaults())
}

// OpenPostgresWithPoolConfig applies the limits read by the service entry point (ADR-0135).
func OpenPostgresWithPoolConfig(ctx context.Context, dsn string, config dbpool.Config) (*sql.DB, error) {
	db, err := openPool(dsn, config)
	if err != nil {
		return nil, err
	}
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, err
	}
	res, err := migrate.Apply(ctx, db, "password-vault", migrations.Files)
	if err != nil {
		db.Close()
		return nil, err
	}
	res.Log("password-vault", log.Printf)
	return db, nil
}

type PostgresStore struct {
	db *sql.DB
}

func NewPostgresStore(db *sql.DB) *PostgresStore {
	return &PostgresStore{db: db}
}

func (s *PostgresStore) Create(ctx context.Context, a *domain.PrivilegedAccount) error {
	return createAccount(ctx, s.db, a)
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func createAccount(ctx context.Context, db execer, a *domain.PrivilegedAccount) error {
	sshAuthentication := a.SSHAuthentication
	if sshAuthentication == "" {
		sshAuthentication = domain.SSHPassword
	}
	databaseMode := a.DatabaseMode
	if databaseMode == "" {
		databaseMode = domain.DatabaseReadOnly
	}
	var kubernetes any
	if a.Kubernetes != nil {
		raw, err := json.Marshal(a.Kubernetes)
		if err != nil {
			return err
		}
		kubernetes = string(raw)
	}
	_, err := db.ExecContext(ctx, `
		INSERT INTO privileged_accounts (id, name, username, target_host, protocol, rotation_policy, created_at, reconciliation_account_id, host_key, rotation_interval_days, approval_required, tls_certificate_sha256, target_domain, ssh_authentication, database_name, database_mode, kubernetes, owner, site)
		VALUES ($1, $2, $3, $4, $5, $6, now(), $7, $8, $9, $10, $11, $12, $13, $14, $15, $16::jsonb, $17, $18)`,
		a.ID, a.Name, a.Username, a.TargetHost, a.Protocol, string(a.RotationPolicy), a.ReconciliationAccountID, a.HostKey, a.RotationIntervalDays, a.ApprovalRequired, a.TLSCertificateSHA256, a.TargetDomain, sshAuthentication, a.DatabaseName, databaseMode, kubernetes, a.Owner, a.Site)
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && pqErr.Code == "23505" { // unique_violation
		return domain.ErrAlreadyExists
	}
	return err
}

func (s *PostgresStore) Get(ctx context.Context, id string) (*domain.PrivilegedAccount, error) {
	var a domain.PrivilegedAccount
	var rotationPolicy string
	var lastRotatedAt, disabledAt, attemptedAt, owedSince, unconfirmed sql.NullTime
	var profile, kerberos, tunnelPolicy, commandPolicy, kubernetes []byte
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, username, target_host, protocol, rotation_policy, last_rotated_at, created_at, disabled_at, reconciliation_account_id, host_key,
		       rotation_interval_days, rotation_attempted_at, rotation_failures, rotation_owed_since, approval_required, tls_certificate_sha256, target_domain, screen_profile, kerberos, browser_sftp_upload_enabled, browser_sftp_download_enabled, ssh_tunnel_policy, command_policy, shadow_enabled, shadow_consent_required, shadow_default_duration_minutes, takeover_max_minutes, ssh_authentication, database_name, database_mode, database_identity, database_profile, kubernetes, owner, site, `+unconfirmedSince+`
		FROM privileged_accounts WHERE id = $1`, id)
	if err := row.Scan(&a.ID, &a.Name, &a.Username, &a.TargetHost, &a.Protocol, &rotationPolicy, &lastRotatedAt, &a.CreatedAt, &disabledAt, &a.ReconciliationAccountID, &a.HostKey,
		&a.RotationIntervalDays, &attemptedAt, &a.RotationFailures, &owedSince, &a.ApprovalRequired, &a.TLSCertificateSHA256, &a.TargetDomain, &profile, &kerberos, &a.BrowserSFTPPolicy.UploadEnabled, &a.BrowserSFTPPolicy.DownloadEnabled, &tunnelPolicy, &commandPolicy, &a.ShadowPolicy.Enabled, &a.ShadowPolicy.ConsentRequired, &a.ShadowPolicy.DefaultDurationMinutes, &a.ShadowPolicy.TakeoverMaxMinutes, &a.SSHAuthentication, &a.DatabaseName, &a.DatabaseMode, &a.DatabaseIdentity, &a.DatabaseProfile, &kubernetes, &a.Owner, &a.Site, &unconfirmed); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	screenProfile, err := decodeScreenProfile(profile)
	if err != nil {
		return nil, err
	}
	a.ScreenProfile = screenProfile
	if a.Kerberos, err = decodeKerberos(kerberos); err != nil {
		return nil, err
	}
	if a.SSHTunnelPolicy, err = decodeSSHTunnelPolicy(tunnelPolicy); err != nil {
		return nil, err
	}
	if a.CommandPolicy, err = decodeCommandPolicy(commandPolicy); err != nil {
		return nil, err
	}
	if a.Kubernetes, err = decodeKubernetes(kubernetes); err != nil {
		return nil, err
	}
	a.RotationPolicy = domain.RotationPolicy(rotationPolicy)
	if lastRotatedAt.Valid {
		a.LastRotatedAt = &lastRotatedAt.Time
	}
	if disabledAt.Valid {
		a.DisabledAt = &disabledAt.Time
	}
	if attemptedAt.Valid {
		a.RotationAttemptedAt = &attemptedAt.Time
	}
	if owedSince.Valid {
		a.RotationOwedSince = &owedSince.Time
	}
	if unconfirmed.Valid {
		a.RotationUnconfirmedSince = &unconfirmed.Time
	}
	return &a, nil
}

// List mirrors InMemoryStore.List: excludes disabled accounts, orders by
// id (docs/api/rest/openapi.yaml names no sort order), paginates with LIMIT/OFFSET. page
// and pageSize are already validated/capped by the caller
// (application.VaultService.ListAccounts).
func (s *PostgresStore) List(ctx context.Context, page, pageSize int) ([]*domain.PrivilegedAccount, int, error) {
	var totalItems int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM privileged_accounts WHERE disabled_at IS NULL`,
	).Scan(&totalItems); err != nil {
		return nil, 0, err
	}

	offset := (page - 1) * pageSize
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, username, target_host, protocol, rotation_policy, last_rotated_at, created_at, disabled_at, host_key, rotation_interval_days, rotation_failures, approval_required, tls_certificate_sha256, target_domain, screen_profile, kerberos, browser_sftp_upload_enabled, browser_sftp_download_enabled, ssh_tunnel_policy, command_policy, shadow_enabled, shadow_consent_required, shadow_default_duration_minutes, takeover_max_minutes, ssh_authentication, database_name, database_mode, database_identity, database_profile, kubernetes, owner, site, `+unconfirmedSince+`
		FROM privileged_accounts WHERE disabled_at IS NULL
		ORDER BY id
		LIMIT $1 OFFSET $2`, pageSize, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	accounts := []*domain.PrivilegedAccount{}
	for rows.Next() {
		var a domain.PrivilegedAccount
		var rotationPolicy string
		var lastRotatedAt, disabledAt, unconfirmed sql.NullTime
		var profile, kerberos, tunnelPolicy, commandPolicy, kubernetes []byte
		if err := rows.Scan(&a.ID, &a.Name, &a.Username, &a.TargetHost, &a.Protocol, &rotationPolicy, &lastRotatedAt, &a.CreatedAt, &disabledAt, &a.HostKey, &a.RotationIntervalDays, &a.RotationFailures, &a.ApprovalRequired, &a.TLSCertificateSHA256, &a.TargetDomain, &profile, &kerberos, &a.BrowserSFTPPolicy.UploadEnabled, &a.BrowserSFTPPolicy.DownloadEnabled, &tunnelPolicy, &commandPolicy, &a.ShadowPolicy.Enabled, &a.ShadowPolicy.ConsentRequired, &a.ShadowPolicy.DefaultDurationMinutes, &a.ShadowPolicy.TakeoverMaxMinutes, &a.SSHAuthentication, &a.DatabaseName, &a.DatabaseMode, &a.DatabaseIdentity, &a.DatabaseProfile, &kubernetes, &a.Owner, &a.Site, &unconfirmed); err != nil {
			return nil, 0, err
		}
		var err error
		if a.ScreenProfile, err = decodeScreenProfile(profile); err != nil {
			return nil, 0, err
		}
		if a.Kerberos, err = decodeKerberos(kerberos); err != nil {
			return nil, 0, err
		}
		if a.SSHTunnelPolicy, err = decodeSSHTunnelPolicy(tunnelPolicy); err != nil {
			return nil, 0, err
		}
		if a.CommandPolicy, err = decodeCommandPolicy(commandPolicy); err != nil {
			return nil, 0, err
		}
		if a.Kubernetes, err = decodeKubernetes(kubernetes); err != nil {
			return nil, 0, err
		}
		a.RotationPolicy = domain.RotationPolicy(rotationPolicy)
		if lastRotatedAt.Valid {
			a.LastRotatedAt = &lastRotatedAt.Time
		}
		if disabledAt.Valid {
			a.DisabledAt = &disabledAt.Time
		}
		if unconfirmed.Valid {
			a.RotationUnconfirmedSince = &unconfirmed.Time
		}
		accounts = append(accounts, &a)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return accounts, totalItems, nil
}

// Changes is the outbox of the accounts disabled (ADR-0223 §4).
var Changes = accesschange.NewOutbox("password_vault_access_changes", accesschange.Account)

// Disable soft-deletes by setting disabled_at — see
// domain.AccountRepository.Disable's doc comment for why. Idempotent:
// re-disabling an already-disabled account just re-stamps the timestamp.
// Existence is checked by the caller (application.VaultService), not here. The event for the Session
// Broker is in the same transaction.
func (s *PostgresStore) Disable(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `
		UPDATE privileged_accounts SET disabled_at = now() WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		if err := Changes.Add(ctx, tx, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ActiveSummaries is domain.AccountRepository.ActiveSummaries: four columns, never the target.
func (s *PostgresStore) ActiveSummaries(ctx context.Context, limit int) ([]domain.AccountSummary, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, protocol, approval_required
		FROM privileged_accounts WHERE disabled_at IS NULL
		ORDER BY id
		LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.AccountSummary{}
	for rows.Next() {
		var a domain.AccountSummary
		if err := rows.Scan(&a.ID, &a.Name, &a.Protocol, &a.ApprovalRequired); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// SetApprovalRequired is domain.AccountRepository.SetApprovalRequired.
func (s *PostgresStore) SetApprovalRequired(ctx context.Context, id string, required bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE privileged_accounts SET approval_required = $2 WHERE id = $1`, id, required)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// SetScreenProfile is domain.AccountRepository.SetScreenProfile: the profile as JSON, NULL for none.
func (s *PostgresStore) SetScreenProfile(ctx context.Context, id string, profile *domain.ScreenProfile) error {
	var value any
	if profile != nil {
		raw, err := json.Marshal(profile)
		if err != nil {
			return err
		}
		value = string(raw)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE privileged_accounts SET screen_profile = $2::jsonb WHERE id = $1`, id, value)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// SetBrowserSFTPPolicy is domain.AccountRepository.SetBrowserSFTPPolicy.
func (s *PostgresStore) SetBrowserSFTPPolicy(ctx context.Context, id string, policy domain.BrowserSFTPPolicy) error {
	res, err := s.db.ExecContext(ctx, `UPDATE privileged_accounts SET browser_sftp_upload_enabled = $2, browser_sftp_download_enabled = $3 WHERE id = $1`, id, policy.UploadEnabled, policy.DownloadEnabled)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// decodeScreenProfile reads the screen_profile column: NULL is no profile; a stored profile that
// does not validate is an error, never taken as "everything allowed".
func decodeScreenProfile(raw []byte) (*domain.ScreenProfile, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var p domain.ScreenProfile
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("reading a stored screen profile: %w", err)
	}
	if err := p.Validate(); err != nil {
		return nil, fmt.Errorf("reading a stored screen profile: %w", err)
	}
	return &p, nil
}

// GetShadowPolicy is the runtime-only read used by Session Broker (ADR-0205).
func (s *PostgresStore) GetShadowPolicy(ctx context.Context, id string) (domain.ShadowPolicy, error) {
	var policy domain.ShadowPolicy
	var protocol string
	var disabledAt sql.NullTime
	err := s.db.QueryRowContext(ctx, `SELECT shadow_enabled, shadow_consent_required, shadow_default_duration_minutes, takeover_max_minutes, protocol, disabled_at FROM privileged_accounts WHERE id = $1`, id).Scan(
		&policy.Enabled, &policy.ConsentRequired, &policy.DefaultDurationMinutes, &policy.TakeoverMaxMinutes, &protocol, &disabledAt)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && disabledAt.Valid) {
		return domain.ShadowPolicy{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.ShadowPolicy{}, err
	}
	if protocol != "rdp" && protocol != "vnc" {
		return domain.ShadowPolicy{}, domain.ErrNotFound
	}
	if err := policy.Validate(); err != nil {
		return domain.ShadowPolicy{}, fmt.Errorf("reading stored Shadow policy: %w", err)
	}
	return policy, nil
}

// SetShadowPolicy persists the policy after the application has authorized and audited it.
func (s *PostgresStore) SetShadowPolicy(ctx context.Context, id string, policy domain.ShadowPolicy) (domain.ShadowPolicy, error) {
	if err := policy.ValidateChange(); err != nil {
		return domain.ShadowPolicy{}, err
	}
	err := s.db.QueryRowContext(ctx, `
		UPDATE privileged_accounts
		SET shadow_enabled = $2, shadow_consent_required = $3, shadow_default_duration_minutes = $4,
		    takeover_max_minutes = COALESCE(NULLIF($5, 0), takeover_max_minutes)
		WHERE id = $1 AND disabled_at IS NULL AND protocol IN ('rdp', 'vnc')
		RETURNING takeover_max_minutes`,
		id, policy.Enabled, policy.ConsentRequired, policy.DefaultDurationMinutes, policy.TakeoverMaxMinutes).Scan(&policy.TakeoverMaxMinutes)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ShadowPolicy{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.ShadowPolicy{}, err
	}
	return policy, nil
}

// SetKerberos is domain.AccountRepository.SetKerberos: the settings as JSON, NULL for none.
func (s *PostgresStore) SetKerberos(ctx context.Context, id string, settings *domain.KerberosSettings) error {
	var value any
	if settings != nil {
		raw, err := json.Marshal(settings)
		if err != nil {
			return err
		}
		value = string(raw)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE privileged_accounts SET kerberos = $2::jsonb WHERE id = $1`, id, value)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// SetSSHTunnelPolicy is domain.AccountRepository.SetSSHTunnelPolicy.
func (s *PostgresStore) SetSSHTunnelPolicy(ctx context.Context, id string, policy sshtunnel.Policy) error {
	raw, err := json.Marshal(policy)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE privileged_accounts SET ssh_tunnel_policy = $2::jsonb WHERE id = $1`, id, string(raw))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// decodeSSHTunnelPolicy refuses a stored policy that cannot be parsed or normalized.
func decodeSSHTunnelPolicy(raw []byte) (sshtunnel.Policy, error) {
	if len(raw) == 0 {
		return sshtunnel.Policy{}, nil
	}
	var policy sshtunnel.Policy
	if err := json.Unmarshal(raw, &policy); err != nil {
		return sshtunnel.Policy{}, fmt.Errorf("reading stored SSH tunnel policy: %w", err)
	}
	normalized, err := policy.Normalized()
	if err != nil {
		return sshtunnel.Policy{}, fmt.Errorf("reading stored SSH tunnel policy: %w", err)
	}
	return normalized, nil
}

// SetCommandPolicy is domain.AccountRepository.SetCommandPolicy.
func (s *PostgresStore) SetCommandPolicy(ctx context.Context, id string, policy cmdpolicy.Policy) error {
	raw, err := json.Marshal(policy)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE privileged_accounts SET command_policy = $2::jsonb WHERE id = $1`, id, string(raw))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// SetDatabaseMode is domain.AccountRepository.SetDatabaseMode.
func (s *PostgresStore) SetDatabaseMode(ctx context.Context, id, mode string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE privileged_accounts SET database_mode = $2 WHERE id = $1`, id, mode)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// SetDatabasePerSession is domain.AccountRepository.SetDatabasePerSession.
func (s *PostgresStore) SetDatabasePerSession(ctx context.Context, id, profile string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE privileged_accounts SET database_identity = 'per_session', database_profile = $2
		WHERE id = $1 AND protocol = 'postgresql' AND disabled_at IS NULL`, id, profile)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// IsDatabaseCreator is domain.AccountRepository.IsDatabaseCreator.
func (s *PostgresStore) IsDatabaseCreator(ctx context.Context, a *domain.PrivilegedAccount) (creator bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM privileged_accounts
		WHERE database_identity = 'per_session' AND username = $1
		  AND ((site = $4 AND lower(target_host) = lower($2)) OR (tls_certificate_sha256 <> '' AND tls_certificate_sha256 = $3)))`,
		a.Username, a.TargetHost, a.TLSCertificateSHA256, a.Site).Scan(&creator)
	return creator, err
}

// SetKubernetesAuthority is domain.AccountRepository.SetKubernetesAuthority.
func (s *PostgresStore) SetKubernetesAuthority(ctx context.Context, id, authority, serverName string) error {
	return s.changeKubernetes(ctx, id, map[string]any{"certificateAuthority": authority, "serverName": serverName})
}

// SetKubernetesNodeAccess is domain.AccountRepository.SetKubernetesNodeAccess.
func (s *PostgresStore) SetKubernetesNodeAccess(ctx context.Context, id string, allowed bool) error {
	return s.changeKubernetes(ctx, id, map[string]any{"nodeAccessAllowed": allowed})
}

// changeKubernetes writes the fields given, and leaves the others as they are in the row.
func (s *PostgresStore) changeKubernetes(ctx context.Context, id string, fields map[string]any) error {
	raw, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE privileged_accounts SET kubernetes = kubernetes || $2::jsonb WHERE id = $1 AND kubernetes IS NOT NULL`, id, string(raw))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// decodeKubernetes reads the kubernetes column; NULL is an account of another protocol.
func decodeKubernetes(raw []byte) (*kubetarget.Target, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var target kubetarget.Target
	if err := json.Unmarshal(raw, &target); err != nil {
		return nil, fmt.Errorf("reading stored Kubernetes target: %w", err)
	}
	normalized, err := target.Normalized()
	if err != nil {
		return nil, fmt.Errorf("reading stored Kubernetes target: %w", err)
	}
	return &normalized, nil
}

// decodeCommandPolicy refuses a stored policy that this version does not understand: taking it as
// no policy would let through what it refuses.
func decodeCommandPolicy(raw []byte) (cmdpolicy.Policy, error) {
	var policy cmdpolicy.Policy
	if err := json.Unmarshal(raw, &policy); err != nil {
		return cmdpolicy.Policy{}, fmt.Errorf("reading stored command policy: %w", err)
	}
	normalized, err := policy.Normalized()
	if err != nil {
		return cmdpolicy.Policy{}, fmt.Errorf("reading stored command policy: %w", err)
	}
	return normalized, nil
}

// decodeKerberos reads the kerberos column: NULL is NTLMv2; stored settings that do not validate
// are an error, never taken as "no Kerberos" (which would send the secret over NTLM).
func decodeKerberos(raw []byte) (*domain.KerberosSettings, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var k domain.KerberosSettings
	if err := json.Unmarshal(raw, &k); err != nil {
		return nil, fmt.Errorf("reading stored Kerberos settings: %w", err)
	}
	normalized, err := k.Normalized()
	if err != nil {
		return nil, fmt.Errorf("reading stored Kerberos settings: %w", err)
	}
	return &normalized, nil
}

// SetHostKey is domain.AccountRepository.SetHostKey.
func (s *PostgresStore) SetHostKey(ctx context.Context, id, hostKey string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE privileged_accounts SET host_key = $2 WHERE id = $1`, id, hostKey)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return domain.ErrNotFound
	}
	return nil
}

// SetTLSPin is domain.AccountRepository.SetTLSPin.
func (s *PostgresStore) SetTLSPin(ctx context.Context, id, fingerprint, targetDomain string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE privileged_accounts SET tls_certificate_sha256 = $2, target_domain = $3 WHERE id = $1`, id, fingerprint, targetDomain)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return domain.ErrNotFound
	}
	return nil
}

// SetReconciliation is domain.AccountRepository.SetReconciliation.
func (s *PostgresStore) SetReconciliation(ctx context.Context, id, reconciliationID string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE privileged_accounts SET reconciliation_account_id = $2 WHERE id = $1`, id, reconciliationID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return domain.ErrNotFound
	}
	return nil
}

// ConvertToSSHCertificate is domain.AccountRepository.ConvertToSSHCertificate: one transaction that
// holds the row of the account, so that insertSecret comes before it or is refused.
func (s *PostgresStore) ConvertToSSHCertificate(ctx context.Context, id string, recorded func() error) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var authentication string
	err = tx.QueryRowContext(ctx, `SELECT ssh_authentication FROM privileged_accounts
		WHERE id = $1 AND disabled_at IS NULL FOR UPDATE`, id).Scan(&authentication)
	if errors.Is(err, sql.ErrNoRows) {
		return false, domain.ErrNotFound
	}
	if err != nil {
		return false, err
	}
	if authentication == domain.SSHCertificate {
		return false, nil
	}
	var pending, reconciles bool
	if err := tx.QueryRowContext(ctx, `SELECT
		EXISTS (SELECT 1 FROM vault_secrets WHERE privileged_account_id = $1 AND pending),
		EXISTS (SELECT 1 FROM privileged_accounts WHERE reconciliation_account_id = $1 AND disabled_at IS NULL)`, id).Scan(&pending, &reconciles); err != nil {
		return false, err
	}
	if pending {
		return false, domain.ErrRotationInProgress
	}
	if reconciles {
		return false, domain.ErrReconcilesOthers
	}
	if err := recorded(); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE privileged_accounts SET ssh_authentication = 'certificate',
		rotation_policy = 'manual', rotation_interval_days = 0, reconciliation_account_id = '',
		rotation_owed_since = NULL, rotation_attempted_at = NULL, rotation_failures = 0 WHERE id = $1`, id); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM vault_secrets WHERE privileged_account_id = $1`, id); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// MarkRotated sets last_rotated_at — see domain.AccountRepository.MarkRotated's
// doc comment for why this method exists (a real, previously-undiscovered
// gap of the same shape as Disable/disabled_at before it).
func (s *PostgresStore) MarkRotated(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE privileged_accounts SET last_rotated_at = now(), rotation_failures = 0, rotation_owed_since = NULL WHERE id = $1`, id)
	return err
}

// RecordRotationFailure is domain.AccountRepository.RecordRotationFailure: one UPDATE, so two
// Vaults never count the same failure as one.
func (s *PostgresStore) RecordRotationFailure(ctx context.Context, id string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `UPDATE privileged_accounts SET rotation_failures = rotation_failures + 1
		WHERE id = $1 RETURNING rotation_failures`, id).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, domain.ErrNotFound
	}
	return n, err
}

func (s *PostgresStore) CurrentVersion(ctx context.Context, accountID string) (*domain.SecretVersion, error) {
	var v domain.SecretVersion
	var supersededAt sql.NullTime
	row := s.db.QueryRowContext(ctx, `
		SELECT id, privileged_account_id, encrypted_material, encryption_key_id, version, created_at, superseded_at
		FROM vault_secrets WHERE privileged_account_id = $1 AND superseded_at IS NULL AND NOT pending`, accountID)
	if err := row.Scan(&v.ID, &v.PrivilegedAccountID, &v.EncryptedMaterial, &v.EncryptionKeyID, &v.Version, &v.CreatedAt, &supersededAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	if supersededAt.Valid {
		v.SupersededAt = &supersededAt.Time
	}
	return &v, nil
}

// insertSecret stores a version, unless the account opens with a certificate (ADR-0226). The row of
// the account is locked for it: an insert that meets a conversion waits for it, reads the account
// again, and is refused.
func (s *PostgresStore) insertSecret(ctx context.Context, sv *domain.SecretVersion, pending bool) error {
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO vault_secrets (id, privileged_account_id, encrypted_material, encryption_key_id, version, created_at, pending, rotation_held_until)
		SELECT $1, id, $3, $4, $5, now(), $6, CASE WHEN $6 THEN now() + $7 * interval '1 second' END FROM privileged_accounts
		WHERE id = $2 AND ssh_authentication <> 'certificate' FOR SHARE`,
		sv.ID, sv.PrivilegedAccountID, sv.EncryptedMaterial, sv.EncryptionKeyID, sv.Version, pending, domain.RotationLease.Seconds())
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 1 {
		return err
	}
	if _, err := s.Get(ctx, sv.PrivilegedAccountID); err != nil {
		return err
	}
	return domain.ErrNoStoredSecret
}

func (s *PostgresStore) AddVersion(ctx context.Context, sv *domain.SecretVersion) error {
	return s.insertSecret(ctx, sv, false)
}

func (s *PostgresStore) SupersedeCurrent(ctx context.Context, accountID string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE vault_secrets SET superseded_at = now()
		WHERE privileged_account_id = $1 AND superseded_at IS NULL AND NOT pending`, accountID)
	return err
}

// AddPending is domain.SecretRepository.AddPending; the partial unique index of
// 002_rotation.sql refuses a second pending version.
func (s *PostgresStore) AddPending(ctx context.Context, sv *domain.SecretVersion) error {
	err := s.insertSecret(ctx, sv, true)
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && pqErr.Code == "23505" {
		return domain.ErrRotationInProgress
	}
	return err
}

// PendingVersion is domain.SecretRepository.PendingVersion.
func (s *PostgresStore) PendingVersion(ctx context.Context, accountID string) (*domain.SecretVersion, error) {
	var v domain.SecretVersion
	err := s.db.QueryRowContext(ctx, `
		SELECT id, privileged_account_id, encrypted_material, encryption_key_id, version, created_at
		FROM vault_secrets WHERE privileged_account_id = $1 AND pending`, accountID).
		Scan(&v.ID, &v.PrivilegedAccountID, &v.EncryptedMaterial, &v.EncryptionKeyID, &v.Version, &v.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	v.Pending = true
	return &v, nil
}

// TakePending is domain.SecretRepository.TakePending: one UPDATE, by the database's clock, so that of
// two Vaults one holds the version.
func (s *PostgresStore) TakePending(ctx context.Context, accountID string) (*domain.SecretVersion, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE vault_secrets v SET rotation_held_until = now() + $2 * interval '1 second'
		WHERE privileged_account_id = $1 AND pending AND `+pendingFree, accountID, domain.RotationLease.Seconds())
	if err != nil {
		return nil, err
	}
	taken, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	pending, err := s.PendingVersion(ctx, accountID)
	if err != nil || pending == nil {
		return nil, err
	}
	if taken == 0 {
		return nil, domain.ErrRotationInProgress
	}
	return pending, nil
}

// ReleasePending is domain.SecretRepository.ReleasePending.
func (s *PostgresStore) ReleasePending(ctx context.Context, accountID string, version int) error {
	_, err := s.db.ExecContext(ctx, `UPDATE vault_secrets SET rotation_held_until = NULL
		WHERE privileged_account_id = $1 AND version = $2 AND pending`, accountID, version)
	return err
}

// SetOwner is domain.AccountRepository.SetOwner.
func (s *PostgresStore) SetOwner(ctx context.Context, id, owner string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE privileged_accounts SET owner = $2 WHERE id = $1`, id, owner)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// PromotePending is domain.SecretRepository.PromotePending: one transaction.
func (s *PostgresStore) PromotePending(ctx context.Context, accountID string, version int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE vault_secrets SET superseded_at = now()
		WHERE privileged_account_id = $1 AND superseded_at IS NULL AND NOT pending`, accountID); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE vault_secrets SET pending = FALSE
		WHERE privileged_account_id = $1 AND version = $2 AND pending`, accountID, version)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return domain.ErrNotFound
	}
	return tx.Commit()
}

// DiscardPending is domain.SecretRepository.DiscardPending.
func (s *PostgresStore) DiscardPending(ctx context.Context, accountID string, version int) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM vault_secrets WHERE privileged_account_id = $1 AND version = $2 AND pending`, accountID, version)
	return err
}

func (s *PostgresStore) Save(ctx context.Context, g *domain.ScopeGrant) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO vault_scope_grants (token, session_id, privileged_account_id, proxy_service_id, expires_at, consumed, created_at, operator_id, session_ends_at)
		VALUES ($1, $2, $3, $4, $5, $6, now(), $7, $8)`,
		g.Token, g.SessionID, g.PrivilegedAccountID, g.ProxyServiceID, g.ExpiresAt, g.Consumed,
		g.OperatorID, sql.NullTime{Time: g.SessionEndsAt, Valid: !g.SessionEndsAt.IsZero()})
	return err
}

func (s *PostgresStore) ConsumeIfValid(ctx context.Context, token, callingProxyID string) (*domain.ScopeGrant, error) {
	var g domain.ScopeGrant
	row := s.db.QueryRowContext(ctx, `
		UPDATE vault_scope_grants
		SET consumed = true
		WHERE token = $1 AND consumed = false AND proxy_service_id = $2 AND expires_at > now()
		RETURNING token, session_id, privileged_account_id, proxy_service_id, expires_at, consumed, operator_id, session_ends_at`,
		token, callingProxyID)
	var endsAt sql.NullTime
	if err := row.Scan(&g.Token, &g.SessionID, &g.PrivilegedAccountID, &g.ProxyServiceID, &g.ExpiresAt, &g.Consumed, &g.OperatorID, &endsAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errors.New("scope token unknown, expired, already consumed, or not authorized for calling proxy")
		}
		return nil, err
	}
	g.SessionEndsAt = endsAt.Time
	return &g, nil
}

// The conditions of an account to be rotated at $1 and not taken since $2 (ADR-0040, ADR-0044,
// ADR-0127): it owes a rotation, the outcome of its last one is unknown — a pending version nobody
// holds —, or its schedule is due. The time it has waited since orders them.
const (
	pendingFree      = `(v.rotation_held_until IS NULL OR v.rotation_held_until <= now())`
	unconfirmedSince = `(SELECT v.created_at FROM vault_secrets v WHERE v.privileged_account_id = privileged_accounts.id AND v.pending AND ` + pendingFree + `)`

	rotationDueAt  = `COALESCE(last_rotated_at, created_at) + rotation_interval_days * interval '1 day'`
	rotationWaited = `COALESCE(rotation_owed_since, ` + rotationDueAt + `)`
	notTaken       = `disabled_at IS NULL AND (rotation_attempted_at IS NULL OR rotation_attempted_at <= $2)`
	owed           = `(rotation_owed_since IS NOT NULL OR ` + unconfirmedSince + ` IS NOT NULL)`
	scheduleDue    = `(rotation_policy = 'scheduled' AND rotation_interval_days > 0 AND ` + rotationDueAt + ` <= $1)`
	dueForRotation = notTaken + ` AND (` + owed + ` OR ` + scheduleDue + `)`
	owedOnly       = notTaken + ` AND ` + owed + ` AND $1::timestamptz IS NOT NULL`
)

// ListDueForRotation is domain.AccountRepository.ListDueForRotation.
func (s *PostgresStore) ListDueForRotation(ctx context.Context, now time.Time, retryAfter time.Duration, limit int, scheduled bool) ([]*domain.PrivilegedAccount, error) {
	cond := owedOnly
	if scheduled {
		cond = dueForRotation
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM privileged_accounts WHERE `+cond+`
		ORDER BY `+rotationWaited+`, id LIMIT $3`, now, now.Add(-retryAfter), limit)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	due := make([]*domain.PrivilegedAccount, 0, len(ids))
	for _, id := range ids {
		a, err := s.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		due = append(due, a)
	}
	return due, nil
}

// MarkRotationOwed is domain.AccountRepository.MarkRotationOwed: the earliest date is kept.
func (s *PostgresStore) MarkRotationOwed(ctx context.Context, id string, at time.Time) error {
	// A new debt (none was owed) lifts the delay after an attempt — that delay is for failures;
	// a debt already owed, and failing, keeps it.
	res, err := s.db.ExecContext(ctx, `UPDATE privileged_accounts
		SET rotation_attempted_at = CASE WHEN rotation_owed_since IS NULL THEN NULL ELSE rotation_attempted_at END,
		    rotation_owed_since = LEAST(COALESCE(rotation_owed_since, $2), $2)
		WHERE id = $1 AND ssh_authentication <> 'certificate'`, id, at)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return domain.ErrNotFound
	}
	return nil
}

// ClaimRotation is domain.AccountRepository.ClaimRotation: one UPDATE, so that of two Vaults
// that list the same account, one takes it.
func (s *PostgresStore) ClaimRotation(ctx context.Context, id string, now time.Time, retryAfter time.Duration) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE privileged_accounts SET rotation_attempted_at = $1
		WHERE id = $3 AND `+dueForRotation, now, now.Add(-retryAfter), id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// SealedUnder is domain.SecretRepository.SealedUnder.
func (s *PostgresStore) SealedUnder(ctx context.Context, keyIDs []string, afterID string, limit int) ([]*domain.SecretVersion, error) {
	if len(keyIDs) == 0 || limit <= 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, privileged_account_id, encrypted_material, encryption_key_id, version
		FROM vault_secrets WHERE encryption_key_id = ANY($1) AND id > $2 ORDER BY id LIMIT $3`, pq.Array(keyIDs), afterID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*domain.SecretVersion
	for rows.Next() {
		var v domain.SecretVersion
		if err := rows.Scan(&v.ID, &v.PrivilegedAccountID, &v.EncryptedMaterial, &v.EncryptionKeyID, &v.Version); err != nil {
			return nil, err
		}
		out = append(out, &v)
	}
	return out, rows.Err()
}

// ResealIf is domain.SecretRepository.ResealIf: one UPDATE, conditional on the key still being
// the old one.
func (s *PostgresStore) ResealIf(ctx context.Context, versionID, oldKeyID string, material []byte, newKeyID string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `
		UPDATE vault_secrets SET encrypted_material = $3, encryption_key_id = $4
		WHERE id = $1 AND encryption_key_id = $2`, versionID, oldKeyID, material, newKeyID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}
