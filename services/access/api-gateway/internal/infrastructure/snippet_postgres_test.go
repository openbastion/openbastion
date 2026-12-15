package infrastructure_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/dbpool"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/application"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
)

func TestPostgresSnippetStore_QuotaIsAtomicAndOwnerScoped(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set — PostgreSQL integration test skipped")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := infrastructure.OpenSnippetPostgres(ctx, dsn, dbpool.Defaults())
	if err != nil {
		t.Fatalf("open snippet PostgreSQL: %v", err)
	}
	defer db.Close()

	store := infrastructure.NewPostgresSnippetStore(db)
	ownerID := fmt.Sprintf("adr0203-test-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), "DELETE FROM snippets WHERE owner_id = $1", ownerID)
	})
	now := time.Now().UTC()
	snippetID := func(sequence uint64) string {
		return fmt.Sprintf("snp_%016x%016x", uint64(now.UnixNano()), sequence)
	}
	for i := 1; i < application.MaxSnippetsPerUser; i++ {
		item := application.Snippet{
			ID: snippetID(uint64(i)), Title: fmt.Sprintf("snippet-%d", i),
			Text: fmt.Sprintf("echo %d", i), CreatedAt: now, UpdatedAt: now,
		}
		if err := store.Create(ctx, ownerID, item); err != nil {
			t.Fatalf("create initial snippet %d: %v", i, err)
		}
	}

	const contenders = 16
	var wg sync.WaitGroup
	results := make(chan error, contenders)
	for i := 0; i < contenders; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			item := application.Snippet{
				ID: snippetID(uint64(100 + i)), Title: fmt.Sprintf("racing-%d", i),
				Text: fmt.Sprintf("echo race-%d", i), CreatedAt: now, UpdatedAt: now,
			}
			results <- store.Create(ctx, ownerID, item)
		}(i)
	}
	wg.Wait()
	close(results)
	successes, refusals := 0, 0
	for err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, application.ErrSnippetLimit):
			refusals++
		default:
			t.Fatalf("concurrent create failed unexpectedly: %v", err)
		}
	}
	if successes != 1 || refusals != contenders-1 {
		t.Fatalf("concurrent quota outcomes: %d success, %d quota refusals; want 1 and %d", successes, refusals, contenders-1)
	}

	items, err := store.List(ctx, ownerID)
	if err != nil || len(items) != application.MaxSnippetsPerUser {
		t.Fatalf("list returned %d snippets, err=%v; want exactly %d", len(items), err, application.MaxSnippetsPerUser)
	}
	first, err := store.Get(ctx, ownerID, snippetID(1))
	if err != nil || first.Text != "echo 1" {
		t.Fatalf("owner read: %+v, %v", first, err)
	}
	if _, err := store.Get(ctx, ownerID+"-other", first.ID); !errors.Is(err, application.ErrSnippetNotFound) {
		t.Fatalf("another owner read the snippet: %v", err)
	}
	first.Title, first.Text, first.UpdatedAt = "updated", "echo updated", time.Now().UTC()
	if err := store.Update(ctx, ownerID, first); err != nil {
		t.Fatalf("update: %v", err)
	}
	if err := store.Delete(ctx, ownerID, first.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}

	// The database constraint also protects imported or manually inserted rows.
	_, err = db.ExecContext(ctx, "INSERT INTO snippets (id, owner_id, title, snippet_text, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6)",
		snippetID(999), ownerID, "invalid", "first line\nsecond line", now, now)
	if err == nil {
		t.Fatal("PostgreSQL accepted a multiline snippet")
	}
	_, err = db.ExecContext(ctx, "INSERT INTO snippets (id, owner_id, title, snippet_text, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6)",
		snippetID(1000), ownerID, "invalid", "first line\u2028second line", now, now)
	if err == nil {
		t.Fatal("PostgreSQL accepted a Unicode line separator")
	}
}
