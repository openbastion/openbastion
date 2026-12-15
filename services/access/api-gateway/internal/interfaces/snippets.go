package interfaces

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	maxSnippetsPerUser = 50
	maxSnippetTitle    = 80
	maxSnippetText     = 4096
	maxSnippetBody     = 8 << 10
)

var (
	ErrSnippetNotFound = errors.New("snippet not found")
	ErrSnippetLimit    = errors.New("snippet limit reached")
)

// Snippet is returned only to its owner. Text is plain terminal input, never HTML.
type Snippet struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// SnippetStore implementations must scope every operation by ownerID. Create must
// enforce maxSnippetsPerUser atomically with insertion, including concurrent calls.
type SnippetStore interface {
	List(ctx context.Context, ownerID string) ([]Snippet, error)
	Get(ctx context.Context, ownerID, snippetID string) (Snippet, error)
	Create(ctx context.Context, ownerID string, snippet Snippet, maxPerUser int) error
	Update(ctx context.Context, ownerID string, snippet Snippet) error
	Delete(ctx context.Context, ownerID, snippetID string) error
}

type snippetInput struct {
	Title string `json:"title"`
	Text  string `json:"text"`
}

func validSnippetInput(in snippetInput) bool {
	if !utf8.ValidString(in.Title) || !utf8.ValidString(in.Text) {
		return false
	}
	title := strings.TrimSpace(in.Title)
	if title == "" || len(title) > maxSnippetTitle || len(in.Text) == 0 || len(in.Text) > maxSnippetText || strings.TrimSpace(in.Text) == "" {
		return false
	}
	for _, value := range []string{title, in.Text} {
		if strings.IndexFunc(value, unicode.IsControl) >= 0 {
			return false
		}
	}
	return true
}

func newSnippetID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "snp_" + hex.EncodeToString(raw[:]), nil
}

func validSnippetID(value string) bool {
	if len(value) != 36 || !strings.HasPrefix(value, "snp_") {
		return false
	}
	_, err := hex.DecodeString(value[4:])
	return err == nil && strings.ToLower(value) == value
}

func (g *GatewayServer) WithSnippetStore(store SnippetStore) *GatewayServer {
	g.snippets = store
	return g
}

func (g *GatewayServer) handleSnippets(w http.ResponseWriter, r *http.Request, id identity) {
	w.Header().Set("Cache-Control", "no-store")
	if id.UserID == "" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "no parameter is accepted", http.StatusBadRequest)
		return
	}
	if g.snippets == nil {
		http.Error(w, "snippets unavailable", http.StatusServiceUnavailable)
		return
	}
	switch r.Method {
	case http.MethodGet:
		items, err := g.snippets.List(r.Context(), id.UserID)
		if err != nil {
			http.Error(w, "snippets unavailable", http.StatusServiceUnavailable)
			return
		}
		if items == nil {
			items = []Snippet{}
		}
		writeGatewayJSON(w, http.StatusOK, map[string]any{"snippets": items})
	case http.MethodPost:
		var input snippetInput
		if !decodeSnippetInput(w, r, &input) {
			return
		}
		if !validSnippetInput(input) {
			http.Error(w, "invalid snippet", http.StatusBadRequest)
			return
		}
		snippetID, err := newSnippetID()
		if err != nil {
			http.Error(w, "snippets unavailable", http.StatusServiceUnavailable)
			return
		}
		now := time.Now().UTC()
		item := Snippet{ID: snippetID, Title: strings.TrimSpace(input.Title), Text: input.Text, CreatedAt: now, UpdatedAt: now}
		if err := g.snippets.Create(r.Context(), id.UserID, item, maxSnippetsPerUser); err != nil {
			if errors.Is(err, ErrSnippetLimit) {
				http.Error(w, "snippet limit reached", http.StatusConflict)
				return
			}
			http.Error(w, "snippets unavailable", http.StatusServiceUnavailable)
			return
		}
		writeGatewayJSON(w, http.StatusCreated, item)
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (g *GatewayServer) handleSnippet(w http.ResponseWriter, r *http.Request, id identity) {
	w.Header().Set("Cache-Control", "no-store")
	if id.UserID == "" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "no parameter is accepted", http.StatusBadRequest)
		return
	}
	snippetID := strings.TrimPrefix(r.URL.Path, "/snippets/")
	if !validSnippetID(snippetID) || strings.Contains(snippetID, "/") {
		http.NotFound(w, r)
		return
	}
	if g.snippets == nil {
		http.Error(w, "snippets unavailable", http.StatusServiceUnavailable)
		return
	}
	switch r.Method {
	case http.MethodGet:
		item, err := g.snippets.Get(r.Context(), id.UserID, snippetID)
		if errors.Is(err, ErrSnippetNotFound) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, "snippets unavailable", http.StatusServiceUnavailable)
			return
		}
		writeGatewayJSON(w, http.StatusOK, item)
	case http.MethodPut:
		var input snippetInput
		if !decodeSnippetInput(w, r, &input) {
			return
		}
		if !validSnippetInput(input) {
			http.Error(w, "invalid snippet", http.StatusBadRequest)
			return
		}
		item, err := g.snippets.Get(r.Context(), id.UserID, snippetID)
		if errors.Is(err, ErrSnippetNotFound) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, "snippets unavailable", http.StatusServiceUnavailable)
			return
		}
		item.Title, item.Text, item.UpdatedAt = strings.TrimSpace(input.Title), input.Text, time.Now().UTC()
		if err := g.snippets.Update(r.Context(), id.UserID, item); err != nil {
			if errors.Is(err, ErrSnippetNotFound) {
				http.NotFound(w, r)
				return
			}
			http.Error(w, "snippets unavailable", http.StatusServiceUnavailable)
			return
		}
		writeGatewayJSON(w, http.StatusOK, item)
	case http.MethodDelete:
		if err := g.snippets.Delete(r.Context(), id.UserID, snippetID); err != nil {
			if errors.Is(err, ErrSnippetNotFound) {
				http.NotFound(w, r)
				return
			}
			http.Error(w, "snippets unavailable", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set("Allow", "GET, PUT, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func decodeSnippetInput(w http.ResponseWriter, r *http.Request, out *snippetInput) bool {
	if r.ContentLength > maxSnippetBody {
		http.Error(w, "snippet body too large", http.StatusRequestEntityTooLarge)
		return false
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxSnippetBody+1))
	if err != nil || len(data) > maxSnippetBody {
		http.Error(w, "invalid snippet body", http.StatusBadRequest)
		return false
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		http.Error(w, "invalid snippet body", http.StatusBadRequest)
		return false
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		http.Error(w, "invalid snippet body", http.StatusBadRequest)
		return false
	}
	return true
}
