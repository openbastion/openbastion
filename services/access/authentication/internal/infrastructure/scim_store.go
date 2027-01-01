package infrastructure

// What a provider announces by SCIM, and its secrets (ADR-0244), on both stores.

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

// lockSCIM makes the changes of a provider's persons wait for its logins under way, and the reverse.
// Logins do not wait for each other.
func lockSCIM(ctx context.Context, tx *sql.Tx, provider string, exclusive bool) error {
	lock := `SELECT pg_advisory_xact_lock_shared(hashtextextended($1, 0))`
	if exclusive {
		lock = `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`
	}
	_, err := tx.ExecContext(ctx, lock, "scim:"+provider)
	return err
}

func (s *PostgresStore) scimTx(ctx context.Context, provider string, exists error, do func(*sql.Tx) error) error {
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		if err := lockSCIM(ctx, tx, provider, true); err != nil {
			return err
		}
		return do(tx)
	})
	if uniqueViolation(err) {
		return exists
	}
	return err
}

func uniqueViolation(err error) bool {
	var e *pq.Error
	return errors.As(err, &e) && e.Code == "23505"
}

const personColumns = `id, external_id, user_name, display_name, active, created_at, updated_at`

func scanPerson(row interface{ Scan(...any) error }) (domain.SCIMPerson, error) {
	var p domain.SCIMPerson
	err := row.Scan(&p.ID, &p.ExternalID, &p.UserName, &p.DisplayName, &p.Active, &p.CreatedAt, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		err = domain.ErrPersonNotFound
	}
	return p, err
}

// CreateSCIMPerson is domain.SCIMRepository.CreateSCIMPerson.
func (s *PostgresStore) CreateSCIMPerson(ctx context.Context, realm domain.SCIMRealm, p domain.SCIMPerson, owed domain.SCIMOwed) (domain.SCIMPerson, error) {
	err := s.scimTx(ctx, realm.Provider, domain.ErrPersonExists, func(tx *sql.Tx) (err error) {
		if err := dropMark(ctx, tx, realm.Provider, p.ExternalID); err != nil {
			return err
		}
		if p, err = scanPerson(tx.QueryRowContext(ctx, `INSERT INTO scim_persons (id, provider, external_id, user_name, display_name, active)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING `+personColumns, p.ID, realm.Provider, p.ExternalID, p.UserName, p.DisplayName, p.Active)); err != nil {
			return err
		}
		return endInactive(ctx, tx, realm, p, owed)
	})
	return p, err
}

// dropMark forgets that externalID was removed: it is announced again.
func dropMark(ctx context.Context, tx *sql.Tx, provider, externalID string) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM scim_persons WHERE provider = $1 AND external_id = $2 AND deleted_at IS NOT NULL`, provider, externalID)
	return err
}

func endInactive(ctx context.Context, tx *sql.Tx, realm domain.SCIMRealm, p domain.SCIMPerson, owed domain.SCIMOwed) error {
	if p.Active {
		return nil
	}
	return endAnnounced(ctx, tx, realm, p.ExternalID, owed)
}

// endAnnounced takes every role, and what lets it in, from each account of the person externalID.
func endAnnounced(ctx context.Context, tx *sql.Tx, realm domain.SCIMRealm, externalID string, owed domain.SCIMOwed) error {
	return takeRoles(ctx, tx, realm, []string{externalID}, func(string, []string) []string { return nil }, owed)
}

// takeRoles leaves each account of the persons externalIDs with what left gives of the roles it has:
// the same, some, or none, which cuts it. Too many cuts are a SCIMHeldError.
func takeRoles(ctx context.Context, tx *sql.Tx, realm domain.SCIMRealm, externalIDs []string, left func(externalID string, roles []string) []string, owed domain.SCIMOwed) error {
	var confirmed bool
	var since time.Time // the cuts the guard counts
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(max(confirmed_until) > now(), false), GREATEST(max(confirmed_until), LEAST(now(), max(held_at)) - make_interval(secs => $2))
		FROM scim_guards WHERE provider = $1`, realm.Provider, domain.SCIMGuardWindow.Seconds()).Scan(&confirmed, &since); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT id, username, display_name, password_hash, roles, identity_source, identity_provider, external_subject, disabled_at, token_epoch,
			CASE announced_id WHEN '' THEN external_subject ELSE announced_id END, COALESCE(scim_cut_at > $4, false)
		FROM users WHERE identity_source = $1 AND identity_provider = $2 AND roles <> '{}'
			AND (announced_id = ANY($3) OR announced_id = '' AND external_subject = ANY($3)) ORDER BY id FOR UPDATE`,
		realm.Source, realm.Accounts, pq.Array(externalIDs), since)
	if err != nil {
		return err
	}
	defer rows.Close()
	type loss struct {
		u    *domain.User
		left []string
	}
	var losses []loss
	would := 0
	for rows.Next() {
		var link string
		var counted bool
		u, err := scanUser(moreColumns{rows, []any{&link, &counted}})
		if err != nil {
			return err
		}
		l := loss{u, left(link, u.Roles)}
		if len(l.left) == len(u.Roles) {
			continue
		}
		losses = append(losses, l)
		if len(l.left) == 0 && !counted && u.DisabledAt == nil { // a disabled account has no access to lose
			would++
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if would > 0 && !confirmed {
		if err := guard(ctx, tx, realm, since, would); err != nil {
			return err
		}
	}
	for _, l := range losses {
		if len(l.left) > 0 {
			if _, err := tx.ExecContext(ctx, `UPDATE users SET roles = $2 WHERE id = $1`, l.u.ID, pq.Array(l.left)); err != nil {
				return err
			}
			if err := Changes.Add(ctx, tx, l.u.ID); err != nil {
				return err
			}
			if err := oweAudit(ctx, tx, owed(*l.u, l.left)); err != nil {
				return err
			}
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE users SET roles = '{}', token_epoch = token_epoch + 1, scim_cut_at = now() WHERE id = $1`, l.u.ID); err != nil {
			return err
		}
		if err := endAccess(ctx, tx, l.u.ID, owed(*l.u, nil)); err != nil {
			return err
		}
	}
	return nil
}

// moreColumns scans the columns of a user, then more.
type moreColumns struct {
	*sql.Rows
	more []any
}

func (r moreColumns) Scan(into ...any) error { return r.Rows.Scan(append(into, r.more...)...) }

// guard refuses to cut that many accounts more than those cut since then, when that is too many.
func guard(ctx context.Context, tx *sql.Tx, realm domain.SCIMRealm, since time.Time, would int) error {
	var accounts, cut int
	if err := tx.QueryRowContext(ctx, `
		SELECT count(*) FILTER (WHERE roles <> '{}' OR scim_cut_at > $3), count(*) FILTER (WHERE scim_cut_at > $3)
		FROM users WHERE identity_source = $1 AND identity_provider = $2 AND disabled_at IS NULL`, realm.Source, realm.Accounts, since).Scan(&accounts, &cut); err != nil {
		return err
	}
	return domain.SCIMGuard(accounts, cut, would)
}

// SCIMPerson is domain.SCIMRepository.SCIMPerson.
func (s *PostgresStore) SCIMPerson(ctx context.Context, provider, id string) (domain.SCIMPerson, error) {
	return scanPerson(s.db.QueryRowContext(ctx, `SELECT `+personColumns+` FROM scim_persons WHERE provider = $1 AND id = $2 AND deleted_at IS NULL`, provider, id))
}

// SCIMPersons is domain.SCIMRepository.SCIMPersons.
func (s *PostgresStore) SCIMPersons(ctx context.Context, provider string, f domain.SCIMFilter, offset, limit int) ([]domain.SCIMPerson, int, error) {
	const which = ` FROM scim_persons WHERE provider = $1 AND deleted_at IS NULL AND ($2 = '' OR external_id = $2)
		AND ($3 = '' OR lower(user_name) = lower($3)) AND ($4 = '' OR lower(display_name) = lower($4))`
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*)`+which, provider, f.ExternalID, f.UserName, f.DisplayName).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+personColumns+which+` ORDER BY created_at, id OFFSET $5 LIMIT $6`,
		provider, f.ExternalID, f.UserName, f.DisplayName, offset, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []domain.SCIMPerson
	for rows.Next() {
		p, err := scanPerson(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, p)
	}
	return out, total, rows.Err()
}

// ChangeSCIMPerson is domain.SCIMRepository.ChangeSCIMPerson.
func (s *PostgresStore) ChangeSCIMPerson(ctx context.Context, realm domain.SCIMRealm, id string, c domain.SCIMPersonChange, owed domain.SCIMOwed) (p domain.SCIMPerson, err error) {
	err = s.scimTx(ctx, realm.Provider, domain.ErrPersonExists, func(tx *sql.Tx) error {
		before, err := scanPerson(tx.QueryRowContext(ctx, `SELECT `+personColumns+` FROM scim_persons WHERE provider = $1 AND id = $2 AND deleted_at IS NULL`, realm.Provider, id))
		if err != nil {
			return err
		}
		if p = c.Of(before); p != before {
			if p.ExternalID != before.ExternalID {
				if err := dropMark(ctx, tx, realm.Provider, p.ExternalID); err != nil {
					return err
				}
			}
			if p, err = scanPerson(tx.QueryRowContext(ctx, `UPDATE scim_persons SET external_id = $2, user_name = $3, display_name = $4, active = $5, updated_at = now()
				WHERE id = $1 RETURNING `+personColumns, id, p.ExternalID, p.UserName, p.DisplayName, p.Active)); err != nil {
				return err
			}
		}
		return endInactive(ctx, tx, realm, p, owed)
	})
	return p, err
}

// DeleteSCIMPerson is domain.SCIMRepository.DeleteSCIMPerson.
func (s *PostgresStore) DeleteSCIMPerson(ctx context.Context, realm domain.SCIMRealm, id string, owed domain.SCIMOwed) error {
	return s.scimTx(ctx, realm.Provider, domain.ErrPersonExists, func(tx *sql.Tx) error {
		p, err := scanPerson(tx.QueryRowContext(ctx, `UPDATE scim_persons SET active = false, deleted_at = now(), updated_at = now()
			WHERE provider = $1 AND id = $2 AND deleted_at IS NULL RETURNING `+personColumns, realm.Provider, id))
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM scim_members WHERE person_id = $1`, id); err != nil {
			return err
		}
		return endAnnounced(ctx, tx, realm, p.ExternalID, owed)
	})
}

// SignInAnnounced is domain.SCIMRepository.SignInAnnounced.
func (s *PostgresStore) SignInAnnounced(ctx context.Context, realm domain.SCIMRealm, externalID string, required bool, u domain.User) (*domain.User, error) {
	out, err := s.signInAnnounced(ctx, realm, externalID, required, u)
	if uniqueViolation(err) { // two first logins at once: the other made it; or its name is taken
		if out, err = s.signInAnnounced(ctx, realm, externalID, required, u); uniqueViolation(err) {
			err = ErrUsernameTaken
		}
	}
	return out, err
}

func (s *PostgresStore) signInAnnounced(ctx context.Context, realm domain.SCIMRealm, externalID string, required bool, u domain.User) (out *domain.User, err error) {
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		if err := lockSCIM(ctx, tx, realm.Provider, false); err != nil {
			return err
		}
		var active, deleted bool
		err := tx.QueryRowContext(ctx, `SELECT active, deleted_at IS NOT NULL FROM scim_persons WHERE provider = $1 AND external_id = $2`, realm.Provider, externalID).Scan(&active, &deleted)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err := mayEnter(err == nil, active, deleted, required); err != nil {
			return err
		}
		var withheld []string
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(array_agg(role), '{}') FROM scim_withheld_roles WHERE provider = $1 AND external_id = $2 AND until > now()`,
			realm.Provider, externalID).Scan(pq.Array(&withheld)); err != nil {
			return err
		}
		roles, err := notWithheld(u.Roles, withheld)
		if err != nil {
			return err
		}
		out, err = scanUser(tx.QueryRowContext(ctx, `
			SELECT id, username, display_name, password_hash, roles, identity_source, identity_provider, external_subject, disabled_at, token_epoch
			FROM users WHERE identity_source = $1 AND identity_provider = $2 AND external_subject = $3 FOR UPDATE`, realm.Source, realm.Accounts, u.ExternalSubject))
		if errors.Is(err, ErrUserNotFound) {
			out = &u
			out.Roles = roles
			_, err := tx.ExecContext(ctx, `
				INSERT INTO users (id, username, display_name, password_hash, roles, identity_source, identity_provider, external_subject, announced_id)
				VALUES ($1, $2, $3, '', $4, $5, $6, $7, $8)`, u.ID, u.Username, u.DisplayName, pq.Array(roles), realm.Source, realm.Accounts, u.ExternalSubject, externalID)
			return err
		}
		if err != nil || out.DisabledAt != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE users SET display_name = $2, roles = $3, announced_id = $4 WHERE id = $1`, out.ID, u.DisplayName, pq.Array(roles), externalID); err != nil {
			return err
		}
		if !sameRoles(out.Roles, roles) {
			if err := Changes.Add(ctx, tx, out.ID); err != nil {
				return err
			}
		}
		out.DisplayName, out.Roles = u.DisplayName, roles
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func mayEnter(announced, active, deleted, required bool) error {
	switch {
	case deleted:
		return domain.ErrPersonDeleted
	case announced && !active:
		return domain.ErrPersonInactive
	case !announced && required:
		return domain.ErrPersonNotAnnounced
	}
	return nil
}

// notWithheld is roles without withheld; none left is ErrRolesWithheld.
func notWithheld(roles, withheld []string) ([]string, error) {
	left := slices.DeleteFunc(append([]string{}, roles...), func(r string) bool { return slices.Contains(withheld, r) })
	if len(left) == 0 && len(roles) > 0 {
		return nil, domain.ErrRolesWithheld
	}
	return left, nil
}

const tokenColumns = `id, provider, token_hash, created_at, expires_at, revoked_at, last_used_at, refused_at`

func scanSCIMToken(row interface{ Scan(...any) error }) (domain.SCIMToken, error) {
	var t domain.SCIMToken
	err := row.Scan(&t.ID, &t.Provider, &t.Hash, &t.CreatedAt, &t.ExpiresAt, &t.RevokedAt, &t.LastUsedAt, &t.RefusedAt)
	if errors.Is(err, sql.ErrNoRows) {
		err = domain.ErrSCIMTokenNotFound
	}
	return t, err
}

func scanSCIMTokens(rows *sql.Rows, err error) ([]domain.SCIMToken, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.SCIMToken
	for rows.Next() {
		t, err := scanSCIMToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// SaveSCIMToken is domain.SCIMRepository.SaveSCIMToken.
func (s *PostgresStore) SaveSCIMToken(ctx context.Context, t domain.SCIMToken, max int) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if err := lockSCIM(ctx, tx, t.Provider, true); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM scim_tokens WHERE provider = $1 AND revoked_at IS NULL AND expires_at > now()`, t.Provider).Scan(&n); err != nil {
			return err
		}
		if n >= max {
			return domain.ErrTooManySCIMTokens
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO scim_tokens (id, provider, token_hash, created_at, expires_at) VALUES ($1, $2, $3, $4, $5)`, t.ID, t.Provider, t.Hash, t.CreatedAt, t.ExpiresAt)
		return err
	})
}

// SCIMTokenByHash is domain.SCIMRepository.SCIMTokenByHash.
func (s *PostgresStore) SCIMTokenByHash(ctx context.Context, hash []byte) (domain.SCIMToken, error) {
	return scanSCIMToken(s.db.QueryRowContext(ctx, `SELECT `+tokenColumns+` FROM scim_tokens WHERE token_hash = $1`, hash))
}

// SCIMTokens is domain.SCIMRepository.SCIMTokens.
func (s *PostgresStore) SCIMTokens(ctx context.Context) ([]domain.SCIMToken, error) {
	return scanSCIMTokens(s.db.QueryContext(ctx, `SELECT `+tokenColumns+` FROM scim_tokens ORDER BY provider, created_at, id`))
}

// RevokeSCIMToken is domain.SCIMRepository.RevokeSCIMToken.
func (s *PostgresStore) RevokeSCIMToken(ctx context.Context, id string, owed func(domain.SCIMToken) domain.AuditEvent) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		t, err := scanSCIMToken(tx.QueryRowContext(ctx, `UPDATE scim_tokens SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL AND expires_at > now() RETURNING `+tokenColumns, id))
		if err != nil {
			return err
		}
		return oweAudit(ctx, tx, owed(t))
	})
}

// TellSCIMTokensEnding is domain.SCIMRepository.TellSCIMTokensEnding.
func (s *PostgresStore) TellSCIMTokensEnding(ctx context.Context, providers []string, before time.Time, owed func(domain.SCIMToken) domain.AuditEvent) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		ending, err := scanSCIMTokens(tx.QueryContext(ctx, `UPDATE scim_tokens SET expiry_told = true
			WHERE provider = ANY($1) AND revoked_at IS NULL AND NOT expiry_told AND expires_at < $2 RETURNING `+tokenColumns, pq.Array(providers), before))
		if err != nil {
			return err
		}
		for _, t := range ending {
			if err := oweAudit(ctx, tx, owed(t)); err != nil {
				return err
			}
		}
		return nil
	})
}

// memoryPerson and memorySCIMToken are rows of the in-memory store.
type memoryPerson struct {
	domain.SCIMPerson
	provider string
	deleted  bool
}

type memorySCIMToken struct {
	domain.SCIMToken
	told bool
}

// memorySCIM is what the in-memory store keeps of SCIM.
type memorySCIM struct {
	persons   []*memoryPerson
	tokens    []*memorySCIMToken
	announced map[string]string    // user id → users.announced_id
	cutAt     map[string]time.Time // user id → users.scim_cut_at
	groups    []*memoryGroup
	withheld  map[memoryWithheld]time.Time
	guards    map[string]memoryGuard // by provider
	silences  map[string]*domain.SCIMSilence
}

func (s *InMemoryStore) scimPerson(provider, id string) *memoryPerson {
	for _, p := range s.scim.persons {
		if p.provider == provider && p.ID == id && !p.deleted {
			return p
		}
	}
	return nil
}

// scimTaken says whether another person than id has the externalId or the userName of p, and forgets
// the mark of its externalId.
func (s *InMemoryStore) scimTaken(provider, id string, p domain.SCIMPerson) bool {
	for _, o := range s.scim.persons {
		if o.provider == provider && o.ID != id && !o.deleted && (o.ExternalID == p.ExternalID || strings.EqualFold(o.UserName, p.UserName)) {
			return true
		}
	}
	s.scim.persons = slices.DeleteFunc(s.scim.persons, func(o *memoryPerson) bool {
		return o.provider == provider && o.deleted && o.ExternalID == p.ExternalID
	})
	return false
}

func (s *InMemoryStore) endAnnounced(realm domain.SCIMRealm, externalID string, owed domain.SCIMOwed) error {
	return s.takeRoles(realm, []string{externalID}, func(string, []string) []string { return nil }, owed)
}

// takeRoles is that of PostgresStore. It changes nothing when it fails.
func (s *InMemoryStore) takeRoles(realm domain.SCIMRealm, externalIDs []string, left func(externalID string, roles []string) []string, owed domain.SCIMOwed) error {
	losses := map[string][]string{}
	accounts, cut, would := 0, 0, 0
	g := s.scim.guards[realm.Provider]
	since := time.Now()
	if !g.held.IsZero() {
		since = g.held
	}
	if since = since.Add(-domain.SCIMGuardWindow); g.confirmed.After(since) {
		since = g.confirmed
	}
	for id, u := range s.byID {
		if u.IdentitySource != realm.Source || u.IdentityProvider != realm.Accounts {
			continue
		}
		recent := s.scim.cutAt[id].After(since)
		if u.DisabledAt == nil && (recent || len(u.Roles) > 0) {
			accounts++
			if recent {
				cut++
			}
		}
		link := s.scim.announced[id]
		if link == "" {
			link = u.ExternalSubject
		}
		if len(u.Roles) == 0 || !slices.Contains(externalIDs, link) {
			continue
		}
		l := left(link, u.Roles)
		if len(l) == len(u.Roles) {
			continue
		}
		losses[id] = l
		if len(l) == 0 && !recent && u.DisabledAt == nil {
			would++
		}
	}
	if !time.Now().Before(g.confirmed) {
		if err := domain.SCIMGuard(accounts, cut, would); err != nil {
			return err
		}
	}
	for id, l := range losses {
		u := s.byID[id]
		e := owed(*copyUser(u), l)
		u.Roles = l
		if len(l) > 0 {
			s.oweAudit(e)
			continue
		}
		u.TokenEpoch++
		s.scim.cutAt[id] = time.Now()
		s.endAccess(id, e)
	}
	return nil
}

// CreateSCIMPerson is domain.SCIMRepository.CreateSCIMPerson.
func (s *InMemoryStore) CreateSCIMPerson(_ context.Context, realm domain.SCIMRealm, p domain.SCIMPerson, owed domain.SCIMOwed) (domain.SCIMPerson, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.scimTaken(realm.Provider, "", p) {
		return p, domain.ErrPersonExists
	}
	if !p.Active {
		if err := s.endAnnounced(realm, p.ExternalID, owed); err != nil {
			return p, err
		}
	}
	p.CreatedAt = time.Now()
	p.UpdatedAt = p.CreatedAt
	s.scim.persons = append(s.scim.persons, &memoryPerson{SCIMPerson: p, provider: realm.Provider})
	return p, nil
}

// SCIMPerson is domain.SCIMRepository.SCIMPerson.
func (s *InMemoryStore) SCIMPerson(_ context.Context, provider, id string) (domain.SCIMPerson, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.scimPerson(provider, id); p != nil {
		return p.SCIMPerson, nil
	}
	return domain.SCIMPerson{}, domain.ErrPersonNotFound
}

// SCIMPersons is domain.SCIMRepository.SCIMPersons.
func (s *InMemoryStore) SCIMPersons(_ context.Context, provider string, f domain.SCIMFilter, offset, limit int) ([]domain.SCIMPerson, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var all []domain.SCIMPerson
	for _, p := range s.scim.persons {
		if p.provider == provider && !p.deleted && (f.ExternalID == "" || p.ExternalID == f.ExternalID) &&
			(f.UserName == "" || strings.EqualFold(p.UserName, f.UserName)) && (f.DisplayName == "" || strings.EqualFold(p.DisplayName, f.DisplayName)) {
			all = append(all, p.SCIMPerson)
		}
	}
	from := min(offset, len(all))
	return all[from:min(from+limit, len(all))], len(all), nil
}

// ChangeSCIMPerson is domain.SCIMRepository.ChangeSCIMPerson.
func (s *InMemoryStore) ChangeSCIMPerson(_ context.Context, realm domain.SCIMRealm, id string, c domain.SCIMPersonChange, owed domain.SCIMOwed) (domain.SCIMPerson, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.scimPerson(realm.Provider, id)
	if p == nil {
		return domain.SCIMPerson{}, domain.ErrPersonNotFound
	}
	after := c.Of(p.SCIMPerson)
	if after != p.SCIMPerson {
		if s.scimTaken(realm.Provider, id, after) {
			return after, domain.ErrPersonExists
		}
		after.UpdatedAt = time.Now()
	}
	if !after.Active {
		if err := s.endAnnounced(realm, after.ExternalID, owed); err != nil {
			return after, err
		}
	}
	p.SCIMPerson = after
	return after, nil
}

// DeleteSCIMPerson is domain.SCIMRepository.DeleteSCIMPerson.
func (s *InMemoryStore) DeleteSCIMPerson(_ context.Context, realm domain.SCIMRealm, id string, owed domain.SCIMOwed) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.scimPerson(realm.Provider, id)
	if p == nil {
		return domain.ErrPersonNotFound
	}
	if err := s.endAnnounced(realm, p.ExternalID, owed); err != nil {
		return err
	}
	p.Active, p.deleted = false, true
	for _, g := range s.scim.groups {
		g.Members = slices.DeleteFunc(g.Members, func(m string) bool { return m == id })
	}
	return nil
}

// SignInAnnounced is domain.SCIMRepository.SignInAnnounced.
func (s *InMemoryStore) SignInAnnounced(_ context.Context, realm domain.SCIMRealm, externalID string, required bool, u domain.User) (*domain.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var person memoryPerson
	announced := false
	for _, p := range s.scim.persons {
		if p.provider == realm.Provider && p.ExternalID == externalID {
			person, announced = *p, true
		}
	}
	if err := mayEnter(announced, person.Active, person.deleted, required); err != nil {
		return nil, err
	}
	var withheld []string
	for w, until := range s.scim.withheld {
		if w.provider == realm.Provider && w.externalID == externalID && time.Now().Before(until) {
			withheld = append(withheld, w.role)
		}
	}
	roles, err := notWithheld(u.Roles, withheld)
	if err != nil {
		return nil, err
	}
	u.Roles = roles
	for id, have := range s.byID {
		if have.IdentitySource != realm.Source || have.IdentityProvider != realm.Accounts || have.ExternalSubject != u.ExternalSubject {
			continue
		}
		if have.DisabledAt == nil {
			have.DisplayName, have.Roles = u.DisplayName, slices.Clone(u.Roles)
			s.scim.announced[id] = externalID
		}
		return copyUser(have), nil
	}
	if _, taken := s.byUsername[u.Username]; taken {
		return nil, ErrUsernameTaken
	}
	made := copyUser(&u)
	made.IdentitySource, made.IdentityProvider = realm.Source, realm.Accounts
	s.byID[u.ID], s.byUsername[u.Username] = made, made
	s.scim.announced[u.ID] = externalID
	return copyUser(made), nil
}

func (t *memorySCIMToken) inForce() bool { return t.RevokedAt == nil && t.ExpiresAt.After(time.Now()) }

// SaveSCIMToken is domain.SCIMRepository.SaveSCIMToken.
func (s *InMemoryStore) SaveSCIMToken(_ context.Context, t domain.SCIMToken, max int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, o := range s.scim.tokens {
		if o.Provider == t.Provider && o.inForce() {
			n++
		}
	}
	if n >= max {
		return domain.ErrTooManySCIMTokens
	}
	s.scim.tokens = append(s.scim.tokens, &memorySCIMToken{SCIMToken: t})
	return nil
}

// SCIMTokenByHash is domain.SCIMRepository.SCIMTokenByHash.
func (s *InMemoryStore) SCIMTokenByHash(_ context.Context, hash []byte) (domain.SCIMToken, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.scim.tokens {
		if bytes.Equal(t.Hash, hash) {
			return t.SCIMToken, nil
		}
	}
	return domain.SCIMToken{}, domain.ErrSCIMTokenNotFound
}

// SCIMTokens is domain.SCIMRepository.SCIMTokens.
func (s *InMemoryStore) SCIMTokens(context.Context) ([]domain.SCIMToken, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.SCIMToken
	for _, t := range s.scim.tokens {
		out = append(out, t.SCIMToken)
	}
	return out, nil
}

// RevokeSCIMToken is domain.SCIMRepository.RevokeSCIMToken.
func (s *InMemoryStore) RevokeSCIMToken(_ context.Context, id string, owed func(domain.SCIMToken) domain.AuditEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.scim.tokens {
		if t.ID == id && t.inForce() {
			now := time.Now()
			t.RevokedAt = &now
			s.oweAudit(owed(t.SCIMToken))
			return nil
		}
	}
	return domain.ErrSCIMTokenNotFound
}

// TellSCIMTokensEnding is domain.SCIMRepository.TellSCIMTokensEnding.
func (s *InMemoryStore) TellSCIMTokensEnding(_ context.Context, providers []string, before time.Time, owed func(domain.SCIMToken) domain.AuditEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.scim.tokens {
		if slices.Contains(providers, t.Provider) && t.RevokedAt == nil && !t.told && t.ExpiresAt.Before(before) {
			t.told = true
			s.oweAudit(owed(t.SCIMToken))
		}
	}
	return nil
}
