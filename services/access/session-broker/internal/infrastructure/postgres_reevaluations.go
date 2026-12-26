package infrastructure

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// reevaluationAlertLock makes "is another session already waiting for an answer?" and "this one is"
// one step across the replicas, so that an outage raises one alert. Same namespace as pendingLockClass,
// another class.
const reevaluationAlertLock = 0x0B7B

// ClaimReevaluations is domain.ReevaluationRepository.ClaimReevaluations. A date or a lease further
// away than the interval or the lease allow is not believed: the interval may have been shortened
// since, and these rows are not signed.
func (s *PostgresStore) ClaimReevaluations(ctx context.Context, now time.Time, interval, lease time.Duration, limit int) ([]domain.DueReevaluation, error) {
	if _, err := s.db.ExecContext(ctx, `
		DELETE FROM session_reevaluations r USING sessions s
		WHERE s.id = r.session_id AND s.status <> $1 AND r.audit_due_at IS NULL AND r.alert_due_at IS NULL`,
		string(domain.StatusActive)); err != nil {
		return nil, err
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO session_reevaluations (session_id, due_at)
		SELECT s.id, $2 FROM sessions s
		WHERE s.status = $1 AND s.expires_at >= $2 AND NOT s.legacy_unverified
		  AND NOT EXISTS (SELECT 1 FROM session_reevaluations r WHERE r.session_id = s.id)
		ORDER BY s.id
		ON CONFLICT (session_id) DO NOTHING`, string(domain.StatusActive), now); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, `
		SELECT `+sessionColumns+`, r.first_failed_at, r.change_ref
		FROM session_reevaluations r JOIN sessions ON id = r.session_id
		WHERE status = $1 AND expires_at >= $2 AND NOT legacy_unverified
		  AND (r.due_at <= $2 OR r.due_at > $3)
		  AND (r.lease_until IS NULL OR r.lease_until <= $2 OR r.lease_until > $4)
		ORDER BY r.due_at, r.session_id
		LIMIT $5
		FOR UPDATE OF r SKIP LOCKED`,
		string(domain.StatusActive), now, now.Add(interval), now.Add(lease), limit)
	if err != nil {
		return nil, err
	}
	var due []domain.DueReevaluation
	var unverified []string
	err = func() error {
		defer rows.Close()
		for rows.Next() {
			var failed sql.NullTime
			var change string
			row, err := scanRow(rows, &failed, &change)
			if err != nil {
				return err
			}
			sess, err := s.verified(row)
			if err != nil { // logged by verified; a row nobody signed decides nothing
				unverified = append(unverified, row.sess.ID)
				continue
			}
			due = append(due, domain.DueReevaluation{Session: sess, FirstFailedAt: failed.Time, Change: change})
		}
		return rows.Err()
	}()
	if err != nil {
		return nil, err
	}
	for _, d := range due {
		if _, err := tx.ExecContext(ctx, `UPDATE session_reevaluations SET lease_until = $2 WHERE session_id = $1`, d.Session.ID, now.Add(lease)); err != nil {
			return nil, err
		}
	}
	// Put off, so that such rows cannot stand at the head of the queue for ever.
	for _, id := range unverified {
		if _, err := tx.ExecContext(ctx, `UPDATE session_reevaluations SET due_at = $2 WHERE session_id = $1`, id, now.Add(interval)); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return due, nil
}

// reevaluationRequestsKept is how long a reported change is remembered: what a cause_event_id of the
// audit refers to, and far longer than its emitter repeats it.
const reevaluationRequestsKept = 30 * 24 * time.Hour

// RequestReevaluation is domain.ReevaluationRepository.RequestReevaluation: the record and the dates
// are one transaction. A session without a row is due already, and one that waits for a change
// of that kind is left as it is: the questions come after this change too, and the sweep skips rows that
// are locked. The rows are locked in one order, so that two changes cannot wait for each other.
func (s *PostgresStore) RequestReevaluation(ctx context.Context, now time.Time, c domain.AccessChange) (bool, error) {
	concerned := ""
	args := []any{string(domain.StatusActive), now, c.Ref()}
	switch c.Kind {
	case domain.ChangePolicy:
	case domain.ChangeUser:
		concerned, args = `AND COALESCE(NULLIF(s.on_behalf_of, ''), s.requested_by) = $4`, append(args, c.Subject)
	case domain.ChangeAccount:
		concerned, args = `AND s.privileged_account_id = $4`, append(args, c.Subject)
	default:
		return false, fmt.Errorf("unknown kind of change %q", c.Kind)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM session_reevaluation_requests WHERE received_at < $1`, now.Add(-reevaluationRequestsKept)); err != nil {
		return false, err
	}
	res, err := tx.ExecContext(ctx, `
		INSERT INTO session_reevaluation_requests (kind, cause_event_id, subject, received_at) VALUES ($1, $2, $3, $4)
		ON CONFLICT (kind, cause_event_id) DO NOTHING`, c.Kind, c.EventID, c.Subject, now)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE session_reevaluations SET due_at = LEAST(due_at, $2), change_ref = $3
		WHERE session_id IN (
			SELECT r.session_id FROM session_reevaluations r JOIN sessions s ON s.id = r.session_id
			WHERE s.status = $1 `+concerned+`
			  AND NOT (r.due_at <= $2 AND (r.lease_until IS NULL OR r.lease_until <= $2)
			    AND split_part(r.change_ref, ':', 1) = split_part($3, ':', 1))
			ORDER BY r.session_id FOR UPDATE OF r)`, args...); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func (s *PostgresStore) ReevaluationAnswered(ctx context.Context, id, change string, now, next time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE session_reevaluations SET lease_until = NULL, first_failed_at = NULL,
			due_at = CASE WHEN change_ref = $2 THEN $4 ELSE GREATEST(due_at, $3) END,
			change_ref = CASE WHEN change_ref = $2 THEN '' ELSE change_ref END
		WHERE session_id = $1`, id, change, now, next)
	return err
}

func (s *PostgresStore) PostponeReevaluation(ctx context.Context, id string, next time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE session_reevaluations SET due_at = $2, lease_until = NULL WHERE session_id = $1`, id, next)
	return err
}

// ReevaluationUnanswered is domain.ReevaluationRepository.ReevaluationUnanswered.
func (s *PostgresStore) ReevaluationUnanswered(ctx context.Context, id string, now, next, alertDue time.Time) (alert bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1, 0)`, reevaluationAlertLock); err != nil {
		return false, err
	}
	if err := tx.QueryRowContext(ctx, `
		SELECT NOT EXISTS (
			SELECT 1 FROM session_reevaluations r JOIN sessions s ON s.id = r.session_id
			WHERE r.first_failed_at IS NOT NULL AND s.status = $1)`, string(domain.StatusActive)).Scan(&alert); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE session_reevaluations SET due_at = $3, lease_until = NULL,
			first_failed_at = CASE WHEN first_failed_at <= $2 THEN first_failed_at ELSE $2 END,
			alert_due_at = CASE WHEN $4 THEN $5 ELSE alert_due_at END
		WHERE session_id = $1`, id, now, next, alert, alertDue); err != nil {
		return false, err
	}
	return alert, tx.Commit()
}

func (s *PostgresStore) ClaimReevaluationAlerts(ctx context.Context, now, retryAt time.Time, limit int) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		UPDATE session_reevaluations SET alert_due_at = $2
		WHERE session_id IN (
			SELECT session_id FROM session_reevaluations WHERE alert_due_at <= $1
			ORDER BY alert_due_at, session_id LIMIT $3 FOR UPDATE SKIP LOCKED)
		RETURNING session_id`, now, retryAt, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *PostgresStore) MarkReevaluationAlerted(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE session_reevaluations SET alert_due_at = NULL WHERE session_id = $1`, id)
	return err
}

// TerminateReevaluated is domain.ReevaluationRepository.TerminateReevaluated: the end of the session
// and the debt of its event are one transaction.
func (s *PostgresStore) TerminateReevaluated(ctx context.Context, id, reason, cause, change string, now, auditDue time.Time) (*domain.Session, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	row, err := s.lockRow(ctx, tx, id)
	if err != nil || row == nil {
		return nil, err
	}
	stored, err := s.writable(row)
	if err != nil {
		return nil, err
	}
	if stored.Status != domain.StatusActive {
		return nil, nil
	}
	next := *stored
	next.Status, next.TerminatedAt, next.AfterUseOwed = domain.StatusTerminated, &now, true
	if err := s.update(ctx, tx, &next, ""); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO session_reevaluations (session_id, due_at, end_reason, end_cause, audit_due_at, change_ref) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (session_id) DO UPDATE SET lease_until = NULL, end_reason = $3, end_cause = $4, audit_due_at = $5, change_ref = $6`,
		id, now, reason, cause, auditDue, change); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if err := s.attest(ctx, &next); err != nil {
		log.Printf("session-broker: the end of session %q: %v", id, err)
	}
	return &next, nil
}

func (s *PostgresStore) ClaimOwedTerminations(ctx context.Context, now, retryAt time.Time, limit int) ([]domain.OwedTermination, error) {
	rows, err := s.db.QueryContext(ctx, `
		UPDATE session_reevaluations r SET audit_due_at = $2
		FROM sessions s
		WHERE s.id = r.session_id AND r.session_id IN (
			SELECT session_id FROM session_reevaluations WHERE audit_due_at <= $1
			ORDER BY audit_due_at, session_id LIMIT $3 FOR UPDATE SKIP LOCKED)
		RETURNING r.session_id, s.protocol, r.end_reason, r.end_cause, r.change_ref`, now, retryAt, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.OwedTermination
	for rows.Next() {
		var o domain.OwedTermination
		if err := rows.Scan(&o.SessionID, &o.Protocol, &o.Reason, &o.Cause, &o.Change); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (s *PostgresStore) MarkTerminationAudited(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE session_reevaluations SET audit_due_at = NULL WHERE session_id = $1`, id)
	return err
}

func (s *PostgresStore) ReevaluationBacklog(ctx context.Context) (time.Time, int, error) {
	var oldest sql.NullTime
	var unanswered int
	err := s.db.QueryRowContext(ctx, `
		SELECT min(r.due_at), count(r.first_failed_at)
		FROM session_reevaluations r JOIN sessions s ON s.id = r.session_id
		WHERE s.status = $1`, string(domain.StatusActive)).Scan(&oldest, &unanswered)
	return oldest.Time, unanswered, err
}
