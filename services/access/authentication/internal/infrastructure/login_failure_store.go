package infrastructure

// The failed logins of each identifier (ADR-0181), in memory and in PostgreSQL (login_failures,
// migration 013). The PostgreSQL store counts in one statement and locks in a second one guarded by
// the count, so that two replicas that reach the threshold together start one lock, not two.

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

type loginFailure struct {
	failures      int
	windowStarted time.Time
	lockedUntil   time.Time
}

func (s *InMemoryStore) LockedUntil(_ context.Context, mac []byte, now time.Time) (time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.failures[hex.EncodeToString(mac)]
	if !ok || !now.Before(f.lockedUntil) {
		return time.Time{}, nil
	}
	return f.lockedUntil, nil
}

func (s *InMemoryStore) RecordFailure(_ context.Context, mac []byte, now time.Time, p domain.LockoutPolicy) (time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failures == nil {
		s.failures = map[string]loginFailure{}
	}
	k := hex.EncodeToString(mac)
	f, ok := s.failures[k]
	if !ok || !f.windowStarted.After(now.Add(-p.Window)) {
		f.failures, f.windowStarted = 1, now
	} else {
		f.failures++
	}
	var started time.Time
	if f.failures >= p.Threshold && !now.Before(f.lockedUntil) {
		f.lockedUntil, f.failures, f.windowStarted = now.Add(p.Duration), 0, now
		started = f.lockedUntil
	}
	s.failures[k] = f
	return started, nil
}

func (s *InMemoryStore) ClearFailures(_ context.Context, mac []byte) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := hex.EncodeToString(mac)
	_, ok := s.failures[k]
	delete(s.failures, k)
	return ok, nil
}

func (s *InMemoryStore) PurgeFailures(_ context.Context, now time.Time, window time.Duration) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	for k, f := range s.failures {
		if !f.windowStarted.After(now.Add(-window)) && !now.Before(f.lockedUntil) {
			delete(s.failures, k)
			n++
		}
	}
	return n, nil
}

func (s *PostgresStore) LockedUntil(ctx context.Context, mac []byte, now time.Time) (time.Time, error) {
	var until sql.NullTime
	err := s.db.QueryRowContext(ctx, `SELECT locked_until FROM login_failures WHERE identifier_mac = $1`, mac).Scan(&until)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	if !until.Valid || !now.Before(until.Time) {
		return time.Time{}, nil
	}
	return until.Time.UTC(), nil
}

func (s *PostgresStore) RecordFailure(ctx context.Context, mac []byte, now time.Time, p domain.LockoutPolicy) (time.Time, error) {
	now = now.UTC()
	var failures int
	err := s.db.QueryRowContext(ctx, `INSERT INTO login_failures AS f (identifier_mac, failures, window_started_at)
		VALUES ($1, 1, $2)
		ON CONFLICT (identifier_mac) DO UPDATE SET
			failures = CASE WHEN f.window_started_at <= $3 THEN 1 ELSE f.failures + 1 END,
			window_started_at = CASE WHEN f.window_started_at <= $3 THEN $2 ELSE f.window_started_at END
		RETURNING failures`, mac, now, now.Add(-p.Window)).Scan(&failures)
	if err != nil {
		return time.Time{}, err
	}
	if failures < p.Threshold {
		return time.Time{}, nil
	}
	var until time.Time
	err = s.db.QueryRowContext(ctx, `UPDATE login_failures SET locked_until = $2, failures = 0, window_started_at = $3
		WHERE identifier_mac = $1 AND failures >= $4 AND (locked_until IS NULL OR locked_until <= $3)
		RETURNING locked_until`, mac, now.Add(p.Duration), now, p.Threshold).Scan(&until)
	if errors.Is(err, sql.ErrNoRows) { // another replica locked it first, or it is locked already
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	return until.UTC(), nil
}

func (s *PostgresStore) ClearFailures(ctx context.Context, mac []byte) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM login_failures WHERE identifier_mac = $1`, mac)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (s *PostgresStore) PurgeFailures(ctx context.Context, now time.Time, window time.Duration) (int64, error) {
	now = now.UTC()
	res, err := s.db.ExecContext(ctx, `DELETE FROM login_failures
		WHERE window_started_at <= $1 AND (locked_until IS NULL OR locked_until <= $2)`, now.Add(-window), now)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
