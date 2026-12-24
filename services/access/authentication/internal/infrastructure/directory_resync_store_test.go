package infrastructure_test

// ADR-0229 §12, on both stores: what a revocation takes, all of it or nothing; one pass per interval
// whatever the number of replicas; an alert said once per episode.

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

func resyncOf(s adminStore) domain.DirectoryResyncRepository {
	return s.(domain.DirectoryResyncRepository)
}

func TestRevokeDirectoryAccount_TakesWhatLetsIn_AndDoesNotDisable(t *testing.T) {
	onBothStores(t, func(t *testing.T, s adminStore, db *sql.DB) {
		ctx, now := context.Background(), time.Now().UTC().Truncate(time.Microsecond)
		id := newUser(t, s, "dba", "ops")
		letIn(t, s, id, now)
		owed := domain.AuditEvent{Action: "x", ResourceType: "account", ResourceID: id}
		if err := resyncOf(s).RevokeDirectoryAccount(ctx, id, []string{"dba"}, owed); !errors.Is(err, domain.ErrUserChanged) {
			t.Fatalf("other roles than those read: %v", err)
		}
		if u, _ := s.GetByID(ctx, id); len(u.Roles) != 2 || u.TokenEpoch != 0 {
			t.Fatalf("%+v", u)
		}
		if _, due, err := s.NextOwedAudit(ctx, 0); due || err != nil {
			t.Fatalf("an event for nothing: %v", err)
		}
		if err := resyncOf(s).RevokeDirectoryAccount(ctx, id, []string{"ops", "dba"}, owed); err != nil {
			t.Fatal(err)
		}
		if left := whatLetsIn(t, s, id, now); len(left) != 0 {
			t.Errorf("left: %v", left)
		}
		if u, _ := s.GetByID(ctx, id); len(u.Roles) != 0 || u.TokenEpoch != 1 || u.DisabledAt != nil {
			t.Fatalf("%+v", u)
		}
		if e, due, err := s.NextOwedAudit(ctx, time.Minute); !due || err != nil || e.ResourceID != id {
			t.Fatalf("%+v %v", e, err)
		}
		if db != nil {
			var told int
			if err := db.QueryRow(`SELECT count(*) FROM authentication_access_changes WHERE subject = $1`, id).Scan(&told); err != nil || told != 1 {
				t.Errorf("told to the Session Broker: %d %v", told, err)
			}
		}
		if err := resyncOf(s).RevokeDirectoryAccount(ctx, id+"_unknown", nil, owed); err == nil {
			t.Error("an unknown account")
		}
	})
}

func TestDirectoryAccounts_AreThoseOfTheDirectory(t *testing.T) {
	onBothStores(t, func(t *testing.T, s adminStore, _ *sql.DB) {
		ctx := context.Background()
		p := uniqueUsername("dir")
		for _, u := range []domain.User{
			{ID: p + "1", IdentitySource: domain.SourceLDAP, IdentityProvider: p, ExternalSubject: "e1", Roles: []string{"dba"}},
			{ID: p + "2", IdentitySource: domain.SourceLDAP, IdentityProvider: p + "x", ExternalSubject: "e1"},
			{ID: p + "3", IdentitySource: domain.SourceOIDC, IdentityProvider: p, ExternalSubject: "e1"},
			{ID: p + "4", IdentitySource: domain.SourceLDAP, IdentityProvider: p, ExternalSubject: "e2"},
		} {
			u.Username = u.ID
			if err := s.Create(ctx, &u); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.DisableUser(ctx, p+"4", time.Now(), domain.AuditEvent{}); err != nil {
			t.Fatal(err)
		}
		got, err := resyncOf(s).DirectoryAccounts(ctx, p)
		if err != nil || len(got) != 2 {
			t.Fatalf("%+v %v", got, err)
		}
		for _, u := range got {
			first := u.ID == p+"1"
			if u.Username != u.ID || u.IdentitySource != domain.SourceLDAP || u.IdentityProvider != p ||
				(u.ExternalSubject == "e1") != first || (len(u.Roles) == 1) != first || (u.DisabledAt == nil) != first {
				t.Errorf("%+v", u)
			}
		}
	})
}

func TestDirectoryResync_OneReplicaAPass_AndAnAlertOnce(t *testing.T) {
	onBothStores(t, func(t *testing.T, s adminStore, _ *sql.DB) {
		ctx, r, p := context.Background(), resyncOf(s), uniqueUsername("dir")
		claims := func(provider string, every time.Duration) int32 {
			var n atomic.Int32
			var wg sync.WaitGroup
			for range 8 {
				wg.Go(func() {
					ok, err := r.ClaimDirectoryResync(ctx, provider, every)
					if err != nil {
						t.Error(err)
					}
					if ok {
						n.Add(1)
					}
				})
			}
			wg.Wait()
			return n.Load()
		}
		if a, b, other := claims(p, time.Hour), claims(p, time.Hour), claims(p+"x", time.Hour); a != 1 || b != 0 || other != 1 {
			t.Fatalf("%d then %d claims, %d for another directory", a, b, other)
		}
		// The interval made shorter counts at once, not after the longer one.
		if n := claims(p, time.Minute); n != 1 {
			t.Fatalf("a shorter interval: %d claims", n)
		}

		failed := func(alert string, repeat time.Duration) bool {
			t.Helper()
			tell, err := r.DirectoryResyncFailed(ctx, p, alert, 0, repeat)
			if err != nil {
				t.Fatal(err)
			}
			return tell
		}
		if !failed("silent", time.Hour) || !failed("silent", time.Hour) {
			t.Fatal("not said, and not to be said again")
		}
		if err := r.DirectoryResyncAlerted(ctx, p, "silent"); err != nil {
			t.Fatal(err)
		}
		if failed("silent", time.Hour) || failed("", time.Hour) || !failed("other", time.Hour) || !failed("silent", 0) {
			t.Fatal("said once, again for another reason, and again after a while")
		}
		if n := claims(p, time.Hour); n != 1 {
			t.Fatalf("the retry: %d claims", n)
		}
		if tell, err := r.DirectoryResyncFailed(ctx, p, "silent", time.Hour, time.Hour); tell || err != nil || claims(p, time.Hour) != 0 {
			t.Fatalf("the retry is not due yet: %v %v", tell, err)
		}
		if was, err := r.DirectoryResyncDone(ctx, p); !was || err != nil {
			t.Fatalf("%v %v", was, err)
		}
		if was, err := r.DirectoryResyncDone(ctx, p); was || err != nil || !failed("silent", time.Hour) {
			t.Fatalf("over: %v %v", was, err)
		}
	})
}
