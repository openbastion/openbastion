package infrastructure

// What reading a directory again needs of the stores (ADR-0229 §12).

import (
	"context"
	"database/sql"
	"time"

	"github.com/lib/pq"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

// DirectoryAccounts is domain.DirectoryResyncRepository.DirectoryAccounts.
func (s *PostgresStore) DirectoryAccounts(ctx context.Context, provider string) ([]domain.User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, username, display_name, roles, external_subject, disabled_at FROM users
		WHERE identity_source = $1 AND identity_provider = $2 AND external_subject <> '' ORDER BY id`, domain.SourceLDAP, provider)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.User
	for rows.Next() {
		u := domain.User{IdentitySource: domain.SourceLDAP, IdentityProvider: provider}
		if err := rows.Scan(&u.ID, &u.Username, &u.DisplayName, pq.Array(&u.Roles), &u.ExternalSubject, &u.DisabledAt); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// RevokeDirectoryAccount is domain.DirectoryResyncRepository.RevokeDirectoryAccount.
func (s *PostgresStore) RevokeDirectoryAccount(ctx context.Context, id string, expected []string, owed domain.AuditEvent) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if err := expectRoles(ctx, tx, id, expected); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE users SET roles = '{}', token_epoch = token_epoch + 1 WHERE id = $1`, id); err != nil {
			return err
		}
		return endAccess(ctx, tx, id, owed)
	})
}

// ClaimDirectoryResync is domain.DirectoryResyncRepository.ClaimDirectoryResync, on the database's
// clock. A pass due later than every was planned with a longer interval: it is due now. The minute is
// for two replicas asking together: the now() of the one that waits for the other is the older.
func (s *PostgresStore) ClaimDirectoryResync(ctx context.Context, provider string, every time.Duration) (bool, error) {
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO directory_resyncs AS r (identity_provider, next_at) VALUES ($1, now() + make_interval(secs => $2))
		ON CONFLICT (identity_provider) DO UPDATE SET next_at = EXCLUDED.next_at
		WHERE r.next_at <= now() OR r.next_at > EXCLUDED.next_at + interval '1 minute'`, provider, every.Seconds())
	return changed(res, err)
}

// DirectoryResyncFailed is domain.DirectoryResyncRepository.DirectoryResyncFailed.
func (s *PostgresStore) DirectoryResyncFailed(ctx context.Context, provider, alert string, retry, repeat time.Duration) (tell bool, err error) {
	err = s.db.QueryRowContext(ctx, `UPDATE directory_resyncs SET next_at = now() + make_interval(secs => $3) WHERE identity_provider = $1
		RETURNING $2 <> '' AND (alert <> $2 OR alerted_at <= now() - make_interval(secs => $4))`,
		provider, alert, retry.Seconds(), repeat.Seconds()).Scan(&tell)
	return tell, err
}

// DirectoryResyncAlerted is domain.DirectoryResyncRepository.DirectoryResyncAlerted.
func (s *PostgresStore) DirectoryResyncAlerted(ctx context.Context, provider, alert string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE directory_resyncs SET alert = $2, alerted_at = now() WHERE identity_provider = $1`, provider, alert)
	return err
}

// DirectoryResyncDone is domain.DirectoryResyncRepository.DirectoryResyncDone.
func (s *PostgresStore) DirectoryResyncDone(ctx context.Context, provider string) (bool, error) {
	return changed(s.db.ExecContext(ctx, `UPDATE directory_resyncs SET alert = '', alerted_at = NULL WHERE identity_provider = $1 AND alert <> ''`, provider))
}

func changed(res sql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// memoryResync is a row of directory_resyncs.
type memoryResync struct {
	next      time.Time
	alert     string
	alertedAt time.Time
}

// DirectoryAccounts is domain.DirectoryResyncRepository.DirectoryAccounts.
func (s *InMemoryStore) DirectoryAccounts(_ context.Context, provider string) ([]domain.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.User
	for _, u := range s.byID {
		if u.IdentitySource == domain.SourceLDAP && u.IdentityProvider == provider && u.ExternalSubject != "" {
			out = append(out, *copyUser(u))
		}
	}
	return out, nil
}

// RevokeDirectoryAccount is domain.DirectoryResyncRepository.RevokeDirectoryAccount.
func (s *InMemoryStore) RevokeDirectoryAccount(_ context.Context, id string, expected []string, owed domain.AuditEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.byID[id]
	if !ok {
		return ErrUserNotFound
	}
	if !sameRoles(u.Roles, expected) {
		return domain.ErrUserChanged
	}
	u.Roles = nil
	u.TokenEpoch++
	s.endAccess(id, owed)
	return nil
}

// ClaimDirectoryResync is domain.DirectoryResyncRepository.ClaimDirectoryResync.
func (s *InMemoryStore) ClaimDirectoryResync(_ context.Context, provider string, every time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now, r := time.Now(), s.resyncs[provider]
	if r.next.After(now) && !r.next.After(now.Add(every)) {
		return false, nil
	}
	r.next = now.Add(every)
	s.resyncs[provider] = r
	return true, nil
}

// DirectoryResyncFailed is domain.DirectoryResyncRepository.DirectoryResyncFailed.
func (s *InMemoryStore) DirectoryResyncFailed(_ context.Context, provider, alert string, retry, repeat time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now, r := time.Now(), s.resyncs[provider]
	r.next = now.Add(retry)
	s.resyncs[provider] = r
	return alert != "" && (r.alert != alert || !r.alertedAt.After(now.Add(-repeat))), nil
}

// DirectoryResyncAlerted is domain.DirectoryResyncRepository.DirectoryResyncAlerted.
func (s *InMemoryStore) DirectoryResyncAlerted(_ context.Context, provider, alert string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.resyncs[provider]
	r.alert, r.alertedAt = alert, time.Now()
	s.resyncs[provider] = r
	return nil
}

// DirectoryResyncDone is domain.DirectoryResyncRepository.DirectoryResyncDone.
func (s *InMemoryStore) DirectoryResyncDone(_ context.Context, provider string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.resyncs[provider]
	was := r.alert != ""
	r.alert, r.alertedAt = "", time.Time{}
	s.resyncs[provider] = r
	return was, nil
}
