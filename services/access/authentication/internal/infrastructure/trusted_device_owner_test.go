package infrastructure_test

// ADR-0181 §5: the owner of a trusted-device token is found by its hash alone, without using the
// device; an expired, revoked or unknown hash finds nothing, and the hash is never given back.

import (
	"context"
	"crypto/rand"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

func TestTrustedDeviceOwner_FindsTheLiveDeviceByItsHash_WithoutUsingIt(t *testing.T) {
	for name, open := range trustedDeviceStores(t) {
		t.Run(name, func(t *testing.T) {
			repo, user := open(t)
			ctx := context.Background()
			now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
			random := func(n int) []byte {
				b := make([]byte, n)
				_, _ = rand.Read(b)
				return b
			}
			d := domain.TrustedDevice{ID: random(16), UserID: user, TokenHash: random(32), Name: "Laptop", CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
			if err := repo.CreateTrustedDevice(ctx, d, 10); err != nil {
				t.Fatal(err)
			}
			got, ok, err := repo.TrustedDeviceOwner(ctx, d.TokenHash, now.Add(time.Minute))
			if err != nil || !ok || got.UserID != user || string(got.ID) != string(d.ID) || len(got.TokenHash) != 0 {
				t.Fatalf("owner: %+v %v %v", got, ok, err)
			}
			if list, _ := repo.ListTrustedDevices(ctx, user, now); len(list) != 1 || !list[0].LastUsedAt.IsZero() {
				t.Fatalf("looking the owner up used the device: %+v", list)
			}
			for what, c := range map[string]struct {
				hash []byte
				at   time.Time
			}{
				"an unknown hash": {random(32), now},
				"at its expiry":   {d.TokenHash, now.Add(time.Hour)},
			} {
				if _, ok, err := repo.TrustedDeviceOwner(ctx, c.hash, c.at); ok || err != nil {
					t.Fatalf("%s: found=%v %v", what, ok, err)
				}
			}
			if removed, err := repo.RevokeTrustedDevice(ctx, user, d.ID); !removed || err != nil {
				t.Fatalf("revoke: %v %v", removed, err)
			}
			if _, ok, err := repo.TrustedDeviceOwner(ctx, d.TokenHash, now); ok || err != nil {
				t.Fatalf("a revoked device: found=%v %v", ok, err)
			}
		})
	}
}
