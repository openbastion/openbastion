package infrastructure_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
)

// TestPostgresUserProfile_ReadsWhatTheDatabaseHolds is ADR-0163 §4 on a real PostgreSQL: the
// identity, the TOTP state and the keys' dates, oldest first; nothing for a disabled account.
func TestPostgresUserProfile_ReadsWhatTheDatabaseHolds(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	svc := application.NewAuthenticationService(store, infrastructure.Argon2Hasher{}, infrastructure.NewTokenIssuer(make([]byte, 32)), time.Hour).
		WithMFA(nil, store, nil)
	ctx := context.Background()
	u := &domain.User{ID: uniqueID("user"), Username: uniqueUsername("profile"), DisplayName: "Profile P.", PasswordHash: "x", Roles: []string{"dba"}, IdentitySource: domain.SourceLocal}
	if err := store.Create(ctx, u); err != nil {
		t.Fatal(err)
	}
	p, err := svc.GetUserProfile(ctx, u.ID)
	if err != nil || !p.Active || p.TOTP || len(p.SecurityKeys) != 0 || p.IdentitySource != "local" || p.Username != u.Username || len(p.Roles) != 1 {
		t.Fatalf("before any factor: %+v %v", p, err)
	}
	if err := store.SetTOTP(ctx, u.ID, []byte("sealed"), 1); err != nil {
		t.Fatal(err)
	}
	// The database dates a key at its insertion: the first added is the oldest.
	for i := range 2 {
		if ok, err := store.AddWebAuthnCredential(ctx, u.ID, domain.WebAuthnCredential{ID: []byte(uniqueID(fmt.Sprint("key", i))), Data: []byte("{}")}, application.MaxWebAuthnKeys); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
	p, err = svc.GetUserProfile(ctx, u.ID)
	if err != nil || !p.TOTP || len(p.SecurityKeys) != 2 || p.SecurityKeys[0].CreatedAt.IsZero() || p.SecurityKeys[1].CreatedAt.Before(p.SecurityKeys[0].CreatedAt) ||
		!p.SecurityKeys[0].LastUsedAt.IsZero() {
		t.Fatalf("with its factors: %+v %v", p, err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE users SET disabled_at = now() WHERE id = $1`, u.ID); err != nil {
		t.Fatal(err)
	}
	p, err = svc.GetUserProfile(ctx, u.ID)
	if err != nil || !p.Exists || p.Active || p.Username != "" || p.TOTP || p.SecurityKeys != nil {
		t.Fatalf("disabled: %+v %v", p, err)
	}
}

// TestPostgresUserDirectory_ResolvesActiveNamesWithOneBatchQuery is ADR-0214's storage contract.
func TestPostgresUserDirectory_ResolvesActiveNamesWithOneBatchQuery(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	disabledAt := time.Now().UTC()
	users := []*domain.User{
		{ID: uniqueID("user"), Username: uniqueUsername("directory-active"), DisplayName: "Active User", PasswordHash: "x"},
		{ID: uniqueID("user"), Username: uniqueUsername("directory-disabled"), DisplayName: "Disabled User", PasswordHash: "x", DisabledAt: &disabledAt},
		{ID: uniqueID("user"), Username: uniqueUsername("directory-nameless"), PasswordHash: "x"},
	}
	for _, user := range users {
		if err := store.Create(ctx, user); err != nil {
			t.Fatal(err)
		}
	}
	got, err := store.GetActiveDisplayNames(ctx, []string{users[0].ID, users[1].ID, users[2].ID, uniqueID("missing")})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != users[0].ID || got[0].DisplayName != "Active User" {
		t.Fatalf("batch projection = %#v", got)
	}
}
