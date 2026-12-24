package infrastructure

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
)

// ExportCursors, OpenExport, SaveExport, EventsAfter and CountAfter are application.ExportStore
// (ADR-0227).
func (s *PostgresStore) ExportCursors(ctx context.Context) ([]domain.ExportCursor, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT name, sequence, event_id, event_hash, event_hash_version, announced_host, active, failing_since, reported_reason
		FROM audit_export_cursor ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.ExportCursor
	for rows.Next() {
		var c domain.ExportCursor
		var since sql.NullTime
		if err := rows.Scan(&c.Name, &c.Sequence, &c.EventID, &c.EventHash, &c.EventVersion, &c.AnnouncedHost, &c.Active, &since, &c.ReportedReason); err != nil {
			return nil, err
		}
		if since.Valid {
			c.FailingSince = since.Time.UTC()
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *PostgresStore) OpenExport(ctx context.Context, c domain.ExportCursor) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO audit_export_cursor (name, sequence, event_id, event_hash, event_hash_version, announced_host, active, failing_since, reported_reason)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		c.Name, int64(c.Sequence), c.EventID, c.EventHash, c.EventVersion, c.AnnouncedHost, c.Active, nullIfZero(c.FailingSince), c.ReportedReason)
	return err
}

func (s *PostgresStore) SaveExport(ctx context.Context, c domain.ExportCursor, from uint64) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE audit_export_cursor
		SET sequence = $2, event_id = $3, event_hash = $4, event_hash_version = $5, announced_host = $6, active = $7, failing_since = $8, reported_reason = $9, updated_at = now()
		WHERE name = $1 AND sequence = $10`,
		c.Name, int64(c.Sequence), c.EventID, c.EventHash, c.EventVersion, c.AnnouncedHost, c.Active, nullIfZero(c.FailingSince), c.ReportedReason, int64(from))
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return fmt.Errorf("export %q: %w", c.Name, domain.ErrExportCursorMoved)
	}
	return nil
}

const afterEvent = `seq > COALESCE((SELECT seq FROM audit_events WHERE id = $1), 0)`

func (s *PostgresStore) EventsAfter(ctx context.Context, id string, limit int) ([]*domain.Event, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, ts, actor_id, action, resource_type, resource_id, details, success, prev_hash, hash, hash_version, emitter, chain_key_id
		FROM audit_events WHERE `+afterEvent+` ORDER BY seq ASC LIMIT $2`, id, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*domain.Event
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *PostgresStore) CountAfter(ctx context.Context, id string) (n int64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM audit_events WHERE `+afterEvent, id).Scan(&n)
	return n, err
}

func nullIfZero(t time.Time) sql.NullTime { return sql.NullTime{Time: t, Valid: !t.IsZero()} }

func (s *InMemoryStore) ExportCursors(ctx context.Context) ([]domain.ExportCursor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.exports), nil
}

func (s *InMemoryStore) OpenExport(ctx context.Context, c domain.ExportCursor) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if slices.ContainsFunc(s.exports, func(o domain.ExportCursor) bool { return o.Name == c.Name }) {
		return fmt.Errorf("export %q exists", c.Name)
	}
	s.exports = append(s.exports, c)
	return nil
}

func (s *InMemoryStore) SaveExport(ctx context.Context, c domain.ExportCursor, from uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, o := range s.exports {
		if o.Name == c.Name && o.Sequence == from {
			s.exports[i] = c
			return nil
		}
	}
	return fmt.Errorf("export %q: %w", c.Name, domain.ErrExportCursorMoved)
}

func (s *InMemoryStore) after(id string) []*domain.Event {
	at := slices.IndexFunc(s.events, func(e *domain.Event) bool { return e.ID == id })
	return s.events[at+1:]
}

func (s *InMemoryStore) EventsAfter(ctx context.Context, id string, limit int) ([]*domain.Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	events := s.after(id)
	return slices.Clone(events[:min(limit, len(events))]), nil
}

func (s *InMemoryStore) CountAfter(ctx context.Context, id string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return int64(len(s.after(id))), nil
}
