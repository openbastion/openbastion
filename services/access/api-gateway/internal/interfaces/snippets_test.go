package interfaces_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/api-gateway/internal/application"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/interfaces"
)

type memorySnippetStore struct {
	items map[string]map[string]interfaces.Snippet
}

func newMemorySnippetStore() *memorySnippetStore {
	return &memorySnippetStore{items: make(map[string]map[string]interfaces.Snippet)}
}
func (s *memorySnippetStore) List(_ context.Context, owner string) ([]interfaces.Snippet, error) {
	out := make([]interfaces.Snippet, 0, len(s.items[owner]))
	for _, item := range s.items[owner] {
		out = append(out, item)
	}
	return out, nil
}
func (s *memorySnippetStore) Get(_ context.Context, owner, id string) (interfaces.Snippet, error) {
	item, ok := s.items[owner][id]
	if !ok {
		return interfaces.Snippet{}, interfaces.ErrSnippetNotFound
	}
	return item, nil
}
func (s *memorySnippetStore) Create(_ context.Context, owner string, item interfaces.Snippet) error {
	if s.items[owner] == nil {
		s.items[owner] = make(map[string]interfaces.Snippet)
	}
	if len(s.items[owner]) >= application.MaxSnippetsPerUser {
		return interfaces.ErrSnippetLimit
	}
	s.items[owner][item.ID] = item
	return nil
}
func (s *memorySnippetStore) Update(_ context.Context, owner string, item interfaces.Snippet) error {
	if _, ok := s.items[owner][item.ID]; !ok {
		return interfaces.ErrSnippetNotFound
	}
	s.items[owner][item.ID] = item
	return nil
}
func (s *memorySnippetStore) Delete(_ context.Context, owner, id string) error {
	if _, ok := s.items[owner][id]; !ok {
		return interfaces.ErrSnippetNotFound
	}
	delete(s.items[owner], id)
	return nil
}

func snippetGateway(t *testing.T, store interfaces.SnippetStore) http.Handler {
	t.Helper()
	audit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(audit.Close)
	return snippetGatewayWithAudit(t, store, audit.URL)
}

func snippetGatewayWithAudit(t *testing.T, store interfaces.SnippetStore, auditURL string) http.Handler {
	t.Helper()
	auth := newFakeTokenVerifierServer(t, "good-token", "user-alice", "alice", []string{"operator"})
	t.Cleanup(auth.Close)
	gw := interfaces.NewGatewayServer(&infrastructure.AuthenticationHTTPClient{BaseURL: auth.URL},
		application.NewRateLimiter(100, time.Minute), application.NewRateLimiter(100, time.Minute),
		auth.URL, "", "", "", "").WithSnippetStore(store).WithAuditServiceURL(auditURL)
	return gw.Routes()
}

func snippetRequest(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer good-token")
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestSnippets_CRUDAndOwnerIsolation(t *testing.T) {
	store := newMemorySnippetStore()
	h := snippetGateway(t, store)
	created := snippetRequest(h, http.MethodPost, "/snippets", "{\"title\":\"Deploy\",\"text\":\"kubectl rollout status deploy/api\"}")
	if created.Code != http.StatusCreated || created.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("create: %d %s", created.Code, created.Body)
	}
	var item struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &item); err != nil || !validTestSnippetID(item.ID) {
		t.Fatalf("created response: %s (%v)", created.Body, err)
	}
	if got := snippetRequest(h, http.MethodGet, "/snippets/"+item.ID, ""); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), "kubectl rollout status") {
		t.Fatalf("get: %d %s", got.Code, got.Body)
	}
	if got := snippetRequest(h, http.MethodPut, "/snippets/"+item.ID, `{"title":"Restart","text":"kubectl rollout restart deploy/api"}`); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"title":"Restart"`) {
		t.Fatalf("update: %d %s", got.Code, got.Body)
	}
	if got := snippetRequest(h, http.MethodDelete, "/snippets/"+item.ID, ""); got.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", got.Code, got.Body)
	}
	if got := snippetRequest(h, http.MethodGet, "/snippets/"+item.ID, ""); got.Code != http.StatusNotFound {
		t.Fatalf("deleted item: %d", got.Code)
	}
	if _, err := store.Get(context.Background(), "another-user", item.ID); !errors.Is(err, interfaces.ErrSnippetNotFound) {
		t.Fatalf("another owner unexpectedly read snippet: %v", err)
	}
}

func validTestSnippetID(value string) bool {
	return len(value) == 36 && strings.HasPrefix(value, "snp_")
}

func TestSnippets_RejectsMalformedAndMultilineInput(t *testing.T) {
	h := snippetGateway(t, newMemorySnippetStore())
	for _, body := range []string{
		`{"title":"","text":"echo ok"}`,
		`{"title":"x","text":"echo one\necho two"}`,
		`{"title":"x","text":"echo\tbad"}`,
		`{"title":"\nX","text":"echo ok"}`,
		`{"title":"x","text":"echo\u2028second"}`,
		`{"title":"x","text":"echo ok","ownerId":"victim"}`,
		`{"title":"x","text":"first","text":"second"}`,
		`{"Title":"x","text":"echo ok"}`,
		`{"title":"x"}`,
		`{"title":"x","text":"echo ok"} {"extra":true}`,
		`not-json`,
	} {
		if got := snippetRequest(h, http.MethodPost, "/snippets", body); got.Code != http.StatusBadRequest {
			t.Errorf("%q: got %d %s", body, got.Code, got.Body)
		}
	}
	invalidUTF8 := string([]byte{'{', '"', 't', 'i', 't', 'l', 'e', '"', ':', '"', 0xff, '"', '}'})
	if got := snippetRequest(h, http.MethodPost, "/snippets", invalidUTF8); got.Code != http.StatusBadRequest {
		t.Fatalf("invalid UTF-8 body: %d", got.Code)
	}
}

func TestSnippets_AuthenticationAndUnavailableStore(t *testing.T) {
	auth := newFakeTokenVerifierServer(t, "good-token", "user-alice", "alice", nil)
	defer auth.Close()
	gw := interfaces.NewGatewayServer(&infrastructure.AuthenticationHTTPClient{BaseURL: auth.URL},
		application.NewRateLimiter(100, time.Minute), application.NewRateLimiter(100, time.Minute), auth.URL, "", "", "", "")
	h := gw.Routes()
	req := httptest.NewRequest(http.MethodGet, "/snippets", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated: %d", rec.Code)
	}
	if got := snippetRequest(h, http.MethodGet, "/snippets", ""); got.Code != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured store: %d", got.Code)
	}
}

func TestSnippets_RejectsWrongMediaTypeAndOversizeBody(t *testing.T) {
	h := snippetGateway(t, newMemorySnippetStore())
	wrongType := httptest.NewRequest(http.MethodPost, "/snippets", strings.NewReader("{\"title\":\"x\",\"text\":\"echo ok\"}"))
	wrongType.Header.Set("Authorization", "Bearer good-token")
	wrongType.Header.Set("Content-Type", "text/plain")
	wrongTypeResponse := httptest.NewRecorder()
	h.ServeHTTP(wrongTypeResponse, wrongType)
	if wrongTypeResponse.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("wrong media type: %d", wrongTypeResponse.Code)
	}
	oversize := strings.Repeat("x", 17<<10)
	if got := snippetRequest(h, http.MethodPost, "/snippets", oversize); got.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize body: %d", got.Code)
	}
}

func TestSnippets_AuditsMutationsWithoutSnippetContent(t *testing.T) {
	store := newMemorySnippetStore()
	var events []map[string]any
	var bodies []string
	audit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/audit/v1/emit-event" {
			t.Errorf("unexpected audit request %s %s", r.Method, r.URL.Path)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read audit body: %v", err)
		}
		bodies = append(bodies, string(body))
		var event map[string]any
		if err := json.Unmarshal(body, &event); err != nil {
			t.Errorf("decode audit body: %v", err)
		}
		events = append(events, event)
		w.WriteHeader(http.StatusOK)
	}))
	defer audit.Close()
	h := snippetGatewayWithAudit(t, store, audit.URL)

	created := snippetRequest(h, http.MethodPost, "/snippets", `{"title":"Sensitive label","text":"echo secret-value-123"}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", created.Code, created.Body)
	}
	var item struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &item); err != nil || item.ID == "" {
		t.Fatalf("created response: %s (%v)", created.Body, err)
	}
	updated := snippetRequest(h, http.MethodPut, "/snippets/"+item.ID, `{"title":"Updated label","text":"echo another-secret-value"}`)
	if updated.Code != http.StatusOK {
		t.Fatalf("update: %d %s", updated.Code, updated.Body)
	}
	deleted := snippetRequest(h, http.MethodDelete, "/snippets/"+item.ID, "")
	if deleted.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", deleted.Code, deleted.Body)
	}
	if len(events) != 3 {
		t.Fatalf("got %d audit events, want 3: %#v", len(events), events)
	}
	wantActions := []string{"snippet.create", "snippet.update", "snippet.delete"}
	for i, event := range events {
		if event["actor_id"] != "user-alice" || event["action"] != wantActions[i] || event["resource_type"] != "snippet" || event["resource_id"] != item.ID || event["success"] != true {
			t.Fatalf("audit event %d has wrong metadata: %#v", i, event)
		}
		if len(event) != 5 {
			t.Fatalf("audit event %d contains unexpected fields: %#v", i, event)
		}
	}
	for _, body := range bodies {
		if strings.Contains(body, "secret-value") || strings.Contains(body, "Sensitive label") || strings.Contains(body, "Updated label") || strings.Contains(body, "\"text\"") || strings.Contains(body, "\"title\"") {
			t.Fatalf("snippet content leaked into audit event: %s", body)
		}
	}
}

func TestSnippets_AuditFailurePreventsMutation(t *testing.T) {
	store := newMemorySnippetStore()
	audit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer audit.Close()
	h := snippetGatewayWithAudit(t, store, audit.URL)
	if got := snippetRequest(h, http.MethodPost, "/snippets", `{"title":"Deploy","text":"kubectl apply -f prod.yaml"}`); got.Code != http.StatusServiceUnavailable {
		t.Fatalf("audit failure status: %d %s", got.Code, got.Body)
	}
	items, err := store.List(context.Background(), "user-alice")
	if err != nil || len(items) != 0 {
		t.Fatalf("snippet was persisted without its audit event: %#v, %v", items, err)
	}
}
