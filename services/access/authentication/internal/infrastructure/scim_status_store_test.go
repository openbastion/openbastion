package infrastructure_test

// ADR-0244 (c), on both stores: where a provider stands, and what it says of the holder of an account.

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

func TestSCIMStatus_OfEachProvider(t *testing.T) {
	onBothStores(t, func(t *testing.T, s adminStore, db *sql.DB) {
		ctx, now := context.Background(), time.Now().UTC().Truncate(time.Second)
		realm, other := newRealm(), newRealm()
		both := []string{realm.Provider, other.Provider}
		status := func(realm domain.SCIMRealm) domain.SCIMStatus {
			t.Helper()
			all, err := scimOf(s).SCIMStatuses(ctx, both)
			if err != nil || len(all) != 2 {
				t.Fatalf("%v %v", all, err)
			}
			return all[realm.Provider]
		}
		if got := status(realm); got != (domain.SCIMStatus{}) {
			t.Fatalf("a provider that never called: %+v", got)
		}
		announce(t, s, realm, "a", "a", true)
		announce(t, s, realm, "b", "b", true)
		announce(t, s, realm, "c", "c", false)
		gone := announce(t, s, realm, "d", "d", true)
		if err := scimOf(s).DeleteSCIMPerson(ctx, realm, gone.ID, owedFor); err != nil {
			t.Fatal(err)
		}
		group(t, s, realm, "g", "G")
		token := func(name string, expires time.Time) string {
			id := uniqueUsername("scim")
			if err := scimOf(s).SaveSCIMToken(ctx, domain.SCIMToken{ID: id, Provider: realm.Provider, Hash: []byte(id + name), CreatedAt: now, ExpiresAt: expires}, 5); err != nil {
				t.Fatal(err)
			}
			return id
		}
		first, _ := token("1", now.Add(time.Hour)), token("0", now.Add(-time.Hour))
		last := token("2", now.Add(3*time.Hour))
		if got := status(realm); got.Active != 2 || got.Inactive != 1 || got.Groups != 1 || got.LastRequestAt != nil || got.SecretExpiresAt == nil || !got.SecretExpiresAt.Equal(now.Add(3*time.Hour)) {
			t.Fatalf("%+v", got)
		}
		if err := scimOf(s).NoteSCIMTokenUsed(ctx, first, time.Hour); err != nil {
			t.Fatal(err)
		}
		used := status(realm).LastRequestAt
		if used == nil || time.Since(*used).Abs() > time.Minute {
			t.Fatalf("%v", used)
		}
		// Within the hour, the first is what is kept; after it, the next.
		if err := scimOf(s).NoteSCIMTokenUsed(ctx, first, time.Hour); err != nil || !status(realm).LastRequestAt.Equal(*used) {
			t.Fatalf("written again: %v", err)
		}
		if err := scimOf(s).NoteSCIMTokenUsed(ctx, first, 0); err != nil || !status(realm).LastRequestAt.After(*used) {
			t.Fatalf("not written again: %v", err)
		}
		// A secret revoked is no longer in force, and was used all the same.
		for _, id := range []string{last, first} {
			if err := scimOf(s).RevokeSCIMToken(ctx, id, func(domain.SCIMToken) domain.AuditEvent { return owedFor(domain.User{ID: id}, nil) }); err != nil {
				t.Fatal(err)
			}
		}
		if got := status(realm); got.SecretExpiresAt != nil || got.LastRequestAt == nil {
			t.Fatalf("%+v", got)
		}
		if err := scimOf(s).TellSCIMHeld(ctx, realm.Provider, time.Hour, owedFor(domain.User{ID: "x"}, nil)); err != nil {
			t.Fatal(err)
		}
		if got := status(realm); got.HeldSince == nil || got.ConfirmedUntil != nil {
			t.Fatalf("held: %+v", got)
		}
		until := now.Add(2 * time.Hour)
		if err := scimOf(s).ConfirmSCIMDepartures(ctx, realm.Provider, until); err != nil {
			t.Fatal(err)
		}
		if got := status(realm); got.HeldSince != nil || got.ConfirmedUntil == nil || !got.ConfirmedUntil.Equal(until) {
			t.Fatalf("confirmed: %+v", got)
		}
		if err := scimOf(s).ConfirmSCIMDepartures(ctx, realm.Provider, now.Add(-time.Second)); err != nil || status(realm).ConfirmedUntil != nil {
			t.Fatalf("over: %v", err)
		}
		if got := status(other); got != (domain.SCIMStatus{}) {
			t.Fatalf("another provider: %+v", got)
		}
	})
}

func TestSCIMStatus_OfTheHolderOfAnAccount(t *testing.T) {
	onBothStores(t, func(t *testing.T, s adminStore, _ *sql.DB) {
		ctx := context.Background()
		realm, other := newRealm(), newRealm()
		linked, err := enter(s, realm, "oid", "sub", false, "dba")
		if err != nil {
			t.Fatal(err)
		}
		// Made before SCIM: known by its subject.
		before := &domain.User{ID: uniqueUsername("user"), Username: uniqueUsername("u"), Roles: []string{"dba"}, IdentitySource: realm.Source, IdentityProvider: realm.Accounts, ExternalSubject: "old"}
		if err := s.Create(ctx, before); err != nil {
			t.Fatal(err)
		}
		want := func(id, state string, since bool) {
			t.Helper()
			got, err := scimOf(s).SCIMAnnounced(ctx, realm.Provider, id)
			if err != nil || got.State != state || (got.ChangedAt != nil) != since {
				t.Fatalf("%+v %v, want %s", got, err, state)
			}
		}
		announce(t, s, realm, "sub", "somebody else", true) // the subject is not what links this one
		announce(t, s, other, "oid", "of another provider", true)
		want(linked.ID, domain.SCIMNotAnnounced, false)
		want("nobody", domain.SCIMNotAnnounced, false)
		p := announce(t, s, realm, "oid", "alice", true)
		want(linked.ID, domain.SCIMActive, true)
		if _, err := scimOf(s).ChangeSCIMPerson(ctx, realm, p.ID, active(false), owedFor); err != nil {
			t.Fatal(err)
		}
		want(linked.ID, domain.SCIMInactive, true)
		if err := scimOf(s).DeleteSCIMPerson(ctx, realm, p.ID, owedFor); err != nil {
			t.Fatal(err)
		}
		want(linked.ID, domain.SCIMRemoved, true)
		want(before.ID, domain.SCIMNotAnnounced, false)
		announce(t, s, realm, "old", "old", true)
		want(before.ID, domain.SCIMActive, true)
	})
}
