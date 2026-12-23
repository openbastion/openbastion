package infrastructure_test

import (
	"context"
	"testing"

	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/infrastructure"
)

// Disabling an account and its event for the Session Broker are one transaction (ADR-0223 §4).
func TestPostgresStore_DisableLeavesItsEvent(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	store := infrastructure.NewPostgresStore(db)
	id := uniqueID("acc")
	if err := store.Create(ctx, &domain.PrivilegedAccount{ID: id, Name: id, Username: "root", TargetHost: id + ":22", Protocol: "ssh", RotationPolicy: domain.RotationManual}); err != nil {
		t.Fatal(err)
	}
	events := func(subject string) (n int) {
		t.Helper()
		if err := db.QueryRow(`SELECT count(*) FROM password_vault_access_changes WHERE subject = $1`, subject).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	rename := func(from, to string) {
		t.Helper()
		if _, err := db.Exec(`ALTER TABLE ` + from + ` RENAME TO ` + to); err != nil {
			t.Fatal(err)
		}
	}
	rename("password_vault_access_changes", "password_vault_access_changes_away")
	err := store.Disable(ctx, id)
	rename("password_vault_access_changes_away", "password_vault_access_changes")
	if a, _ := store.Get(ctx, id); err == nil || a.DisabledAt != nil {
		t.Fatalf("disabled without its event: %v %+v", err, a)
	}
	if err := store.Disable(ctx, id); err != nil {
		t.Fatal(err)
	}
	if a, _ := store.Get(ctx, id); a.DisabledAt == nil || events(id) != 1 {
		t.Fatalf("%+v with %d events, want one", a, events(id))
	}
	if err := store.Disable(ctx, id+"_unknown"); err != nil || events(id+"_unknown") != 0 {
		t.Fatalf("an unknown account: %v, %d events", err, events(id+"_unknown"))
	}
}
