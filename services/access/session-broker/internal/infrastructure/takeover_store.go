package infrastructure

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

const takeoverRequestColumns = `id, session_id, admin_user_id, requester_user_id, account_id, protocol,
	mode, status, consent_mode, justification, ticket_reference, duration_minutes,
	requested_at, expires_at, takeover_expires_at, lease_id, decided_at, ended_at,
	consumed_seconds, overrun_seconds, end_reason_code, revision`

func scanTakeoverRequest(sc scanner) (*domain.TakeoverRequest, error) {
	var r domain.TakeoverRequest
	var takeoverExpiresAt, decidedAt, endedAt sql.NullTime
	var leaseID, endReason sql.NullString
	var revision int64
	if err := sc.Scan(&r.ID, &r.SessionID, &r.AdminUserID, &r.RequesterUserID, &r.AccountID,
		&r.Protocol, &r.Mode, &r.Status, &r.ConsentMode, &r.Justification, &r.TicketReference,
		&r.DurationMinutes, &r.RequestedAt, &r.ExpiresAt, &takeoverExpiresAt, &leaseID,
		&decidedAt, &endedAt, &r.ConsumedSeconds, &r.OverrunSeconds, &endReason, &revision); err != nil {
		return nil, err
	}
	r.RequestedAt, r.ExpiresAt = r.RequestedAt.UTC(), r.ExpiresAt.UTC()
	if takeoverExpiresAt.Valid {
		t := takeoverExpiresAt.Time.UTC()
		r.TakeoverExpiresAt = &t
	}
	if leaseID.Valid {
		r.LeaseID = leaseID.String
	}
	if decidedAt.Valid {
		t := decidedAt.Time.UTC()
		r.DecidedAt = &t
	}
	if endedAt.Valid {
		t := endedAt.Time.UTC()
		r.EndedAt = &t
	}
	if endReason.Valid {
		r.EndReasonCode = endReason.String
	}
	if revision > 0 {
		r.Revision = uint64(revision)
	}
	return &r, nil
}

func loadTakeoverRequest(ctx context.Context, q querier, sessionID, requestID string, lock bool) (*domain.TakeoverRequest, error) {
	query := `SELECT ` + takeoverRequestColumns + ` FROM session_takeover_requests WHERE session_id=$1 AND id=$2`
	if lock {
		query += ` FOR UPDATE`
	}
	r, err := scanTakeoverRequest(q.QueryRowContext(ctx, query, sessionID, requestID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	return r, err
}

func (s *PostgresStore) verifyTakeoverProjection(sess *domain.Session, request *domain.TakeoverRequest) error {
	if sess.TakeoverRequestID == "" || sess.TakeoverRequestID != request.ID || len(sess.TakeoverStateDigest) != 32 {
		return domain.ErrMetadataIntegrity
	}
	if err := request.Validate(); err != nil {
		return fmt.Errorf("%w: invalid takeover projection: %v", domain.ErrMetadataIntegrity, err)
	}
	digest := domain.TakeoverStateDigest(*request)
	if !bytes.Equal(digest[:], sess.TakeoverStateDigest) {
		return domain.ErrMetadataIntegrity
	}
	return nil
}

func truncateTakeoverTimes(request *domain.TakeoverRequest) {
	request.RequestedAt = request.RequestedAt.UTC().Truncate(time.Microsecond)
	request.ExpiresAt = request.ExpiresAt.UTC().Truncate(time.Microsecond)
	if request.TakeoverExpiresAt != nil {
		t := request.TakeoverExpiresAt.UTC().Truncate(time.Microsecond)
		request.TakeoverExpiresAt = &t
	}
	if request.DecidedAt != nil {
		t := request.DecidedAt.UTC().Truncate(time.Microsecond)
		request.DecidedAt = &t
	}
	if request.EndedAt != nil {
		t := request.EndedAt.UTC().Truncate(time.Microsecond)
		request.EndedAt = &t
	}
}

func (s *PostgresStore) writeTakeoverState(ctx context.Context, tx *sql.Tx, sess *domain.Session, request *domain.TakeoverRequest) error {
	truncateTakeoverTimes(request)
	if err := request.Validate(); err != nil {
		return err
	}
	digest := domain.TakeoverStateDigest(*request)
	next := *sess
	next.TakeoverRequestID = request.ID
	next.TakeoverStateDigest = append([]byte(nil), digest[:]...)
	if err := s.update(ctx, tx, &next, ""); err != nil {
		return err
	}
	*sess = next
	return nil
}

func persistTakeoverRequest(ctx context.Context, tx *sql.Tx, request *domain.TakeoverRequest, expected uint64) error {
	// Before the row is written, not only before it is signed: PostgreSQL rounds to the microsecond,
	// the digest cuts to it, and one takeover in two would then look forged.
	truncateTakeoverTimes(request)
	res, err := tx.ExecContext(ctx, `UPDATE session_takeover_requests SET status=$1, decided_at=$2, ended_at=$3,
		takeover_expires_at=$4, lease_id=$5, consumed_seconds=$6, overrun_seconds=$7,
		end_reason_code=$8, revision=$9 WHERE session_id=$10 AND id=$11 AND revision=$12`,
		request.Status, request.DecidedAt, request.EndedAt, request.TakeoverExpiresAt,
		nullableString(request.LeaseID), request.ConsumedSeconds, request.OverrunSeconds,
		nullableString(request.EndReasonCode), int64(request.Revision),
		request.SessionID, request.ID, int64(expected))
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return domain.ErrConflict
	}
	return nil
}

func (s *PostgresStore) CreateTakeoverRequest(ctx context.Context, request *domain.TakeoverRequest) error {
	if request == nil {
		return domain.ErrInvalidTakeoverRequest
	}
	truncateTakeoverTimes(request)
	if err := request.Validate(); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	r, err := s.lockRow(ctx, tx, request.SessionID)
	if err != nil {
		return err
	}
	if r == nil {
		return domain.ErrNotFound
	}
	sess, err := s.writable(r)
	if err != nil {
		return err
	}
	if sess.Status != domain.StatusActive ||
		(sess.Protocol != domain.TakeoverProtocolRDP && sess.Protocol != domain.TakeoverProtocolVNC) ||
		request.RequesterUserID != sess.Holder() ||
		request.AccountID != sess.PrivilegedAccountID ||
		request.Protocol != sess.Protocol ||
		request.AdminUserID == sess.Holder() ||
		request.ExpiresAt.After(sess.ExpiresAt) {
		return domain.ErrConflict
	}
	if sess.TakeoverRequestID != "" {
		current, err := loadTakeoverRequest(ctx, tx, sess.ID, sess.TakeoverRequestID, true)
		if err != nil {
			return err
		}
		if !domain.TakeoverStatusTerminal(current.Status) {
			return domain.ErrConflict
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO session_takeover_requests (
		id, session_id, admin_user_id, requester_user_id, account_id, protocol, mode, status,
		consent_mode, justification, ticket_reference, duration_minutes, requested_at, expires_at,
		takeover_expires_at, lease_id, decided_at, ended_at, consumed_seconds, overrun_seconds,
		end_reason_code, revision)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22)`,
		request.ID, request.SessionID, request.AdminUserID, request.RequesterUserID, request.AccountID,
		request.Protocol, request.Mode, request.Status, request.ConsentMode, request.Justification,
		request.TicketReference, request.DurationMinutes, request.RequestedAt, request.ExpiresAt,
		request.TakeoverExpiresAt, nullableString(request.LeaseID), request.DecidedAt, request.EndedAt,
		request.ConsumedSeconds, request.OverrunSeconds, nullableString(request.EndReasonCode), int64(request.Revision))
	if err != nil {
		return err
	}
	if err := s.writeTakeoverState(ctx, tx, sess, request); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if err := s.attest(ctx, sess); err != nil {
		return fmt.Errorf("attest takeover metadata after commit: %w", err)
	}
	return nil
}

func (s *PostgresStore) GetTakeoverRequest(ctx context.Context, sessionID, requestID string) (*domain.TakeoverRequest, error) {
	r, err := scanRow(s.db.QueryRowContext(ctx, `SELECT `+sessionColumns+` FROM sessions WHERE id=$1`, sessionID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	sess, err := s.verified(r)
	if err != nil {
		return nil, err
	}
	if err := s.againstHead(ctx, sess); err != nil {
		return nil, err
	}
	request, err := loadTakeoverRequest(ctx, s.db, sessionID, requestID, false)
	if err != nil {
		return nil, err
	}
	if err := s.verifyTakeoverProjection(sess, request); err != nil {
		return nil, err
	}
	return request, nil
}

func (s *PostgresStore) CurrentTakeoverRequest(ctx context.Context, sessionID string) (*domain.TakeoverRequest, error) {
	r, err := scanRow(s.db.QueryRowContext(ctx, `SELECT `+sessionColumns+` FROM sessions WHERE id=$1`, sessionID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	sess, err := s.verified(r)
	if err != nil {
		return nil, err
	}
	if err := s.againstHead(ctx, sess); err != nil {
		return nil, err
	}
	if sess.TakeoverRequestID == "" {
		return nil, domain.ErrNotFound
	}
	request, err := loadTakeoverRequest(ctx, s.db, sessionID, sess.TakeoverRequestID, false)
	if err != nil {
		return nil, err
	}
	if err := s.verifyTakeoverProjection(sess, request); err != nil {
		return nil, err
	}
	return request, nil
}

func (s *PostgresStore) DecideTakeoverRequest(ctx context.Context, sessionID, requestID, requesterID, decision string, at time.Time) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	r, err := s.lockRow(ctx, tx, sessionID)
	if err != nil {
		return false, err
	}
	if r == nil {
		return false, domain.ErrNotFound
	}
	sess, err := s.writable(r)
	if err != nil {
		return false, err
	}
	request, err := loadTakeoverRequest(ctx, tx, sessionID, requestID, true)
	if err != nil {
		return false, err
	}
	if sess.TakeoverRequestID != request.ID {
		return false, domain.ErrMetadataIntegrity
	}
	if err := s.verifyTakeoverProjection(sess, request); err != nil {
		return false, err
	}
	expected := request.Revision
	if err := request.Decide(requesterID, decision, at); err != nil {
		return false, err
	}
	if err := persistTakeoverRequest(ctx, tx, request, expected); err != nil {
		return false, err
	}
	if err := s.writeTakeoverState(ctx, tx, sess, request); err != nil {
		return false, err
	}
	event := request.AnsweredEvent("session.takeover_decided", map[string]string{"decision": decision})
	if err := insertShadowAuditOutbox(ctx, tx, event, at.UTC()); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	if err := s.attest(ctx, sess); err != nil {
		return false, fmt.Errorf("attest takeover decision: %w", err)
	}
	return true, nil
}

func (s *PostgresStore) MarkTakeoverNotificationDelivered(ctx context.Context, sessionID, requestID string, at time.Time) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	r, err := s.lockRow(ctx, tx, sessionID)
	if err != nil {
		return false, err
	}
	if r == nil {
		return false, domain.ErrNotFound
	}
	sess, err := s.writable(r)
	if err != nil {
		return false, err
	}
	request, err := loadTakeoverRequest(ctx, tx, sessionID, requestID, true)
	if err != nil {
		return false, err
	}
	if sess.TakeoverRequestID != request.ID {
		return false, domain.ErrMetadataIntegrity
	}
	if err := s.verifyTakeoverProjection(sess, request); err != nil {
		return false, err
	}
	if request.Status == domain.TakeoverApproved {
		return false, nil
	}
	expected := request.Revision
	if err := request.NotificationDelivered(at); err != nil {
		return false, err
	}
	if err := persistTakeoverRequest(ctx, tx, request, expected); err != nil {
		return false, err
	}
	if err := s.writeTakeoverState(ctx, tx, sess, request); err != nil {
		return false, err
	}
	event := request.AnsweredEvent("session.takeover_notification_acknowledged", map[string]string{"delivery": "persistent_portal_banner"})
	if err := insertShadowAuditOutbox(ctx, tx, event, at.UTC()); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	if err := s.attest(ctx, sess); err != nil {
		return false, fmt.Errorf("attest takeover notification: %w", err)
	}
	return true, nil
}

func (s *PostgresStore) StartTakeover(ctx context.Context, sessionID, requestID, leaseID string, takeoverDeadline, at time.Time) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	r, err := s.lockRow(ctx, tx, sessionID)
	if err != nil {
		return false, err
	}
	if r == nil {
		return false, domain.ErrNotFound
	}
	sess, err := s.writable(r)
	if err != nil {
		return false, err
	}
	request, err := loadTakeoverRequest(ctx, tx, sessionID, requestID, true)
	if err != nil {
		return false, err
	}
	if sess.TakeoverRequestID != request.ID {
		return false, domain.ErrMetadataIntegrity
	}
	if err := s.verifyTakeoverProjection(sess, request); err != nil {
		return false, err
	}
	reservedSeconds := request.DurationMinutes * 60
	expected := request.Revision
	if err := request.Start(at, sess.ExpiresAt, reservedSeconds, leaseID, takeoverDeadline); err != nil {
		return false, err
	}
	if err := persistTakeoverRequest(ctx, tx, request, expected); err != nil {
		return false, err
	}
	if err := s.writeTakeoverState(ctx, tx, sess, request); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	if err := s.attest(ctx, sess); err != nil {
		return false, fmt.Errorf("attest takeover start: %w", err)
	}
	return true, nil
}

// EndTakeover is domain.TakeoverRepository.EndTakeover. The event is owed by the transaction that ends
// the takeover: no Broker can write an end it did not make, nor die between the two and lose it.
func (s *PostgresStore) EndTakeover(ctx context.Context, sessionID, requestID string, end domain.TakeoverEnd) (domain.TakeoverEndResult, bool, error) {
	if end.ActorID == "" {
		return domain.TakeoverEndResult{}, false, fmt.Errorf("%w: an end without its actor", domain.ErrInvalidTakeoverRequest)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.TakeoverEndResult{}, false, err
	}
	defer func() { _ = tx.Rollback() }()
	r, err := s.lockRow(ctx, tx, sessionID)
	if err != nil {
		return domain.TakeoverEndResult{}, false, err
	}
	if r == nil {
		return domain.TakeoverEndResult{}, false, domain.ErrNotFound
	}
	sess, err := s.writable(r)
	if err != nil {
		return domain.TakeoverEndResult{}, false, err
	}
	request, err := loadTakeoverRequest(ctx, tx, sessionID, requestID, true)
	if err != nil {
		return domain.TakeoverEndResult{}, false, err
	}
	if sess.TakeoverRequestID != request.ID {
		return domain.TakeoverEndResult{}, false, domain.ErrMetadataIntegrity
	}
	if err := s.verifyTakeoverProjection(sess, request); err != nil {
		return domain.TakeoverEndResult{}, false, err
	}
	if request.EndedAt != nil {
		return domain.TakeoverEndResult{ConsumedSeconds: request.ConsumedSeconds, OverrunSeconds: request.OverrunSeconds}, false, nil
	}
	consumed := 0
	if request.TakeoverExpiresAt != nil && request.DecidedAt != nil {
		endAt := end.At
		if endAt.After(*request.TakeoverExpiresAt) {
			endAt = *request.TakeoverExpiresAt
		}
		elapsed := endAt.Sub(*request.DecidedAt)
		if elapsed < 0 {
			elapsed = 0
		}
		consumed = int((elapsed + time.Second - 1) / time.Second)
		if consumed > domain.TakeoverMaximumSeconds {
			consumed = domain.TakeoverMaximumSeconds
		}
	}
	result := domain.TakeoverEndResult{ConsumedSeconds: consumed}
	expected := request.Revision
	if err := request.End(end.Status, end.ReasonCode, result, end.At); err != nil {
		return domain.TakeoverEndResult{}, false, err
	}
	if err := persistTakeoverRequest(ctx, tx, request, expected); err != nil {
		return domain.TakeoverEndResult{}, false, err
	}
	if err := s.writeTakeoverState(ctx, tx, sess, request); err != nil {
		return domain.TakeoverEndResult{}, false, err
	}
	if err := insertShadowAuditOutbox(ctx, tx, request.EndedEvent(end), end.At.UTC()); err != nil {
		return domain.TakeoverEndResult{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return domain.TakeoverEndResult{}, false, err
	}
	if err := s.attest(ctx, sess); err != nil {
		return domain.TakeoverEndResult{}, false, fmt.Errorf("attest takeover end: %w", err)
	}
	return result, true, nil
}

// ListDueTakeovers returns only active, expired leases. Each row is re-read through the
// attested session projection before it is handed to the reconciliation worker. One that cannot be
// read is left out and said in the error, which comes with the others: it must not keep them open.
func (s *PostgresStore) ListDueTakeovers(ctx context.Context, at time.Time, limit int) ([]*domain.TakeoverRequest, error) {
	if limit < 1 || limit > 500 {
		return nil, domain.ErrInvalidTakeoverRequest
	}
	rows, err := s.db.QueryContext(ctx, `SELECT session_id, id FROM session_takeover_requests
		WHERE status = 'active' AND takeover_expires_at <= $1
		ORDER BY takeover_expires_at, session_id, id LIMIT $2`, at.UTC(), limit)
	if err != nil {
		return nil, err
	}
	type ref struct{ sessionID, requestID string }
	refs := make([]ref, 0, limit)
	for rows.Next() {
		var item ref
		if err := rows.Scan(&item.sessionID, &item.requestID); err != nil {
			rows.Close()
			return nil, err
		}
		refs = append(refs, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	out := make([]*domain.TakeoverRequest, 0, len(refs))
	var unreadable []error
	for _, item := range refs {
		request, err := s.GetTakeoverRequest(ctx, item.sessionID, item.requestID)
		if err != nil {
			unreadable = append(unreadable, fmt.Errorf("takeover %s: %w", item.requestID, err))
			continue
		}
		out = append(out, request)
	}
	return out, errors.Join(unreadable...)
}
