// Package infrastructure — this file implements domain.PolicyRepository
// against a real PostgreSQL database (github.com/lib/pq — hosted directly
// on GitHub, no vanity-import resolution needed, unlike golang.org/x/*;
// see /NOTES_SANDBOX.md). Mirrors
// services/vault/password-vault/internal/infrastructure/postgres_store.go.
package infrastructure

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"time"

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

// Create is domain.PolicyRepository.Create.
func (s *PostgresStore) Create(ctx context.Context, p *domain.Policy, recorded func() error) error {
	return s.create(ctx, p, func(*sql.Tx) error { return recorded() })
}

// CreateOwing is domain.PolicyRepository.CreateOwing.
func (s *PostgresStore) CreateOwing(ctx context.Context, p *domain.Policy, owed domain.AuditEvent) error {
	details, err := json.Marshal(owed.Details)
	if err != nil {
		return err
	}
	return s.create(ctx, p, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO authorization_audit_owed (actor_id, action, resource_type, resource_id, details) VALUES ($1, $2, $3, $4, $5)`,
			owed.ActorID, owed.Action, owed.ResourceType, owed.ResourceID, details)
		return err
	})
}

// NextOwedAudit is domain.PolicyRepository.NextOwedAudit. One that is refused comes due again behind
// the others: it does not hold them back.
func (s *PostgresStore) NextOwedAudit(ctx context.Context, lease time.Duration) (domain.AuditEvent, bool, error) {
	var e domain.AuditEvent
	var details []byte
	err := s.db.QueryRowContext(ctx, `
		UPDATE authorization_audit_owed SET next_attempt_at = now() + make_interval(secs => $1)
		WHERE seq = (
			SELECT seq FROM authorization_audit_owed WHERE next_attempt_at <= now()
			ORDER BY next_attempt_at, seq LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING seq, actor_id, action, resource_type, resource_id, details`, lease.Seconds()).
		Scan(&e.Seq, &e.ActorID, &e.Action, &e.ResourceType, &e.ResourceID, &details)
	if errors.Is(err, sql.ErrNoRows) {
		return e, false, nil
	}
	if err != nil {
		return e, false, err
	}
	return e, true, json.Unmarshal(details, &e.Details)
}

// OwedAuditSent is domain.PolicyRepository.OwedAuditSent.
func (s *PostgresStore) OwedAuditSent(ctx context.Context, seq int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM authorization_audit_owed WHERE seq = $1`, seq)
	return err
}

// create writes a policy, for a deny its event for the Session Broker, then what audited does, in one
// transaction. An allow takes nothing from anybody: the Broker is not told.
func (s *PostgresStore) create(ctx context.Context, p *domain.Policy, audited func(*sql.Tx) error) error {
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
	if err := audited(tx); err != nil {
		return err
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

// All is domain.PolicyRepository.All.
func (s *PostgresStore) All(ctx context.Context) ([]*domain.Policy, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, role, resource_pattern, action_pattern, effect, created_by, created_at FROM policies`)
	if err != nil {
		return nil, err
	}
	return scanPolicies(rows)
}

// List is domain.PolicyRepository.List: the count and the page are of one snapshot. Its order is that
// of the bytes, whatever the database's language is.
func (s *PostgresStore) List(ctx context.Context, filter domain.PolicyFilter, limit, offset int) ([]*domain.Policy, int, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = tx.Rollback() }()
	const kept = ` FROM policies WHERE ($1 = '' OR role = $1) AND ($2 = '' OR effect = $2)`
	var total int
	if err := tx.QueryRowContext(ctx, `SELECT count(*)`+kept, filter.Role, string(filter.Effect)).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT id, name, role, resource_pattern, action_pattern, effect, created_by, created_at`+kept+`
		ORDER BY role COLLATE "C", resource_pattern COLLATE "C", action_pattern COLLATE "C", effect COLLATE "C" LIMIT $3 OFFSET $4`,
		filter.Role, string(filter.Effect), limit, offset)
	if err != nil {
		return nil, 0, err
	}
	items, err := scanPolicies(rows)
	return items, total, err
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
