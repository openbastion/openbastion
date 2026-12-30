package infrastructure_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/infrastructure"
)

type declarationStore interface {
	domain.TargetDeclarationRepository
	domain.AccountRepository
}

// ADR-0242: both stores keep the same promises.
func TestTargetDeclarationStores(t *testing.T) {
	t.Run("memory", func(t *testing.T) { targetDeclarationStore(t, infrastructure.NewInMemoryStore()) })
	t.Run("postgres", func(t *testing.T) { targetDeclarationStore(t, infrastructure.NewPostgresStore(testDB(t))) })
}

func targetDeclarationStore(t *testing.T, store declarationStore) {
	ctx := context.Background()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ns := uniqueID("ns")
	put := func(name, digest, problem string) {
		t.Helper()
		check(store.PutDeclaration(ctx, &domain.TargetDeclaration{Namespace: ns, Name: name, Digest: digest, Problem: problem,
			Target: domain.DeclaredTarget{Protocol: "ssh", Address: ns + ":22", Username: "root", Command: []string{"/bin/sh", "-c"}}}))
	}
	account := func(id string) *domain.PrivilegedAccount {
		return &domain.PrivilegedAccount{ID: id, Name: id, Username: "root", TargetHost: ns + ":22", Protocol: "ssh", RotationPolicy: domain.RotationManual}
	}
	// Every state, as the domain computes it from what the store gives, and as the store filters it.
	statuses := []domain.DeclarationStatus{domain.DeclarationProposed, domain.DeclarationRefused, domain.DeclarationDismissed, domain.DeclarationAdopted, domain.DeclarationWithdrawn}
	states := func(want map[string]domain.DeclarationStatus) {
		t.Helper()
		got := map[string]domain.DeclarationStatus{}
		for _, status := range statuses {
			items, total, err := store.ListDeclarations(ctx, []string{ns, "another"}, []domain.DeclarationStatus{status}, 1, 100)
			check(err)
			if total != len(items) {
				t.Fatalf("%s: %d of %d", status, len(items), total)
			}
			for _, d := range items {
				if d.Status() != status {
					t.Fatalf("%s: the store says %s, the domain %q", d.Name, status, d.Status())
				}
				got[d.Name] = status
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%v, want %v", got, want)
		}
	}

	put("web", "d1", "")
	put("db", "d1", "")
	put("bad", "d1", "address")
	states(map[string]domain.DeclarationStatus{"web": "proposed", "db": "proposed", "bad": "refused"})
	d, err := store.GetDeclaration(ctx, ns, "web")
	check(err)
	if d.Digest != "d1" || d.Target.Address != ns+":22" || len(d.Target.Command) != 2 || d.ChangedAt.IsZero() {
		t.Fatalf("%+v", d)
	}
	if _, err := store.GetDeclaration(ctx, ns, "nothing"); !errors.Is(err, domain.ErrDeclarationNotFound) {
		t.Fatalf("%v", err)
	}

	for what, err := range map[string]error{
		"another digest":     store.DismissDeclaration(ctx, ns, "web", "d0"),
		"a refused one":      store.DismissDeclaration(ctx, ns, "bad", "d1"),
		"an unknown one":     store.DismissDeclaration(ctx, ns, "nothing", "d1"),
		"adopt, old digest":  store.CreateFromDeclaration(ctx, account(uniqueID("no")), ns, "web", "d0"),
		"adopt a refused":    store.CreateFromDeclaration(ctx, account(uniqueID("no")), ns, "bad", "d1"),
		"adopt an unknown":   store.CreateFromDeclaration(ctx, account(uniqueID("no")), ns, "nothing", "d1"),
		"adopt from another": store.CreateFromDeclaration(ctx, account(uniqueID("no")), "another", "web", "d1"),
	} {
		if !errors.Is(err, domain.ErrDeclarationChanged) {
			t.Fatalf("%s: %v", what, err)
		}
	}
	check(store.DismissDeclaration(ctx, ns, "db", "d1"))

	// Many adopt it at once: one account, and it is whole.
	const racers = 12
	errs := make([]error, racers)
	ids := make([]string, racers)
	var wg sync.WaitGroup
	for i := range racers {
		ids[i] = fmt.Sprintf("%s_%d", ns, i)
		wg.Go(func() { errs[i] = store.CreateFromDeclaration(ctx, account(ids[i]), ns, "web", "d1") })
	}
	wg.Wait()
	winner := ""
	for i, err := range errs {
		_, getErr := store.Get(ctx, ids[i])
		switch {
		case err == nil && getErr == nil && winner == "":
			winner = ids[i]
		case !errors.Is(err, domain.ErrDeclarationChanged) || !errors.Is(getErr, domain.ErrNotFound):
			t.Fatalf("racer %d: %v, its account: %v, winner %q", i, err, getErr, winner)
		}
	}
	if winner == "" {
		t.Fatal("nobody adopted it")
	}
	states(map[string]domain.DeclarationStatus{"web": "adopted", "db": "dismissed", "bad": "refused"})
	of, err := store.AccountDeclarations(ctx, []string{winner, "nobody"})
	check(err)
	if len(of) != 1 || of[winner].Name != "web" {
		t.Fatalf("%v", of)
	}

	put("web", "d2", "") // it changed: a proposal again, that knows its account
	states(map[string]domain.DeclarationStatus{"web": "proposed", "db": "dismissed", "bad": "refused"})
	// An account whose creation fails leaves the declaration as it was.
	if err := store.CreateFromDeclaration(ctx, account(winner), ns, "web", "d2"); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Fatalf("%v", err)
	}
	states(map[string]domain.DeclarationStatus{"web": "proposed", "db": "dismissed", "bad": "refused"})

	for _, name := range []string{"web", "db", "bad", "nothing"} {
		check(store.RemoveDeclaration(ctx, ns, name))
	}
	states(map[string]domain.DeclarationStatus{"web": "withdrawn"})
	if _, err := store.GetDeclaration(ctx, ns, "db"); !errors.Is(err, domain.ErrDeclarationNotFound) {
		t.Fatalf("one that is gone: %v", err)
	}
	all, err := store.NamespaceDeclarations(ctx, ns)
	check(err)
	if len(all) != 2 { // what was decided of web and db is kept
		t.Fatalf("%d kept", len(all))
	}
	put("db", "d1", "")
	put("web", "d1", "")
	states(map[string]domain.DeclarationStatus{"web": "adopted", "db": "dismissed"})
	check(store.Disable(ctx, winner))
	states(map[string]domain.DeclarationStatus{"web": "proposed", "db": "dismissed"})
	check(store.RemoveDeclaration(ctx, ns, "web"))
	states(map[string]domain.DeclarationStatus{"db": "dismissed"})

	for i := range 5 {
		put(fmt.Sprintf("p%d", i), "d", "")
	}
	seen := map[string]bool{}
	for page := 1; page <= 4; page++ {
		items, total, err := store.ListDeclarations(ctx, []string{ns}, statuses, page, 2)
		check(err)
		if total != 6 || (page == 4) != (len(items) == 0) {
			t.Fatalf("page %d: %d of %d", page, len(items), total)
		}
		for _, d := range items {
			seen[d.Name] = true
		}
	}
	if len(seen) != 6 {
		t.Fatalf("the pages show %v", seen)
	}

	namespace := func() domain.TargetNamespace {
		t.Helper()
		found, err := store.TargetNamespaces(ctx)
		check(err)
		for _, n := range found {
			if n.Namespace == ns {
				return n
			}
		}
		t.Fatal("unknown namespace")
		return domain.TargetNamespace{}
	}
	check(store.ReportNamespace(ctx, ns, "unreadable"))
	if n := namespace(); n.ReadAt != nil || n.Problem != "unreadable" {
		t.Fatalf("%+v", n)
	}
	check(store.ReportNamespace(ctx, ns, ""))
	read := namespace()
	check(store.ReportNamespace(ctx, ns, "too_many"))
	if n := namespace(); read.ReadAt == nil || n.ReadAt == nil || !n.ReadAt.Equal(*read.ReadAt) || n.Problem != "too_many" {
		t.Fatalf("%+v, read %+v", n, read)
	}
}

// Two administrators adopt the same declaration: the second waits for the first, then sees what it did.
func TestCreateFromDeclaration_WaitsForWhoeverIsAdopting(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ns := uniqueID("ns")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	account := func(id string) *domain.PrivilegedAccount {
		return &domain.PrivilegedAccount{ID: id, Name: id, Username: "root", TargetHost: ns + ":22", Protocol: "ssh", RotationPolicy: domain.RotationManual}
	}
	check(store.PutDeclaration(ctx, &domain.TargetDeclaration{Namespace: ns, Name: "web", Digest: "d1"}))
	check(store.Create(ctx, account(ns+"_first")))
	first, err := db.BeginTx(ctx, nil)
	check(err)
	defer func() { _ = first.Rollback() }()
	_, err = first.ExecContext(ctx, `UPDATE vault_target_declarations SET account_id = $2, adopted_digest = digest WHERE namespace = $1`, ns, ns+"_first")
	check(err)

	second := make(chan error, 1)
	go func() { second <- store.CreateFromDeclaration(ctx, account(ns+"_second"), ns, "web", "d1") }()
	for waiting := false; !waiting; {
		select {
		case err := <-second:
			t.Fatalf("it did not wait: %v", err)
		case <-time.After(20 * time.Millisecond):
		}
		check(db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'
			AND query LIKE '%vault_target_declarations%')`).Scan(&waiting))
	}
	check(first.Commit())
	if err := <-second; !errors.Is(err, domain.ErrDeclarationChanged) {
		t.Fatalf("adopted twice: %v", err)
	}
	if _, err := store.Get(ctx, ns+"_second"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a second account: %v", err)
	}
}
