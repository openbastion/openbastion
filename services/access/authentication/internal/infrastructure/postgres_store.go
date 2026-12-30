// Package infrastructure — this file implements domain.UserRepository
// against a real PostgreSQL database (github.com/lib/pq — hosted
// directly on GitHub, no vanity-import resolution needed, unlike
// golang.org/x/*; see /NOTES_SANDBOX.md). Mirrors
// services/vault/password-vault/internal/infrastructure/postgres_store.go
// and services/access/authorization/internal/infrastructure/postgres_store.go.
package infrastructure

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"slices"

	"github.com/lib/pq"

	"github.com/openbastion/openbastion/pkg/accesschange"
	"github.com/openbastion/openbastion/pkg/dbpool"
	"github.com/openbastion/openbastion/pkg/migrate"
	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
	"github.com/openbastion/openbastion/services/access/authentication/migrations"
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
	res, err := migrate.Apply(ctx, db, "authentication", migrations.Files)
	if err != nil {
		db.Close()
		return nil, err
	}
	res.Log("authentication", log.Printf)
	return db, nil
}

type PostgresStore struct {
	db *sql.DB
}

func NewPostgresStore(db *sql.DB) *PostgresStore {
	return &PostgresStore{db: db}
}

// Create returns the exact same sentinel ErrUsernameTaken that
// InMemoryStore returns (defined once, in memory_store.go, and shared by
// both implementations of this package) — a caller must see identical
// behavior regardless of which storage engine is wired in, which is
// exactly what let the real bugs documented in NOTES_SANDBOX.md surface
// as test failures instead of silent divergence.
func (s *PostgresStore) Create(ctx context.Context, u *domain.User) error {
	roles := u.Roles
	if roles == nil {
		// pq.Array(nil) serializes a nil []string as SQL NULL, not as an
		// empty array — and the roles column is NOT NULL DEFAULT '{}'
		// (001_init.sql). InMemoryStore has no such constraint and
		// happily stores a nil slice, so a user created with no roles
		// yet (a legitimate case: an account pending a role grant)
		// compiled and passed every in-memory test, then failed outright
		// the first time it ran against a real database — exactly the
		// class of bug NOTES_SANDBOX.md already documents twice over for
		// this project. Normalizing to a non-nil, empty slice here keeps
		// Create's behavior identical across both storage engines.
		roles = []string{}
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO users (id, username, display_name, password_hash, roles, identity_source, identity_provider, external_subject, disabled_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		u.ID, u.Username, u.DisplayName, u.PasswordHash, pq.Array(roles), sourceOrLocal(u.IdentitySource), u.IdentityProvider, u.ExternalSubject, u.DisabledAt)
	if err != nil {
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23505" { // unique_violation
			return ErrUsernameTaken
		}
		return err
	}
	return nil
}

func (s *PostgresStore) GetByUsername(ctx context.Context, username string) (*domain.User, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, username, display_name, password_hash, roles, identity_source, identity_provider, external_subject, disabled_at, token_epoch
		FROM users WHERE username = $1`, username)
	return scanUser(row)
}

func (s *PostgresStore) GetByID(ctx context.Context, id string) (*domain.User, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, username, display_name, password_hash, roles, identity_source, identity_provider, external_subject, disabled_at, token_epoch
		FROM users WHERE id = $1`, id)
	return scanUser(row)
}

// GetActiveDisplayNames resolves a bounded ID set in one SQL query. Only the two public
// projection columns are selected; unknown, disabled, and nameless users are omitted.
func (s *PostgresStore) GetActiveDisplayNames(ctx context.Context, ids []string) ([]domain.UserDisplayName, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, display_name
		FROM users
		WHERE id = ANY($1) AND disabled_at IS NULL AND btrim(display_name) <> ''`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.UserDisplayName, 0, len(ids))
	for rows.Next() {
		var item domain.UserDisplayName
		if err := rows.Scan(&item.ID, &item.DisplayName); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func scanUser(row interface{ Scan(...any) error }) (*domain.User, error) {
	var u domain.User
	var disabledAt sql.NullTime
	if err := row.Scan(&u.ID, &u.Username, &u.DisplayName, &u.PasswordHash, pq.Array(&u.Roles), &u.IdentitySource, &u.IdentityProvider, &u.ExternalSubject, &disabledAt, &u.TokenEpoch); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrUserNotFound
		}
		return nil, err
	}
	if disabledAt.Valid {
		value := disabledAt.Time.UTC()
		u.DisabledAt = &value
	}
	return &u, nil
}

func sourceOrLocal(s string) string {
	if s == "" {
		return domain.SourceLocal
	}
	return s
}

// GetByExternalSubject is domain.UserRepository.GetByExternalSubject.
func (s *PostgresStore) GetByExternalSubject(ctx context.Context, source, provider, subject string) (*domain.User, error) {
	if subject == "" {
		return nil, ErrUserNotFound
	}
	row := s.db.QueryRowContext(ctx, `
		SELECT id, username, display_name, password_hash, roles, identity_source, identity_provider, external_subject, disabled_at, token_epoch
		FROM users WHERE identity_source = $1 AND identity_provider = $2 AND external_subject = $3`, source, provider, subject)
	return scanUser(row)
}

// CountExternalAccounts counts the accounts of source kept under provider (ADR-0076): at start, the
// accounts made before that no entry adopts are said.
func (s *PostgresStore) CountExternalAccounts(ctx context.Context, source, provider string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE identity_source = $1 AND identity_provider = $2 AND external_subject <> ''`, source, provider).Scan(&n)
	return n, err
}

// Changes is the outbox of the users whose roles changed (ADR-0223 §4), or who were disabled (ADR-0229).
var Changes = accesschange.NewOutbox("authentication_access_changes", accesschange.User)

// UpdateIdentity is domain.UserRepository.UpdateIdentity. Roles that are not those of before have an
// event for the Session Broker, in the same transaction: a role gained counts too, since a policy may
// deny it something.
func (s *PostgresStore) UpdateIdentity(ctx context.Context, id, displayName string, roles []string) error {
	if roles == nil {
		roles = []string{}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var before []string
	err = tx.QueryRowContext(ctx, `SELECT roles FROM users WHERE id = $1 FOR UPDATE`, id).Scan(pq.Array(&before))
	if errors.Is(err, sql.ErrNoRows) {
		return ErrUserNotFound
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET display_name = $2, roles = $3 WHERE id = $1`, id, displayName, pq.Array(roles)); err != nil {
		return err
	}
	if !sameRoles(before, roles) {
		if err := Changes.Add(ctx, tx, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// sameRoles compares two sets: the order and the repetitions of a provider's groups are not a change.
func sameRoles(a, b []string) bool {
	set := func(roles []string) []string {
		roles = slices.Clone(roles)
		slices.Sort(roles)
		return slices.Compact(roles)
	}
	return slices.Equal(set(a), set(b))
}

// SaveAttempt is domain.LoginAttemptRepository.SaveAttempt. It also drops the attempts past
// their end: they can never be taken.
func (s *PostgresStore) SaveAttempt(ctx context.Context, a domain.LoginAttempt) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM oidc_login_attempts WHERE expires_at < now() - interval '1 hour'`); err != nil {
		return err
	}
	application := a.Application
	if application == "" {
		application = "admin-ui"
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO oidc_login_attempts (state, verifier, nonce, provider, application, browser_challenge, expires_at) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		a.State, a.Verifier, a.Nonce, a.Provider, application, a.BrowserChallenge, a.ExpiresAt)
	return err
}

// TakeAttempt is domain.LoginAttemptRepository.TakeAttempt: one DELETE … RETURNING, so that
// of two callbacks with the same state, one at most gets it — whichever replica they reach.
func (s *PostgresStore) TakeAttempt(ctx context.Context, state string) (domain.LoginAttempt, error) {
	var a domain.LoginAttempt
	err := s.db.QueryRowContext(ctx, `DELETE FROM oidc_login_attempts WHERE state = $1 RETURNING state, verifier, nonce, provider, application, browser_challenge, expires_at`, state).
		Scan(&a.State, &a.Verifier, &a.Nonce, &a.Provider, &a.Application, &a.BrowserChallenge, &a.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return a, domain.ErrAttemptNotFound
	}
	return a, err
}
