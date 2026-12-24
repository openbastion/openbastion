package infrastructure

// The state and the roles of an account, changed by an administrator, and the audit events owed for
// what takes an access away (ADR-0229), on both stores.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/lib/pq"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

// ownedByUser are the tables whose rows let an account in, or say it proved something: they go when
// it is disabled, or when its directory no longer vouches for it.
var ownedByUser = []string{"mfa_challenges", "mfa_action_challenges", "mfa_action_grants", "mfa_login_approvals", "trusted_devices", "user_activation_codes"}

// DisableUser is domain.UserAdministrationRepository.DisableUser.
func (s *PostgresStore) DisableUser(ctx context.Context, id string, at time.Time, owed domain.AuditEvent) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE users SET disabled_at = COALESCE(disabled_at, $2), token_epoch = token_epoch + 1 WHERE id = $1`, id, at)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return errOrNotFound(err)
		}
		return endAccess(ctx, tx, id, owed)
	})
}

// endAccess drops what lets id in or proves something for it, tells the Session Broker and keeps owed.
func endAccess(ctx context.Context, tx *sql.Tx, id string, owed domain.AuditEvent) error {
	if err := dropWhatLetsIn(ctx, tx, id); err != nil {
		return err
	}
	if err := Changes.Add(ctx, tx, id); err != nil {
		return err
	}
	return oweAudit(ctx, tx, owed)
}

func dropWhatLetsIn(ctx context.Context, tx *sql.Tx, id string) error {
	for _, table := range ownedByUser {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE user_id = $1`, id); err != nil {
			return err
		}
	}
	return nil
}

// expectRoles locks the account id, and is ErrUserChanged when its roles are no longer expected.
func expectRoles(ctx context.Context, tx *sql.Tx, id string, expected []string) error {
	var before []string
	err := tx.QueryRowContext(ctx, `SELECT roles FROM users WHERE id = $1 FOR UPDATE`, id).Scan(pq.Array(&before))
	if errors.Is(err, sql.ErrNoRows) {
		return ErrUserNotFound
	}
	if err != nil {
		return err
	}
	if !sameRoles(before, expected) {
		return domain.ErrUserChanged
	}
	return nil
}

// EnableUser is domain.UserAdministrationRepository.EnableUser.
func (s *PostgresStore) EnableUser(ctx context.Context, id, revision string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if err := expectRevision(ctx, tx, id, revision); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE users SET disabled_at = NULL, token_epoch = token_epoch + 1 WHERE id = $1`, id)
		return err
	})
}

// SetRoles is domain.UserAdministrationRepository.SetRoles.
func (s *PostgresStore) SetRoles(ctx context.Context, id string, expected, roles []string, owed *domain.AuditEvent) error {
	if roles == nil {
		roles = []string{}
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if err := expectRoles(ctx, tx, id, expected); err != nil {
			return err
		}
		if gainsRole(expected, roles) {
			if _, err := tx.ExecContext(ctx, `DELETE FROM user_activation_codes WHERE user_id = $1`, id); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE users SET roles = $2 WHERE id = $1`, id, pq.Array(roles)); err != nil {
			return err
		}
		if err := Changes.Add(ctx, tx, id); err != nil {
			return err
		}
		if owed == nil {
			return nil
		}
		return oweAudit(ctx, tx, *owed)
	})
}

func oweAudit(ctx context.Context, tx *sql.Tx, e domain.AuditEvent) error {
	details, err := json.Marshal(e.Details)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO authentication_audit_owed (actor_id, action, resource_type, resource_id, details) VALUES ($1, $2, $3, $4, $5)`,
		e.ActorID, e.Action, e.ResourceType, e.ResourceID, details)
	return err
}

// NextOwedAudit is domain.UserAdministrationRepository.NextOwedAudit. One that is refused comes due
// again behind the others: it does not hold them back.
func (s *PostgresStore) NextOwedAudit(ctx context.Context, lease time.Duration) (domain.AuditEvent, bool, error) {
	var e domain.AuditEvent
	var details []byte
	err := s.db.QueryRowContext(ctx, `
		UPDATE authentication_audit_owed SET next_attempt_at = now() + make_interval(secs => $1)
		WHERE seq = (
			SELECT seq FROM authentication_audit_owed WHERE next_attempt_at <= now()
			ORDER BY next_attempt_at, seq LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING seq, actor_id, action, resource_type, resource_id, details`, lease.Seconds()).
		Scan(&e.Seq, &e.ActorID, &e.Action, &e.ResourceType, &e.ResourceID, &details)
	if errors.Is(err, sql.ErrNoRows) {
		return e, false, nil
	}
	if err != nil {
		return e, false, err
	}
	if err := json.Unmarshal(details, &e.Details); err != nil {
		return e, false, err
	}
	return e, true, nil
}

// OwedAuditSent is domain.UserAdministrationRepository.OwedAuditSent.
func (s *PostgresStore) OwedAuditSent(ctx context.Context, seq int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM authentication_audit_owed WHERE seq = $1`, seq)
	return err
}

func (s *PostgresStore) inTx(ctx context.Context, do func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := do(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func errOrNotFound(err error) error {
	if err != nil {
		return err
	}
	return ErrUserNotFound
}

// memoryOwed is an owed event of the in-memory store.
type memoryOwed struct {
	event domain.AuditEvent
	due   time.Time
}

// DisableUser is domain.UserAdministrationRepository.DisableUser. In memory nobody is told: the
// Session Broker's sweep finds it (ADR-0223).
func (s *InMemoryStore) DisableUser(_ context.Context, id string, at time.Time, owed domain.AuditEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.byID[id]
	if !ok {
		return ErrUserNotFound
	}
	if u.DisabledAt == nil {
		at = at.UTC()
		u.DisabledAt = &at
	}
	u.TokenEpoch++
	s.endAccess(id, owed)
	return nil
}

func (s *InMemoryStore) endAccess(id string, owed domain.AuditEvent) {
	s.dropWhatLetsIn(id)
	s.oweAudit(owed)
}

func (s *InMemoryStore) dropWhatLetsIn(id string) {
	maps.DeleteFunc(s.mfa.challenges, func(_ string, c domain.MFAChallenge) bool { return c.UserID == id })
	maps.DeleteFunc(s.mfa.actionChallenges, func(_ string, c memoryActionChallenge) bool { return c.challenge.Binding.UserID == id })
	maps.DeleteFunc(s.mfa.actionGrants, func(_ string, g memoryActionGrant) bool { return g.grant.UserID == id })
	maps.DeleteFunc(s.mfa.loginApprovals, func(_ string, a domain.LoginApproval) bool { return a.UserID == id })
	delete(s.trustedDevices, id)
	delete(s.activations, id)
}

// EnableUser is domain.UserAdministrationRepository.EnableUser.
func (s *InMemoryStore) EnableUser(_ context.Context, id, revision string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.byID[id]
	if !ok {
		return ErrUserNotFound
	}
	if revision != "" && u.Revision() != revision {
		return domain.ErrUserChanged
	}
	u.DisabledAt = nil
	u.TokenEpoch++
	return nil
}

// SetRoles is domain.UserAdministrationRepository.SetRoles.
func (s *InMemoryStore) SetRoles(_ context.Context, id string, expected, roles []string, owed *domain.AuditEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.byID[id]
	if !ok {
		return ErrUserNotFound
	}
	if !sameRoles(u.Roles, expected) {
		return domain.ErrUserChanged
	}
	if gainsRole(u.Roles, roles) {
		delete(s.activations, id)
	}
	u.Roles = slices.Clone(roles)
	if owed != nil {
		s.oweAudit(*owed)
	}
	return nil
}

func (s *InMemoryStore) oweAudit(e domain.AuditEvent) {
	s.owedSeq++
	e.Seq, e.Details = s.owedSeq, maps.Clone(e.Details)
	s.owed = append(s.owed, memoryOwed{event: e})
}

// NextOwedAudit is domain.UserAdministrationRepository.NextOwedAudit.
func (s *InMemoryStore) NextOwedAudit(_ context.Context, lease time.Duration) (domain.AuditEvent, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now, first := time.Now(), -1
	for i, o := range s.owed {
		if !o.due.After(now) && (first < 0 || o.due.Before(s.owed[first].due)) {
			first = i
		}
	}
	if first < 0 {
		return domain.AuditEvent{}, false, nil
	}
	s.owed[first].due = now.Add(lease)
	e := s.owed[first].event
	e.Details = maps.Clone(e.Details)
	return e, true, nil
}

// OwedAuditSent is domain.UserAdministrationRepository.OwedAuditSent.
func (s *InMemoryStore) OwedAuditSent(_ context.Context, seq int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.owed = slices.DeleteFunc(s.owed, func(o memoryOwed) bool { return o.event.Seq == seq })
	return nil
}
