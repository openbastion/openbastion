package application

import (
	"context"
	"errors"
	"time"
)

const MaxSnippetsPerUser = 50

var (
	ErrSnippetNotFound = errors.New("snippet not found")
	ErrSnippetLimit    = errors.New("snippet limit reached")
)

// Snippet is a personal, single-line terminal input template.
type Snippet struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// SnippetStore scopes every operation by ownerID. Create must enforce the quota
// atomically with insertion, including concurrent requests across Gateway replicas.
type SnippetStore interface {
	List(ctx context.Context, ownerID string) ([]Snippet, error)
	Get(ctx context.Context, ownerID, snippetID string) (Snippet, error)
	Create(ctx context.Context, ownerID string, snippet Snippet) error
	Update(ctx context.Context, ownerID string, snippet Snippet) error
	Delete(ctx context.Context, ownerID, snippetID string) error
}
