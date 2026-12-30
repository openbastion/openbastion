package infrastructure_test

// ADR-0244 (b), on both stores: leaving a group takes away what it alone was worth, from nobody else,
// and never gives anything; a mistake that would cut everybody waits.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

// worthOf: the groups "g-dba" and "DBA" are worth dba, "g-ops" is ops and dba.
func worthOf(names ...string) []string {
	var out []string
	for _, n := range names {
		for _, r := range map[string][]string{"g-dba": {"dba"}, "DBA": {"dba"}, "g-ops": {"ops", "dba"}, "g-net": {"net"}}[n] {
			if !slices.Contains(out, r) {
				out = append(out, r)
			}
		}
	}
	return out
}

func group(t *testing.T, s adminStore, realm domain.SCIMRealm, external, name string, members ...string) domain.SCIMGroup {
	t.Helper()
	g, err := scimOf(s).CreateSCIMGroup(context.Background(), realm.Provider, domain.SCIMGroup{ID: uniqueUsername("group"), ExternalID: external, DisplayName: name, Members: members}, worthOf)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func regroup(s adminStore, realm domain.SCIMRealm, id string, c domain.SCIMGroupChange) error {
	_, err := scimOf(s).ChangeSCIMGroup(context.Background(), realm, id, c, worthOf, owedFor)
	return err
}

func moves(only bool, member map[string]bool) domain.SCIMGroupChange {
	return domain.SCIMGroupChange{Members: &domain.SCIMMembersChange{Only: only, Member: member}}
}

// owed takes every event due.
func owed(t *testing.T, s adminStore) []domain.AuditEvent {
	t.Helper()
	var out []domain.AuditEvent
	for {
		e, due, err := s.NextOwedAudit(context.Background(), time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if !due {
			return out
		}
		out = append(out, e)
	}
}

func rolesOf(t *testing.T, s adminStore, id string) []string {
	t.Helper()
	u, err := s.GetByID(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return u.Roles
}

func TestSCIMGroup_LeavingItTakesWhatItAloneWasWorth(t *testing.T) {
	onBothStores(t, func(t *testing.T, s adminStore, db *sql.DB) {
		ctx, now, realm := context.Background(), time.Now().UTC(), newRealm()
		alice, bob := announce(t, s, realm, "a", "alice", true), announce(t, s, realm, "b", "bob", true)
		u, err := enter(s, realm, "a", "sub-a", false, "dba", "net", "ops")
		if err != nil {
			t.Fatal(err)
		}
		other, err := enter(s, realm, "b", "sub-b", false, "dba", "ops")
		if err != nil {
			t.Fatal(err)
		}
		letIn(t, s, u.ID, now)
		ops := group(t, s, realm, "g-ops", "Operators", alice.ID, bob.ID, "person_nobody")
		dba := group(t, s, realm, "", "DBA", alice.ID)
		if !slices.Equal(ops.Members, sorted(alice.ID, bob.ID)) {
			t.Fatalf("%v", ops.Members)
		}
		if len(owed(t, s)) != 0 {
			t.Fatal("a group announced changed something")
		}
		// She leaves the operators, and is a dba by the other group still.
		if err := regroup(s, realm, ops.ID, moves(false, map[string]bool{alice.ID: false, "person_nobody": false})); err != nil {
			t.Fatal(err)
		}
		got, _ := s.GetByID(ctx, u.ID)
		if !slices.Equal(got.Roles, []string{"dba", "net"}) || got.TokenEpoch != 0 {
			t.Fatalf("%+v", got)
		}
		if len(whatLetsIn(t, s, u.ID, now)) == 0 {
			t.Fatal("somebody who keeps a role was put out")
		}
		if r := rolesOf(t, s, other.ID); len(r) != 2 {
			t.Fatalf("somebody else: %v", r)
		}
		if e := owed(t, s); len(e) != 1 || e[0].ResourceID != u.ID || e[0].Details["left"] != "dba,net" || e[0].Details["had"] != "dba,net,ops" {
			t.Fatalf("%+v", e)
		}
		if db != nil {
			var told int
			if err := db.QueryRow(`SELECT count(*) FROM authentication_access_changes WHERE subject = $1`, u.ID).Scan(&told); err != nil || told != 1 {
				t.Errorf("told to the Session Broker: %d %v", told, err)
			}
		}
		// Said again, or said of somebody who has not the role: nothing.
		if err := regroup(s, realm, ops.ID, moves(false, map[string]bool{alice.ID: false})); err != nil {
			t.Fatal(err)
		}
		// Joining gives nothing.
		if err := regroup(s, realm, ops.ID, moves(false, map[string]bool{alice.ID: true})); err != nil {
			t.Fatal(err)
		}
		if r := rolesOf(t, s, u.ID); !slices.Equal(r, []string{"dba", "net"}) || len(owed(t, s)) != 0 {
			t.Fatalf("joining gave a role: %v", r)
		}
		// Another provider's realm reaches nothing of it.
		for _, err := range []error{regroup(s, newRealm(), ops.ID, moves(true, nil)), scimOf(s).DeleteSCIMGroup(ctx, newRealm(), ops.ID, worthOf, owedFor)} {
			if !errors.Is(err, domain.ErrGroupNotFound) {
				t.Fatalf("another provider: %v", err)
			}
		}
		// Bob loses all he has: he is put out, as by a departure.
		if err := scimOf(s).DeleteSCIMGroup(ctx, realm, ops.ID, worthOf, owedFor); err != nil {
			t.Fatal(err)
		}
		if got, _ := s.GetByID(ctx, other.ID); len(got.Roles) != 0 || got.TokenEpoch != 1 {
			t.Fatalf("%+v", got)
		}
		if _, err := scimOf(s).SCIMGroup(ctx, realm.Provider, ops.ID, true); !errors.Is(err, domain.ErrGroupNotFound) {
			t.Fatalf("still there: %v", err)
		}
		if e := owed(t, s); len(e) != 1 || e[0].ResourceID != other.ID || e[0].Details["left"] != "" {
			t.Fatalf("%+v", e)
		}
		// Renamed to what is worth nothing: the same as leaving it.
		name := "Others"
		if err := regroup(s, realm, dba.ID, domain.SCIMGroupChange{DisplayName: &name}); err != nil {
			t.Fatal(err)
		}
		if r := rolesOf(t, s, u.ID); !slices.Equal(r, []string{"net"}) {
			t.Fatalf("%v", r)
		}
		// Joining a group as it stops being worth something takes nothing away.
		one, two := "g-dba", "nothing"
		if got, err := enter(s, realm, "c", "sub-c", false, "dba"); err != nil {
			t.Fatal(err)
		} else {
			carol := announce(t, s, realm, "c", "carol", true)
			c := moves(false, map[string]bool{carol.ID: true})
			c.ExternalID = &two
			if err := regroup(s, realm, group(t, s, realm, one, "D").ID, c); err != nil {
				t.Fatal(err)
			}
			if r := rolesOf(t, s, got.ID); len(r) != 1 {
				t.Fatalf("%v", r)
			}
		}
		// Neither somebody of another provider nor somebody removed is a member.
		stranger, gone := announce(t, s, newRealm(), "x", "x", true), announce(t, s, realm, "gone", "gone", true)
		if err := scimOf(s).DeleteSCIMPerson(ctx, realm, gone.ID, owedFor); err != nil {
			t.Fatal(err)
		}
		if g := group(t, s, realm, "y", "Y", stranger.ID, gone.ID, bob.ID); !slices.Equal(g.Members, []string{bob.ID}) {
			t.Fatalf("%+v", g)
		}
		// Only the listed: net, given by a group nobody announced, is not touched.
		if err := regroup(s, realm, dba.ID, moves(true, map[string]bool{bob.ID: true})); err != nil {
			t.Fatal(err)
		}
		if g, _ := scimOf(s).SCIMGroup(ctx, realm.Provider, dba.ID, true); !slices.Equal(g.Members, []string{bob.ID}) || g.DisplayName != name {
			t.Fatalf("%+v", g)
		}
		if err := scimOf(s).DeleteSCIMPerson(ctx, realm, bob.ID, owedFor); err != nil {
			t.Fatal(err)
		}
		if g, _ := scimOf(s).SCIMGroup(ctx, realm.Provider, dba.ID, true); len(g.Members) != 0 || g.Members == nil {
			t.Fatalf("a person removed is a member still: %+v", g)
		}
	})
}

func sorted(v ...string) []string { slices.Sort(v); return v }

// What a provider signed before she left the group does not give the role back; joining again does.
func TestSCIMGroup_ALoginUnderWayDoesNotBringTheRoleBack(t *testing.T) {
	onBothStores(t, func(t *testing.T, s adminStore, _ *sql.DB) {
		realm := newRealm()
		alice := announce(t, s, realm, "a", "alice", true)
		u, err := enter(s, realm, "a", "a", false, "dba", "net")
		if err != nil {
			t.Fatal(err)
		}
		dba, net := group(t, s, realm, "g-dba", "D", alice.ID), group(t, s, realm, "g-net", "N", alice.ID)
		out, in := moves(false, map[string]bool{alice.ID: false}), moves(false, map[string]bool{alice.ID: true})
		if err := regroup(s, realm, dba.ID, out); err != nil {
			t.Fatal(err)
		}
		if got, err := enter(s, realm, "a", "a", false, "dba", "net"); err != nil || !slices.Equal(got.Roles, []string{"net"}) || !slices.Equal(rolesOf(t, s, u.ID), []string{"net"}) {
			t.Fatalf("%+v %v", got, err)
		}
		// Whoever has another account of the provider, or none yet, is not concerned.
		if got, err := enter(s, realm, "b", "b", false, "dba"); err != nil || len(got.Roles) != 1 {
			t.Fatalf("%+v %v", got, err)
		}
		if err := regroup(s, realm, net.ID, out); err != nil {
			t.Fatal(err)
		}
		if _, err := enter(s, realm, "a", "a", false, "dba", "net"); !errors.Is(err, domain.ErrRolesWithheld) {
			t.Fatalf("%v", err)
		}
		if r := rolesOf(t, s, u.ID); len(r) != 0 {
			t.Fatalf("%v", r)
		}
		if err := regroup(s, realm, dba.ID, in); err != nil {
			t.Fatal(err)
		}
		if got, err := enter(s, realm, "a", "a", false, "dba", "net"); err != nil || !slices.Equal(got.Roles, []string{"dba"}) {
			t.Fatalf("%+v %v", got, err)
		}
		group(t, s, realm, "", "g-net", alice.ID) // another group worth the same
		if got, err := enter(s, realm, "a", "a", false, "dba", "net"); err != nil || len(got.Roles) != 2 {
			t.Fatalf("%+v %v", got, err)
		}
	})
}

func TestSCIMGroup_OneNameIsOneGroup_AndTheListIsWithoutMembers(t *testing.T) {
	onBothStores(t, func(t *testing.T, s adminStore, _ *sql.DB) {
		ctx, realm := context.Background(), newRealm()
		alice := announce(t, s, realm, "a", "alice", true)
		a := group(t, s, realm, "x-1", "Same", alice.ID)
		group(t, s, realm, "x-2", "Same") // Entra ID has several groups of one name
		b := group(t, s, realm, "", "Same")
		add := func(external, name string) error {
			_, err := scimOf(s).CreateSCIMGroup(ctx, realm.Provider, domain.SCIMGroup{ID: uniqueUsername("g"), ExternalID: external, DisplayName: name}, worthOf)
			return err
		}
		for _, err := range []error{add("x-1", "Other"), add("", "SAME")} {
			if !errors.Is(err, domain.ErrGroupExists) {
				t.Fatalf("%v", err)
			}
		}
		taken, none := "x-1", ""
		for _, err := range []error{regroup(s, realm, b.ID, domain.SCIMGroupChange{ExternalID: &taken}), regroup(s, realm, a.ID, domain.SCIMGroupChange{ExternalID: &none})} {
			if !errors.Is(err, domain.ErrGroupExists) {
				t.Fatalf("%v", err)
			}
		}
		group(t, s, newRealm(), "x-1", "Same")
		for name, c := range map[string]struct {
			f             domain.SCIMFilter
			offset, limit int
			total, n      int
		}{
			"all": {limit: 10, total: 3, n: 3}, "a page": {offset: 2, limit: 2, total: 3, n: 1}, "past the end": {offset: 5, limit: 2, total: 3},
			"by name": {f: domain.SCIMFilter{DisplayName: "sAme"}, limit: 1, total: 3, n: 1}, "by externalId": {f: domain.SCIMFilter{ExternalID: "x-2"}, limit: 9, total: 1, n: 1},
		} {
			got, total, err := scimOf(s).SCIMGroups(ctx, realm.Provider, c.f, c.offset, c.limit)
			if err != nil || total != c.total || len(got) != c.n || slices.ContainsFunc(got, func(g domain.SCIMGroup) bool { return g.Members != nil }) {
				t.Errorf("%s: %d %+v %v", name, total, got, err)
			}
		}
		if g, err := scimOf(s).SCIMGroup(ctx, realm.Provider, a.ID, false); err != nil || g.Members != nil {
			t.Fatalf("%+v %v", g, err)
		}
	})
}

// The guard: of 30 accounts, 15 may be cut within an hour. The next waits, whatever says it, until an
// administrator has looked, and nothing of what waits is done.
func TestSCIMGuard_ACutOfTooManyWaitsForAnAdministrator(t *testing.T) {
	onBothStores(t, func(t *testing.T, s adminStore, db *sql.DB) {
		ctx, realm := context.Background(), newRealm()
		people := make([]domain.SCIMPerson, 31)
		accounts := make([]string, 31)
		member := map[string]bool{}
		for i := range people {
			ext := fmt.Sprintf("e-%d", i)
			people[i] = announce(t, s, realm, ext, ext, true)
			u, err := enter(s, realm, ext, ext, false, "dba")
			if err != nil {
				t.Fatal(err)
			}
			accounts[i] = u.ID
			member[people[i].ID] = true
		}
		// A disabled account has nothing to lose, and is not counted.
		if err := s.DisableUser(ctx, accounts[30], time.Now(), owedFor(domain.User{}, nil)); err != nil {
			t.Fatal(err)
		}
		all := group(t, s, realm, "g-dba", "D")
		if err := regroup(s, realm, all.ID, moves(false, member)); err != nil {
			t.Fatal(err)
		}
		held := func(err error, accounts, cut, would int) {
			t.Helper()
			var h *domain.SCIMHeldError
			if !errors.As(err, &h) || *h != (domain.SCIMHeldError{Accounts: accounts, Cut: cut, Would: would}) {
				t.Fatalf("%+v, want %d %d %d", err, accounts, cut, would)
			}
		}
		owed(t, s)
		held(scimOf(s).DeleteSCIMGroup(ctx, realm, all.ID, worthOf, owedFor), 30, 0, 30)
		if g, err := scimOf(s).SCIMGroup(ctx, realm.Provider, all.ID, true); err != nil || len(g.Members) != 31 {
			t.Fatalf("done by halves: %+v %v", g, err)
		}
		if len(owed(t, s)) != 0 || len(rolesOf(t, s, accounts[0])) != 1 {
			t.Fatal("done by halves")
		}
		if _, err := enter(s, realm, "e-0", "e-0", false, "dba"); err != nil {
			t.Fatalf("a role withheld by what was not done: %v", err)
		}
		leave := func(i int) error {
			switch i % 3 {
			case 0:
				_, err := scimOf(s).ChangeSCIMPerson(ctx, realm, people[i].ID, active(false), owedFor)
				return err
			case 1:
				return scimOf(s).DeleteSCIMPerson(ctx, realm, people[i].ID, owedFor)
			}
			return regroup(s, realm, all.ID, moves(false, map[string]bool{people[i].ID: false}))
		}
		for i := range 15 {
			if err := leave(i); err != nil {
				t.Fatalf("%d: %v", i, err)
			}
		}
		for i := 15; i < 18; i++ {
			held(leave(i), 30, 15, 1)
			if r := rolesOf(t, s, accounts[i]); len(r) != 1 {
				t.Fatalf("%v", r)
			}
		}
		if p, err := scimOf(s).SCIMPerson(ctx, realm.Provider, people[15].ID); err != nil || !p.Active {
			t.Fatalf("done by halves: %+v %v", p, err)
		}
		// Somebody already cut, back since, and cut again is one account still.
		if _, err := scimOf(s).ChangeSCIMPerson(ctx, realm, people[0].ID, active(true), owedFor); err != nil {
			t.Fatal(err)
		}
		if _, err := enter(s, realm, "e-0", "e-0", false, "dba"); err != nil {
			t.Fatal(err)
		}
		if err := leave(0); err != nil {
			t.Fatalf("somebody already cut: %v", err)
		}
		// Another provider's departures do not wait for these.
		other := newRealm()
		p := announce(t, s, other, "x", "x", true)
		if _, err := enter(s, other, "x", "x", false, "dba"); err != nil {
			t.Fatal(err)
		}
		if err := scimOf(s).DeleteSCIMPerson(ctx, other, p.ID, owedFor); err != nil {
			t.Fatal(err)
		}
		owed(t, s)

		// Told once, then every repeat.
		e := domain.AuditEvent{Action: "held", ResourceType: "p", ResourceID: realm.Provider}
		tell := func(repeat time.Duration, want int) {
			t.Helper()
			if err := scimOf(s).TellSCIMHeld(ctx, realm.Provider, repeat, e); err != nil {
				t.Fatal(err)
			}
			if got := owed(t, s); len(got) != want {
				t.Fatalf("told %v, want %d", got, want)
			}
		}
		tell(time.Hour, 1)
		tell(time.Hour, 0)
		tell(0, 1)
		if db != nil { // two hours later the same wait: trying again long enough is no way through
			shift := func(by string) {
				t.Helper()
				for _, q := range []string{`UPDATE users SET scim_cut_at = scim_cut_at + $2::interval WHERE identity_provider = $1`, `UPDATE scim_guards SET held_at = held_at + $2::interval WHERE provider = $1`} {
					if _, err := db.Exec(q, realm.Provider, by); err != nil {
						t.Fatal(err)
					}
				}
			}
			shift("-2 hours")
			held(leave(15), 30, 15, 1)
			shift("2 hours")
		}
		// An administrator keeps the guard, which counts again from none.
		if err := scimOf(s).ConfirmSCIMDepartures(ctx, realm.Provider, time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := leave(15); err != nil {
			t.Fatal(err)
		}
		held(scimOf(s).DeleteSCIMGroup(ctx, realm, all.ID, worthOf, owedFor), 15, 1, 14)
		owed(t, s)
		tell(time.Hour, 1)
		// Or lifts it.
		if err := scimOf(s).ConfirmSCIMDepartures(ctx, realm.Provider, time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		if err := scimOf(s).DeleteSCIMGroup(ctx, realm, all.ID, worthOf, owedFor); err != nil {
			t.Fatal(err)
		}
		for i := range 30 {
			if r := rolesOf(t, s, accounts[i]); len(r) != 0 {
				t.Fatalf("%d: %v", i, r)
			}
		}
	})
}

// Fewer than 11 is never too many: a small team may leave at once.
func TestSCIMGuard_AFewAreNeverTooMany(t *testing.T) {
	for _, c := range []struct {
		accounts, cut, would int
		held                 bool
	}{{10, 0, 10, false}, {10, 9, 1, false}, {12, 0, 11, true}, {11, 10, 1, true}, {11, 11, 0, false}, {100, 0, 50, false}, {100, 49, 2, true}, {101, 50, 1, false}, {101, 51, 1, true}} {
		if err := domain.SCIMGuard(c.accounts, c.cut, c.would); (err != nil) != c.held {
			t.Errorf("%+v: %v", c, err)
		}
	}
}

// A login and a group left at the same moment: whichever comes first, the role is gone.
func TestSCIMGroup_ALoginNeverOutlivesALossOfTheSameMoment(t *testing.T) {
	onBothStores(t, func(t *testing.T, s adminStore, _ *sql.DB) {
		realm := newRealm()
		all := group(t, s, realm, "g-dba", "D")
		for i := range 20 {
			ext := uniqueUsername("race")
			p := announce(t, s, realm, ext, ext, true)
			if err := regroup(s, realm, all.ID, moves(false, map[string]bool{p.ID: true})); err != nil {
				t.Fatal(err)
			}
			if i%2 == 0 {
				if _, err := enter(s, realm, ext, ext, false, "dba", "net"); err != nil {
					t.Fatal(err)
				}
			}
			var wg sync.WaitGroup
			for range 3 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if _, err := enter(s, realm, ext, ext, false, "dba", "net"); err != nil {
						t.Error(err)
					}
				}()
			}
			if err := regroup(s, realm, all.ID, moves(false, map[string]bool{p.ID: false})); err != nil {
				t.Fatal(err)
			}
			wg.Wait()
			if u, err := s.GetByExternalSubject(context.Background(), realm.Source, realm.Accounts, ext); err != nil || !slices.Equal(u.Roles, []string{"net"}) {
				t.Fatalf("round %d: %+v %v", i, u, err)
			}
		}
	})
}
