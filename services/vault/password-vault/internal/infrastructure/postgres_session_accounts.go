package infrastructure

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/lib/pq"

	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

// PostgresStore as domain.SessionAccountRepository (ADR-0240). Every time is the database's: two Vaults
// agree on what is due.

func seconds(d time.Duration) float64 { return d.Seconds() }

// ReserveSessionAccount is domain.SessionAccountRepository.ReserveSessionAccount.
func (s *PostgresStore) ReserveSessionAccount(ctx context.Context, scopeToken string, a *domain.SessionAccount) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// EndSession writes the same line: whichever comes second sees what the other did.
	var ended bool
	if err := tx.QueryRowContext(ctx, `SELECT session_ended FROM vault_scope_grants WHERE token = $1 FOR UPDATE`, scopeToken).Scan(&ended); err != nil {
		return err
	}
	if ended {
		return domain.ErrSessionEnded
	}
	var failing int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM vault_session_accounts WHERE account_id = $1 AND state = 'removing' AND last_error <> ''`, a.AccountID).Scan(&failing); err != nil {
		return err
	}
	if failing >= domain.MaxPendingRemovals {
		return domain.ErrTooManyRemovals
	}
	// Those of one session are counted one at a time.
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('vault_session_accounts:' || $1, 0))`, a.SessionID); err != nil {
		return err
	}
	var made int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM vault_session_accounts WHERE session_id = $1`, a.SessionID).Scan(&made); err != nil {
		return err
	}
	if made >= domain.MaxAccountsPerSession {
		return domain.ErrTooManySessionAccounts
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO vault_session_accounts (role, account_id, session_id, operator_id, profile, state, ends_at, next_attempt_at)
		VALUES ($1, $2, $3, $4, $5, 'creating', $6, now() + $7 * interval '1 second')`,
		a.Role, a.AccountID, a.SessionID, a.OperatorID, a.Profile, a.EndsAt, seconds(domain.SessionAccountLease)); err != nil {
		return err
	}
	return tx.Commit()
}

// ActivateSessionAccount is domain.SessionAccountRepository.ActivateSessionAccount.
func (s *PostgresStore) ActivateSessionAccount(ctx context.Context, role string) (bool, error) {
	return s.changedOne(ctx, `UPDATE vault_session_accounts SET state = 'active', next_attempt_at = ends_at WHERE role = $1 AND state = 'creating'`, role)
}

// RemoveSessionAccountNow is domain.SessionAccountRepository.RemoveSessionAccountNow.
func (s *PostgresStore) RemoveSessionAccountNow(ctx context.Context, role string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE vault_session_accounts SET state = 'removing', removing_since = COALESCE(removing_since, now()), next_attempt_at = now()
		WHERE role = $1 AND state <> 'removed'`, role)
	return err
}

// ForgetSessionAccount is domain.SessionAccountRepository.ForgetSessionAccount.
func (s *PostgresStore) ForgetSessionAccount(ctx context.Context, role string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM vault_session_accounts WHERE role = $1`, role)
	return err
}

// EndSession is domain.SessionAccountRepository.EndSession.
func (s *PostgresStore) EndSession(ctx context.Context, sessionID string) ([]string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `UPDATE vault_scope_grants SET session_ended = true WHERE session_id = $1 AND session_ends_at IS NOT NULL`, sessionID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE vault_session_accounts SET state = 'removing', removing_since = now() WHERE session_id = $1 AND state = 'creating'`, sessionID); err != nil {
		return nil, err
	}
	roles, err := queryStrings(ctx, tx, `UPDATE vault_session_accounts SET state = 'removing', removing_since = now(), next_attempt_at = now()
		WHERE session_id = $1 AND state = 'active' RETURNING role`, sessionID)
	if err != nil {
		return nil, err
	}
	return roles, tx.Commit()
}

// DueSessionAccounts is domain.SessionAccountRepository.DueSessionAccounts.
func (s *PostgresStore) DueSessionAccounts(ctx context.Context, limit int) ([]string, error) {
	return queryStrings(ctx, s.db, `SELECT role FROM vault_session_accounts WHERE next_attempt_at <= now() ORDER BY next_attempt_at, role LIMIT $1`, limit)
}

// ClaimSessionAccount is domain.SessionAccountRepository.ClaimSessionAccount.
func (s *PostgresStore) ClaimSessionAccount(ctx context.Context, role string) (*domain.SessionAccount, error) {
	a, err := scanSessionAccount(s.db.QueryRowContext(ctx, `UPDATE vault_session_accounts
		SET state = CASE state WHEN 'removed' THEN state ELSE 'removing' END, removing_since = COALESCE(removing_since, now()),
		    attempts = attempts + 1, next_attempt_at = now() + $2 * interval '1 second'
		WHERE role = $1 AND next_attempt_at <= now()
		RETURNING `+sessionAccountColumns, role, seconds(domain.SessionAccountLease)))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return a, err
}

const sessionAccountColumns = `role, account_id, session_id, operator_id, profile, state, ends_at, removing_since, attempts, last_error, alerted_at`

func scanSessionAccount(row interface{ Scan(...any) error }, more ...any) (*domain.SessionAccount, error) {
	var a domain.SessionAccount
	var since, alerted sql.NullTime
	if err := row.Scan(append([]any{&a.Role, &a.AccountID, &a.SessionID, &a.OperatorID, &a.Profile, &a.State, &a.EndsAt, &since, &a.Attempts, &a.LastError, &alerted}, more...)...); err != nil {
		return nil, err
	}
	if since.Valid {
		a.RemovingSince = &since.Time
	}
	if alerted.Valid {
		a.AlertedAt = &alerted.Time
	}
	return &a, nil
}

// ListSessionAccounts is domain.SessionAccountRepository.ListSessionAccounts.
func (s *PostgresStore) ListSessionAccounts(ctx context.Context, accountID string, limit int) (made []*domain.SessionAccount, total int, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+sessionAccountColumns+`, count(*) OVER () FROM vault_session_accounts WHERE account_id = $1
		ORDER BY (state = 'removing' AND last_error <> '') DESC, ends_at, role LIMIT $2`, accountID, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		a, err := scanSessionAccount(rows, &total)
		if err != nil {
			return nil, 0, err
		}
		made = append(made, a)
	}
	return made, total, rows.Err()
}

// StuckSessionAccounts is domain.SessionAccountRepository.StuckSessionAccounts.
func (s *PostgresStore) StuckSessionAccounts(ctx context.Context, accountIDs []string) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT account_id, count(*) FROM vault_session_accounts
		WHERE account_id = ANY($1) AND state = 'removing' AND last_error <> '' GROUP BY account_id`, pq.Array(accountIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	stuck := map[string]int{}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		stuck[id] = n
	}
	return stuck, rows.Err()
}

// RemovalFailed is domain.SessionAccountRepository.RemovalFailed.
func (s *PostgresStore) RemovalFailed(ctx context.Context, role, reason string, retryIn time.Duration, alerted bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE vault_session_accounts SET last_error = $2, next_attempt_at = now() + $3 * interval '1 second',
		alerted_at = CASE WHEN $4 THEN now() ELSE alerted_at END WHERE role = $1 AND state = 'removing'`, role, reason, seconds(retryIn), alerted)
	return err
}

// MarkSessionAccountRemoved is domain.SessionAccountRepository.MarkSessionAccountRemoved.
func (s *PostgresStore) MarkSessionAccountRemoved(ctx context.Context, role string, retryIn time.Duration) error {
	_, err := s.db.ExecContext(ctx, `UPDATE vault_session_accounts SET state = 'removed', last_error = '', next_attempt_at = now() + $2 * interval '1 second' WHERE role = $1`, role, seconds(retryIn))
	return err
}

// UnknownSessionRoles is domain.SessionAccountRepository.UnknownSessionRoles.
func (s *PostgresStore) UnknownSessionRoles(ctx context.Context, roles []string) ([]string, error) {
	return queryStrings(ctx, s.db, `SELECT name FROM unnest($1::text[]) AS name WHERE NOT EXISTS (SELECT 1 FROM vault_session_accounts WHERE role = name)`, pq.Array(roles))
}

// CountSessionAccounts is domain.SessionAccountRepository.CountSessionAccounts.
func (s *PostgresStore) CountSessionAccounts(ctx context.Context) (n int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM vault_session_accounts`).Scan(&n)
	return n, err
}

func (s *PostgresStore) changedOne(ctx context.Context, query string, args ...any) (bool, error) {
	res, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func queryStrings(ctx context.Context, db interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, query string, args ...any) ([]string, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
