package infrastructure

// domain.RecoveryCodeRepository (ADR-0177), in memory and in PostgreSQL (migration
// 014_recovery_codes.sql).

import (
	"bytes"
	"context"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

type memoryRecoveryCode struct {
	hash      []byte
	createdAt time.Time
	used      bool
}

func (s *InMemoryStore) ReplaceRecoveryCodes(_ context.Context, userID string, hashes [][]byte, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.recoveryCodes == nil {
		s.recoveryCodes = map[string][]memoryRecoveryCode{}
	}
	codes := make([]memoryRecoveryCode, 0, len(hashes))
	for _, h := range hashes {
		codes = append(codes, memoryRecoveryCode{hash: append([]byte(nil), h...), createdAt: now})
	}
	s.recoveryCodes[userID] = codes
	return nil
}

func (s *InMemoryStore) ConsumeRecoveryCode(_ context.Context, userID string, hash []byte, _ time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, c := range s.recoveryCodes[userID] {
		if !c.used && bytes.Equal(c.hash, hash) {
			s.recoveryCodes[userID][i].used = true
			return true, nil
		}
	}
	return false, nil
}

func (s *InMemoryStore) RecoveryCodes(_ context.Context, userID string) (domain.RecoveryCodeState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var st domain.RecoveryCodeState
	for _, c := range s.recoveryCodes[userID] {
		st.CreatedAt = c.createdAt
		if !c.used {
			st.Remaining++
		}
	}
	return st, nil
}

func (s *InMemoryStore) ResetRecoveryCodes(_ context.Context, userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.recoveryCodes, userID)
	return nil
}

// -- PostgreSQL ----------------------------------------------------------------------------

func (s *PostgresStore) ReplaceRecoveryCodes(ctx context.Context, userID string, hashes [][]byte, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM mfa_recovery_codes WHERE user_id = $1`, userID); err != nil {
		return err
	}
	for _, h := range hashes {
		if _, err := tx.ExecContext(ctx, `INSERT INTO mfa_recovery_codes (user_id, code_hash, created_at) VALUES ($1, $2, $3)`, userID, h, now.UTC()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ConsumeRecoveryCode is a conditional update (used_at IS NULL): two logins at the same instant
// use the code once (ADR-0177 §5).
func (s *PostgresStore) ConsumeRecoveryCode(ctx context.Context, userID string, hash []byte, now time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE mfa_recovery_codes SET used_at = $3 WHERE user_id = $1 AND code_hash = $2 AND used_at IS NULL`, userID, hash, now.UTC())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (s *PostgresStore) RecoveryCodes(ctx context.Context, userID string) (domain.RecoveryCodeState, error) {
	var st domain.RecoveryCodeState
	var created *time.Time
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE used_at IS NULL), max(created_at) FROM mfa_recovery_codes WHERE user_id = $1`, userID).Scan(&st.Remaining, &created)
	if err != nil {
		return st, err
	}
	if created != nil {
		st.CreatedAt = created.UTC()
	}
	return st, nil
}

func (s *PostgresStore) ResetRecoveryCodes(ctx context.Context, userID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM mfa_recovery_codes WHERE user_id = $1`, userID)
	return err
}
