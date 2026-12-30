package infrastructure

// The groups a provider announces by SCIM, and the guard against a mistake that would cut everybody
// (ADR-0244), on both stores.

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

const groupColumns = `id, external_id, display_name, created_at, updated_at`

func scanGroup(row interface{ Scan(...any) error }) (domain.SCIMGroup, error) {
	var g domain.SCIMGroup
	err := row.Scan(&g.ID, &g.ExternalID, &g.DisplayName, &g.CreatedAt, &g.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		err = domain.ErrGroupNotFound
	}
	return g, err
}

func groupNames(g domain.SCIMGroup) []string { return []string{g.ExternalID, g.DisplayName} }

// CreateSCIMGroup is domain.SCIMRepository.CreateSCIMGroup.
func (s *PostgresStore) CreateSCIMGroup(ctx context.Context, provider string, g domain.SCIMGroup, worth domain.SCIMWorth) (domain.SCIMGroup, error) {
	members := g.Members
	err := s.scimTx(ctx, provider, domain.ErrGroupExists, func(tx *sql.Tx) (err error) {
		if g, err = scanGroup(tx.QueryRowContext(ctx, `INSERT INTO scim_groups (id, provider, external_id, display_name) VALUES ($1, $2, $3, $4) RETURNING `+groupColumns,
			g.ID, provider, g.ExternalID, g.DisplayName)); err != nil {
			return err
		}
		if err := joinGroup(ctx, tx, provider, g.ID, members); err != nil {
			return err
		}
		if g.Members, err = groupMembers(ctx, tx, g.ID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM scim_withheld_roles WHERE provider = $1 AND role = ANY($2)
			AND external_id IN (SELECT external_id FROM scim_persons WHERE id = ANY($3))`, provider, pq.Array(worth(groupNames(g)...)), pq.Array(g.Members))
		return err
	})
	return g, err
}

// joinGroup adds those of persons that are of provider to the group id.
func joinGroup(ctx context.Context, tx *sql.Tx, provider, id string, persons []string) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO scim_members (group_id, person_id)
		SELECT $1, id FROM scim_persons WHERE provider = $2 AND deleted_at IS NULL AND id = ANY($3) ON CONFLICT DO NOTHING`, id, provider, pq.Array(persons)); err != nil {
		return err
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM scim_members WHERE group_id = $1`, id).Scan(&n); err != nil {
		return err
	}
	if n > domain.MaxSCIMMembers {
		return domain.ErrGroupTooBig
	}
	return nil
}

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func groupMembers(ctx context.Context, q queryer, id string) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT person_id FROM scim_members WHERE group_id = $1 ORDER BY person_id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SCIMGroup is domain.SCIMRepository.SCIMGroup.
func (s *PostgresStore) SCIMGroup(ctx context.Context, provider, id string, members bool) (domain.SCIMGroup, error) {
	g, err := scanGroup(s.db.QueryRowContext(ctx, `SELECT `+groupColumns+` FROM scim_groups WHERE provider = $1 AND id = $2`, provider, id))
	if err == nil && members {
		g.Members, err = groupMembers(ctx, s.db, id)
	}
	return g, err
}

// SCIMGroups is domain.SCIMRepository.SCIMGroups.
func (s *PostgresStore) SCIMGroups(ctx context.Context, provider string, f domain.SCIMFilter, offset, limit int) ([]domain.SCIMGroup, int, error) {
	const which = ` FROM scim_groups WHERE provider = $1 AND ($2 = '' OR external_id = $2) AND ($3 = '' OR lower(display_name) = lower($3))`
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*)`+which, provider, f.ExternalID, f.DisplayName).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+groupColumns+which+` ORDER BY created_at, id OFFSET $4 LIMIT $5`, provider, f.ExternalID, f.DisplayName, offset, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []domain.SCIMGroup
	for rows.Next() {
		g, err := scanGroup(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, g)
	}
	return out, total, rows.Err()
}

// ChangeSCIMGroup is domain.SCIMRepository.ChangeSCIMGroup.
func (s *PostgresStore) ChangeSCIMGroup(ctx context.Context, realm domain.SCIMRealm, id string, c domain.SCIMGroupChange, worth domain.SCIMWorth, owed domain.SCIMOwed) (domain.SCIMGroup, error) {
	return s.changeGroup(ctx, realm, id, c, false, worth, owed)
}

// DeleteSCIMGroup is domain.SCIMRepository.DeleteSCIMGroup.
func (s *PostgresStore) DeleteSCIMGroup(ctx context.Context, realm domain.SCIMRealm, id string, worth domain.SCIMWorth, owed domain.SCIMOwed) error {
	_, err := s.changeGroup(ctx, realm, id, domain.SCIMGroupChange{Members: &domain.SCIMMembersChange{Only: true}}, true, worth, owed)
	return err
}

func (s *PostgresStore) changeGroup(ctx context.Context, realm domain.SCIMRealm, id string, c domain.SCIMGroupChange, remove bool, worth domain.SCIMWorth, owed domain.SCIMOwed) (g domain.SCIMGroup, err error) {
	err = s.scimTx(ctx, realm.Provider, domain.ErrGroupExists, func(tx *sql.Tx) error {
		before, err := scanGroup(tx.QueryRowContext(ctx, `SELECT `+groupColumns+` FROM scim_groups WHERE provider = $1 AND id = $2`, realm.Provider, id))
		if err != nil {
			return err
		}
		if before.Members, err = groupMembers(ctx, tx, id); err != nil {
			return err
		}
		g = c.Of(before)
		joins, leaves := membersMoved(before.Members, c.Members)
		if len(joins) > 0 {
			if err := joinGroup(ctx, tx, realm.Provider, id, joins); err != nil {
				return err
			}
		}
		if len(leaves) > 0 {
			if _, err := tx.ExecContext(ctx, `DELETE FROM scim_members WHERE group_id = $1 AND person_id = ANY($2)`, id, pq.Array(leaves)); err != nil {
				return err
			}
		}
		concerned := append(slices.Clone(joins), leaves...)
		if !slices.Equal(groupNames(g), groupNames(before)) {
			concerned = append(concerned, before.Members...)
		}
		all, err := memberships(ctx, tx, realm.Provider, id, concerned)
		if err != nil {
			return err
		}
		for i := range all {
			_, all[i].Was = slices.BinarySearch(before.Members, all[i].id)
		}
		if remove {
			_, err = tx.ExecContext(ctx, `DELETE FROM scim_groups WHERE id = $1`, id)
		} else if len(concerned) > 0 || g.ExternalID != before.ExternalID || g.DisplayName != before.DisplayName {
			g, err = scanGroup(tx.QueryRowContext(ctx, `UPDATE scim_groups SET external_id = $2, display_name = $3, updated_at = now() WHERE id = $1 RETURNING `+groupColumns, id, g.ExternalID, g.DisplayName))
		}
		if err != nil {
			return err
		}
		lost, gives := groupLosses(all, worth, groupNames(before), groupNames(g))
		if err := withhold(ctx, tx, realm.Provider, lost, gives); err != nil {
			return err
		}
		if len(lost) == 0 {
			return nil
		}
		return takeRoles(ctx, tx, realm, lost.persons(), lost.left, owed)
	})
	g.Members = nil
	return g, err
}

// membersMoved is who c makes a member, and no longer one, of those that members, sorted, are.
func membersMoved(members []string, c *domain.SCIMMembersChange) (joins, leaves []string) {
	if c == nil {
		return nil, nil
	}
	for id, in := range c.Member {
		if _, was := slices.BinarySearch(members, id); in && !was {
			joins = append(joins, id)
		}
	}
	for _, id := range members {
		if in, said := c.Member[id]; said && !in || !said && c.Only {
			leaves = append(leaves, id)
		}
	}
	return joins, leaves
}

type membership struct {
	id string // of the person
	domain.SCIMMembership
}

// memberships is where persons are now, with regard to the group id.
func memberships(ctx context.Context, tx *sql.Tx, provider, id string, persons []string) ([]membership, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT p.id, p.external_id, COALESCE(bool_or(g.id = $2), false),
			COALESCE(array_agg(g.external_id) FILTER (WHERE g.id <> $2), '{}'), COALESCE(array_agg(g.display_name) FILTER (WHERE g.id <> $2), '{}')
		FROM scim_persons p LEFT JOIN scim_members m ON m.person_id = p.id LEFT JOIN scim_groups g ON g.id = m.group_id
		WHERE p.provider = $1 AND p.id = ANY($3) GROUP BY p.id, p.external_id`, provider, id, pq.Array(persons))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []membership
	for rows.Next() {
		var m membership
		var names []string
		if err := rows.Scan(&m.id, &m.ExternalID, &m.Is, pq.Array(&m.Others), pq.Array(&names)); err != nil {
			return nil, err
		}
		m.Others = append(m.Others, names...)
		out = append(out, m)
	}
	return out, rows.Err()
}

// personRoles is roles by externalId of person.
type personRoles map[string][]string

func (p personRoles) persons() []string {
	var out []string
	for id := range p {
		out = append(out, id)
	}
	return out
}

// left is roles without those of externalID.
func (p personRoles) left(externalID string, roles []string) []string {
	var out []string
	for _, r := range roles {
		if !slices.Contains(p[externalID], r) {
			out = append(out, r)
		}
	}
	return out
}

func groupLosses(all []membership, worth domain.SCIMWorth, before, after []string) (lost, gives personRoles) {
	lost, gives = personRoles{}, personRoles{}
	for _, m := range all {
		l, g := m.Lost(worth, before, after)
		if len(l) > 0 {
			lost[m.ExternalID] = l
		}
		if len(g) > 0 {
			gives[m.ExternalID] = g
		}
	}
	return lost, gives
}

// withhold keeps what was lost from a login under way, and no longer what is given again.
func withhold(ctx context.Context, tx *sql.Tx, provider string, lost, gives personRoles) error {
	flat := func(p personRoles) (persons, roles []string) {
		for id, rs := range p {
			for _, r := range rs {
				persons, roles = append(persons, id), append(roles, r)
			}
		}
		return persons, roles
	}
	if persons, roles := flat(gives); len(persons) > 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM scim_withheld_roles WHERE provider = $1 AND (external_id, role) IN (SELECT * FROM unnest($2::text[], $3::text[]))`,
			provider, pq.Array(persons), pq.Array(roles)); err != nil {
			return err
		}
	}
	persons, roles := flat(lost)
	if len(persons) == 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM scim_withheld_roles WHERE provider = $1 AND until <= now()`, provider); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO scim_withheld_roles (provider, external_id, role, until)
		SELECT $1, p, r, now() + make_interval(secs => $4) FROM unnest($2::text[], $3::text[]) AS l (p, r)
		ON CONFLICT (provider, external_id, role) DO UPDATE SET until = EXCLUDED.until`, provider, pq.Array(persons), pq.Array(roles), domain.SCIMWithheld.Seconds())
	return err
}

// TellSCIMHeld is domain.SCIMRepository.TellSCIMHeld.
func (s *PostgresStore) TellSCIMHeld(ctx context.Context, provider string, repeat time.Duration, e domain.AuditEvent) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if err := lockSCIM(ctx, tx, provider, true); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO scim_guards AS g (provider, held_at, told_at) VALUES ($1, now(), now())
			ON CONFLICT (provider) DO UPDATE SET held_at = COALESCE(g.held_at, now()), told_at = now()
			WHERE g.told_at IS NULL OR g.told_at <= now() - make_interval(secs => $2)`, provider, repeat.Seconds())
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		return oweAudit(ctx, tx, e)
	})
}

// ConfirmSCIMDepartures is domain.SCIMRepository.ConfirmSCIMDepartures.
func (s *PostgresStore) ConfirmSCIMDepartures(ctx context.Context, provider string, until time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO scim_guards (provider, confirmed_until) VALUES ($1, $2)
		ON CONFLICT (provider) DO UPDATE SET confirmed_until = EXCLUDED.confirmed_until, held_at = NULL, told_at = NULL`, provider, until)
	return err
}

// memoryGroup, memoryWithheld and memoryGuard are rows of the in-memory store.
type memoryGroup struct {
	domain.SCIMGroup // its Members sorted
	provider         string
}

type memoryWithheld struct{ provider, externalID, role string }

type memoryGuard struct{ held, told, confirmed time.Time }

func (s *InMemoryStore) scimGroup(provider, id string) *memoryGroup {
	for _, g := range s.scim.groups {
		if g.provider == provider && g.ID == id {
			return g
		}
	}
	return nil
}

func (s *InMemoryStore) groupTaken(provider, id string, g domain.SCIMGroup) bool {
	return slices.ContainsFunc(s.scim.groups, func(o *memoryGroup) bool {
		return o.provider == provider && o.ID != id && o.ExternalID == g.ExternalID && (g.ExternalID != "" || strings.EqualFold(o.DisplayName, g.DisplayName))
	})
}

// joined is members with those of joins that are persons of provider, sorted.
func (s *InMemoryStore) joined(provider string, members, joins []string) ([]string, error) {
	out := slices.Clone(members)
	for _, id := range joins {
		if s.scimPerson(provider, id) != nil {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	if out = slices.Compact(out); len(out) > domain.MaxSCIMMembers {
		return nil, domain.ErrGroupTooBig
	}
	return out, nil
}

// withhold is that of PostgresStore.
func (s *InMemoryStore) withhold(provider string, lost, gives personRoles) {
	for id, roles := range gives {
		for _, r := range roles {
			delete(s.scim.withheld, memoryWithheld{provider, id, r})
		}
	}
	for id, roles := range lost {
		for _, r := range roles {
			s.scim.withheld[memoryWithheld{provider, id, r}] = time.Now().Add(domain.SCIMWithheld)
		}
	}
}

// CreateSCIMGroup is domain.SCIMRepository.CreateSCIMGroup.
func (s *InMemoryStore) CreateSCIMGroup(_ context.Context, provider string, g domain.SCIMGroup, worth domain.SCIMWorth) (domain.SCIMGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.groupTaken(provider, "", g) {
		return g, domain.ErrGroupExists
	}
	members, err := s.joined(provider, nil, g.Members)
	if err != nil {
		return g, err
	}
	g.Members = append([]string{}, members...)
	g.CreatedAt = time.Now()
	g.UpdatedAt = g.CreatedAt
	gives := personRoles{}
	for _, id := range members {
		gives[s.scimPerson(provider, id).ExternalID] = worth(groupNames(g)...)
	}
	s.withhold(provider, nil, gives)
	kept := g
	kept.Members = members
	s.scim.groups = append(s.scim.groups, &memoryGroup{SCIMGroup: kept, provider: provider})
	return g, nil
}

// SCIMGroup is domain.SCIMRepository.SCIMGroup.
func (s *InMemoryStore) SCIMGroup(_ context.Context, provider, id string, members bool) (domain.SCIMGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.scimGroup(provider, id)
	if g == nil {
		return domain.SCIMGroup{}, domain.ErrGroupNotFound
	}
	out := g.SCIMGroup
	out.Members = nil
	if members {
		out.Members = append([]string{}, g.Members...)
	}
	return out, nil
}

// SCIMGroups is domain.SCIMRepository.SCIMGroups.
func (s *InMemoryStore) SCIMGroups(_ context.Context, provider string, f domain.SCIMFilter, offset, limit int) ([]domain.SCIMGroup, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var all []domain.SCIMGroup
	for _, g := range s.scim.groups {
		if g.provider == provider && (f.ExternalID == "" || g.ExternalID == f.ExternalID) && (f.DisplayName == "" || strings.EqualFold(g.DisplayName, f.DisplayName)) {
			out := g.SCIMGroup
			out.Members = nil
			all = append(all, out)
		}
	}
	from := min(offset, len(all))
	return all[from:min(from+limit, len(all))], len(all), nil
}

// ChangeSCIMGroup is domain.SCIMRepository.ChangeSCIMGroup.
func (s *InMemoryStore) ChangeSCIMGroup(_ context.Context, realm domain.SCIMRealm, id string, c domain.SCIMGroupChange, worth domain.SCIMWorth, owed domain.SCIMOwed) (domain.SCIMGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, err := s.changeGroup(realm, id, c, worth, owed)
	if err != nil {
		return domain.SCIMGroup{}, err
	}
	out := g.SCIMGroup
	out.Members = nil
	return out, nil
}

// DeleteSCIMGroup is domain.SCIMRepository.DeleteSCIMGroup.
func (s *InMemoryStore) DeleteSCIMGroup(_ context.Context, realm domain.SCIMRealm, id string, worth domain.SCIMWorth, owed domain.SCIMOwed) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, err := s.changeGroup(realm, id, domain.SCIMGroupChange{Members: &domain.SCIMMembersChange{Only: true}}, worth, owed)
	if err != nil {
		return err
	}
	s.scim.groups = slices.DeleteFunc(s.scim.groups, func(o *memoryGroup) bool { return o == g })
	return nil
}

func (s *InMemoryStore) changeGroup(realm domain.SCIMRealm, id string, c domain.SCIMGroupChange, worth domain.SCIMWorth, owed domain.SCIMOwed) (*memoryGroup, error) {
	g := s.scimGroup(realm.Provider, id)
	if g == nil {
		return nil, domain.ErrGroupNotFound
	}
	before, after := g.SCIMGroup, c.Of(g.SCIMGroup)
	if s.groupTaken(realm.Provider, id, after) {
		return nil, domain.ErrGroupExists
	}
	joins, leaves := membersMoved(before.Members, c.Members)
	members, err := s.joined(realm.Provider, before.Members, joins)
	if err != nil {
		return nil, err
	}
	after.Members = slices.DeleteFunc(members, func(m string) bool { return slices.Contains(leaves, m) })
	var all []membership
	for _, person := range slices.Compact(slices.Sorted(slices.Values(append(slices.Clone(before.Members), after.Members...)))) {
		m := membership{id: person, SCIMMembership: domain.SCIMMembership{ExternalID: s.scimPerson(realm.Provider, person).ExternalID,
			Was: slices.Contains(before.Members, person), Is: slices.Contains(after.Members, person)}}
		for _, o := range s.scim.groups {
			if o != g && slices.Contains(o.Members, person) {
				m.Others = append(m.Others, groupNames(o.SCIMGroup)...)
			}
		}
		all = append(all, m)
	}
	lost, gives := groupLosses(all, worth, groupNames(before), groupNames(after))
	if err := s.takeRoles(realm, lost.persons(), lost.left, owed); err != nil {
		return nil, err
	}
	s.withhold(realm.Provider, lost, gives)
	if after.ExternalID != before.ExternalID || after.DisplayName != before.DisplayName || !slices.Equal(after.Members, before.Members) {
		after.UpdatedAt = time.Now()
	}
	g.SCIMGroup = after
	return g, nil
}

// TellSCIMHeld is domain.SCIMRepository.TellSCIMHeld.
func (s *InMemoryStore) TellSCIMHeld(_ context.Context, provider string, repeat time.Duration, e domain.AuditEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, now := s.scim.guards[provider], time.Now()
	if g.held.IsZero() {
		g.held = now
	}
	if g.told.IsZero() || now.Sub(g.told) >= repeat {
		g.told = now
		s.oweAudit(e)
	}
	s.scim.guards[provider] = g
	return nil
}

// ConfirmSCIMDepartures is domain.SCIMRepository.ConfirmSCIMDepartures.
func (s *InMemoryStore) ConfirmSCIMDepartures(_ context.Context, provider string, until time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scim.guards[provider] = memoryGuard{confirmed: until}
	return nil
}
