package interfaces

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/openbastion/openbastion/services/access/api-gateway/internal/application"
)

const (
	maxSnippetTitle = 80
	maxSnippetText  = 4096
	maxSnippetBody  = 16 << 10
)

type Snippet = application.Snippet
type SnippetStore = application.SnippetStore

var (
	ErrSnippetNotFound = application.ErrSnippetNotFound
	ErrSnippetLimit    = application.ErrSnippetLimit
)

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
	for _, value := range []string{in.Title, in.Text} {
		if strings.IndexFunc(value, func(r rune) bool {
			return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
		}) >= 0 {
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

func (g *GatewayServer) auditSnippetMutation(ctx context.Context, ownerID, action, snippetID string) error {
	return g.emitAuditEvent(ctx, gatewayAuditEventRequest{
		ActorID: ownerID, Action: action, ResourceType: "snippet", ResourceID: snippetID, Success: true,
	})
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
		items, err := g.snippets.List(r.Context(), id.UserID)
		if err != nil {
			http.Error(w, "snippets unavailable", http.StatusServiceUnavailable)
			return
		}
		if len(items) >= application.MaxSnippetsPerUser {
			http.Error(w, "snippet limit reached", http.StatusConflict)
			return
		}
		now := time.Now().UTC()
		item := Snippet{ID: snippetID, Title: strings.TrimSpace(input.Title), Text: input.Text, CreatedAt: now, UpdatedAt: now}
		if err := g.auditSnippetMutation(r.Context(), id.UserID, "snippet.create", snippetID); err != nil {
			http.Error(w, "snippets unavailable", http.StatusServiceUnavailable)
			return
		}
		if err := g.snippets.Create(r.Context(), id.UserID, item); err != nil {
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
		if err := g.auditSnippetMutation(r.Context(), id.UserID, "snippet.update", snippetID); err != nil {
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
		if _, err := g.snippets.Get(r.Context(), id.UserID, snippetID); errors.Is(err, ErrSnippetNotFound) {
			http.NotFound(w, r)
			return
		} else if err != nil {
			http.Error(w, "snippets unavailable", http.StatusServiceUnavailable)
			return
		}
		if err := g.auditSnippetMutation(r.Context(), id.UserID, "snippet.delete", snippetID); err != nil {
			http.Error(w, "snippets unavailable", http.StatusServiceUnavailable)
			return
		}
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
	mediaType, _, mediaErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaErr != nil || mediaType != "application/json" {
		http.Error(w, "content type must be application/json", http.StatusUnsupportedMediaType)
		return false
	}
	if r.ContentLength > maxSnippetBody {
		http.Error(w, "snippet body too large", http.StatusRequestEntityTooLarge)
		return false
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxSnippetBody+1))
	if err != nil {
		http.Error(w, "invalid snippet body", http.StatusBadRequest)
		return false
	}
	if len(data) > maxSnippetBody {
		http.Error(w, "snippet body too large", http.StatusRequestEntityTooLarge)
		return false
	}
	if !utf8.Valid(data) {
		http.Error(w, "invalid snippet body", http.StatusBadRequest)
		return false
	}

	// Parse the object explicitly: encoding/json's struct decoder accepts
	// case-insensitive field names and duplicate keys, neither of which belongs
	// in this small, security-sensitive write contract.
	dec := json.NewDecoder(bytes.NewReader(data))
	opening, err := dec.Token()
	if err != nil || opening != json.Delim('{') {
		http.Error(w, "invalid snippet body", http.StatusBadRequest)
		return false
	}
	seen := map[string]bool{}
	for dec.More() {
		token, err := dec.Token()
		key, ok := token.(string)
		if err != nil || !ok || (key != "title" && key != "text") || seen[key] {
			http.Error(w, "invalid snippet body", http.StatusBadRequest)
			return false
		}
		seen[key] = true
		var value string
		if err := dec.Decode(&value); err != nil {
			http.Error(w, "invalid snippet body", http.StatusBadRequest)
			return false
		}
		if key == "title" {
			out.Title = value
		} else {
			out.Text = value
		}
	}
	closing, err := dec.Token()
	if err != nil || closing != json.Delim('}') || !seen["title"] || !seen["text"] {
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
