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
	"sync"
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

// inForce is every policy in force, as one table: those with conditions are apart, out of sight of an
// earlier version of this service, which would grant without them (ADR-0236 §17).
const inForce = `(
		SELECT id, name, role, resource_pattern, action_pattern, effect, created_by, created_at, '' AS conditions FROM policies
		UNION ALL
		SELECT id, name, role, resource_pattern, action_pattern, effect, created_by, created_at, conditions FROM policies_conditional) AS p`

const policyColumns = `id, name, role, resource_pattern, action_pattern, effect, created_by, created_at, conditions`

// Create is domain.PolicyRepository.Create.
func (s *PostgresStore) Create(ctx context.Context, p *domain.Policy, recorded func() error) error {
	return s.create(ctx, p, nil, func(*sql.Tx) error { return recorded() })
}

// CreateOwing is domain.PolicyRepository.CreateOwing.
func (s *PostgresStore) CreateOwing(ctx context.Context, p *domain.Policy, owed domain.AuditEvent, guard domain.Guard) error {
	return s.create(ctx, p, guard, owes(ctx, owed))
}

// Withdraw is domain.PolicyRepository.Withdraw.
func (s *PostgresStore) Withdraw(ctx context.Context, w domain.Withdrawal, guard domain.Guard, recorded func() error) error {
	return s.withdraw(ctx, w, guard, func(*sql.Tx) error { return recorded() })
}

// WithdrawOwing is domain.PolicyRepository.WithdrawOwing.
func (s *PostgresStore) WithdrawOwing(ctx context.Context, w domain.Withdrawal, guard domain.Guard, owed domain.AuditEvent) error {
	return s.withdraw(ctx, w, guard, owes(ctx, owed))
}

// owes writes e among the owed events, in the transaction of its change.
func owes(ctx context.Context, e domain.AuditEvent) func(*sql.Tx) error {
	return func(tx *sql.Tx) error {
		details, err := json.Marshal(e.Details)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO authorization_audit_owed (actor_id, action, resource_type, resource_id, details) VALUES ($1, $2, $3, $4, $5)`,
			e.ActorID, e.Action, e.ResourceType, e.ResourceID, details)
		return err
	}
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

// rightsLock is the advisory lock of what may leave nobody able to administer the policies. It is of
// one database, as this service's tables are.
const rightsLock = 0x6f62_617a_0231

// guarded asks guard on the policies in force, behind rightsLock, which the transaction holds to its
// end. READ COMMITTED: the reading comes after the lock, so it sees what the one before committed.
func guarded(ctx context.Context, tx *sql.Tx, guard domain.Guard) error {
	if guard == nil {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, int64(rightsLock)); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+policyColumns+` FROM `+inForce)
	if err != nil {
		return err
	}
	policies, err := scanPolicies(rows)
	if err != nil {
		return err
	}
	return guard(policies)
}

// withdraw moves a policy to policies_withdrawn, which no decision reads, then for an allow writes its
// event for the Session Broker, then does what audited does, in one transaction. A deny that goes takes
// nothing from anybody: the Broker is not told.
func (s *PostgresStore) withdraw(ctx context.Context, w domain.Withdrawal, guard domain.Guard, audited func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := guarded(ctx, tx, guard); err != nil {
		return err
	}
	var effect string
	err = tx.QueryRowContext(ctx, `
		WITH gone AS (
			DELETE FROM policies WHERE id = $1
			RETURNING id, name, role, resource_pattern, action_pattern, effect, created_by, created_at, '' AS conditions),
		conditional AS (
			DELETE FROM policies_conditional WHERE id = $1
			RETURNING id, name, role, resource_pattern, action_pattern, effect, created_by, created_at, conditions)
		INSERT INTO policies_withdrawn (`+policyColumns+`, withdrawn_by, reason)
		SELECT `+policyColumns+`, $2, $3 FROM (SELECT * FROM gone UNION ALL SELECT * FROM conditional) AS p
		RETURNING effect`, w.PolicyID, w.By, w.Reason).Scan(&effect)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ErrNoSuchPolicy
	}
	if err != nil {
		return err
	}
	if effect == string(domain.EffectAllow) {
		if err := Changes.Add(ctx, tx, w.PolicyID); err != nil {
			return err
		}
	}
	if err := audited(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// create writes a policy, for a deny its event for the Session Broker, then what audited does, in one
// transaction. An allow takes nothing from anybody: the Broker is not told.
func (s *PostgresStore) create(ctx context.Context, p *domain.Policy, guard domain.Guard, audited func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := guarded(ctx, tx, guard); err != nil {
		return err
	}
	if p.Conditions == nil {
		_, err = tx.ExecContext(ctx, `
			INSERT INTO policies (id, name, role, resource_pattern, action_pattern, effect, created_by, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, now())`,
			p.ID, p.Name, p.Role, p.ResourcePattern, p.ActionPattern, string(p.Effect), p.CreatedBy)
	} else {
		_, err = tx.ExecContext(ctx, `
			INSERT INTO policies_conditional (id, name, role, resource_pattern, action_pattern, effect, created_by, created_at, conditions)
			VALUES ($1, $2, $3, $4, $5, $6, $7, now(), $8)`,
			p.ID, p.Name, p.Role, p.ResourcePattern, p.ActionPattern, string(p.Effect), p.CreatedBy, p.Conditions.Canonical())
	}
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
		SELECT `+policyColumns+` FROM `+inForce+` WHERE role = ANY($1)`, pq.Array(roles))
	if err != nil {
		return nil, err
	}
	return scanPolicies(rows)
}

// All is domain.PolicyRepository.All.
func (s *PostgresStore) All(ctx context.Context) ([]*domain.Policy, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+policyColumns+` FROM `+inForce)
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
	const kept = ` FROM ` + inForce + ` WHERE ($1 = '' OR role = $1) AND ($2 = '' OR effect = $2)`
	var total int
	if err := tx.QueryRowContext(ctx, `SELECT count(*)`+kept, filter.Role, string(filter.Effect)).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT `+policyColumns+kept+`
		ORDER BY role COLLATE "C", resource_pattern COLLATE "C", action_pattern COLLATE "C", effect COLLATE "C", conditions COLLATE "C" LIMIT $3 OFFSET $4`,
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
		SELECT `+policyColumns+` FROM `+inForce+` WHERE effect = 'allow' AND resource_pattern LIKE '%*'`)
	if err != nil {
		return nil, err
	}
	return scanPolicies(rows)
}

// unreadable says once that a stored condition cannot be used: policies are read at every decision.
var unreadable sync.Once

func scanPolicies(rows *sql.Rows) ([]*domain.Policy, error) {
	defer rows.Close()
	var out []*domain.Policy
	for rows.Next() {
		var p domain.Policy
		var effect, conditions string
		var createdBy sql.NullString
		if err := rows.Scan(&p.ID, &p.Name, &p.Role, &p.ResourcePattern, &p.ActionPattern, &effect, &createdBy, &p.CreatedAt, &conditions); err != nil {
			return nil, err
		}
		p.Effect = domain.Effect(effect)
		p.Conditions = domain.ReadConditions([]byte(conditions))
		if err := p.Conditions.Check(); err != nil {
			unreadable.Do(func() {
				log.Printf("authorization: WARNING policy %q (id %s) grants nothing: %v (ADR-0236; said once)", p.Name, p.ID, err)
			})
		}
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
	row := s.db.QueryRowContext(ctx, `SELECT count(*) FROM `+inForce)
	if err := row.Scan(&n); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, nil
		}
		return 0, err
	}
	return n, nil
}
