// Package infrastructure — this file implements domain.PolicyRepository
// against a real PostgreSQL database (github.com/lib/pq — hosted directly
// on GitHub, no vanity-import resolution needed, unlike golang.org/x/*;
// see /NOTES_SANDBOX.md). Mirrors
// services/vault/password-vault/internal/infrastructure/postgres_store.go.
package infrastructure

import (
	"context"
	"database/sql"
	"errors"
	"log"

	"github.com/lib/pq"

	"github.com/openbastion/openbastion/pkg/accesschange"
	"github.com/openbastion/openbastion/pkg/dbpool"
	"github.com/openbastion/openbastion/pkg/migrate"
	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
	"github.com/openbastion/openbastion/services/access/authorization/migrations"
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
	res, err := migrate.Apply(ctx, db, "authorization", migrations.Files)
	if err != nil {
		db.Close()
		return nil, err
	}
	res.Log("authorization", log.Printf)
	return db, nil
}

type PostgresStore struct {
	db *sql.DB
}

func NewPostgresStore(db *sql.DB) *PostgresStore {
	return &PostgresStore{db: db}
}

// Changes is the outbox of the policies that may take a right away (ADR-0223 §4).
var Changes = accesschange.NewOutbox("authorization_access_changes", accesschange.Policy)

// Create writes a deny and its event for the Session Broker in one transaction. An allow takes nothing
// from anybody: it has no event.
func (s *PostgresStore) Create(ctx context.Context, p *domain.Policy) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `
		INSERT INTO policies (id, name, role, resource_pattern, action_pattern, effect, created_by, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, now())`,
		p.ID, p.Name, p.Role, p.ResourcePattern, p.ActionPattern, string(p.Effect), p.CreatedBy)
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && pqErr.Code == "23505" { // unique_violation
		return domain.ErrAlreadyExists
	}
	if err != nil {
		return err
	}
	if p.Effect == domain.EffectDeny {
		if err := Changes.Add(ctx, tx, p.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ForRoles uses pq.Array so a single query covers every role in roles,
// rather than one round trip per role — ForRoles is on CheckAccess's hot
// path (docs/architecture/data-architecture.md §3), called on essentially every write and session request
// in the system.
func (s *PostgresStore) ForRoles(ctx context.Context, roles []string) ([]*domain.Policy, error) {
	if len(roles) == 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, role, resource_pattern, action_pattern, effect, created_by, created_at
		FROM policies WHERE role = ANY($1)`, pq.Array(roles))
	if err != nil {
		return nil, err
	}
	return scanPolicies(rows)
}

// WildcardAllows reads every allow whose resource pattern ends with "*" ("*" is not special to
// LIKE). Read once at startup (ADR-0191), so a sequential scan is acceptable.
func (s *PostgresStore) WildcardAllows(ctx context.Context) ([]*domain.Policy, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, role, resource_pattern, action_pattern, effect, created_by, created_at
		FROM policies WHERE effect = 'allow' AND resource_pattern LIKE '%*'`)
	if err != nil {
		return nil, err
	}
	return scanPolicies(rows)
}

func scanPolicies(rows *sql.Rows) ([]*domain.Policy, error) {
	defer rows.Close()
	var out []*domain.Policy
	for rows.Next() {
		var p domain.Policy
		var effect string
		var createdBy sql.NullString
		if err := rows.Scan(&p.ID, &p.Name, &p.Role, &p.ResourcePattern, &p.ActionPattern, &effect, &createdBy, &p.CreatedAt); err != nil {
			return nil, err
		}
		p.Effect = domain.Effect(effect)
		if createdBy.Valid {
			p.CreatedBy = createdBy.String
		}
		out = append(out, &p)
	}
	return out, rows.Err()
}

// Count backs AuthorizationService.BootstrapAdminPolicy — it must see the
// true, current row count, including rows written by another process
// against the same database, which is exactly why this is a real COUNT(*)
// and not anything cached.
func (s *PostgresStore) Count(ctx context.Context) (int, error) {
	var n int
	row := s.db.QueryRowContext(ctx, `SELECT count(*) FROM policies`)
	if err := row.Scan(&n); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, nil
		}
		return 0, err
	}
	return n, nil
}
