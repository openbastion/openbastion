// Package infrastructure stores the hosts and their events, and calls the Authorization and Audit services.
package infrastructure

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
	"github.com/openbastion/openbastion/pkg/dbpool"
	"github.com/openbastion/openbastion/pkg/migrate"
	"github.com/openbastion/openbastion/services/recording-audit/host-telemetry/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/host-telemetry/migrations"
)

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
	result, err := migrate.Apply(ctx, db, "host-telemetry", migrations.Files)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	result.Log("host-telemetry", log.Printf)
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

// in runs do in one transaction.
func (s *PostgresStore) in(ctx context.Context, do func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := do(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *PostgresStore) Declare(ctx context.Context, h domain.Host) error {
	addresses, err := json.Marshal(h.Addresses)
	if err != nil {
		return err
	}
	return s.in(ctx, func(tx *sql.Tx) error {
		// Two declarations at once do not each look for the address without the other.
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, migrate.LockKey("host-telemetry/declare")); err != nil {
			return err
		}
		var taken bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM monitored_hosts WHERE revoked_at IS NULL AND site = $1 AND addresses ?| $2)`,
			h.Site, pq.Array(h.Addresses)).Scan(&taken); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO monitored_hosts (id, name, site, addresses, token_sha256, token_expires_at, created_by, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
			h.ID, h.Name, h.Site, string(addresses), h.TokenSHA256, h.TokenExpiresAt, h.CreatedBy, h.CreatedAt)
		if constraint(err) == "uq_monitored_hosts_name" {
			return domain.ErrAlreadyExists
		}
		if err == nil && taken {
			return domain.ErrAddressTaken
		}
		return err
	})
}

const hostColumns = `id, name, site, addresses, key_sha256, token_sha256, token_expires_at, created_by, created_at, enrolled_at, revoked_by, revoked_at,
	last_event, last_seen_at, silent, agent_version, agent_arch, behind_seconds`

func scanHost(scan func(...any) error) (domain.Host, error) {
	var h domain.Host
	var addresses []byte
	var expires sql.NullTime
	err := scan(&h.ID, &h.Name, &h.Site, &addresses, &h.KeySHA256, &h.TokenSHA256, &expires, &h.CreatedBy, &h.CreatedAt, &h.EnrolledAt, &h.RevokedBy, &h.RevokedAt,
		&h.LastEvent, &h.LastSeenAt, &h.Silent, &h.Version, &h.Arch, &h.Behind)
	if errors.Is(err, sql.ErrNoRows) {
		return h, domain.ErrNotFound
	}
	if err != nil {
		return h, err
	}
	h.TokenExpiresAt = expires.Time
	return h, json.Unmarshal(addresses, &h.Addresses)
}

func (s *PostgresStore) Host(ctx context.Context, name string) (domain.Host, error) {
	return scanHost(s.db.QueryRowContext(ctx, `SELECT `+hostColumns+` FROM monitored_hosts WHERE name = $1 AND revoked_at IS NULL`, name).Scan)
}

func (s *PostgresStore) HostByToken(ctx context.Context, token string) (domain.Host, error) {
	return scanHost(s.db.QueryRowContext(ctx, `SELECT `+hostColumns+` FROM monitored_hosts WHERE token_sha256 = $1 AND token_sha256 <> '' AND revoked_at IS NULL`, token).Scan)
}

func (s *PostgresStore) HostByKey(ctx context.Context, key string) (domain.Host, error) {
	return scanHost(s.db.QueryRowContext(ctx, `SELECT `+hostColumns+` FROM monitored_hosts WHERE key_sha256 = $1 AND key_sha256 <> '' AND revoked_at IS NULL`, key).Scan)
}

func (s *PostgresStore) Hosts(ctx context.Context) ([]domain.Host, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+hostColumns+` FROM monitored_hosts ORDER BY name, created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Host
	for rows.Next() {
		h, err := scanHost(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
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
	result, err := s.db.ExecContext(ctx, `UPDATE monitored_hosts SET token_sha256 = $2, token_expires_at = $3 WHERE id = $1 AND key_sha256 = '' AND revoked_at IS NULL`, id, token, expiresAt)
	return changed(result, err, domain.ErrAlreadyIn)
}

func (s *PostgresStore) Enrol(ctx context.Context, id, token, key string) error {
	result, err := s.db.ExecContext(ctx, `
		UPDATE monitored_hosts SET key_sha256 = $3, token_sha256 = '', enrolled_at = now()
		WHERE id = $1 AND token_sha256 = $2 AND token_sha256 <> '' AND token_expires_at > now() AND key_sha256 = '' AND revoked_at IS NULL`, id, token, key)
	if constraint(err) == "uq_monitored_hosts_key" {
		return domain.ErrKeyTaken
	}
	return changed(result, err, domain.ErrBadToken)
}

func (s *PostgresStore) Revoke(ctx context.Context, id, by string) error {
	result, err := s.db.ExecContext(ctx, `UPDATE monitored_hosts SET revoked_at = now(), revoked_by = $2, token_sha256 = '' WHERE id = $1 AND revoked_at IS NULL`, id, by)
	return changed(result, err, domain.ErrNotFound)
}

func (s *PostgresStore) Take(ctx context.Context, id string, b hostevents.Batch, sha256 string, origin func(hostevents.Event) string) (taken domain.Taken, err error) {
	err = s.in(ctx, func(tx *sql.Tx) error {
		var lastAt, seen sql.NullTime
		var silent bool
		var budget float64
		var now time.Time
		// The host's row is held: its batches follow one another, and a revocation waits for none or comes before.
		err := tx.QueryRowContext(ctx, `
			SELECT last_event, last_batch_sha256, last_batch_at, last_seen_at, silent, clock_timestamp(),
			       least($2, budget + $3 * greatest(0, extract(epoch FROM clock_timestamp() - budget_at)::float8))
			FROM monitored_hosts WHERE id = $1 AND revoked_at IS NULL FOR UPDATE`, id, float64(domain.BudgetBurst), float64(domain.BudgetPerSecond)).
			Scan(&taken.Last, &taken.SHA256, &lastAt, &seen, &silent, &now, &budget)
		if errors.Is(err, sql.ErrNoRows) {
			return domain.ErrNotFound
		}
		if err != nil {
			return err
		}
		taken.LastAt = lastAt.Time
		cost := float64(max(1, len(b.Events)))
		if budget < cost {
			taken.Wait = time.Duration((cost - budget) / domain.BudgetPerSecond * float64(time.Second))
			return nil
		}
		alert, again := judge(b, sha256, taken.Last, taken.SHA256)
		taken.Kept = alert == nil
		if taken.Kept && !again && len(b.Events) > 0 {
			placed := place(b.Events, origin)
			if err := insert(ctx, tx, id, b.First, placed); err != nil {
				return err
			}
			if n, last := outside(placed); n > 0 {
				if err := raiseOutside(ctx, tx, id, n, outsideDetails(last, "")); err != nil {
					return err
				}
			}
			taken.Last, taken.SHA256, taken.LastAt = taken.Last+int64(len(b.Events)), sha256, now
			for _, e := range b.Events {
				if e.Kind == hostevents.KindLost {
					if err := raise(ctx, tx, id, domain.AlertLost, lossDetails(e), domain.AlertAgain); err != nil {
						return err
					}
				}
			}
		}
		if len(alert) > 0 {
			if err := raise(ctx, tx, id, domain.AlertConflict, alert, domain.AlertAgain); err != nil {
				return err
			}
		}
		// One that only asks where it is has not shown that it reads its journal.
		if taken.Kept && silent {
			if err := raise(ctx, tx, id, domain.AlertBack, map[string]string{"silent_since": seen.Time.UTC().Format(time.RFC3339)}, 0); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE monitored_hosts SET last_event = $2, last_batch_sha256 = $3, last_batch_at = $4, budget = $5, budget_at = $6,
			       last_seen_at = CASE WHEN $7 THEN $6 ELSE last_seen_at END, silent = silent AND NOT $7,
			       agent_version = $8, agent_arch = $9, behind_seconds = $10
			WHERE id = $1`, id, taken.Last, taken.SHA256, sql.NullTime{Time: taken.LastAt, Valid: !taken.LastAt.IsZero()}, budget-cost, now, taken.Kept, b.Version, b.Arch, b.Behind)
		return err
	})
	if err != nil {
		return domain.Taken{}, err
	}
	return taken, nil
}

// judge says what a batch is to a host whose last event is last, and whose last batch is sha256: kept (a nil
// alert), again if it already was; or not, and then what is to be said of it, if anything is.
func judge(b hostevents.Batch, sha string, last int64, lastSHA string) (alert map[string]string, again bool) {
	n := int64(len(b.Events))
	switch {
	case b.First == last+1:
		return nil, false
	case n == 0: // it asks where it is
		return map[string]string{}, false
	case b.First+n-1 == last && sha == lastSHA:
		return nil, true
	}
	reason := "already_sent" // an agent put back to an earlier state, or two with one key
	if b.First > last+1 {
		reason = "gap"
	}
	return map[string]string{"reason": reason, "expected": fmt.Sprint(last + 1), "received": fmt.Sprint(b.First)}, false
}

func lossDetails(e hostevents.Event) map[string]string {
	return map[string]string{"reason": e.Reason, "from": e.At.UTC().Format(time.RFC3339), "to": e.Until.UTC().Format(time.RFC3339), "said_by": "agent"}
}

// placedEvent is an event, and where it came from if it is a login.
type placedEvent struct {
	hostevents.Event
	Origin string `json:"origin,omitempty"`
}

func place(events []hostevents.Event, origin func(hostevents.Event) string) []placedEvent {
	out := make([]placedEvent, len(events))
	for i, e := range events {
		out[i].Event = e
		if e.Kind == hostevents.KindLogin {
			out[i].Origin = origin(e)
		}
	}
	return out
}

// outside counts the logins that came from elsewhere, and gives the last one.
func outside(events []placedEvent) (n int, last hostevents.Event) {
	for _, e := range events {
		if e.Origin == domain.OriginOutside {
			n, last = n+1, e.Event
		}
	}
	return n, last
}

func outsideDetails(e hostevents.Event, reason string) map[string]string {
	d := map[string]string{"account": e.Account, "address": e.Address, "method": e.Method, "at": e.At.UTC().Format(time.RFC3339), "said_by": "agent"}
	if e.Session != "" {
		d["claimed_session"], d["reason"] = e.Session, reason
	}
	return d
}

func insert(ctx context.Context, tx *sql.Tx, id string, first int64, placed []placedEvent) error {
	events, err := json.Marshal(placed)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO host_events (host_id, number, kind, at, until, account, target, method, address, port, key, session, program, refused, reason, count, origin, uid, file, watch)
		SELECT $1, $2 + n - 1, kind, at, until, coalesce(account, ''), coalesce(target, ''), coalesce(method, ''), coalesce(address, ''), coalesce(port, 0), coalesce(key, ''),
		       coalesce(session, ''), coalesce(program, ''), coalesce(refused, false), coalesce(reason, ''), coalesce(count, 0), coalesce(origin, ''), uid, file, coalesce(watch, '')
		FROM ROWS FROM (jsonb_to_recordset($3::jsonb) AS (kind text, at timestamptz, until timestamptz, account text, target text, method text, address text, port int,
		       key text, session text, program text, refused bool, reason text, count int, origin text, uid bigint, file jsonb, watch text)) WITH ORDINALITY
		     AS e (kind, at, until, account, target, method, address, port, key, session, program, refused, reason, count, origin, uid, file, watch, n)
		ORDER BY n`, id, first, string(events))
	return err
}

// raise makes an alert wait, unless the same one was told less than after ago, or waits already.
func raise(ctx context.Context, tx *sql.Tx, id, action string, details map[string]string, after time.Duration) error {
	text, err := json.Marshal(details)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO host_alerts (host_id, action, details) VALUES ($1, $2, $3)
		ON CONFLICT (host_id, action) DO UPDATE SET details = excluded.details, raised_at = excluded.raised_at, told_at = NULL
		WHERE $4 = 0 OR (host_alerts.told_at IS NOT NULL AND host_alerts.raised_at <= clock_timestamp() - make_interval(secs => $4))`, id, action, string(text), after.Seconds())
	return err
}

// raiseOutside adds n logins to what the next alert will say, which shows the last of them.
func raiseOutside(ctx context.Context, tx *sql.Tx, id string, n int, details map[string]string) error {
	text, err := json.Marshal(details)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO host_alerts (host_id, action, details, count) VALUES ($1, $2, $3, $4)
		ON CONFLICT (host_id, action) DO UPDATE SET details = excluded.details, count = host_alerts.count + excluded.count,
		       raised_at = CASE WHEN host_alerts.count = 0 THEN excluded.raised_at ELSE host_alerts.raised_at END`, id, domain.AlertOutside, string(text), n)
	return err
}

func (s *PostgresStore) Claims(ctx context.Context, perHost int) ([]domain.Claim, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT e.id, e.received_at, h.id, h.site, h.addresses, e.at, e.account, e.method, e.address, e.port, e.session
		FROM monitored_hosts h CROSS JOIN LATERAL
		     (SELECT * FROM host_events WHERE host_id = h.id AND origin = 'pending' ORDER BY asked_at NULLS FIRST, id LIMIT $1) e
		ORDER BY e.asked_at NULLS FIRST, e.id`, perHost)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Claim
	for rows.Next() {
		c := domain.Claim{Event: hostevents.Event{Kind: hostevents.KindLogin}}
		var addresses []byte
		if err := rows.Scan(&c.EventID, &c.ReceivedAt, &c.HostID, &c.Site, &addresses, &c.At, &c.Account, &c.Method, &c.Address, &c.Port, &c.Session); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(addresses, &c.Addresses); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *PostgresStore) Settle(ctx context.Context, c domain.Claim, origin, reason string) error {
	return s.in(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE host_events SET origin = $3, origin_reason = $4 WHERE id = $1 AND received_at = $2 AND origin = 'pending'`, c.EventID, c.ReceivedAt, origin, reason)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n == 0 || origin != domain.OriginOutside {
			return err // another instance was told the same, or there is nothing to say
		}
		return raiseOutside(ctx, tx, c.HostID, 1, outsideDetails(c.Event, reason))
	})
}

func (s *PostgresStore) Postpone(ctx context.Context, c domain.Claim) error {
	_, err := s.db.ExecContext(ctx, `UPDATE host_events SET asked_at = clock_timestamp() WHERE id = $1 AND received_at = $2 AND origin = 'pending'`, c.EventID, c.ReceivedAt)
	return err
}

func (s *PostgresStore) NoteSilent(ctx context.Context, after time.Duration, heard time.Time) error {
	return s.in(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `
			UPDATE monitored_hosts SET silent = true
			WHERE id IN (SELECT id FROM monitored_hosts
			             WHERE revoked_at IS NULL AND enrolled_at IS NOT NULL AND NOT silent
			               AND greatest(coalesce(last_seen_at, enrolled_at), $2) < clock_timestamp() - make_interval(secs => $1)
			             ORDER BY id FOR UPDATE SKIP LOCKED)
			RETURNING id, coalesce(last_seen_at, enrolled_at)`, after.Seconds(), heard)
		if err != nil {
			return err
		}
		since := map[string]time.Time{}
		for rows.Next() {
			var id string
			var at time.Time
			if err := rows.Scan(&id, &at); err != nil {
				_ = rows.Close()
				return err
			}
			since[id] = at
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for id, at := range since {
			if err := raise(ctx, tx, id, domain.AlertSilent, map[string]string{"last_seen_at": at.UTC().Format(time.RFC3339)}, 0); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *PostgresStore) Tell(ctx context.Context, tell func(domain.Alert) error) (told bool, err error) {
	err = s.in(ctx, func(tx *sql.Tx) error {
		var a domain.Alert
		var details []byte
		var count int
		err := tx.QueryRowContext(ctx, `
			SELECT a.host_id, h.name, a.action, a.details, a.count FROM host_alerts a JOIN monitored_hosts h ON h.id = a.host_id
			WHERE a.told_at IS NULL OR (a.count > 0 AND a.told_at <= clock_timestamp() - make_interval(secs => $1))
			ORDER BY a.raised_at LIMIT 1 FOR UPDATE OF a SKIP LOCKED`, domain.OutsideAgain.Seconds()).Scan(&a.HostID, &a.Host, &a.Action, &details, &count)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := json.Unmarshal(details, &a.Details); err != nil {
			return err
		}
		if count > 0 {
			a.Details["count"] = strconv.Itoa(count)
		}
		if err := tell(a); err != nil {
			return err
		}
		told = true
		_, err = tx.ExecContext(ctx, `UPDATE host_alerts SET told_at = clock_timestamp(), count = 0 WHERE host_id = $1 AND action = $2`, a.HostID, a.Action)
		return err
	})
	return told && err == nil, err
}

func (s *PostgresStore) Search(ctx context.Context, f domain.Filter) ([]domain.Seen, error) {
	args := []any{f.From, f.To, f.Limit}
	where := []string{"e.at >= $1", "e.at < $2"}
	add := func(condition string, values ...any) {
		for _, v := range values {
			args = append(args, v)
			condition = strings.Replace(condition, "?", fmt.Sprintf("$%d", len(args)), 1)
		}
		where = append(where, condition)
	}
	if f.Host != "" { // a name that served twice is two hosts
		add("e.host_id IN (SELECT id FROM monitored_hosts WHERE name = ?)", f.Host)
	}
	if f.Kind != "" {
		add("e.kind = ?", f.Kind)
	}
	if f.Account != "" {
		add("(e.account = ? OR e.target = ?)", f.Account, f.Account)
	}
	if f.Address != "" {
		add("e.address = ?", f.Address)
	}
	if f.Origin != "" {
		add("e.origin = ?", f.Origin)
	}
	if f.BeforeID != 0 {
		add("(e.at, e.id) < (?, ?)", f.BeforeAt, f.BeforeID)
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT e.id, h.name, e.received_at, e.kind, e.at, e.until, e.account, e.target, e.method, e.address, e.port, e.key, e.session, e.program, e.refused, e.reason, e.count, e.origin, e.origin_reason, e.uid, e.file, e.watch
		FROM host_events e JOIN monitored_hosts h ON h.id = e.host_id WHERE `+strings.Join(where, " AND ")+` ORDER BY e.at DESC, e.id DESC LIMIT $3`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Seen
	for rows.Next() {
		var e domain.Seen
		var until sql.NullTime
		var file []byte
		if err := rows.Scan(&e.ID, &e.Host, &e.ReceivedAt, &e.Kind, &e.At, &until, &e.Account, &e.Target, &e.Method, &e.Address, &e.Port, &e.Key, &e.Session, &e.Program, &e.Refused, &e.Reason, &e.Count, &e.Origin, &e.OriginReason, &e.UID, &file, &e.Watch); err != nil {
			return nil, err
		}
		if file != nil {
			if err := json.Unmarshal(file, &e.File); err != nil {
				return nil, err
			}
		}
		e.Until = until.Time
		out = append(out, e)
	}
	return out, rows.Err()
}

const (
	daysAhead = 3
	dayPrefix = "host_events_"
	dayLayout = "20060102"
)

func (s *PostgresStore) Prepare(ctx context.Context, days int) error {
	return s.in(ctx, func(tx *sql.Tx) error {
		// One instance at a time. Whoever reads the events for long is waited for a little, not for ever:
		// those who send would wait behind.
		if _, err := tx.ExecContext(ctx, `SET LOCAL lock_timeout = '3s'`); err != nil {
			return err
		}
		var now time.Time // the database's: an instance whose clock is wrong removes nothing early
		if err := tx.QueryRowContext(ctx, `SELECT clock_timestamp() FROM (SELECT pg_advisory_xact_lock($1)) l`, migrate.LockKey("host-telemetry/days")).Scan(&now); err != nil {
			return err
		}
		today := now.UTC().Truncate(24 * time.Hour)
		rows, err := tx.QueryContext(ctx, `SELECT c.relname FROM pg_inherits i JOIN pg_class c ON c.oid = i.inhrelid WHERE i.inhparent = 'host_events'::regclass`)
		if err != nil {
			return err
		}
		have := map[string]bool{}
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				_ = rows.Close()
				return err
			}
			have[name] = true
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		for i := range daysAhead + 1 {
			day := today.AddDate(0, 0, i)
			if name := dayPrefix + day.Format(dayLayout); !have[name] {
				if _, err := tx.ExecContext(ctx, fmt.Sprintf(`CREATE TABLE %s PARTITION OF host_events FOR VALUES FROM ('%s 00:00+00') TO ('%s 00:00+00')`,
					pq.QuoteIdentifier(name), day.Format(time.DateOnly), day.AddDate(0, 0, 1).Format(time.DateOnly))); err != nil {
					return err
				}
			}
		}
		for name := range have {
			day, err := time.Parse(dayLayout, strings.TrimPrefix(name, dayPrefix))
			if err != nil || name != dayPrefix+day.Format(dayLayout) {
				continue // not made here
			}
			if !day.AddDate(0, 0, 1+days).After(today) { // its last event came days days ago
				if _, err := tx.ExecContext(ctx, `DROP TABLE `+pq.QuoteIdentifier(name)); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
