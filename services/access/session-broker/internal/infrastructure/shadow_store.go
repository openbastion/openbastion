package infrastructure

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/lib/pq"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

const shadowRequestColumns = `id, session_id, observer_user_id, requester_user_id, account_id, protocol,
	status, consent_mode, justification, ticket_reference, duration_minutes,
	requested_at, expires_at, observation_expires_at, lease_id, decided_at, ended_at,
	consumed_seconds, overrun_seconds, end_reason_code, revision`

func scanShadowRequest(sc scanner) (*domain.ShadowRequest, error) {
	var r domain.ShadowRequest
	var observationExpiresAt, decidedAt, endedAt sql.NullTime
	var leaseID sql.NullString
	var endReason sql.NullString
	var revision int64
	if err := sc.Scan(&r.ID, &r.SessionID, &r.ObserverUserID, &r.RequesterUserID, &r.AccountID,
		&r.Protocol, &r.Status, &r.ConsentMode, &r.Justification, &r.TicketReference,
		&r.DurationMinutes, &r.RequestedAt, &r.ExpiresAt, &observationExpiresAt, &leaseID, &decidedAt, &endedAt,
		&r.ConsumedSeconds, &r.OverrunSeconds, &endReason, &revision); err != nil {
		return nil, err
	}
	r.RequestedAt, r.ExpiresAt = r.RequestedAt.UTC(), r.ExpiresAt.UTC()
	if observationExpiresAt.Valid {
		t := observationExpiresAt.Time.UTC()
		r.ObservationExpiresAt = &t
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

func scanShadowBudget(sc scanner) (*domain.ShadowBudget, error) {
	var b domain.ShadowBudget
	var activeSince sql.NullTime
	var revision int64
	if err := sc.Scan(&b.SessionID, &b.ConsumedSeconds, &b.ReservedSeconds, &b.ReservedRequestID,
		&b.ActiveRequestID, &activeSince, &revision); err != nil {
		return nil, err
	}
	if activeSince.Valid {
		t := activeSince.Time.UTC()
		b.ActiveSince = &t
	}
	if revision > 0 {
		b.Revision = uint64(revision)
	}
	return &b, nil
}

func (s *PostgresStore) lockShadowSession(ctx context.Context, tx *sql.Tx, sessionID string, verified *domain.Session) (*domain.Session, error) {
	r, err := s.lockRow(ctx, tx, sessionID)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, domain.ErrNotFound
	}
	// Verify the independent Audit head before opening the transaction. Once the row is locked,
	// compare its exact attested revision/MAC to the snapshot; a concurrent writer yields a retryable
	// conflict rather than holding a PostgreSQL lock while making an internal network call.
	if verified == nil || r.sess.MetadataRevision != verified.MetadataRevision ||
		!bytes.Equal(domain.CanonicalMetadata(&r.sess), domain.CanonicalMetadata(verified)) {
		return nil, domain.ErrConflict
	}
	return s.writable(r)
}

func loadShadowRequest(ctx context.Context, q querier, sessionID, requestID string, lock bool) (*domain.ShadowRequest, error) {
	query := `SELECT ` + shadowRequestColumns + ` FROM session_shadow_requests WHERE session_id=$1 AND id=$2`
	if lock {
		query += ` FOR UPDATE`
	}
	r, err := scanShadowRequest(q.QueryRowContext(ctx, query, sessionID, requestID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	return r, err
}

func loadShadowBudget(ctx context.Context, q querier, sessionID string, lock bool) (*domain.ShadowBudget, error) {
	query := `SELECT session_id, consumed_seconds, reserved_seconds, COALESCE(reserved_request_id,''),
		COALESCE(active_request_id,''), active_since, revision FROM session_shadow_budgets WHERE session_id=$1`
	if lock {
		query += ` FOR UPDATE`
	}
	b, err := scanShadowBudget(q.QueryRowContext(ctx, query, sessionID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrMetadataIntegrity
	}
	return b, err
}

func ensureShadowBudget(ctx context.Context, tx *sql.Tx, sessionID string) (*domain.ShadowBudget, error) {
	if _, err := tx.ExecContext(ctx, `INSERT INTO session_shadow_budgets (session_id, revision) VALUES ($1,1) ON CONFLICT (session_id) DO NOTHING`, sessionID); err != nil {
		return nil, err
	}
	return loadShadowBudget(ctx, tx, sessionID, true)
}

func verifyShadowProjection(sess *domain.Session, request *domain.ShadowRequest, budget *domain.ShadowBudget) error {
	if sess.ShadowRequestID == "" || sess.ShadowRequestID != request.ID || len(sess.ShadowStateDigest) != 32 {
		return domain.ErrMetadataIntegrity
	}
	if err := domain.ValidateShadowState(*request, *budget); err != nil {
		return fmt.Errorf("%w: invalid Shadow projection: %v", domain.ErrMetadataIntegrity, err)
	}
	digest := domain.ShadowStateDigest(*request, *budget)
	if !bytes.Equal(digest[:], sess.ShadowStateDigest) {
		return domain.ErrMetadataIntegrity
	}
	return nil
}

func (s *PostgresStore) currentShadowState(ctx context.Context, q querier, sess *domain.Session, lock bool) (*domain.ShadowRequest, *domain.ShadowBudget, error) {
	if sess.ShadowRequestID == "" {
		return nil, nil, domain.ErrNotFound
	}
	r, err := loadShadowRequest(ctx, q, sess.ID, sess.ShadowRequestID, lock)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, nil, domain.ErrMetadataIntegrity
		}
		return nil, nil, err
	}
	b, err := loadShadowBudget(ctx, q, sess.ID, lock)
	if err != nil {
		return nil, nil, err
	}
	if err := verifyShadowProjection(sess, r, b); err != nil {
		return nil, nil, err
	}
	return r, b, nil
}

func (s *PostgresStore) writeShadowState(ctx context.Context, tx *sql.Tx, sess *domain.Session, request *domain.ShadowRequest, budget *domain.ShadowBudget) error {
	domain.TruncateShadowTimes(request, budget)
	if err := domain.ValidateShadowState(*request, *budget); err != nil {
		return err
	}
	digest := domain.ShadowStateDigest(*request, *budget)
	next := *sess
	next.ShadowRequestID = request.ID
	next.ShadowStateDigest = append([]byte(nil), digest[:]...)
	if err := s.update(ctx, tx, &next, ""); err != nil {
		return err
	}
	*sess = next
	return nil
}

func persistShadowRequest(ctx context.Context, tx *sql.Tx, request *domain.ShadowRequest, expected uint64) error {
	res, err := tx.ExecContext(ctx, `UPDATE session_shadow_requests SET status=$1, decided_at=$2, ended_at=$3,
		observation_expires_at=$4, lease_id=$5, consumed_seconds=$6, overrun_seconds=$7, end_reason_code=$8,
		revision=$9 WHERE session_id=$10 AND id=$11 AND revision=$12`,
		request.Status, request.DecidedAt, request.EndedAt, request.ObservationExpiresAt, nullableString(request.LeaseID),
		request.ConsumedSeconds, request.OverrunSeconds, nullableString(request.EndReasonCode),
		int64(request.Revision), request.SessionID, request.ID, int64(expected))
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

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func persistShadowBudget(ctx context.Context, tx *sql.Tx, budget *domain.ShadowBudget, expected uint64) error {
	var reservedID, activeID any
	if budget.ReservedRequestID != "" {
		reservedID = budget.ReservedRequestID
	}
	if budget.ActiveRequestID != "" {
		activeID = budget.ActiveRequestID
	}
	res, err := tx.ExecContext(ctx, `UPDATE session_shadow_budgets SET consumed_seconds=$1, reserved_seconds=$2,
		reserved_request_id=$3, active_request_id=$4, active_since=$5, revision=$6
		WHERE session_id=$7 AND revision=$8`, budget.ConsumedSeconds, budget.ReservedSeconds,
		reservedID, activeID, budget.ActiveSince, int64(budget.Revision), budget.SessionID, int64(expected))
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

func (s *PostgresStore) commitShadowState(ctx context.Context, tx *sql.Tx, sess *domain.Session) error {
	if err := tx.Commit(); err != nil {
		return err
	}
	if err := s.attest(ctx, sess); err != nil {
		return fmt.Errorf("attest Shadow metadata after commit: %w", err)
	}
	return nil
}

func shadowStoreError(err error) error {
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && (pqErr.Code == "23505" || pqErr.Code == "23503" || pqErr.Code == "23514") {
		return domain.ErrConflict
	}
	return err
}

// CreateShadowRequest inserts the first state and its budget under the target session row lock.
// A pending/active request is unique per target session across every Broker replica.
func (s *PostgresStore) CreateShadowRequest(ctx context.Context, request *domain.ShadowRequest) error {
	if request == nil {
		return domain.ErrInvalidShadowRequest
	}
	// Store exactly the times that writeShadowState hashes (ADR-0116).
	domain.TruncateShadowTimes(request, nil)
	if err := request.Validate(); err != nil {
		return err
	}
	if (request.ConsentMode == domain.ShadowConsentExplicit && request.Status != domain.ShadowPendingConsent) ||
		(request.ConsentMode == domain.ShadowConsentNotificationOnly && request.Status != domain.ShadowNotificationRequired) {
		return domain.ErrInvalidShadowRequest
	}
	verified, err := s.Get(ctx, request.SessionID)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	sess, err := s.lockShadowSession(ctx, tx, request.SessionID, verified)
	if err != nil {
		return err
	}
	if sess.EffectiveStatus(request.RequestedAt) != domain.StatusActive || sess.Protocol != request.Protocol ||
		sess.PrivilegedAccountID != request.AccountID || sess.Holder() != request.RequesterUserID ||
		!request.ExpiresAt.After(request.RequestedAt) || request.ExpiresAt.After(sess.ExpiresAt) {
		return domain.ErrConflict
	}
	budget, err := ensureShadowBudget(ctx, tx, request.SessionID)
	if err != nil {
		return err
	}
	if err := budget.Validate(); err != nil {
		return domain.ErrMetadataIntegrity
	}
	if budget.ReservedRequestID != "" || budget.ActiveRequestID != "" {
		return domain.ErrConflict
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO session_shadow_requests (`+shadowRequestColumns+`)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21)`,
		request.ID, request.SessionID, request.ObserverUserID, request.RequesterUserID, request.AccountID,
		request.Protocol, request.Status, request.ConsentMode, request.Justification, request.TicketReference,
		request.DurationMinutes, request.RequestedAt, request.ExpiresAt, request.ObservationExpiresAt, nullableString(request.LeaseID),
		request.DecidedAt, request.EndedAt, request.ConsumedSeconds, request.OverrunSeconds,
		nullableString(request.EndReasonCode), int64(request.Revision))
	if err != nil {
		return shadowStoreError(err)
	}
	if err := s.writeShadowState(ctx, tx, sess, request, budget); err != nil {
		return err
	}
	if err := s.commitShadowState(ctx, tx, sess); err != nil {
		return err
	}
	return nil
}

// GetShadowRequest returns only the current request. Historical requests are audit-search material;
// a stale request ID cannot be used to mint a capability after a newer request replaced it.
func (s *PostgresStore) GetShadowRequest(ctx context.Context, sessionID, requestID string) (*domain.ShadowRequest, *domain.ShadowBudget, error) {
	return s.readShadow(ctx, sessionID, func(current string) bool { return current == requestID })
}

func (s *PostgresStore) CurrentShadowRequest(ctx context.Context, sessionID string) (*domain.ShadowRequest, *domain.ShadowBudget, error) {
	return s.readShadow(ctx, sessionID, func(string) bool { return true })
}

func (s *PostgresStore) readShadow(ctx context.Context, sessionID string, wanted func(current string) bool) (*domain.ShadowRequest, *domain.ShadowBudget, error) {
	var request *domain.ShadowRequest
	var budget *domain.ShadowBudget
	_, err := s.read(ctx, sessionID, func(q querier, sess *domain.Session) (err error) {
		if !wanted(sess.ShadowRequestID) {
			return domain.ErrNotFound
		}
		request, budget, err = s.currentShadowState(ctx, q, sess, false)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return request, budget, nil
}

func (s *PostgresStore) mutateShadowState(ctx context.Context, sessionID, requestID string, mutate func(*domain.Session, *domain.ShadowRequest, *domain.ShadowBudget) error) (bool, error) {
	return s.mutateShadowStateWithAudit(ctx, sessionID, requestID, nil, mutate)
}

const maxShadowStateConflictRetries = 5

// mutateShadowStateWithAudit retries optimistic session-snapshot conflicts. Independent Broker
// replicas can read the same attested session revision before either acquires its row lock; the
// loser must reload the committed projection and retry rather than turning a benign concurrent
// lifecycle transition into a 503. Domain transition conflicts remain authoritative.
func (s *PostgresStore) mutateShadowStateWithAudit(ctx context.Context, sessionID, requestID string, event *domain.ShadowAuditOutboxEvent, mutate func(*domain.Session, *domain.ShadowRequest, *domain.ShadowBudget) error) (bool, error) {
	for attempt := 0; ; attempt++ {
		changed, err := s.mutateShadowStateWithAuditOnce(ctx, sessionID, requestID, event, mutate)
		if !errors.Is(err, domain.ErrConflict) || attempt+1 >= maxShadowStateConflictRetries {
			return changed, err
		}
		delay := time.Duration(attempt+1) * 5 * time.Millisecond
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false, ctx.Err()
		case <-timer.C:
		}
	}
}

func (s *PostgresStore) mutateShadowStateWithAuditOnce(ctx context.Context, sessionID, requestID string, event *domain.ShadowAuditOutboxEvent, mutate func(*domain.Session, *domain.ShadowRequest, *domain.ShadowBudget) error) (bool, error) {
	verified, err := s.Get(ctx, sessionID)
	if err != nil {
		return false, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	sess, err := s.lockShadowSession(ctx, tx, sessionID, verified)
	if err != nil {
		return false, err
	}
	if sess.ShadowRequestID == "" || sess.ShadowRequestID != requestID {
		return false, domain.ErrNotFound
	}
	r, b, err := s.currentShadowState(ctx, tx, sess, true)
	if err != nil {
		return false, err
	}
	oldRequestRevision, oldBudgetRevision := r.Revision, b.Revision
	if err := mutate(sess, r, b); err != nil {
		return false, err
	}
	// Store exactly the times that writeShadowState hashes (ADR-0116).
	domain.TruncateShadowTimes(r, b)
	if r.Revision != oldRequestRevision {
		if err := persistShadowRequest(ctx, tx, r, oldRequestRevision); err != nil {
			return false, err
		}
	}
	if b.Revision != oldBudgetRevision {
		if err := persistShadowBudget(ctx, tx, b, oldBudgetRevision); err != nil {
			return false, err
		}
	}
	if err := s.writeShadowState(ctx, tx, sess, r, b); err != nil {
		return false, err
	}
	if event != nil {
		if event.ID == "" || event.ActorID == "" || event.Action == "" || event.ResourceType == "" || event.ResourceID == "" {
			return false, fmt.Errorf("invalid Shadow audit outbox event")
		}
		if err := insertShadowAuditOutbox(ctx, tx, *event, time.Now().UTC()); err != nil {
			return false, err
		}
	}
	if err := s.commitShadowState(ctx, tx, sess); err != nil {
		return false, err
	}
	return true, nil
}

func (s *PostgresStore) DecideShadowRequest(ctx context.Context, sessionID, requestID, requesterID, decision string, at time.Time) (bool, error) {
	event := &domain.ShadowAuditOutboxEvent{}
	return s.mutateShadowStateWithAudit(ctx, sessionID, requestID, event, func(_ *domain.Session, r *domain.ShadowRequest, _ *domain.ShadowBudget) error {
		*event = r.AnsweredEvent("session.shadow_decision", map[string]string{"decision": decision})
		return r.Decide(requesterID, decision, at)
	})
}

func (s *PostgresStore) MarkShadowNotificationDelivered(ctx context.Context, sessionID, requestID string, at time.Time) (bool, error) {
	event := &domain.ShadowAuditOutboxEvent{}
	changed, err := s.mutateShadowStateWithAudit(ctx, sessionID, requestID, event, func(_ *domain.Session, r *domain.ShadowRequest, _ *domain.ShadowBudget) error {
		if r.Status == domain.ShadowApproved && r.ConsentMode == domain.ShadowConsentNotificationOnly {
			return errShadowAlreadyNotified
		}
		*event = r.AnsweredEvent("session.shadow_notification_acknowledged", map[string]string{"delivery": "portal_banner_rendered"})
		return r.NotificationDelivered(at)
	})
	if errors.Is(err, errShadowAlreadyNotified) {
		return false, nil
	}
	return changed, err
}

func (s *PostgresStore) ReserveShadowBudget(ctx context.Context, sessionID, requestID string, seconds int, at time.Time) (*domain.ShadowBudget, error) {
	var out *domain.ShadowBudget
	_, err := s.mutateShadowState(ctx, sessionID, requestID, func(sess *domain.Session, r *domain.ShadowRequest, b *domain.ShadowBudget) error {
		if r.Status != domain.ShadowApproved || at.IsZero() || !at.Before(r.ExpiresAt) || seconds > r.DurationMinutes*60 {
			return domain.ErrShadowConflict
		}
		if err := b.Reserve(requestID, seconds); err != nil {
			return err
		}
		copy := *b
		out = &copy
		return nil
	})
	return out, err
}

func (s *PostgresStore) StartShadowObservation(ctx context.Context, sessionID, requestID, leaseID string, observationDeadline, at time.Time) (bool, error) {
	return s.mutateShadowState(ctx, sessionID, requestID, func(sess *domain.Session, r *domain.ShadowRequest, b *domain.ShadowBudget) error {
		if err := r.Start(at, sess.ExpiresAt, b.ReservedSeconds, leaseID, observationDeadline); err != nil {
			return err
		}
		return b.Start(requestID, at)
	})
}

func (s *PostgresStore) ListActiveShadowLeases(ctx context.Context, afterSessionID, afterRequestID string, limit int) ([]domain.ShadowLeaseRef, error) {
	if ctx == nil || limit < 1 || limit > 500 || (afterSessionID == "") != (afterRequestID == "") {
		return nil, domain.ErrInvalidShadowRequest
	}
	rows, err := s.db.QueryContext(ctx, `SELECT session_id,id FROM session_shadow_requests WHERE status='active' AND (session_id,id) > ($1,$2) ORDER BY session_id,id LIMIT $3`, afterSessionID, afterRequestID, limit)
	if err != nil {
		return nil, fmt.Errorf("list active Shadow leases: %w", err)
	}
	defer rows.Close()
	out := make([]domain.ShadowLeaseRef, 0, limit)
	for rows.Next() {
		var ref domain.ShadowLeaseRef
		if err := rows.Scan(&ref.SessionID, &ref.RequestID); err != nil {
			return nil, fmt.Errorf("scan active Shadow lease: %w", err)
		}
		out = append(out, ref)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate active Shadow leases: %w", err)
	}
	return out, nil
}

var (
	errShadowAlreadyEnded    = errors.New("Shadow observation already ended")
	errShadowAlreadyNotified = errors.New("Shadow banner already shown")
)

func (s *PostgresStore) ListDueShadowObservations(ctx context.Context, now time.Time, limit int) ([]domain.ShadowObservationRef, error) {
	if ctx == nil || now.IsZero() || limit < 1 || limit > 500 {
		return nil, domain.ErrInvalidShadowRequest
	}
	rows, err := s.db.QueryContext(ctx, `SELECT session_id,id FROM session_shadow_requests WHERE status='active' AND observation_expires_at <= $1 ORDER BY observation_expires_at,session_id,id LIMIT $2`, now.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("list due Shadow observations: %w", err)
	}
	defer rows.Close()
	out := make([]domain.ShadowObservationRef, 0, limit)
	for rows.Next() {
		var ref domain.ShadowObservationRef
		if err := rows.Scan(&ref.SessionID, &ref.RequestID); err != nil {
			return nil, fmt.Errorf("scan due Shadow observation: %w", err)
		}
		out = append(out, ref)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate due Shadow observations: %w", err)
	}
	return out, nil
}

func (s *PostgresStore) EndShadowObservation(ctx context.Context, sessionID, requestID, terminalStatus, reasonCode string, at time.Time) (domain.ShadowEndResult, bool, error) {
	return s.endShadowObservation(ctx, sessionID, requestID, terminalStatus, reasonCode, at, nil)
}

func (s *PostgresStore) EndShadowObservationWithAudit(ctx context.Context, sessionID, requestID, actorID, terminalStatus, reasonCode string, at time.Time, eventID string) (domain.ShadowEndResult, bool, error) {
	if eventID == "" {
		return domain.ShadowEndResult{}, false, fmt.Errorf("missing Shadow audit event id")
	}
	event := &domain.ShadowAuditOutboxEvent{ID: eventID, Action: "session.shadow_ended", ResourceType: "session", ResourceID: sessionID, Success: true, DueAt: time.Now().UTC()}
	event.ActorID = actorID
	return s.endShadowObservation(ctx, sessionID, requestID, terminalStatus, reasonCode, at, event)
}

func (s *PostgresStore) endShadowObservation(ctx context.Context, sessionID, requestID, terminalStatus, reasonCode string, at time.Time, event *domain.ShadowAuditOutboxEvent) (domain.ShadowEndResult, bool, error) {
	var result domain.ShadowEndResult
	mutate := func(_ *domain.Session, r *domain.ShadowRequest, b *domain.ShadowBudget) error {
		if r.EndedAt != nil && domain.ShadowStatusTerminal(r.Status) {
			result = domain.ShadowEndResult{ConsumedSeconds: r.ConsumedSeconds, OverrunSeconds: r.OverrunSeconds}
			return errShadowAlreadyEnded
		}
		switch {
		case b.ActiveRequestID == requestID:
			var finishErr error
			result, finishErr = b.Finish(requestID, at)
			if finishErr != nil {
				return finishErr
			}
		case b.ReservedRequestID == requestID:
			if err := b.ReleaseUnused(requestID); err != nil {
				return err
			}
		default:
			// An approved but not yet attached request can be cancelled without consuming budget.
		}
		if err := r.End(terminalStatus, reasonCode, result, at); err != nil {
			return err
		}
		if event != nil {
			if event.ActorID == "" {
				event.ActorID = r.ObserverUserID
			}
			event.Details = map[string]string{"protocol": r.Protocol, "shadow_request_id": r.ID, "status": r.Status,
				"reason_code": reasonCode, "consumed_seconds": fmt.Sprintf("%d", result.ConsumedSeconds), "overrun_seconds": fmt.Sprintf("%d", result.OverrunSeconds)}
		}
		return nil
	}
	var changed bool
	var err error
	if event == nil {
		changed, err = s.mutateShadowState(ctx, sessionID, requestID, mutate)
	} else {
		changed, err = s.mutateShadowStateWithAudit(ctx, sessionID, requestID, event, mutate)
	}
	if errors.Is(err, errShadowAlreadyEnded) {
		return result, false, nil
	}
	return result, changed, err
}

func insertShadowAuditOutbox(ctx context.Context, tx *sql.Tx, event domain.ShadowAuditOutboxEvent, now time.Time) error {
	details, err := json.Marshal(event.Details)
	if err != nil {
		return err
	}
	dueAt := event.DueAt
	if dueAt.IsZero() {
		dueAt = now
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO session_shadow_audit_outbox
		(event_id,actor_id,action,resource_type,resource_id,details,success,due_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, event.ID, event.ActorID, event.Action, event.ResourceType, event.ResourceID, details, event.Success, dueAt)
	return err
}

func (s *PostgresStore) ClaimShadowAuditEvents(ctx context.Context, now time.Time, lease time.Duration, limit int) ([]domain.ShadowAuditOutboxEvent, error) {
	if lease <= 0 || limit < 1 {
		return nil, fmt.Errorf("invalid Shadow audit lease or batch size")
	}
	if limit > 100 {
		limit = 100
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	owed, err := readOwedAudit(ctx, tx, `WHERE due_at <= $1 AND (lease_until IS NULL OR lease_until <= $1)
		ORDER BY due_at,event_id LIMIT $2 FOR UPDATE SKIP LOCKED`, now, limit)
	if err != nil {
		return nil, err
	}
	return leaseOwedAudit(ctx, tx, owed, now, lease)
}

// ClaimSessionAuditEvents is domain.ShadowAuditOutboxRepository.ClaimSessionAuditEvents. It waits for a
// claim in progress rather than skip its rows: a start must not take them for nothing owed.
func (s *PostgresStore) ClaimSessionAuditEvents(ctx context.Context, sessionID string, now time.Time, lease time.Duration) ([]domain.ShadowAuditOutboxEvent, int, error) {
	if sessionID == "" || lease <= 0 {
		return nil, 0, fmt.Errorf("invalid Shadow audit session or lease")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	owed, err := readOwedAudit(ctx, tx, `WHERE resource_type='session' AND resource_id=$1
		ORDER BY created_at,event_id FOR UPDATE`, sessionID)
	if err != nil {
		return nil, 0, err
	}
	free := slices.DeleteFunc(slices.Clone(owed), func(e domain.ShadowAuditOutboxEvent) bool {
		return e.LeaseUntil != nil && e.LeaseUntil.After(now)
	})
	claimed, err := leaseOwedAudit(ctx, tx, free, now, lease)
	return claimed, len(owed) - len(free), err
}

// readOwedAudit locks and reads the rows of the outbox that where selects.
func readOwedAudit(ctx context.Context, tx *sql.Tx, where string, args ...any) ([]domain.ShadowAuditOutboxEvent, error) {
	rows, err := tx.QueryContext(ctx, `SELECT event_id,actor_id,action,resource_type,resource_id,details,success,attempts,lease_until
		FROM session_shadow_audit_outbox `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.ShadowAuditOutboxEvent
	for rows.Next() {
		var event domain.ShadowAuditOutboxEvent
		var details []byte
		if err := rows.Scan(&event.ID, &event.ActorID, &event.Action, &event.ResourceType, &event.ResourceID, &details, &event.Success, &event.Attempts, &event.LeaseUntil); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(details, &event.Details); err != nil {
			return nil, err
		}
		out = append(out, event)
	}
	return out, rows.Err()
}

// leaseOwedAudit leases the rows tx has locked, and commits it.
func leaseOwedAudit(ctx context.Context, tx *sql.Tx, out []domain.ShadowAuditOutboxEvent, now time.Time, lease time.Duration) ([]domain.ShadowAuditOutboxEvent, error) {
	for i := range out {
		var raw [16]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return nil, err
		}
		token := hex.EncodeToString(raw[:])
		until := now.Add(lease)
		if _, err := tx.ExecContext(ctx, `UPDATE session_shadow_audit_outbox SET lease_until=$1,lease_token=$2,attempts=attempts+1 WHERE event_id=$3`, until, token, out[i].ID); err != nil {
			return nil, err
		}
		out[i].LeaseUntil, out[i].LeaseToken, out[i].Attempts = &until, token, out[i].Attempts+1
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *PostgresStore) CompleteShadowAuditEvent(ctx context.Context, eventID, leaseToken string) error {
	// Completion is idempotent: a stale Broker may finish after another Broker
	// reclaimed the event. Its fencing token must not delete the new lease, but
	// that harmless no-op is not a business conflict.
	_, err := s.db.ExecContext(ctx, `DELETE FROM session_shadow_audit_outbox WHERE event_id=$1 AND lease_token=$2`, eventID, leaseToken)
	return err
}

func (s *PostgresStore) RetryShadowAuditEvent(ctx context.Context, eventID, leaseToken string, dueAt time.Time) error {
	result, err := s.db.ExecContext(ctx, `UPDATE session_shadow_audit_outbox SET due_at=$1,lease_until=NULL,lease_token=NULL WHERE event_id=$2 AND lease_token=$3`, dueAt, eventID, leaseToken)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return domain.ErrConflict
	}
	return nil
}

func (s *PostgresStore) ReleaseShadowReservation(ctx context.Context, sessionID, requestID string) (bool, error) {
	return s.mutateShadowState(ctx, sessionID, requestID, func(_ *domain.Session, _ *domain.ShadowRequest, b *domain.ShadowBudget) error {
		return b.ReleaseUnused(requestID)
	})
}

var _ domain.ShadowRepository = (*PostgresStore)(nil)
var _ domain.ShadowAuditOutboxRepository = (*PostgresStore)(nil)
