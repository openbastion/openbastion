package infrastructure

// domain.AccountRepository on both stores (ADR-0229 §3 and §8).

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

// gainsRole: roles has one that before does not.
func gainsRole(before, roles []string) bool {
	return slices.ContainsFunc(roles, func(r string) bool { return !slices.Contains(before, r) })
}

// expectRevision locks the account id, and is ErrUserChanged when it is no longer at revision; "" is any.
func expectRevision(ctx context.Context, tx *sql.Tx, id, revision string) error {
	u := domain.User{ID: id}
	var disabledAt sql.NullTime
	err := tx.QueryRowContext(ctx, `SELECT roles, disabled_at, token_epoch FROM users WHERE id = $1 FOR UPDATE`, id).
		Scan(pq.Array(&u.Roles), &disabledAt, &u.TokenEpoch)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrUserNotFound
	}
	if err != nil {
		return err
	}
	if disabledAt.Valid {
		u.DisabledAt = &disabledAt.Time
	}
	if revision != "" && u.Revision() != revision {
		return domain.ErrUserChanged
	}
	return nil
}

// accountFilter takes the text escaped for LIKE ($1) and the state ($2).
const accountFilter = `
	 WHERE ($1 = '' OR username ILIKE '%' || $1 || '%' OR display_name ILIKE '%' || $1 || '%')
	   AND ($2 = '' OR $2 = CASE
	       WHEN disabled_at IS NOT NULL THEN 'disabled'
	       WHEN identity_source = 'local' AND password_hash = '' THEN 'pending'
	       ELSE 'active' END)`

// SearchAccounts is domain.AccountRepository.SearchAccounts. No password hash is read.
func (s *PostgresStore) SearchAccounts(ctx context.Context, q domain.AccountSearch) ([]domain.Account, int, error) {
	text := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q.Text)
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM users`+accountFilter, text, q.State).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, username, display_name, CASE WHEN password_hash = '' THEN '' ELSE 'set' END, roles,
		       identity_source, identity_provider, external_subject, disabled_at, token_epoch
		  FROM users`+accountFilter+` ORDER BY username COLLATE "C" LIMIT $3 OFFSET $4`, text, q.State, q.Limit, q.Offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	page := []domain.Account{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, 0, err
		}
		page = append(page, domain.AccountOf(u))
	}
	return page, total, rows.Err()
}

// CreateWithActivation is domain.AccountRepository.CreateWithActivation.
func (s *PostgresStore) CreateWithActivation(ctx context.Context, u *domain.User, code domain.ActivationCode) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO users (id, username, display_name, password_hash, roles, identity_source) VALUES ($1, $2, $3, '', $4, 'local')`,
			u.ID, u.Username, u.DisplayName, pq.Array(append([]string{}, u.Roles...)))
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23505" {
			return ErrUsernameTaken
		}
		if err != nil {
			return err
		}
		return putActivationCode(ctx, tx, u.ID, code)
	})
}

// PutActivationCode is domain.AccountRepository.PutActivationCode.
func (s *PostgresStore) PutActivationCode(ctx context.Context, id, revision string, code domain.ActivationCode) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if err := expectRevision(ctx, tx, id, revision); err != nil {
			return err
		}
		return putActivationCode(ctx, tx, id, code)
	})
}

func putActivationCode(ctx context.Context, tx *sql.Tx, id string, code domain.ActivationCode) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO user_activation_codes (user_id, code_hash, expires_at) VALUES ($1, $2, $3)
		ON CONFLICT (user_id) DO UPDATE SET code_hash = EXCLUDED.code_hash, expires_at = EXCLUDED.expires_at, created_at = now()`,
		id, code.Hash, code.ExpiresAt.UTC())
	return err
}

// HasActivationCode is domain.AccountRepository.HasActivationCode.
func (s *PostgresStore) HasActivationCode(ctx context.Context, id string, hash []byte, now time.Time) (bool, error) {
	var has bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM user_activation_codes WHERE user_id = $1 AND code_hash = $2 AND expires_at > $3)`,
		id, hash, now.UTC()).Scan(&has)
	return has, err
}

// Activate is domain.AccountRepository.Activate. The account is locked first, as every other change
// of it does: two activations, or one and a disabling, follow each other.
func (s *PostgresStore) Activate(ctx context.Context, id string, hash []byte, passwordHash string, now time.Time) (bool, error) {
	done := false
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var disabled bool
		err := tx.QueryRowContext(ctx, `SELECT disabled_at IS NOT NULL FROM users WHERE id = $1 FOR UPDATE`, id).Scan(&disabled)
		if errors.Is(err, sql.ErrNoRows) || disabled {
			return nil
		}
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM user_activation_codes WHERE user_id = $1 AND code_hash = $2 AND expires_at > $3`, id, hash, now.UTC())
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = $2, token_epoch = token_epoch + 1 WHERE id = $1`, id, passwordHash); err != nil {
			return err
		}
		if err := dropWhatLetsIn(ctx, tx, id); err != nil {
			return err
		}
		done = true
		return nil
	})
	return done && err == nil, err
}

// SearchAccounts is domain.AccountRepository.SearchAccounts.
func (s *InMemoryStore) SearchAccounts(_ context.Context, q domain.AccountSearch) ([]domain.Account, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	text, found := strings.ToLower(q.Text), []domain.Account{}
	for _, u := range s.byID {
		a := domain.AccountOf(u)
		if (q.State == "" || q.State == a.State()) &&
			(strings.Contains(strings.ToLower(a.Username), text) || strings.Contains(strings.ToLower(a.DisplayName), text)) {
			found = append(found, a)
		}
	}
	slices.SortFunc(found, func(a, b domain.Account) int { return cmp.Compare(a.Username, b.Username) })
	from := min(q.Offset, len(found))
	return found[from:min(from+q.Limit, len(found))], len(found), nil
}

// CreateWithActivation is domain.AccountRepository.CreateWithActivation.
func (s *InMemoryStore) CreateWithActivation(ctx context.Context, u *domain.User, code domain.ActivationCode) error {
	if err := s.Create(ctx, u); err != nil {
		return err
	}
	return s.PutActivationCode(ctx, u.ID, "", code)
}

// PutActivationCode is domain.AccountRepository.PutActivationCode.
func (s *InMemoryStore) PutActivationCode(_ context.Context, id, revision string, code domain.ActivationCode) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.byID[id]
	if !ok {
		return ErrUserNotFound
	}
	if revision != "" && u.Revision() != revision {
		return domain.ErrUserChanged
	}
	s.activations[id] = domain.ActivationCode{Hash: bytes.Clone(code.Hash), ExpiresAt: code.ExpiresAt}
	return nil
}

func (s *InMemoryStore) hasActivationCode(id string, hash []byte, now time.Time) bool {
	c, ok := s.activations[id]
	return ok && bytes.Equal(c.Hash, hash) && now.Before(c.ExpiresAt)
}

// HasActivationCode is domain.AccountRepository.HasActivationCode.
func (s *InMemoryStore) HasActivationCode(_ context.Context, id string, hash []byte, now time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hasActivationCode(id, hash, now), nil
}

// Activate is domain.AccountRepository.Activate.
func (s *InMemoryStore) Activate(_ context.Context, id string, hash []byte, passwordHash string, now time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.byID[id]
	if !ok || u.DisabledAt != nil || !s.hasActivationCode(id, hash, now) {
		return false, nil
	}
	u.PasswordHash = passwordHash
	u.TokenEpoch++
	s.dropWhatLetsIn(id)
	return true, nil
}
