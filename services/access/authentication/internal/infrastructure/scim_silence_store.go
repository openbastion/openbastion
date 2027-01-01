package infrastructure

// The providers that no longer call (ADR-0252), on both stores.

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

// NoteSCIMTokenRefused is domain.SCIMRepository.NoteSCIMTokenRefused.
func (s *PostgresStore) NoteSCIMTokenRefused(ctx context.Context, id string, every time.Duration) error {
	_, err := s.db.ExecContext(ctx, `UPDATE scim_tokens SET refused_at = now()
		WHERE id = $1 AND (refused_at IS NULL OR refused_at <= now() - make_interval(secs => $2))`, id, every.Seconds())
	return err
}

// TellSCIMSilence is domain.SCIMRepository.TellSCIMSilence.
func (s *PostgresStore) TellSCIMSilence(ctx context.Context, rule domain.SCIMSilenceRule, owed func(domain.SCIMSilence) domain.AuditEvent) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		// What was told is read first: a request that comes in between then ends it, and is not lost.
		told := &domain.SCIMSilence{Provider: rule.Provider}
		err := tx.QueryRowContext(ctx, `SELECT reason, since FROM scim_silences WHERE provider = $1`, rule.Provider).Scan(&told.Reason, &told.Since)
		if errors.Is(err, sql.ErrNoRows) {
			told, err = nil, nil
		}
		if err != nil {
			return err
		}
		var c domain.SCIMCalls
		var first, ended sql.NullTime
		if err := tx.QueryRowContext(ctx, `
			SELECT clock_timestamp(), min(created_at), max(last_used_at), max(refused_at),
				coalesce((array_agg(id ORDER BY refused_at DESC NULLS LAST))[1], ''),
				coalesce(bool_or(revoked_at IS NULL AND expires_at > now()), false), max(least(revoked_at, expires_at))
			FROM scim_tokens WHERE provider = $1`, rule.Provider).Scan(&c.Now, &first, &c.Last, &c.Refused, &c.RefusedToken, &c.InForce, &ended); err != nil {
			return err
		}
		if !first.Valid {
			return nil // it never had a secret
		}
		c.First, c.Ended = first.Time, ended.Time
		now, news := c.Silence(told, rule)
		// Of two instances, one alone changes the row, and it alone says it.
		var res sql.Result
		switch {
		case now == told:
			return nil
		case now == nil:
			res, err = tx.ExecContext(ctx, `DELETE FROM scim_silences WHERE provider = $1 AND reason = $2`, rule.Provider, told.Reason)
			now, told.HeardAt = told, c.Last
		case told == nil:
			res, err = tx.ExecContext(ctx, `INSERT INTO scim_silences (provider, reason, since) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, rule.Provider, now.Reason, now.Since)
		default:
			res, err = tx.ExecContext(ctx, `UPDATE scim_silences SET reason = $2, told_at = now() WHERE provider = $1 AND reason = $3`, rule.Provider, now.Reason, told.Reason)
		}
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 || !news {
			return err
		}
		return oweAudit(ctx, tx, owed(*now))
	})
}

// NoteSCIMTokenRefused is domain.SCIMRepository.NoteSCIMTokenRefused.
func (s *InMemoryStore) NoteSCIMTokenRefused(_ context.Context, id string, every time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for _, t := range s.scim.tokens {
		if t.ID == id && (t.RefusedAt == nil || !t.RefusedAt.After(now.Add(-every))) {
			t.RefusedAt = &now
		}
	}
	return nil
}

// TellSCIMSilence is domain.SCIMRepository.TellSCIMSilence.
func (s *InMemoryStore) TellSCIMSilence(_ context.Context, rule domain.SCIMSilenceRule, owed func(domain.SCIMSilence) domain.AuditEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := domain.SCIMCalls{Now: time.Now()}
	for _, t := range s.scim.tokens {
		if t.Provider != rule.Provider {
			continue
		}
		if c.First.IsZero() || t.CreatedAt.Before(c.First) {
			c.First = t.CreatedAt
		}
		if t.LastUsedAt != nil {
			c.Last = latest(c.Last, *t.LastUsedAt)
		}
		if t.RefusedAt != nil && (c.Refused == nil || t.RefusedAt.After(*c.Refused)) {
			c.Refused, c.RefusedToken = t.RefusedAt, t.ID
		}
		c.InForce = c.InForce || t.inForce()
		ended := t.ExpiresAt
		if t.RevokedAt != nil && t.RevokedAt.Before(ended) {
			ended = *t.RevokedAt
		}
		if ended.After(c.Ended) {
			c.Ended = ended
		}
	}
	if c.First.IsZero() {
		return nil
	}
	told := s.scim.silences[rule.Provider]
	now, news := c.Silence(told, rule)
	if now == told {
		return nil
	}
	if now == nil {
		delete(s.scim.silences, rule.Provider)
		over := *told
		over.HeardAt = c.Last
		now = &over
	} else {
		if s.scim.silences == nil {
			s.scim.silences = map[string]*domain.SCIMSilence{}
		}
		s.scim.silences[rule.Provider] = now
	}
	if news {
		s.oweAudit(owed(*now))
	}
	return nil
}
