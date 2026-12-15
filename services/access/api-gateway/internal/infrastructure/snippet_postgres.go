package infrastructure

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"

	_ "github.com/lib/pq"

	"github.com/openbastion/openbastion/pkg/dbpool"
	"github.com/openbastion/openbastion/pkg/migrate"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/application"
	"github.com/openbastion/openbastion/services/access/api-gateway/migrations"
)

func OpenSnippetPostgres(ctx context.Context, dsn string, config dbpool.Config) (*sql.DB, error) {
	if dsn == "" {
		return nil, errors.New("api-gateway: PostgreSQL DSN is empty")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, fmt.Errorf("open PostgreSQL pool: %w", err)
	}
	if err := dbpool.Configure(db, config); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping PostgreSQL: %w", err)
	}
	result, err := migrate.Apply(ctx, db, "api-gateway", migrations.Files)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("apply API Gateway schema migrations: %w", err)
	}
	result.Log("api-gateway", log.Printf)
	return db, nil
}

type PostgresSnippetStore struct{ db *sql.DB }

func NewPostgresSnippetStore(db *sql.DB) *PostgresSnippetStore {
	return &PostgresSnippetStore{db: db}
}

func (s *PostgresSnippetStore) List(ctx context.Context, ownerID string) ([]application.Snippet, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, title, snippet_text, created_at, updated_at FROM snippets WHERE owner_id = $1 ORDER BY created_at DESC, id LIMIT $2", ownerID, application.MaxSnippetsPerUser)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]application.Snippet, 0)
	for rows.Next() {
		var item application.Snippet
		if err := rows.Scan(&item.ID, &item.Title, &item.Text, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *PostgresSnippetStore) Get(ctx context.Context, ownerID, snippetID string) (application.Snippet, error) {
	var item application.Snippet
	err := s.db.QueryRowContext(ctx, "SELECT id, title, snippet_text, created_at, updated_at FROM snippets WHERE owner_id = $1 AND id = $2", ownerID, snippetID).
		Scan(&item.ID, &item.Title, &item.Text, &item.CreatedAt, &item.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return application.Snippet{}, application.ErrSnippetNotFound
	}
	return item, err
}

func (s *PostgresSnippetStore) Create(ctx context.Context, ownerID string, item application.Snippet) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// A transaction-scoped, per-owner advisory lock makes the quota check and insert
	// atomic across Gateway replicas without serializing unrelated users.
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('openbastion.snippets:' || $1, 0))", ownerID); err != nil {
		return err
	}
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM snippets WHERE owner_id = $1", ownerID).Scan(&count); err != nil {
		return err
	}
	if count >= application.MaxSnippetsPerUser {
		return application.ErrSnippetLimit
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO snippets (id, owner_id, title, snippet_text, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6)",
		item.ID, ownerID, item.Title, item.Text, item.CreatedAt, item.UpdatedAt)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *PostgresSnippetStore) Update(ctx context.Context, ownerID string, item application.Snippet) error {
	result, err := s.db.ExecContext(ctx, "UPDATE snippets SET title = $1, snippet_text = $2, updated_at = $3 WHERE owner_id = $4 AND id = $5",
		item.Title, item.Text, item.UpdatedAt, ownerID, item.ID)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return application.ErrSnippetNotFound
	}
	return nil
}

func (s *PostgresSnippetStore) Delete(ctx context.Context, ownerID, snippetID string) error {
	result, err := s.db.ExecContext(ctx, "DELETE FROM snippets WHERE owner_id = $1 AND id = $2", ownerID, snippetID)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return application.ErrSnippetNotFound
	}
	return nil
}

var _ application.SnippetStore = (*PostgresSnippetStore)(nil)
