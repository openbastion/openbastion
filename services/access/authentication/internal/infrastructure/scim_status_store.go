package infrastructure

// What an administrator sees of SCIM (ADR-0244 c), on both stores.

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/lib/pq"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

// NoteSCIMTokenUsed is domain.SCIMRepository.NoteSCIMTokenUsed.
func (s *PostgresStore) NoteSCIMTokenUsed(ctx context.Context, id string, every time.Duration) error {
	_, err := s.db.ExecContext(ctx, `UPDATE scim_tokens SET last_used_at = now()
		WHERE id = $1 AND (last_used_at IS NULL OR last_used_at <= now() - make_interval(secs => $2))`, id, every.Seconds())
	return err
}

// SCIMStatuses is domain.SCIMRepository.SCIMStatuses.
func (s *PostgresStore) SCIMStatuses(ctx context.Context, providers []string) (map[string]domain.SCIMStatus, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT p.id,
			(SELECT count(*) FROM scim_persons WHERE provider = p.id AND active),
			(SELECT count(*) FROM scim_persons WHERE provider = p.id AND deleted_at IS NULL AND NOT active),
			(SELECT count(*) FROM scim_groups WHERE provider = p.id),
			(SELECT max(last_used_at) FROM scim_tokens WHERE provider = p.id),
			(SELECT max(expires_at) FROM scim_tokens WHERE provider = p.id AND revoked_at IS NULL AND expires_at > now()),
			g.held_at, CASE WHEN g.confirmed_until > now() THEN g.confirmed_until END,
			-- A new secret was made since: what is awaited is its first use.
			CASE WHEN q.reason = 'no_secret' AND EXISTS (SELECT FROM scim_tokens WHERE provider = p.id AND revoked_at IS NULL AND expires_at > now())
				THEN 'no_request' ELSE coalesce(q.reason, '') END, q.since
		FROM unnest($1::text[]) AS p (id) LEFT JOIN scim_guards g ON g.provider = p.id LEFT JOIN scim_silences q ON q.provider = p.id`, pq.Array(providers))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]domain.SCIMStatus{}
	for rows.Next() {
		var id string
		var st domain.SCIMStatus
		if err := rows.Scan(&id, &st.Active, &st.Inactive, &st.Groups, &st.LastRequestAt, &st.SecretExpiresAt, &st.HeldSince, &st.ConfirmedUntil, &st.SilentReason, &st.SilentSince); err != nil {
			return nil, err
		}
		out[id] = st
	}
	return out, rows.Err()
}

// SCIMAnnounced is domain.SCIMRepository.SCIMAnnounced.
func (s *PostgresStore) SCIMAnnounced(ctx context.Context, provider, userID string) (domain.SCIMAnnounced, error) {
	var active, deleted bool
	var at time.Time
	err := s.db.QueryRowContext(ctx, `
		SELECT p.active, p.deleted_at IS NOT NULL, p.updated_at FROM users u
		JOIN scim_persons p ON p.provider = $1 AND p.external_id = CASE u.announced_id WHEN '' THEN u.external_subject ELSE u.announced_id END
		WHERE u.id = $2`, provider, userID).Scan(&active, &deleted, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.SCIMAnnounced{State: domain.SCIMNotAnnounced}, nil
	}
	if err != nil {
		return domain.SCIMAnnounced{}, err
	}
	return announcedAs(active, deleted, at), nil
}

func announcedAs(active, deleted bool, at time.Time) domain.SCIMAnnounced {
	a := domain.SCIMAnnounced{State: domain.SCIMInactive, ChangedAt: &at}
	switch {
	case deleted:
		a.State = domain.SCIMRemoved
	case active:
		a.State = domain.SCIMActive
	}
	return a
}

// NoteSCIMTokenUsed is domain.SCIMRepository.NoteSCIMTokenUsed.
func (s *InMemoryStore) NoteSCIMTokenUsed(_ context.Context, id string, every time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for _, t := range s.scim.tokens {
		if t.ID == id && (t.LastUsedAt == nil || !t.LastUsedAt.After(now.Add(-every))) {
			t.LastUsedAt = &now
		}
	}
	return nil
}

func latest(a *time.Time, b time.Time) *time.Time {
	if b.IsZero() || a != nil && a.After(b) {
		return a
	}
	return &b
}

// SCIMStatuses is domain.SCIMRepository.SCIMStatuses.
func (s *InMemoryStore) SCIMStatuses(_ context.Context, providers []string) (map[string]domain.SCIMStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]domain.SCIMStatus{}
	for _, id := range providers {
		var st domain.SCIMStatus
		for _, p := range s.scim.persons {
			switch {
			case p.provider != id || p.deleted:
			case p.Active:
				st.Active++
			default:
				st.Inactive++
			}
		}
		for _, g := range s.scim.groups {
			if g.provider == id {
				st.Groups++
			}
		}
		for _, t := range s.scim.tokens {
			if t.Provider != id {
				continue
			}
			if t.LastUsedAt != nil {
				st.LastRequestAt = latest(st.LastRequestAt, *t.LastUsedAt)
			}
			if t.inForce() {
				st.SecretExpiresAt = latest(st.SecretExpiresAt, t.ExpiresAt)
			}
		}
		g := s.scim.guards[id]
		st.HeldSince = latest(nil, g.held)
		if g.confirmed.After(time.Now()) {
			st.ConfirmedUntil = &g.confirmed
		}
		if q := s.scim.silences[id]; q != nil {
			st.SilentReason, st.SilentSince = q.Reason, q.Since
			if q.Reason == domain.SCIMNoSecret && st.SecretExpiresAt != nil {
				st.SilentReason = domain.SCIMNoRequest
			}
		}
		out[id] = st
	}
	return out, nil
}

// SCIMAnnounced is domain.SCIMRepository.SCIMAnnounced.
func (s *InMemoryStore) SCIMAnnounced(_ context.Context, provider, userID string) (domain.SCIMAnnounced, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if u, ok := s.byID[userID]; ok {
		link := s.scim.announced[userID]
		if link == "" {
			link = u.ExternalSubject
		}
		for _, p := range s.scim.persons {
			if p.provider == provider && p.ExternalID == link {
				return announcedAs(p.Active, p.deleted, p.UpdatedAt), nil
			}
		}
	}
	return domain.SCIMAnnounced{State: domain.SCIMNotAnnounced}, nil
}
