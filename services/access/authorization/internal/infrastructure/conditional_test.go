package infrastructure_test

import (
	"context"
	"errors"
	"testing"

	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
	"github.com/openbastion/openbastion/services/access/authorization/internal/infrastructure"
)

// ADR-0236 §17: conditions are kept with their policy, out of sight of an earlier version of the
// service, and what cannot be read gives nothing.
func TestPostgresStore_PoliciesWithConditions(t *testing.T) {
	db := testDB(t)
	store, ctx := infrastructure.NewPostgresStore(db), context.Background()
	recorded := func() error { return nil }
	role := uniqueID("role")
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM policies_conditional WHERE role = $1`, role)
		_, _ = db.Exec(`DELETE FROM authorization_access_changes WHERE subject LIKE $1`, role+"%")
	})
	policy := func(id, conditions string) *domain.Policy {
		return &domain.Policy{ID: role + id, Name: "n", Role: role, ResourcePattern: "vault:account:*", ActionPattern: "session:create",
			Effect: domain.EffectAllow, CreatedBy: "c", Conditions: domain.ReadConditions([]byte(conditions))}
	}
	const factor, network = `{"secondFactor":"required"}`, `{"networks":["192.0.2.0/24"]}`
	before, err := store.Count(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for id, conditions := range map[string]string{"-factor": factor, "-network": network} {
		if err := store.Create(ctx, policy(id, conditions), recorded); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Create(ctx, policy("-again", ` { "secondFactor" : "required" } `), recorded); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Fatalf("the same rule again: %v", err)
	}
	if n, _ := store.Count(ctx); n != before+2 {
		t.Fatalf("%d policies, want 2 more than %d", n, before)
	}
	// What the version before this one reads: `policies`, and nothing else.
	var old int
	if err := db.QueryRow(`SELECT count(*) FROM policies WHERE role = $1`, role).Scan(&old); err != nil || old != 0 {
		t.Fatalf("an earlier version reads %d of them: %v", old, err)
	}
	mine, err := store.ForRoles(ctx, []string{role})
	if err != nil || len(mine) != 2 {
		t.Fatalf("%v %v", mine, err)
	}
	for _, p := range mine {
		if want := map[string]string{role + "-factor": factor, role + "-network": network}[p.ID]; p.Conditions.Canonical() != want {
			t.Errorf("%s came back with %s", p.ID, p.Conditions.Canonical())
		}
	}
	page, total, err := store.List(ctx, domain.PolicyFilter{Role: role}, 1, 0)
	if err != nil || total != 2 || len(page) != 1 || page[0].ID != role+"-network" {
		t.Fatalf("listed %v of %d: %v", page, total, err)
	}

	seen := 0
	if err := store.Withdraw(ctx, domain.Withdrawal{PolicyID: role + "-factor", By: "u", Reason: "r"}, func(all []*domain.Policy) error {
		for _, p := range all {
			if p.Role == role {
				seen++
			}
		}
		return nil
	}, recorded); err != nil || seen != 2 {
		t.Fatalf("withdrawn, the guard saw %d: %v", seen, err)
	}
	var kept string
	if err := db.QueryRow(`SELECT conditions FROM policies_withdrawn WHERE id = $1`, role+"-factor").Scan(&kept); err != nil || kept != factor {
		t.Fatalf("kept with %q: %v", kept, err)
	}
	var told int
	if err := db.QueryRow(`SELECT count(*) FROM authorization_access_changes WHERE subject = $1`, role+"-factor").Scan(&told); err != nil || told != 1 {
		t.Fatalf("the Broker is told %d times: %v", told, err)
	}

	if _, err := db.Exec(`UPDATE policies_conditional SET conditions = '{"moonPhase":"full"}' WHERE id = $1`, role+"-network"); err != nil {
		t.Fatal(err)
	}
	mine, err = store.ForRoles(ctx, []string{role})
	if err != nil || len(mine) != 1 || mine[0].Conditions.Check() == nil {
		t.Fatalf("conditions of a later version: %v %v", mine, err)
	}
	if e := domain.Evaluate(mine, "vault:account:1", "session:create", domain.Facts{}); e.Outcome != domain.OutcomeConditions {
		t.Fatalf("they grant: %+v", e)
	}
	if _, err := db.Exec(`UPDATE policies_conditional SET effect = 'deny' WHERE id = $1`, role+"-network"); err == nil {
		t.Fatal("a deny is kept with conditions")
	}
}
