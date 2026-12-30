package infrastructure

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/lib/pq"

	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

// PostgresStore as domain.TargetDeclarationRepository (ADR-0242). An account that was withdrawn is
// read as none: its declaration is one like any other again.

const (
	declarationsRead = `(SELECT d.namespace, d.name, d.digest, d.content, d.problem, d.gone, COALESCE(a.id, '') AS account_id,
			d.adopted_digest, d.dismissed_digest, d.changed_at
		FROM vault_target_declarations d
		LEFT JOIN privileged_accounts a ON a.id = d.account_id AND a.disabled_at IS NULL) d`
	declarationColumns = `d.namespace, d.name, d.digest, d.content, d.problem, d.gone, d.account_id, d.adopted_digest, d.dismissed_digest, d.changed_at`
	// declarationStatus is domain.TargetDeclaration.Status.
	declarationStatus = `CASE WHEN d.gone AND d.account_id <> '' THEN 'withdrawn' WHEN d.gone THEN '' WHEN d.problem <> '' THEN 'refused'
		WHEN d.account_id <> '' AND d.adopted_digest = d.digest THEN 'adopted' WHEN d.dismissed_digest = d.digest THEN 'dismissed' ELSE 'proposed' END`
)

func scanDeclaration(row interface{ Scan(...any) error }) (*domain.TargetDeclaration, error) {
	var d domain.TargetDeclaration
	var content []byte
	if err := row.Scan(&d.Namespace, &d.Name, &d.Digest, &content, &d.Problem, &d.Gone, &d.AccountID, &d.AdoptedDigest, &d.DismissedDigest, &d.ChangedAt); err != nil {
		return nil, err
	}
	return &d, json.Unmarshal(content, &d.Target)
}

func (s *PostgresStore) queryDeclarations(ctx context.Context, query string, args ...any) ([]*domain.TargetDeclaration, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*domain.TargetDeclaration{}
	for rows.Next() {
		d, err := scanDeclaration(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *PostgresStore) NamespaceDeclarations(ctx context.Context, namespace string) ([]*domain.TargetDeclaration, error) {
	return s.queryDeclarations(ctx, `SELECT `+declarationColumns+` FROM `+declarationsRead+` WHERE d.namespace = $1`, namespace)
}

func (s *PostgresStore) GetDeclaration(ctx context.Context, namespace, name string) (*domain.TargetDeclaration, error) {
	d, err := scanDeclaration(s.db.QueryRowContext(ctx, `SELECT `+declarationColumns+` FROM `+declarationsRead+`
		WHERE d.namespace = $1 AND d.name = $2 AND NOT d.gone`, namespace, name))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrDeclarationNotFound
	}
	return d, err
}

func (s *PostgresStore) PutDeclaration(ctx context.Context, d *domain.TargetDeclaration) error {
	content, err := json.Marshal(d.Target)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO vault_target_declarations (namespace, name, digest, content, problem)
		VALUES ($1, $2, $3, $4::jsonb, $5)
		ON CONFLICT (namespace, name) DO UPDATE SET digest = EXCLUDED.digest, content = EXCLUDED.content, problem = EXCLUDED.problem,
			gone = false, changed_at = now()`, d.Namespace, d.Name, d.Digest, string(content), d.Problem)
	return err
}

func (s *PostgresStore) RemoveDeclaration(ctx context.Context, namespace, name string) error {
	// One statement at a time is enough: what is decided between the two is kept, and marked as gone.
	if _, err := s.db.ExecContext(ctx, `DELETE FROM vault_target_declarations
		WHERE namespace = $1 AND name = $2 AND account_id IS NULL AND dismissed_digest = ''`, namespace, name); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE vault_target_declarations SET gone = true, changed_at = now() WHERE namespace = $1 AND name = $2`, namespace, name)
	return err
}

func (s *PostgresStore) DismissDeclaration(ctx context.Context, namespace, name, digest string) error {
	changed, err := s.changedOne(ctx, `UPDATE vault_target_declarations SET dismissed_digest = digest
		WHERE namespace = $1 AND name = $2 AND digest = $3 AND NOT gone AND problem = ''`, namespace, name, digest)
	if err == nil && !changed {
		return domain.ErrDeclarationChanged
	}
	return err
}

func (s *PostgresStore) CreateFromDeclaration(ctx context.Context, a *domain.PrivilegedAccount, namespace, name, digest string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// The row first, and alone: whoever waited for it sees, in the next statement, the account of
	// the one who had it.
	var locked string
	err = tx.QueryRowContext(ctx, `SELECT digest FROM vault_target_declarations
		WHERE namespace = $1 AND name = $2 AND NOT gone AND problem = '' FOR UPDATE`, namespace, name).Scan(&locked)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && locked != digest) {
		return domain.ErrDeclarationChanged
	}
	if err != nil {
		return err
	}
	var adopted bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM vault_target_declarations d
		JOIN privileged_accounts a ON a.id = d.account_id AND a.disabled_at IS NULL
		WHERE d.namespace = $1 AND d.name = $2 AND d.adopted_digest = d.digest)`, namespace, name).Scan(&adopted); err != nil {
		return err
	}
	if adopted {
		return domain.ErrDeclarationChanged
	}
	if err := createAccount(ctx, tx, a); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE vault_target_declarations SET account_id = $3, adopted_digest = digest
		WHERE namespace = $1 AND name = $2`, namespace, name, a.ID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *PostgresStore) ListDeclarations(ctx context.Context, namespaces []string, statuses []domain.DeclarationStatus, page, pageSize int) ([]*domain.TargetDeclaration, int, error) {
	wanted := make([]string, len(statuses))
	for i, status := range statuses {
		wanted[i] = string(status)
	}
	const where = ` FROM ` + declarationsRead + ` WHERE d.namespace = ANY($1) AND ` + declarationStatus + ` = ANY($2)`
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*)`+where, pq.Array(namespaces), pq.Array(wanted)).Scan(&total); err != nil {
		return nil, 0, err
	}
	items, err := s.queryDeclarations(ctx, `SELECT `+declarationColumns+where+`
		ORDER BY d.changed_at DESC, d.namespace, d.name LIMIT $3 OFFSET $4`, pq.Array(namespaces), pq.Array(wanted), pageSize, (page-1)*pageSize)
	return items, total, err
}

func (s *PostgresStore) AccountDeclarations(ctx context.Context, accountIDs []string) (map[string]*domain.TargetDeclaration, error) {
	items, err := s.queryDeclarations(ctx, `SELECT `+declarationColumns+` FROM `+declarationsRead+` WHERE d.account_id = ANY($1)`, pq.Array(accountIDs))
	if err != nil {
		return nil, err
	}
	out := make(map[string]*domain.TargetDeclaration, len(items))
	for _, d := range items {
		out[d.AccountID] = d
	}
	return out, nil
}

func (s *PostgresStore) ReportNamespace(ctx context.Context, namespace, problem string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO vault_target_namespaces (namespace, problem, read_at)
		VALUES ($1, $2, CASE WHEN $2 = '' THEN now() END)
		ON CONFLICT (namespace) DO UPDATE SET problem = EXCLUDED.problem, reported_at = now(),
			read_at = COALESCE(EXCLUDED.read_at, vault_target_namespaces.read_at)`, namespace, problem)
	return err
}

func (s *PostgresStore) TargetNamespaces(ctx context.Context) ([]domain.TargetNamespace, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT namespace, read_at, problem FROM vault_target_namespaces`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.TargetNamespace{}
	for rows.Next() {
		var n domain.TargetNamespace
		var readAt sql.NullTime
		if err := rows.Scan(&n.Namespace, &readAt, &n.Problem); err != nil {
			return nil, err
		}
		if readAt.Valid {
			n.ReadAt = &readAt.Time
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
