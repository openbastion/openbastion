package infrastructure

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/openbastion/openbastion/services/access/workflow-service/internal/domain"
)

// The reviews of command lines (ADR-0228 (c)), in both stores.

func newCommandReview(input domain.CreateApprovalInput, hash [32]byte, now time.Time) domain.ApprovalRequest {
	command := *input.Command
	return domain.ApprovalRequest{
		ID: input.RequestID, ResourceType: input.ResourceType, ResourceID: input.ResourceID,
		RequesterUserID: input.RequesterUserID, InitiatorUserID: input.InitiatorUserID, AccountID: input.AccountID,
		Status: domain.ApprovalPending, IdempotencyKey: input.IdempotencyKey, RequestHash: hash,
		DecisionExpiresAt: input.DecisionExpiresAt, CreatedAt: now, Revision: 1, Command: &command,
	}
}

func (s *PostgresStore) CreateCommandReview(ctx context.Context, input domain.CreateApprovalInput, hash [32]byte, now time.Time, event domain.AuditOutboxEvent) (*domain.ApprovalRequest, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	c := input.Command
	inserted, err := tx.ExecContext(ctx, `
		INSERT INTO workflow_requests (id, resource_type, resource_id, requester_user_id, account_id, status, hierarchy_revision,
			idempotency_key, request_hash, decision_expires_at, created_at, initiator_user_id, session_id, rule, program, first_sequence, last_sequence)
		VALUES ($1,$2,$3,$4,$5,'pending',0,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
		ON CONFLICT DO NOTHING`,
		input.RequestID, input.ResourceType, input.ResourceID, input.RequesterUserID, input.AccountID, input.IdempotencyKey, hash[:],
		input.DecisionExpiresAt, now, input.InitiatorUserID, c.SessionID, c.Rule, c.Program, c.FirstSequence, c.LastSequence)
	if err != nil {
		return nil, false, err
	}
	n, err := inserted.RowsAffected()
	if err != nil {
		return nil, false, err
	}
	if n == 0 {
		existing, err := scanApprovalRequest(tx.QueryRowContext(ctx, approvalSelect+` WHERE r.idempotency_key = $1 OR r.id = $2`, input.IdempotencyKey, input.RequestID))
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, domain.ErrConflict // another line of this session waits
		}
		if err != nil {
			return nil, false, err
		}
		if existing.RequestHash != hash {
			return nil, false, domain.ErrIdempotencyConflict
		}
		return existing, false, tx.Commit()
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO workflow_approvals (workflow_request_id, approver_user_id, hierarchy_revision, status, created_at)
		VALUES ($1,'',0,'pending',$2)`, input.RequestID, now); err != nil {
		return nil, false, err
	}
	if err := insertAuditOutbox(ctx, tx, event, now); err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	request := newCommandReview(input, hash, now)
	return &request, true, nil
}

func (s *PostgresStore) ListPendingCommandReviews(ctx context.Context, userID string, limit int, now time.Time) (domain.ApprovalPage, error) {
	rows, err := s.db.QueryContext(ctx, approvalSelect+`
		WHERE r.resource_type = 'command' AND r.status = 'pending' AND r.decision_expires_at > $1
		  AND r.requester_user_id <> $2 AND r.initiator_user_id <> $2
		ORDER BY r.created_at, r.id LIMIT $3`, now, userID, limit+1)
	if err != nil {
		return domain.ApprovalPage{}, err
	}
	defer rows.Close()
	var items []domain.ApprovalRequest
	for rows.Next() {
		item, err := scanApprovalRequest(rows)
		if err != nil {
			return domain.ApprovalPage{}, err
		}
		items = append(items, *item)
	}
	return boundedPage(items, limit), rows.Err()
}

func (s *PostgresStore) ConsumeCommandReview(ctx context.Context, requestID string, now time.Time, event domain.AuditOutboxEvent) (*domain.ApprovalRequest, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	used, err := tx.ExecContext(ctx, `
		UPDATE workflow_requests SET consumed_at = $2
		WHERE id = $1 AND resource_type = 'command' AND status = 'approved' AND consumed_at IS NULL AND decision_expires_at > $2`, requestID, now)
	if err != nil {
		return nil, err
	}
	if n, err := used.RowsAffected(); err != nil {
		return nil, err
	} else if n != 1 {
		return nil, domain.ErrConflict
	}
	if err := insertAuditOutbox(ctx, tx, event, now); err != nil {
		return nil, err
	}
	request, err := scanApprovalRequest(tx.QueryRowContext(ctx, approvalSelect+` WHERE r.id = $1`, requestID))
	if err != nil {
		return nil, err
	}
	return request, tx.Commit()
}

func (s *MemoryStore) CreateCommandReview(_ context.Context, input domain.CreateApprovalInput, hash [32]byte, now time.Time, event domain.AuditOutboxEvent) (*domain.ApprovalRequest, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id, ok := s.idempotency[input.IdempotencyKey]; ok {
		existing := cloneApproval(s.requests[id])
		if existing.RequestHash != hash {
			return nil, false, domain.ErrIdempotencyConflict
		}
		return &existing, false, nil
	}
	for _, r := range s.requests {
		if r.Command != nil && r.Status == domain.ApprovalPending && r.Command.SessionID == input.Command.SessionID {
			return nil, false, domain.ErrConflict
		}
	}
	request := newCommandReview(input, hash, now)
	s.requests[request.ID] = request
	s.idempotency[request.IdempotencyKey] = request.ID
	event.DueAt = now
	s.outbox[event.ID] = event
	copy := cloneApproval(request)
	return &copy, true, nil
}

func (s *MemoryStore) ListPendingCommandReviews(_ context.Context, userID string, limit int, now time.Time) (domain.ApprovalPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var items []domain.ApprovalRequest
	for _, r := range s.requests {
		if r.Command != nil && r.Status == domain.ApprovalPending && r.DecisionExpiresAt.After(now) && !r.IsParty(userID) {
			items = append(items, cloneApproval(r))
		}
	}
	sortApprovalRequests(items)
	return boundedPage(items, limit), nil
}

func (s *MemoryStore) ConsumeCommandReview(_ context.Context, requestID string, now time.Time, event domain.AuditOutboxEvent) (*domain.ApprovalRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.requests[requestID]
	if !ok || r.Command == nil || r.Status != domain.ApprovalApproved || r.ConsumedAt != nil || !r.DecisionExpiresAt.After(now) {
		return nil, domain.ErrConflict
	}
	r.ConsumedAt = &now
	s.requests[requestID] = r
	event.DueAt = now
	s.outbox[event.ID] = event
	copy := cloneApproval(r)
	return &copy, nil
}

// boundedPage keeps limit items, and says whether there were more.
func boundedPage(items []domain.ApprovalRequest, limit int) domain.ApprovalPage {
	page := domain.ApprovalPage{Truncated: len(items) > limit}
	page.Items = items[:min(len(items), limit)]
	page.TotalItems = len(page.Items)
	return page
}
