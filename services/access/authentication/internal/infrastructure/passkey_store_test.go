package infrastructure_test

// ADR-0176 on both stores: a key keeps its kind and its backup flags; a passkey is found by its
// identifier alone; a passkey login's challenge serves once, ends at its expiry, and the logins
// under way are bounded.

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

type passkeyStore interface {
	mfaStore
	domain.PasskeyChallengeRepository
}

func passkeyStores(t *testing.T) map[string]func(*testing.T) passkeyStore {
	stores := map[string]func(*testing.T) passkeyStore{}
	for name, open := range mfaStores(t) {
		stores[name] = func(t *testing.T) passkeyStore { return open(t).(passkeyStore) }
	}
	return stores
}

func TestPasskeyStore_AKeyKeepsItsKindAndItsFlags_AndIsFoundByItsIdentifier(t *testing.T) {
	for name, open := range passkeyStores(t) {
		t.Run(name, func(t *testing.T) {
			s, ctx := open(t), context.Background()
			id := fmt.Sprintf("user_pk_%d", time.Now().UnixNano())
			if err := s.Create(ctx, &domain.User{ID: id, Username: id, DisplayName: id, PasswordHash: "x", IdentitySource: domain.SourceLocal}); err != nil {
				t.Fatal(err)
			}
			pk, sk := []byte("pk"+id), []byte("sk"+id)
			if ok, err := s.AddWebAuthnCredential(ctx, id, domain.WebAuthnCredential{ID: pk, Data: []byte("{}"), Name: "Téléphone", Kind: domain.KeyPasskey, BackupEligible: true}, 5); !ok || err != nil {
				t.Fatal(ok, err)
			}
			// A key from before ADR-0176 says no kind: it is a security key.
			if ok, err := s.AddWebAuthnCredential(ctx, id, domain.WebAuthnCredential{ID: sk, Data: []byte("{}")}, 5); !ok || err != nil {
				t.Fatal(ok, err)
			}
			// Neither store keeps a kind that is not one (in PostgreSQL, the CHECK of migration 015).
			if ok, err := s.AddWebAuthnCredential(ctx, id, domain.WebAuthnCredential{ID: []byte("bogus" + id), Data: []byte("{}"), Kind: "platform-key"}, 5); ok || err == nil {
				t.Fatalf("an unknown kind kept: %v %v", ok, err)
			}
			// A login changes its counter and BS; never its kind, its name or BE.
			if err := s.UpdateWebAuthnCredential(ctx, id, domain.WebAuthnCredential{ID: pk, Data: []byte("{}"), SignCount: 3, BackedUp: true, Kind: domain.KeySecurityKey, Name: "other"}); err != nil {
				t.Fatal(err)
			}
			owner, k, err := s.WebAuthnCredentialByID(ctx, pk)
			if err != nil || owner != id || k.Kind != domain.KeyPasskey || k.Name != "Téléphone" || !k.BackupEligible || !k.BackedUp || k.SignCount != 3 {
				t.Fatalf("the passkey: %s %+v %v", owner, k, err)
			}
			if owner, k, err := s.WebAuthnCredentialByID(ctx, sk); err != nil || owner != id || k.Kind != domain.KeySecurityKey || k.BackupEligible || k.BackedUp {
				t.Fatalf("the security key: %s %+v %v", owner, k, err)
			}
			if _, _, err := s.WebAuthnCredentialByID(ctx, []byte("nobody"+id)); !errors.Is(err, domain.ErrCredentialNotFound) {
				t.Fatalf("an unknown key: %v", err)
			}
			keys, _ := s.WebAuthnCredentials(ctx, id)
			kinds := map[string]string{}
			for _, k := range keys {
				kinds[string(k.ID)] = k.Kind
			}
			if kinds[string(pk)] != domain.KeyPasskey || kinds[string(sk)] != domain.KeySecurityKey {
				t.Fatalf("the list: %v", kinds)
			}
		})
	}
}

func TestPasskeyStore_AChallengeServesOnce_EndsAtItsExpiry_AndTheLiveOnesAreBounded(t *testing.T) {
	for name, open := range passkeyStores(t) {
		t.Run(name, func(t *testing.T) {
			s, ctx := open(t), context.Background()
			// Far ahead, so that what other tests left has expired: the bound counts this test's only.
			now := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(time.Now().UnixNano() % int64(time.Hour))).Truncate(time.Second)
			save := func(i int, expires time.Time, max int) ([]byte, error) {
				h := []byte(fmt.Sprintf("pk-challenge-%d-%d-0123456789", now.UnixNano(), i))
				return h, s.SavePasskeyChallenge(ctx, domain.PasskeyChallenge{Hash: h, Session: []byte(fmt.Sprintf("session-%d", i)), ExpiresAt: expires}, now, max)
			}
			h, err := save(0, now.Add(5*time.Minute), 3)
			if err != nil {
				t.Fatal(err)
			}
			c, err := s.TakePasskeyChallenge(ctx, h, now)
			if err != nil || string(c.Session) != "session-0" || !c.ExpiresAt.Equal(now.Add(5*time.Minute)) {
				t.Fatalf("taken: %+v %v", c, err)
			}
			if _, err := s.TakePasskeyChallenge(ctx, h, now); !errors.Is(err, domain.ErrChallengeNotFound) {
				t.Fatalf("taken twice: %v", err)
			}
			// At its expiry, it is gone — and taking it spent it.
			h, _ = save(1, now.Add(time.Minute), 3)
			if _, err := s.TakePasskeyChallenge(ctx, h, now.Add(time.Minute)); !errors.Is(err, domain.ErrChallengeNotFound) {
				t.Fatalf("expired: %v", err)
			}
			// Of two answers at the same instant, one finds it.
			h, _ = save(2, now.Add(time.Minute), 3)
			var wg sync.WaitGroup
			var mu sync.Mutex
			found := 0
			for i := 0; i < 8; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if _, err := s.TakePasskeyChallenge(ctx, h, now); err == nil {
						mu.Lock()
						found++
						mu.Unlock()
					}
				}()
			}
			wg.Wait()
			if found != 1 {
				t.Fatalf("taken %d times at once", found)
			}
			// The bound: three live, a fourth refused; one expires, a fourth is kept.
			for i := 3; i < 6; i++ {
				expires := now.Add(5 * time.Minute)
				if i == 3 {
					expires = now.Add(time.Minute)
				}
				if _, err := save(i, expires, 3); err != nil {
					t.Fatalf("live %d: %v", i, err)
				}
			}
			if _, err := save(6, now.Add(5*time.Minute), 3); !errors.Is(err, domain.ErrPasskeyChallengesFull) {
				t.Fatalf("past the bound: %v", err)
			}
			now = now.Add(time.Minute)
			if _, err := save(7, now.Add(5*time.Minute), 3); err != nil {
				t.Fatalf("once one expired: %v", err)
			}
		})
	}
}
