package infrastructure_test

// ADR-0244, on both stores: a person announced inactive or removed takes every access from their
// account and from no other, and a login never slips between a departure and its effect.

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

func scimOf(s adminStore) domain.SCIMRepository { return s.(domain.SCIMRepository) }

func newRealm() domain.SCIMRealm {
	id := uniqueUsername("corp")
	return domain.SCIMRealm{Provider: id, Source: domain.SourceOIDC, Accounts: id}
}

func owedFor(u domain.User, left []string) domain.AuditEvent {
	return domain.AuditEvent{Action: "revoked", ResourceType: "account", ResourceID: u.ID, Details: map[string]string{"n": "x", "had": strings.Join(u.Roles, ","), "left": strings.Join(left, ",")}}
}

func announce(t *testing.T, s adminStore, realm domain.SCIMRealm, external, name string, active bool) domain.SCIMPerson {
	t.Helper()
	p, err := scimOf(s).CreateSCIMPerson(context.Background(), realm, domain.SCIMPerson{ID: uniqueUsername("person"), ExternalID: external, UserName: name, Active: active}, owedFor)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func enter(s adminStore, realm domain.SCIMRealm, external, subject string, required bool, roles ...string) (*domain.User, error) {
	id := uniqueUsername("user")
	return scimOf(s).SignInAnnounced(context.Background(), realm, external, required, domain.User{
		ID: id, Username: realm.Provider + ":" + subject, DisplayName: "D", Roles: roles, IdentitySource: realm.Source, IdentityProvider: realm.Accounts, ExternalSubject: subject})
}

func active(v bool) domain.SCIMPersonChange { return domain.SCIMPersonChange{Active: &v} }

func TestSCIM_ADepartureTakesEverything_FromThatPersonAlone(t *testing.T) {
	onBothStores(t, func(t *testing.T, s adminStore, db *sql.DB) {
		ctx, now := context.Background(), time.Now().UTC().Truncate(time.Microsecond)
		realm, other := newRealm(), newRealm()
		in := func(realm domain.SCIMRealm, external, subject string) *domain.User {
			t.Helper()
			u, err := enter(s, realm, external, subject, false, "dba", "ops")
			if err != nil {
				t.Fatal(err)
			}
			return u
		}
		alice := announce(t, s, realm, "oid-1", "alice@corp", true)
		// Linked by what the provider signs: the account's own subject is another value.
		u := in(realm, "oid-1", "pairwise-1")
		colleague, namesake := in(realm, "oid-2", "pairwise-2"), in(other, "oid-1", "pairwise-1")
		letIn(t, s, u.ID, now)
		if len(whatLetsIn(t, s, u.ID, now)) == 0 {
			t.Fatal("the test proves nothing")
		}

		// Announced again as it is: nothing.
		if _, err := scimOf(s).ChangeSCIMPerson(ctx, realm, alice.ID, active(true), owedFor); err != nil {
			t.Fatal(err)
		}
		if got, _ := s.GetByID(ctx, u.ID); len(got.Roles) != 2 || got.TokenEpoch != 0 {
			t.Fatalf("%+v", got)
		}
		// Another provider's realm does not reach her.
		if _, err := scimOf(s).ChangeSCIMPerson(ctx, other, alice.ID, active(false), owedFor); !errors.Is(err, domain.ErrPersonNotFound) {
			t.Fatalf("another provider: %v", err)
		}
		if err := scimOf(s).DeleteSCIMPerson(ctx, other, alice.ID, owedFor); !errors.Is(err, domain.ErrPersonNotFound) {
			t.Fatalf("another provider: %v", err)
		}
		if _, due, _ := s.NextOwedAudit(ctx, 0); due {
			t.Fatal("an event for nothing")
		}

		p, err := scimOf(s).ChangeSCIMPerson(ctx, realm, alice.ID, active(false), owedFor)
		if err != nil || p.Active {
			t.Fatalf("%+v %v", p, err)
		}
		if got, _ := s.GetByID(ctx, u.ID); len(got.Roles) != 0 || got.TokenEpoch != 1 || got.DisabledAt != nil {
			t.Fatalf("%+v", got)
		}
		if left := whatLetsIn(t, s, u.ID, now); len(left) != 0 {
			t.Errorf("left: %v", left)
		}
		for _, o := range []*domain.User{colleague, namesake} {
			if got, _ := s.GetByID(ctx, o.ID); len(got.Roles) != 2 || got.TokenEpoch != 0 {
				t.Fatalf("somebody else: %+v", got)
			}
		}
		if e, due, err := s.NextOwedAudit(ctx, time.Minute); !due || err != nil || e.ResourceID != u.ID {
			t.Fatalf("%+v %v", e, err)
		}
		if db != nil {
			var told int
			if err := db.QueryRow(`SELECT count(*) FROM authentication_access_changes WHERE subject = $1`, u.ID).Scan(&told); err != nil || told != 1 {
				t.Errorf("told to the Session Broker: %d %v", told, err)
			}
		}
		// Said twice, done and written once; and nobody enters.
		if _, err := scimOf(s).ChangeSCIMPerson(ctx, realm, alice.ID, active(false), owedFor); err != nil {
			t.Fatal(err)
		}
		if _, due, _ := s.NextOwedAudit(ctx, 0); due {
			t.Fatal("the same departure twice in the audit")
		}
		if _, err := enter(s, realm, "oid-1", "pairwise-1", false, "dba"); !errors.Is(err, domain.ErrPersonInactive) {
			t.Fatalf("inactive: %v", err)
		}
		if got, _ := s.GetByID(ctx, u.ID); len(got.Roles) != 0 {
			t.Fatalf("a refused login gave its roles back: %+v", got)
		}

		// Active again gives nothing by itself; the login does.
		if _, err := scimOf(s).ChangeSCIMPerson(ctx, realm, alice.ID, active(true), owedFor); err != nil {
			t.Fatal(err)
		}
		if got, _ := s.GetByID(ctx, u.ID); len(got.Roles) != 0 {
			t.Fatalf("SCIM gave a role: %+v", got)
		}
		if got, err := enter(s, realm, "oid-1", "pairwise-1", true, "dba"); err != nil || got.ID != u.ID || !slices.Equal(got.Roles, []string{"dba"}) {
			t.Fatalf("%+v %v", got, err)
		}

		// Removed: the mark stays until she is announced again.
		if err := scimOf(s).DeleteSCIMPerson(ctx, realm, alice.ID, owedFor); err != nil {
			t.Fatal(err)
		}
		if got, _ := s.GetByID(ctx, u.ID); got == nil || len(got.Roles) != 0 {
			t.Fatalf("%+v", got)
		}
		if _, err := scimOf(s).SCIMPerson(ctx, realm.Provider, alice.ID); !errors.Is(err, domain.ErrPersonNotFound) {
			t.Fatalf("still there: %v", err)
		}
		if _, err := enter(s, realm, "oid-1", "pairwise-1", false, "dba"); !errors.Is(err, domain.ErrPersonDeleted) {
			t.Fatalf("removed: %v", err)
		}
		announce(t, s, realm, "oid-1", "alice@corp", true)
		if _, err := enter(s, realm, "oid-1", "pairwise-1", true, "dba"); err != nil {
			t.Fatalf("announced again: %v", err)
		}
	})
}

// An account of before SCIM has no link yet: its subject is one, where the provider announces it.
func TestSCIM_AnAccountOfBefore_IsFoundByItsSubject(t *testing.T) {
	onBothStores(t, func(t *testing.T, s adminStore, _ *sql.DB) {
		ctx, realm := context.Background(), newRealm()
		id := uniqueUsername("before")
		if err := s.Create(ctx, &domain.User{ID: id, Username: id, Roles: []string{"dba"}, IdentitySource: realm.Source, IdentityProvider: realm.Accounts, ExternalSubject: "sub-1"}); err != nil {
			t.Fatal(err)
		}
		announce(t, s, realm, "sub-1", "a", false) // announced as already gone
		if got, _ := s.GetByID(ctx, id); len(got.Roles) != 0 || got.TokenEpoch != 1 {
			t.Fatalf("%+v", got)
		}
		// Once linked under another value, the subject no longer is a link.
		u, err := enter(s, realm, "oid-9", "sub-9", false, "dba")
		if err != nil {
			t.Fatal(err)
		}
		announce(t, s, realm, "sub-9", "b", false)
		if got, _ := s.GetByID(ctx, u.ID); len(got.Roles) != 1 {
			t.Fatalf("%+v", got)
		}
	})
}

func TestSCIM_ADisabledAccountStaysSo_AndRequiredMeansAnnounced(t *testing.T) {
	onBothStores(t, func(t *testing.T, s adminStore, _ *sql.DB) {
		ctx, realm := context.Background(), newRealm()
		if _, err := enter(s, realm, "e", "e", true, "dba"); !errors.Is(err, domain.ErrPersonNotAnnounced) {
			t.Fatalf("not announced: %v", err)
		}
		p := announce(t, s, realm, "e", "e", true)
		u, err := enter(s, realm, "e", "e", true, "dba")
		if err != nil {
			t.Fatal(err)
		}
		if err := s.DisableUser(ctx, u.ID, time.Now(), owedFor(*u, nil)); err != nil {
			t.Fatal(err)
		}
		before, _ := s.GetByID(ctx, u.ID)
		for _, v := range []bool{false, true} {
			if _, err := scimOf(s).ChangeSCIMPerson(ctx, realm, p.ID, active(v), owedFor); err != nil {
				t.Fatal(err)
			}
		}
		after, _ := s.GetByID(ctx, u.ID)
		if after.DisabledAt == nil || !after.DisabledAt.Equal(*before.DisabledAt) {
			t.Fatalf("SCIM changed disabled_at: %v, was %v", after.DisabledAt, before.DisabledAt)
		}
		got, err := enter(s, realm, "e", "e", true, "platform-admin")
		if err != nil || got.DisabledAt == nil {
			t.Fatalf("%+v %v", got, err)
		}
		if after, _ = s.GetByID(ctx, u.ID); len(after.Roles) != 0 {
			t.Fatalf("a login of a disabled account gave it roles: %+v", after)
		}
	})
}

func TestSCIM_OneIdentifierIsOnePerson(t *testing.T) {
	onBothStores(t, func(t *testing.T, s adminStore, _ *sql.DB) {
		ctx, realm := context.Background(), newRealm()
		a, b := announce(t, s, realm, "x-1", "Alice", true), announce(t, s, realm, "x-2", "bob", true)
		add := func(external, name string) error {
			_, err := scimOf(s).CreateSCIMPerson(ctx, realm, domain.SCIMPerson{ID: uniqueUsername("p"), ExternalID: external, UserName: name, Active: false}, owedFor)
			return err
		}
		if err := add("x-1", "carol"); !errors.Is(err, domain.ErrPersonExists) {
			t.Fatalf("the same externalId: %v", err)
		}
		if err := add("x-3", "ALICE"); !errors.Is(err, domain.ErrPersonExists) {
			t.Fatalf("the same userName: %v", err)
		}
		taken, name := "x-1", "alice"
		for _, c := range []domain.SCIMPersonChange{{ExternalID: &taken}, {UserName: &name}} {
			if _, err := scimOf(s).ChangeSCIMPerson(ctx, realm, b.ID, c, owedFor); !errors.Is(err, domain.ErrPersonExists) {
				t.Fatalf("%v", err)
			}
		}
		if got, _ := scimOf(s).SCIMPerson(ctx, realm.Provider, b.ID); got.ExternalID != "x-2" || got.UserName != "bob" {
			t.Fatalf("%+v", got)
		}
		// Elsewhere it is somebody else; and what a removed person had is free.
		announce(t, s, newRealm(), "x-1", "alice", true)
		if err := scimOf(s).DeleteSCIMPerson(ctx, realm, a.ID, owedFor); err != nil {
			t.Fatal(err)
		}
		if _, err := scimOf(s).ChangeSCIMPerson(ctx, realm, b.ID, domain.SCIMPersonChange{ExternalID: &taken, UserName: &name}, owedFor); err != nil {
			t.Fatal(err)
		}
	})
}

func TestSCIM_TheListIsFilteredAndPaged(t *testing.T) {
	onBothStores(t, func(t *testing.T, s adminStore, _ *sql.DB) {
		ctx, realm := context.Background(), newRealm()
		for _, n := range []string{"a", "b", "c"} {
			announce(t, s, realm, "id-"+n, "User-"+n, true)
		}
		gone := announce(t, s, realm, "id-d", "User-d", true)
		if err := scimOf(s).DeleteSCIMPerson(ctx, realm, gone.ID, owedFor); err != nil {
			t.Fatal(err)
		}
		announce(t, s, newRealm(), "id-a", "User-a", true)
		for name, c := range map[string]struct {
			f             domain.SCIMFilter
			offset, limit int
			total         int
			want          []string
		}{
			"all":                {limit: 10, total: 3, want: []string{"User-a", "User-b", "User-c"}},
			"the second page":    {offset: 2, limit: 2, total: 3, want: []string{"User-c"}},
			"past the end":       {offset: 9, limit: 2, total: 3},
			"the count only":     {total: 3},
			"by userName":        {f: domain.SCIMFilter{UserName: "user-B"}, limit: 10, total: 1, want: []string{"User-b"}},
			"by externalId":      {f: domain.SCIMFilter{ExternalID: "id-c"}, limit: 10, total: 1, want: []string{"User-c"}},
			"externalId is case": {f: domain.SCIMFilter{ExternalID: "ID-c"}, limit: 10},
			"a removed one":      {f: domain.SCIMFilter{ExternalID: "id-d"}, limit: 10},
		} {
			got, total, err := scimOf(s).SCIMPersons(ctx, realm.Provider, c.f, c.offset, c.limit)
			var names []string
			for _, p := range got {
				names = append(names, p.UserName)
			}
			if err != nil || total != c.total || !slices.Equal(names, c.want) {
				t.Errorf("%s: %d %v %v", name, total, names, err)
			}
		}
	})
}

// A login and a departure at the same moment: whichever comes first, the account ends with no role.
func TestSCIM_ALoginNeverOutlivesADepartureOfTheSameMoment(t *testing.T) {
	onBothStores(t, func(t *testing.T, s adminStore, _ *sql.DB) {
		ctx := context.Background()
		for i := range 25 {
			realm := newRealm() // as many departures from one would wait
			ext := uniqueUsername("race")
			p := announce(t, s, realm, ext, ext, true)
			if i%2 == 0 { // the account exists already, or this is its first login
				if _, err := enter(s, realm, ext, ext, false, "dba"); err != nil {
					t.Fatal(err)
				}
			}
			var wg sync.WaitGroup
			for range 3 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if _, err := enter(s, realm, ext, ext, false, "dba"); err != nil && !errors.Is(err, domain.ErrPersonInactive) {
						t.Error(err)
					}
				}()
			}
			if _, err := scimOf(s).ChangeSCIMPerson(ctx, realm, p.ID, active(false), owedFor); err != nil {
				t.Fatal(err)
			}
			wg.Wait()
			if u, err := s.GetByExternalSubject(ctx, realm.Source, realm.Accounts, ext); err == nil && len(u.Roles) != 0 {
				t.Fatalf("round %d: %+v", i, u)
			}
		}
	})
}

func TestSCIM_Tokens(t *testing.T) {
	onBothStores(t, func(t *testing.T, s adminStore, _ *sql.DB) {
		ctx, now := context.Background(), time.Now().UTC().Truncate(time.Microsecond)
		provider := uniqueUsername("corp")
		token := func(id string, life time.Duration) domain.SCIMToken {
			return domain.SCIMToken{ID: provider + id, Provider: provider, Hash: digest(id, provider), CreatedAt: now, ExpiresAt: now.Add(life)}
		}
		owed := func(tok domain.SCIMToken) domain.AuditEvent {
			return domain.AuditEvent{Action: "t", ResourceType: "scim_token", ResourceID: tok.ID}
		}
		for _, tok := range []domain.SCIMToken{token("old", -time.Hour), token("a", 10*24*time.Hour), token("b", 90*24*time.Hour)} {
			if err := scimOf(s).SaveSCIMToken(ctx, tok, 2); err != nil { // an expired one does not count
				t.Fatal(err)
			}
		}
		if err := scimOf(s).SaveSCIMToken(ctx, token("c", time.Hour), 2); !errors.Is(err, domain.ErrTooManySCIMTokens) {
			t.Fatalf("a third: %v", err)
		}
		if got, err := scimOf(s).SCIMTokenByHash(ctx, digest("a", provider)); err != nil || got.ID != provider+"a" || !got.ExpiresAt.Equal(now.Add(10*24*time.Hour)) {
			t.Fatalf("%+v %v", got, err)
		}
		if _, err := scimOf(s).SCIMTokenByHash(ctx, digest("c", provider)); !errors.Is(err, domain.ErrSCIMTokenNotFound) {
			t.Fatalf("%v", err)
		}
		// Told once each, and not of a provider that no longer declares SCIM.
		if err := scimOf(s).TellSCIMTokensEnding(ctx, []string{"another"}, now.Add(30*24*time.Hour), owed); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err := scimOf(s).TellSCIMTokensEnding(ctx, []string{provider}, now.Add(30*24*time.Hour), owed); err != nil {
				t.Fatal(err)
			}
		}
		var told []string
		for {
			e, due, err := s.NextOwedAudit(ctx, time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			if !due {
				break
			}
			told = append(told, e.ResourceID)
		}
		slices.Sort(told)
		if !slices.Equal(told, []string{provider + "a", provider + "old"}) {
			t.Fatalf("told %v", told)
		}
		if err := scimOf(s).RevokeSCIMToken(ctx, provider+"a", owed); err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"a", "old", "none"} {
			if err := scimOf(s).RevokeSCIMToken(ctx, provider+id, owed); !errors.Is(err, domain.ErrSCIMTokenNotFound) {
				t.Fatalf("%s: %v", id, err)
			}
		}
		if got, _ := scimOf(s).SCIMTokenByHash(ctx, digest("a", provider)); got.RevokedAt == nil {
			t.Fatal("not revoked")
		}
		if err := scimOf(s).SaveSCIMToken(ctx, token("c", time.Hour), 2); err != nil {
			t.Fatalf("after a revocation: %v", err)
		}
	})
}
