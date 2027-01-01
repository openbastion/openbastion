// Package infrastructure stores the sites and the agents, and calls the Authorization and Audit services.
package infrastructure

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"time"

	"github.com/lib/pq"

	"github.com/openbastion/openbastion/pkg/dbpool"
	"github.com/openbastion/openbastion/pkg/migrate"
	"github.com/openbastion/openbastion/services/proxy/agent-control/internal/domain"
	"github.com/openbastion/openbastion/services/proxy/agent-control/migrations"
)

// instanceAlive is how long an instance counts as running after it last said so: three of its beats.
const instanceAlive = "15 seconds"

// PostgresStore implements domain.Store.
type PostgresStore struct{ db *sql.DB }

// OpenPostgres connects and applies the migrations.
func OpenPostgres(ctx context.Context, dsn string, config dbpool.Config) (*PostgresStore, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	cfg, err := pq.NewConfig(dsn)
	if err != nil {
		return nil, err
	}
	if cfg.ConnectTimeout <= 0 {
		cfg.ConnectTimeout = 10 * time.Second
	}
	connector, err := pq.NewConnectorConfig(cfg)
	if err != nil {
		return nil, err
	}
	db := sql.OpenDB(connector)
	if err := dbpool.Configure(db, config); err != nil {
		_ = db.Close()
		return nil, err
	}
	result, err := migrate.Apply(ctx, db, "agent-control", migrations.Files)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	result.Log("agent-control", log.Printf)
	return &PostgresStore{db: db}, nil
}

func (s *PostgresStore) Close() error { return s.db.Close() }

// constraint is the unique index a write went against, "" for another error.
func constraint(err error) string {
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && pqErr.Code == "23505" {
		return pqErr.Constraint
	}
	return ""
}

func (s *PostgresStore) CreateSite(ctx context.Context, site domain.Site) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO agent_sites (name, description, created_by, created_at) VALUES ($1, $2, $3, $4)`,
		site.Name, site.Description, site.CreatedBy, site.CreatedAt)
	if constraint(err) != "" {
		return domain.ErrAlreadyExists
	}
	return err
}

func (s *PostgresStore) Site(ctx context.Context, name string) (domain.Site, error) {
	site := domain.Site{Name: name}
	err := s.db.QueryRowContext(ctx, `SELECT description, created_by, created_at FROM agent_sites WHERE name = $1`, name).
		Scan(&site.Description, &site.CreatedBy, &site.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Site{}, domain.ErrNotFound
	}
	return site, err
}

func (s *PostgresStore) Sites(ctx context.Context) ([]domain.Site, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name, description, created_by, created_at FROM agent_sites ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Site
	for rows.Next() {
		var site domain.Site
		if err := rows.Scan(&site.Name, &site.Description, &site.CreatedBy, &site.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, site)
	}
	return out, rows.Err()
}

func (s *PostgresStore) DeclareAgent(ctx context.Context, a domain.Agent, limit int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// The site's row is held: two declarations at once do not each count without the other.
	if err := tx.QueryRowContext(ctx, `SELECT name FROM agent_sites WHERE name = $1 FOR UPDATE`, a.Site).Scan(new(string)); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.ErrNotFound
		}
		return err
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM agents WHERE site = $1 AND revoked_at IS NULL`, a.Site).Scan(&n); err != nil {
		return err
	}
	if n >= limit {
		return domain.ErrTooManyAgents
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO agents (id, site, name, token_sha256, token_expires_at, created_by, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		a.ID, a.Site, a.Name, a.TokenSHA256, a.TokenExpiresAt, a.CreatedBy, a.CreatedAt); err != nil {
		if constraint(err) == "uq_agents_site_name" {
			return domain.ErrAlreadyExists
		}
		return err
	}
	return tx.Commit()
}

const agentColumns = `id, site, name, key_sha256, token_sha256, token_expires_at, created_by, created_at, enrolled_at, revoked_by, revoked_at`

func scanAgent(scan func(...any) error) (domain.Agent, error) {
	var a domain.Agent
	var expires, enrolled, revoked sql.NullTime
	err := scan(&a.ID, &a.Site, &a.Name, &a.KeySHA256, &a.TokenSHA256, &expires, &a.CreatedBy, &a.CreatedAt, &enrolled, &a.RevokedBy, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return a, domain.ErrNotFound
	}
	a.TokenExpiresAt = expires.Time
	if enrolled.Valid {
		a.EnrolledAt = &enrolled.Time
	}
	if revoked.Valid {
		a.RevokedAt = &revoked.Time
	}
	return a, err
}

func (s *PostgresStore) Agent(ctx context.Context, site, name string) (domain.Agent, error) {
	return scanAgent(s.db.QueryRowContext(ctx, `SELECT `+agentColumns+` FROM agents WHERE site = $1 AND name = $2 AND revoked_at IS NULL`, site, name).Scan)
}

func (s *PostgresStore) AgentByToken(ctx context.Context, token string) (domain.Agent, error) {
	return scanAgent(s.db.QueryRowContext(ctx, `SELECT `+agentColumns+` FROM agents WHERE token_sha256 = $1 AND token_sha256 <> '' AND revoked_at IS NULL`, token).Scan)
}

func (s *PostgresStore) Agents(ctx context.Context) ([]domain.Agent, error) {
	return s.agents(ctx, `SELECT `+agentColumns+` FROM agents ORDER BY site, name, created_at`)
}

func (s *PostgresStore) Enrolled(ctx context.Context) ([]domain.Agent, error) {
	return s.agents(ctx, `SELECT `+agentColumns+` FROM agents WHERE key_sha256 <> '' AND revoked_at IS NULL`)
}

func (s *PostgresStore) agents(ctx context.Context, query string) ([]domain.Agent, error) {
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Agent
	for rows.Next() {
		a, err := scanAgent(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// changed is what an UPDATE that had to find a row came to.
func changed(result sql.Result, err, none error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return none
	}
	return err
}

func (s *PostgresStore) ReplaceToken(ctx context.Context, id, token string, expiresAt time.Time) error {
	result, err := s.db.ExecContext(ctx, `UPDATE agents SET token_sha256 = $2, token_expires_at = $3 WHERE id = $1 AND key_sha256 = '' AND revoked_at IS NULL`, id, token, expiresAt)
	return changed(result, err, domain.ErrAlreadyIn)
}

func (s *PostgresStore) Enrol(ctx context.Context, id, token, key string) error {
	result, err := s.db.ExecContext(ctx, `
		UPDATE agents SET key_sha256 = $3, token_sha256 = '', enrolled_at = now()
		WHERE id = $1 AND token_sha256 = $2 AND token_sha256 <> '' AND token_expires_at > now() AND key_sha256 = '' AND revoked_at IS NULL`, id, token, key)
	if constraint(err) == "uq_agents_key" {
		return domain.ErrKeyTaken
	}
	return changed(result, err, domain.ErrBadToken)
}

func (s *PostgresStore) Revoke(ctx context.Context, id, by string) error {
	result, err := s.db.ExecContext(ctx, `UPDATE agents SET revoked_at = now(), revoked_by = $2, token_sha256 = '' WHERE id = $1 AND revoked_at IS NULL`, id, by)
	return changed(result, err, domain.ErrNotFound)
}

func (s *PostgresStore) MayConnect(ctx context.Context, id string) (may bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM agents WHERE id = $1 AND key_sha256 <> '' AND revoked_at IS NULL)`, id).Scan(&may)
	return may, err
}

func (s *PostgresStore) Beat(ctx context.Context, instance string, connected []domain.Presence) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO agent_control_instances (name, seen_at) VALUES ($1, now()) ON CONFLICT (name) DO UPDATE SET seen_at = now()`, instance); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM agent_presence WHERE instance = $1`, instance); err != nil {
		return 0, err
	}
	for _, p := range connected {
		if _, err := tx.ExecContext(ctx, `INSERT INTO agent_presence (instance, agent_id, waiting, tunnels, version, arch, since) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			instance, p.AgentID, p.Waiting, p.Tunnels, p.Version, p.Arch, p.Since); err != nil {
			return 0, err
		}
	}
	// An instance that never said it stopped is forgotten.
	if _, err := tx.ExecContext(ctx, `DELETE FROM agent_control_instances WHERE seen_at < now() - interval '1 hour'`); err != nil {
		return 0, err
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM agent_control_instances WHERE seen_at > now() - interval '`+instanceAlive+`'`).Scan(&n); err != nil {
		return 0, err
	}
	return n, tx.Commit()
}

func (s *PostgresStore) Leave(ctx context.Context, instance string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM agent_control_instances WHERE name = $1`, instance)
	return err
}

func (s *PostgresStore) Connected(ctx context.Context) ([]domain.Presence, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT p.instance, p.agent_id, p.waiting, p.tunnels, p.version, p.arch, p.since
		FROM agent_presence p JOIN agent_control_instances i ON i.name = p.instance
		WHERE i.seen_at > now() - interval '`+instanceAlive+`' ORDER BY p.agent_id, p.instance`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Presence
	for rows.Next() {
		var p domain.Presence
		if err := rows.Scan(&p.Instance, &p.AgentID, &p.Waiting, &p.Tunnels, &p.Version, &p.Arch, &p.Since); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// The sites with an enrolled agent, and those with one that is connected to an instance that runs.
const (
	sitesInUse     = `SELECT site FROM agents WHERE key_sha256 <> '' AND revoked_at IS NULL`
	sitesConnected = `SELECT a.site FROM agent_presence p
		JOIN agent_control_instances i ON i.name = p.instance AND i.seen_at > now() - interval '` + instanceAlive + `'
		JOIN agents a ON a.id = p.agent_id AND a.revoked_at IS NULL`
)

func (s *PostgresStore) WatchSites(ctx context.Context, after time.Duration, tell func(domain.Outage) error) error {
	if _, err := s.db.ExecContext(ctx, `INSERT INTO agent_site_outages (site) SELECT DISTINCT site FROM agents
		WHERE site IN (`+sitesInUse+`) AND site NOT IN (`+sitesConnected+`) ON CONFLICT (site) DO NOTHING`); err != nil {
		return err
	}
	// Nothing to say of a site that came back before the alert, nor of one whose agents were all revoked.
	if _, err := s.db.ExecContext(ctx, `DELETE FROM agent_site_outages
		WHERE (NOT told AND site IN (`+sitesConnected+`)) OR site NOT IN (`+sitesInUse+`)`); err != nil {
		return err
	}
	for {
		said, err := s.tellOne(ctx, after, tell)
		if err != nil || !said {
			return err
		}
	}
}

// tellOne holds the row of one site while it is told: another instance passes over it.
func (s *PostgresStore) tellOne(ctx context.Context, after time.Duration, tell func(domain.Outage) error) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var o domain.Outage
	err = tx.QueryRowContext(ctx, `SELECT site, since, told FROM agent_site_outages
		WHERE (told AND site IN (`+sitesConnected+`))
		   OR (NOT told AND $1::float8 > 0 AND since <= now() - $1::float8 * interval '1 second' AND site NOT IN (`+sitesConnected+`))
		ORDER BY since LIMIT 1 FOR UPDATE SKIP LOCKED`, after.Seconds()).Scan(&o.Site, &o.Since, &o.Over)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := tell(o); err != nil {
		return false, err
	}
	change := `UPDATE agent_site_outages SET told = true WHERE site = $1`
	if o.Over {
		change = `DELETE FROM agent_site_outages WHERE site = $1`
	}
	if _, err := tx.ExecContext(ctx, change, o.Site); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func (s *PostgresStore) Down(ctx context.Context) (map[string]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT site, since FROM agent_site_outages WHERE site IN (`+sitesInUse+`) AND site NOT IN (`+sitesConnected+`)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var site string
		var since time.Time
		if err := rows.Scan(&site, &since); err != nil {
			return nil, err
		}
		out[site] = since
	}
	return out, rows.Err()
}
