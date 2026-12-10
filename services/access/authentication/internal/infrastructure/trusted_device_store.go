package infrastructure

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

func copyTrustedDevice(d domain.TrustedDevice) domain.TrustedDevice {
	d.ID = append([]byte(nil), d.ID...)
	d.TokenHash = append([]byte(nil), d.TokenHash...)
	return d
}

func (s *InMemoryStore) CreateTrustedDevice(_ context.Context, d domain.TrustedDevice, max int) error {
	if max < 1 || len(d.ID) != 16 || len(d.TokenHash) != 32 || d.UserID == "" || !d.ExpiresAt.After(d.CreatedAt) {
		return errors.New("invalid trusted device")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.trustedDevices == nil {
		s.trustedDevices = map[string][]domain.TrustedDevice{}
	}
	devices := append(s.trustedDevices[d.UserID], copyTrustedDevice(d))
	for len(devices) > max {
		oldest := 0
		for i := 1; i < len(devices); i++ {
			if devices[i].CreatedAt.Before(devices[oldest].CreatedAt) {
				oldest = i
			}
		}
		devices = append(devices[:oldest], devices[oldest+1:]...)
	}
	s.trustedDevices[d.UserID] = devices
	return nil
}

func (s *InMemoryStore) UseTrustedDevice(_ context.Context, userID string, tokenHash []byte, now time.Time) (domain.TrustedDevice, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.trustedDevices[userID] {
		d := &s.trustedDevices[userID][i]
		if len(d.TokenHash) == len(tokenHash) && bytes.Equal(d.TokenHash, tokenHash) && d.ExpiresAt.After(now) {
			d.LastUsedAt = now.UTC()
			used := copyTrustedDevice(*d)
			used.TokenHash = nil
			return used, true, nil
		}
	}
	return domain.TrustedDevice{}, false, nil
}

func (s *InMemoryStore) TrustedDeviceOwner(_ context.Context, tokenHash []byte, now time.Time) (domain.TrustedDevice, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, devices := range s.trustedDevices {
		for _, d := range devices {
			if len(tokenHash) == 32 && bytes.Equal(d.TokenHash, tokenHash) && d.ExpiresAt.After(now) {
				found := copyTrustedDevice(d)
				found.TokenHash = nil
				return found, true, nil
			}
		}
	}
	return domain.TrustedDevice{}, false, nil
}

func (s *InMemoryStore) ListTrustedDevices(_ context.Context, userID string, now time.Time) ([]domain.TrustedDevice, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.TrustedDevice
	for _, d := range s.trustedDevices[userID] {
		if d.ExpiresAt.After(now) {
			listed := copyTrustedDevice(d)
			listed.TokenHash = nil
			out = append(out, listed)
		}
	}
	return out, nil
}

func (s *InMemoryStore) RevokeTrustedDevice(_ context.Context, userID string, id []byte) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	devices := s.trustedDevices[userID]
	for i, d := range devices {
		if bytes.Equal(d.ID, id) {
			s.trustedDevices[userID] = append(devices[:i], devices[i+1:]...)
			return true, nil
		}
	}
	return false, nil
}

func (s *InMemoryStore) ResetTrustedDevices(_ context.Context, userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.trustedDevices, userID)
	return nil
}

func (s *InMemoryStore) ResetAllTrustedDevices(_ context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.trustedDevices = map[string][]domain.TrustedDevice{}
	return nil
}

// -- PostgreSQL ------------------------------------------------------------------------------

func (s *PostgresStore) CreateTrustedDevice(ctx context.Context, d domain.TrustedDevice, max int) error {
	if max < 1 || len(d.ID) != 16 || len(d.TokenHash) != 32 || d.UserID == "" || !d.ExpiresAt.After(d.CreatedAt) {
		return errors.New("invalid trusted device")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Serialize the per-account cap across service replicas. A monotonic microsecond tie-break
	// preserves insertion order when callers share a fixed clock (e.g. deterministic tests).
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, d.UserID); err != nil {
		return err
	}
	var latest sql.NullTime
	if err := tx.QueryRowContext(ctx, `SELECT MAX(created_at) FROM trusted_devices WHERE user_id = $1`, d.UserID).Scan(&latest); err != nil {
		return err
	}
	if latest.Valid && !d.CreatedAt.After(latest.Time) {
		d.CreatedAt = latest.Time.Add(time.Microsecond)
	}
	if !d.ExpiresAt.After(d.CreatedAt) {
		return errors.New("trusted device expiry must follow its creation time")
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO trusted_devices (id, user_id, token_hash, name, created_at, expires_at, last_used_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, d.ID, d.UserID, d.TokenHash, d.Name, d.CreatedAt.UTC(), d.ExpiresAt.UTC(), d.LastUsedAt); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM trusted_devices WHERE user_id = $1 AND id IN (
		SELECT id FROM trusted_devices WHERE user_id = $1 ORDER BY created_at ASC, id ASC
		LIMIT (SELECT GREATEST(COUNT(*) - $2, 0) FROM trusted_devices WHERE user_id = $1)
	)`, d.UserID, max); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *PostgresStore) UseTrustedDevice(ctx context.Context, userID string, tokenHash []byte, now time.Time) (domain.TrustedDevice, bool, error) {
	var d domain.TrustedDevice
	d.UserID = userID
	err := s.db.QueryRowContext(ctx, `UPDATE trusted_devices SET last_used_at = $3
		WHERE user_id = $1 AND token_hash = $2 AND expires_at > $3
		RETURNING id, name, created_at, expires_at, last_used_at`, userID, tokenHash, now.UTC()).
		Scan(&d.ID, &d.Name, &d.CreatedAt, &d.ExpiresAt, &d.LastUsedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.TrustedDevice{}, false, nil
	}
	if err != nil {
		return domain.TrustedDevice{}, false, err
	}
	return d, true, nil
}

func (s *PostgresStore) TrustedDeviceOwner(ctx context.Context, tokenHash []byte, now time.Time) (domain.TrustedDevice, bool, error) {
	var d domain.TrustedDevice
	var lastUsed sql.NullTime
	err := s.db.QueryRowContext(ctx, `SELECT id, user_id, name, created_at, expires_at, last_used_at
		FROM trusted_devices WHERE token_hash = $1 AND expires_at > $2`, tokenHash, now.UTC()).
		Scan(&d.ID, &d.UserID, &d.Name, &d.CreatedAt, &d.ExpiresAt, &lastUsed)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.TrustedDevice{}, false, nil
	}
	if err != nil {
		return domain.TrustedDevice{}, false, err
	}
	if lastUsed.Valid {
		d.LastUsedAt = lastUsed.Time
	}
	return d, true, nil
}

func (s *PostgresStore) ListTrustedDevices(ctx context.Context, userID string, now time.Time) ([]domain.TrustedDevice, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, user_id, name, created_at, expires_at, last_used_at
		FROM trusted_devices WHERE user_id = $1 AND expires_at > $2 ORDER BY created_at, id`, userID, now.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.TrustedDevice
	for rows.Next() {
		var d domain.TrustedDevice
		if err := rows.Scan(&d.ID, &d.UserID, &d.Name, &d.CreatedAt, &d.ExpiresAt, &d.LastUsedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *PostgresStore) RevokeTrustedDevice(ctx context.Context, userID string, id []byte) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM trusted_devices WHERE user_id = $1 AND id = $2`, userID, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (s *PostgresStore) ResetTrustedDevices(ctx context.Context, userID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM trusted_devices WHERE user_id = $1`, userID)
	return err
}

func (s *PostgresStore) ResetAllTrustedDevices(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM trusted_devices`)
	return err
}
