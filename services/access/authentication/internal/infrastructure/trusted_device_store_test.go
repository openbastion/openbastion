package infrastructure_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
)

func trustedDeviceStores(t *testing.T) map[string]func(*testing.T) (domain.TrustedDeviceRepository, string) {
	return map[string]func(*testing.T) (domain.TrustedDeviceRepository, string){
		"memory": func(*testing.T) (domain.TrustedDeviceRepository, string) {
			return infrastructure.NewInMemoryStore(), fmt.Sprintf("trusted_%d", time.Now().UnixNano())
		},
		"postgres": func(t *testing.T) (domain.TrustedDeviceRepository, string) {
			store := infrastructure.NewPostgresStore(testDB(t))
			id := fmt.Sprintf("trusted_%d", time.Now().UnixNano())
			if err := store.Create(context.Background(), &domain.User{ID: id, Username: id, DisplayName: id, PasswordHash: "not-used", Roles: []string{}}); err != nil {
				t.Fatal(err)
			}
			return store, id
		},
	}
}

func TestTrustedDevices_BoundToAccount_Capped_Expired_Revocable_AndReset(t *testing.T) {
	for name, open := range trustedDeviceStores(t) {
		t.Run(name, func(t *testing.T) {
			repo, user := open(t)
			ctx := context.Background()
			now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
			makeDevice := func(n int, created time.Time) domain.TrustedDevice {
				id := make([]byte, 16)
				hash := make([]byte, 32)
				for i := range id {
					id[i] = byte(n + 1)
				}
				for i := range hash {
					hash[i] = byte(n + 11)
				}
				return domain.TrustedDevice{ID: id, UserID: user, TokenHash: hash, Name: fmt.Sprintf("browser-%d", n),
					CreatedAt: created, ExpiresAt: created.Add(24 * time.Hour)}
			}
			for i := 0; i < 11; i++ {
				if err := repo.CreateTrustedDevice(ctx, makeDevice(i, now.Add(time.Duration(i)*time.Minute)), 10); err != nil {
					t.Fatal(err)
				}
			}
			list, err := repo.ListTrustedDevices(ctx, user, now)
			if err != nil || len(list) != 10 {
				t.Fatalf("cap: %d devices, %v", len(list), err)
			}
			for _, d := range list {
				if len(d.TokenHash) != 0 {
					t.Fatal("listing exposed a token hash")
				}
			}
			// The oldest was evicted; the eleventh is retained.
			foundOld, foundNew := false, false
			for _, d := range list {
				if d.Name == "browser-0" {
					foundOld = true
				}
				if d.Name == "browser-10" {
					foundNew = true
				}
			}
			if foundOld || !foundNew {
				t.Fatalf("oldest eviction: old=%t new=%t", foundOld, foundNew)
			}
			tokenHash := make([]byte, 32)
			for i := range tokenHash {
				tokenHash[i] = byte(21)
			}
			used, ok, err := repo.UseTrustedDevice(ctx, user, tokenHash, now.Add(time.Hour))
			if err != nil || !ok || used.Name != "browser-10" || used.LastUsedAt.IsZero() {
				t.Fatalf("use: %+v %t %v", used, ok, err)
			}
			if _, ok, err := repo.UseTrustedDevice(ctx, "another-account", tokenHash, now.Add(time.Hour)); err != nil || ok {
				t.Fatalf("cross-account use: %t %v", ok, err)
			}
			if _, ok, err := repo.UseTrustedDevice(ctx, user, tokenHash, now.Add(25*time.Hour)); err != nil || ok {
				t.Fatalf("expired use: %t %v", ok, err)
			}
			removed, err := repo.RevokeTrustedDevice(ctx, user, used.ID)
			if err != nil || !removed {
				t.Fatalf("revoke: %t %v", removed, err)
			}
			if removed, err := repo.RevokeTrustedDevice(ctx, "another-account", used.ID); err != nil || removed {
				t.Fatalf("cross-account revoke: %t %v", removed, err)
			}
			if err := repo.ResetTrustedDevices(ctx, user); err != nil {
				t.Fatal(err)
			}
			if list, err := repo.ListTrustedDevices(ctx, user, now); err != nil || len(list) != 0 {
				t.Fatalf("reset: %d %v", len(list), err)
			}
			if err := repo.ResetAllTrustedDevices(ctx); err != nil {
				t.Fatalf("reset all: %v", err)
			}
		})
	}
}
