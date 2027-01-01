package infrastructure_test

// ADR-0252, on both stores: a silence is told once, and its end.

import (
	"context"
	"database/sql"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

func TestSCIMSilence_IsToldOnce_AndSoIsItsEnd(t *testing.T) {
	onBothStores(t, func(t *testing.T, s adminStore, _ *sql.DB) {
		ctx, now := context.Background(), time.Now().UTC()
		corp, other := newRealm().Provider, newRealm().Provider
		secret := func(provider, id string, made, ends time.Duration) string {
			t.Helper()
			tok := domain.SCIMToken{ID: provider + id, Provider: provider, Hash: digest(id, provider), CreatedAt: now.Add(made), ExpiresAt: now.Add(ends)}
			if err := scimOf(s).SaveSCIMToken(ctx, tok, 2); err != nil {
				t.Fatal(err)
			}
			return tok.ID
		}
		must := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		// told is what ten instances at once say of provider, and what is then kept of it.
		told := func(provider string, quiet time.Duration) (said []domain.SCIMSilence, reason string) {
			t.Helper()
			var mu sync.Mutex
			var wg sync.WaitGroup
			for range 10 {
				wg.Go(func() {
					if err := scimOf(s).TellSCIMSilence(ctx, domain.SCIMSilenceRule{Provider: provider, Quiet: quiet}, func(q domain.SCIMSilence) domain.AuditEvent {
						mu.Lock()
						defer mu.Unlock()
						said = append(said, q)
						return domain.AuditEvent{Action: "silence", ResourceType: "identity_provider", ResourceID: q.Provider}
					}); err != nil {
						t.Error(err)
					}
				})
			}
			wg.Wait()
			all, err := scimOf(s).SCIMStatuses(ctx, []string{corp, other})
			must(err)
			for range said {
				if e, due, err := s.NextOwedAudit(ctx, time.Minute); err != nil || !due || e.ResourceID != provider {
					t.Fatalf("owed: %+v %v %v", e, due, err)
				}
			}
			if _, due, _ := s.NextOwedAudit(ctx, time.Minute); due {
				t.Fatal("more is owed than was said")
			}
			return said, all[provider].SilentReason
		}
		want := func(provider string, quiet time.Duration, news int, reason string) domain.SCIMSilence {
			t.Helper()
			said, kept := told(provider, quiet)
			if len(said) != news || kept != reason {
				t.Fatalf("said %+v, kept %q; want %d and %q", said, kept, news, reason)
			}
			if news == 0 {
				return domain.SCIMSilence{}
			}
			return said[0]
		}
		const day = 24 * time.Hour
		want(corp, day, 0, "") // it never had a secret

		first := secret(corp, "1", -2*day, day)
		secret(other, "1", -2*day, day)
		if q := want(corp, day, 1, domain.SCIMNoRequest); q.Since != nil || q.HeardAt != nil {
			t.Fatalf("never called: %+v", q)
		}
		want(corp, day, 0, domain.SCIMNoRequest)
		want(corp, 0, 0, "") // the suspicion is turned off, without a word
		want(corp, day, 1, domain.SCIMNoRequest)

		// The secret of another ends nothing here.
		must(scimOf(s).NoteSCIMTokenUsed(ctx, other+"1", 0))
		want(corp, day, 0, domain.SCIMNoRequest)
		must(scimOf(s).NoteSCIMTokenUsed(ctx, first, 0))
		if q := want(corp, day, 1, ""); q.HeardAt == nil || q.Reason != domain.SCIMNoRequest {
			t.Fatalf("it calls: %+v", q)
		}
		want(corp, day, 0, "")

		// Since its last request, this time.
		time.Sleep(20 * time.Millisecond)
		if q := want(corp, 10*time.Millisecond, 1, domain.SCIMNoRequest); q.Since == nil {
			t.Fatalf("%+v", q)
		}

		// A secret that is over and still used: a certainty, with its identifier. It ends nothing.
		late := newRealm().Provider
		corp = late
		old := secret(late, "old", -3*day, -30*time.Minute)
		older := secret(late, "older", -4*day, -time.Hour)
		secret(late, "new", -time.Minute, day)
		want(late, day, 1, domain.SCIMNoRequest)
		must(scimOf(s).NoteSCIMTokenRefused(ctx, older, time.Minute))
		time.Sleep(2 * time.Millisecond)
		must(scimOf(s).NoteSCIMTokenRefused(ctx, old, time.Minute))
		if q := want(late, day, 1, domain.SCIMSecretRefused); q.RefusedToken != old || q.Since != nil {
			t.Fatalf("%+v", q)
		}
		must(scimOf(s).NoteSCIMTokenRefused(ctx, old, 0))
		want(late, day, 0, domain.SCIMSecretRefused)

		// None in force for an hour; a new one is awaited until it is used.
		none := newRealm().Provider
		corp = none
		secret(none, "1", -3*day, -2*time.Hour)
		want(none, 0, 1, domain.SCIMNoSecret)
		next := secret(none, "2", 0, day)
		want(none, 0, 0, domain.SCIMNoRequest)
		must(scimOf(s).NoteSCIMTokenUsed(ctx, next, 0))
		want(none, 0, 1, "")
	})
}

func TestSCIMToken_ARefusalIsKeptOnceInAWhile(t *testing.T) {
	onBothStores(t, func(t *testing.T, s adminStore, _ *sql.DB) {
		ctx, now, provider := context.Background(), time.Now(), newRealm().Provider
		tok := domain.SCIMToken{ID: provider + "a", Provider: provider, Hash: digest("a", provider), CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
		if err := scimOf(s).SaveSCIMToken(ctx, tok, 2); err != nil {
			t.Fatal(err)
		}
		refused := func(every time.Duration) time.Time {
			t.Helper()
			if err := scimOf(s).NoteSCIMTokenRefused(ctx, tok.ID, every); err != nil {
				t.Fatal(err)
			}
			got, err := scimOf(s).SCIMTokenByHash(ctx, tok.Hash)
			if err != nil || got.RefusedAt == nil || got.LastUsedAt != nil {
				t.Fatalf("%+v %v", got, err)
			}
			return *got.RefusedAt
		}
		first := refused(time.Hour)
		time.Sleep(2 * time.Millisecond)
		if again := refused(time.Hour); !again.Equal(first) {
			t.Error("written again within the hour")
		}
		if later := refused(0); !later.After(first) {
			t.Error("not written again")
		}
	})
}
