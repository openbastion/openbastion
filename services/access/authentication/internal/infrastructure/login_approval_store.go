package infrastructure

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"

	"github.com/lib/pq"
	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

func cloneLoginApproval(a domain.LoginApproval) domain.LoginApproval {
	a.ChallengeHash = append([]byte(nil), a.ChallengeHash...)
	a.NumberHash = append([]byte(nil), a.NumberHash...)
	a.DecisionClaim = append([]byte(nil), a.DecisionClaim...)
	return a
}

func (s *InMemoryStore) CreateLoginApproval(_ context.Context, a domain.LoginApproval, max int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := hex.EncodeToString(a.ChallengeHash)
	c, ok := s.mfa.challenges[key]
	if !ok || c.UserID != a.UserID || c.Kind != domain.MFAVerify || !a.ExpiresAt.After(a.RequestedAt) || c.ExpiresAt.Before(a.RequestedAt) {
		return domain.ErrChallengeNotFound
	}
	if c.PushRequests >= max {
		return domain.ErrLoginApprovalLimit
	}
	for id, old := range s.mfa.loginApprovals {
		if old.UserID != a.UserID {
			continue
		}
		if old.Status == "deciding" {
			return domain.ErrLoginApprovalDecisionInProgress
		}
		if old.Status == "pending" || bytes.Equal(old.ChallengeHash, a.ChallengeHash) {
			delete(s.mfa.loginApprovals, id)
		}
	}
	c.PushRequests++
	s.mfa.challenges[key] = c
	a.Status = "pending"
	s.mfa.loginApprovals[a.ID] = cloneLoginApproval(a)
	return nil
}

func (s *InMemoryStore) PollLoginApproval(_ context.Context, hash []byte, now time.Time) (domain.LoginApproval, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, a := range s.mfa.loginApprovals {
		if !bytes.Equal(a.ChallengeHash, hash) {
			continue
		}
		if !now.Before(a.ExpiresAt) {
			delete(s.mfa.loginApprovals, id)
			return domain.LoginApproval{}, domain.ErrLoginApprovalGone
		}
		if !a.LastPolledAt.IsZero() && now.Sub(a.LastPolledAt) < time.Second {
			return domain.LoginApproval{}, domain.ErrLoginApprovalPoll
		}
		a.LastPolledAt = now
		out := cloneLoginApproval(a)
		if a.Status == "denied" {
			delete(s.mfa.loginApprovals, id)
		}
		s.mfa.loginApprovals[id] = a
		return out, nil
	}
	return domain.LoginApproval{}, domain.ErrLoginApprovalGone
}

func (s *InMemoryStore) TakeApprovedLoginApproval(_ context.Context, hash []byte, now time.Time) (domain.LoginApproval, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, a := range s.mfa.loginApprovals {
		if bytes.Equal(a.ChallengeHash, hash) && a.Status == "approved" && now.Before(a.ExpiresAt) {
			delete(s.mfa.loginApprovals, id)
			return cloneLoginApproval(a), nil
		}
	}
	return domain.LoginApproval{}, domain.ErrLoginApprovalGone
}

func (s *InMemoryStore) PendingLoginApproval(_ context.Context, userID string, now time.Time) (domain.LoginApproval, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, a := range s.mfa.loginApprovals {
		if a.UserID != userID || a.Status != "pending" {
			continue
		}
		if !now.Before(a.ExpiresAt) {
			delete(s.mfa.loginApprovals, id)
			continue
		}
		out := cloneLoginApproval(a)
		out.NumberHash, out.DecisionClaim = nil, nil
		return out, true, nil
	}
	return domain.LoginApproval{}, false, nil
}

func (s *InMemoryStore) ClaimLoginApprovalDecision(_ context.Context, userID, id string, claim []byte, now time.Time) (domain.LoginApproval, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.mfa.loginApprovals[id]
	if !ok || a.UserID != userID || a.Status != "pending" || !now.Before(a.ExpiresAt) {
		return domain.LoginApproval{}, domain.ErrLoginApprovalGone
	}
	a.Status, a.DecisionClaim = "deciding", append([]byte(nil), claim...)
	s.mfa.loginApprovals[id] = a
	return cloneLoginApproval(a), nil
}

func (s *InMemoryStore) CompleteLoginApprovalDecision(_ context.Context, id string, claim []byte, decision, approvedBy string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.mfa.loginApprovals[id]
	if !ok || a.Status != "deciding" || !bytes.Equal(a.DecisionClaim, claim) {
		return domain.ErrLoginApprovalGone
	}
	a.Status, a.ApprovedBy, a.DecisionClaim = decision, approvedBy, nil
	s.mfa.loginApprovals[id] = a
	return nil
}

func (s *InMemoryStore) ReleaseLoginApprovalDecision(_ context.Context, id string, claim []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.mfa.loginApprovals[id]
	if !ok || a.Status != "deciding" || !bytes.Equal(a.DecisionClaim, claim) {
		return domain.ErrLoginApprovalGone
	}
	a.Status, a.DecisionClaim = "pending", nil
	s.mfa.loginApprovals[id] = a
	return nil
}

// PostgreSQL: all transitions are compare-and-swap updates so multiple Gateway and Authentication
// replicas cannot issue two decisions for the same request.
func (s *PostgresStore) CreateLoginApproval(ctx context.Context, a domain.LoginApproval, max int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, a.UserID); err != nil {
		return err
	}
	var userID, kind string
	var expires time.Time
	var count int
	err = tx.QueryRowContext(ctx, `SELECT user_id, kind, expires_at, push_requests FROM mfa_challenges WHERE challenge_hash = $1 FOR UPDATE`, a.ChallengeHash).Scan(&userID, &kind, &expires, &count)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ErrChallengeNotFound
	}
	if err != nil {
		return err
	}
	if userID != a.UserID || kind != domain.MFAVerify || !expires.After(a.RequestedAt) {
		return domain.ErrChallengeNotFound
	}
	if count >= max {
		return domain.ErrLoginApprovalLimit
	}
	if _, err = tx.ExecContext(ctx, `UPDATE mfa_challenges SET push_requests = push_requests + 1 WHERE challenge_hash = $1`, a.ChallengeHash); err != nil {
		return err
	}
	var deciding bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM mfa_login_approvals WHERE user_id=$1 AND status='deciding')`, a.UserID).Scan(&deciding); err != nil {
		return err
	}
	if deciding {
		return domain.ErrLoginApprovalDecisionInProgress
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM mfa_login_approvals WHERE user_id = $1 AND status = 'pending' AND challenge_hash <> $2`, a.UserID, a.ChallengeHash); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO mfa_login_approvals (id,user_id,challenge_hash,number_hash,application,source_address,requested_at,expires_at,status) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'pending')
		ON CONFLICT (challenge_hash) DO UPDATE SET id=EXCLUDED.id, user_id=EXCLUDED.user_id, number_hash=EXCLUDED.number_hash,
		application=EXCLUDED.application, source_address=EXCLUDED.source_address, requested_at=EXCLUDED.requested_at,
		expires_at=EXCLUDED.expires_at, last_polled_at=NULL, status='pending', decision_claim=NULL, approved_by=NULL`, a.ID, a.UserID, a.ChallengeHash, a.NumberHash, a.Application, a.SourceAddress, a.RequestedAt.UTC(), a.ExpiresAt.UTC())
	if err != nil {
		var pgErr *pq.Error
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return domain.ErrLoginApprovalDecisionInProgress
		}
		return err
	}
	return tx.Commit()
}

func scanLoginApproval(row interface{ Scan(...any) error }) (domain.LoginApproval, error) {
	var a domain.LoginApproval
	var last sql.NullTime
	var claim []byte
	var approvedBy sql.NullString
	err := row.Scan(&a.ID, &a.UserID, &a.ChallengeHash, &a.NumberHash, &a.Application, &a.SourceAddress, &a.RequestedAt, &a.ExpiresAt, &last, &a.Status, &claim, &approvedBy)
	if last.Valid {
		a.LastPolledAt = last.Time
	}
	if approvedBy.Valid {
		a.ApprovedBy = approvedBy.String
	}
	a.DecisionClaim = claim
	return a, err
}

const loginApprovalColumns = `id,user_id,challenge_hash,number_hash,application,source_address,requested_at,expires_at,last_polled_at,status,decision_claim,approved_by`

func (s *PostgresStore) PollLoginApproval(ctx context.Context, hash []byte, now time.Time) (domain.LoginApproval, error) {
	q := `UPDATE mfa_login_approvals SET last_polled_at=$2 WHERE challenge_hash=$1 AND expires_at>$2 AND (last_polled_at IS NULL OR last_polled_at <= $2 - interval '1 second') RETURNING ` + loginApprovalColumns
	a, err := scanLoginApproval(s.db.QueryRowContext(ctx, q, hash, now.UTC()))
	if err == nil {
		if a.Status == "denied" {
			_, _ = s.db.ExecContext(ctx, `DELETE FROM mfa_login_approvals WHERE id=$1 AND status='denied'`, a.ID)
		}
		return a, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return domain.LoginApproval{}, err
	}
	var exists bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM mfa_login_approvals WHERE challenge_hash=$1 AND expires_at>$2)`, hash, now.UTC()).Scan(&exists); err != nil {
		return domain.LoginApproval{}, err
	}
	if exists {
		return domain.LoginApproval{}, domain.ErrLoginApprovalPoll
	}
	_, _ = s.db.ExecContext(ctx, `DELETE FROM mfa_login_approvals WHERE challenge_hash=$1 AND expires_at <= $2`, hash, now.UTC())
	return domain.LoginApproval{}, domain.ErrLoginApprovalGone
}

func (s *PostgresStore) TakeApprovedLoginApproval(ctx context.Context, hash []byte, now time.Time) (domain.LoginApproval, error) {
	q := `DELETE FROM mfa_login_approvals WHERE challenge_hash=$1 AND status='approved' AND expires_at>$2 RETURNING ` + loginApprovalColumns
	a, err := scanLoginApproval(s.db.QueryRowContext(ctx, q, hash, now.UTC()))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.LoginApproval{}, domain.ErrLoginApprovalGone
	}
	return a, err
}

func (s *PostgresStore) PendingLoginApproval(ctx context.Context, userID string, now time.Time) (domain.LoginApproval, bool, error) {
	q := `SELECT ` + loginApprovalColumns + ` FROM mfa_login_approvals WHERE user_id=$1 AND status='pending' AND expires_at>$2 ORDER BY requested_at DESC LIMIT 1`
	a, err := scanLoginApproval(s.db.QueryRowContext(ctx, q, userID, now.UTC()))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.LoginApproval{}, false, nil
	}
	if err != nil {
		return domain.LoginApproval{}, false, err
	}
	a.NumberHash, a.DecisionClaim = nil, nil
	return a, true, nil
}

func (s *PostgresStore) ClaimLoginApprovalDecision(ctx context.Context, userID, id string, claim []byte, now time.Time) (domain.LoginApproval, error) {
	q := `UPDATE mfa_login_approvals SET status='deciding',decision_claim=$3 WHERE id=$1 AND user_id=$2 AND status='pending' AND expires_at>$4 RETURNING ` + loginApprovalColumns
	return scanLoginApproval(s.db.QueryRowContext(ctx, q, id, userID, claim, now.UTC()))
}

func (s *PostgresStore) CompleteLoginApprovalDecision(ctx context.Context, id string, claim []byte, decision, approvedBy string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE mfa_login_approvals SET status=$3,approved_by=$4,decision_claim=NULL WHERE id=$1 AND decision_claim=$2 AND status='deciding'`, id, claim, decision, approvedBy)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return domain.ErrLoginApprovalGone
	}
	return nil
}

func (s *PostgresStore) ReleaseLoginApprovalDecision(ctx context.Context, id string, claim []byte) error {
	res, err := s.db.ExecContext(ctx, `UPDATE mfa_login_approvals SET status='pending',decision_claim=NULL WHERE id=$1 AND decision_claim=$2 AND status='deciding'`, id, claim)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return domain.ErrLoginApprovalGone
	}
	return nil
}
