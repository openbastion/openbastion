package infrastructure_test

import (
	"context"
	"errors"
	"testing"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
)

// Roles that change and their event for the Session Broker are one transaction (ADR-0223 §4). A login
// that gives the same roles, which is nearly every one, has no event.
func TestPostgresStore_RolesThatChangeLeaveTheirEvent(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	store := infrastructure.NewPostgresStore(db)
	id := uniqueUsername("user")
	if err := store.Create(ctx, &domain.User{ID: id, Username: id, DisplayName: "A", Roles: []string{"dba", "ops"}, IdentitySource: domain.SourceOIDC, ExternalSubject: id}); err != nil {
		t.Fatal(err)
	}
	events := func() (n int) {
		t.Helper()
		if err := db.QueryRow(`SELECT count(*) FROM authentication_access_changes WHERE subject = $1`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, step := range []struct {
		what  string
		roles []string
		want  int
	}{
		{"the same", []string{"dba", "ops"}, 0},
		{"another order, one twice", []string{"ops", "dba", "ops"}, 0},
		{"one lost", []string{"dba"}, 1},
		{"one gained: a policy may deny it something", []string{"dba", "intern"}, 2},
		{"one for another", []string{"dba", "ops"}, 3},
		{"none", nil, 4},
		{"none again", []string{}, 4},
	} {
		if err := store.UpdateIdentity(ctx, id, step.what, step.roles); err != nil {
			t.Fatal(err)
		}
		u, err := store.GetByID(ctx, id)
		if err != nil || u.DisplayName != step.what || len(u.Roles) != len(step.roles) {
			t.Fatalf("%s: %+v %v", step.what, u, err)
		}
		if n := events(); n != step.want {
			t.Fatalf("%s: %d events, want %d", step.what, n, step.want)
		}
	}
	if err := store.UpdateIdentity(ctx, id+"_unknown", "B", []string{"dba"}); !errors.Is(err, infrastructure.ErrUserNotFound) {
		t.Fatalf("an unknown user: %v", err)
	}

	rename := func(from, to string) {
		t.Helper()
		if _, err := db.Exec(`ALTER TABLE ` + from + ` RENAME TO ` + to); err != nil {
			t.Fatal(err)
		}
	}
	rename("authentication_access_changes", "authentication_access_changes_away")
	err := store.UpdateIdentity(ctx, id, "C", []string{"dba"})
	rename("authentication_access_changes_away", "authentication_access_changes")
	if u, _ := store.GetByID(ctx, id); err == nil || len(u.Roles) != 0 {
		t.Fatalf("changed without its event: %v %+v", err, u)
	}
}
