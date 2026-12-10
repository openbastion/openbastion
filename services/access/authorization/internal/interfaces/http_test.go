package interfaces_test

// ADR-0043: POST /authz/v1/policies (relayed by the Gateway as POST /policies) answers a
// refusal with its reason, a duplicate with 409, and a failing store with a 503 that names
// nothing of it.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/services/access/authorization/internal/application"
	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
	"github.com/openbastion/openbastion/services/access/authorization/internal/interfaces"
)

// store holds an admin policy, and fails Create with createErr.
type store struct{ createErr error }

func (s store) Create(context.Context, *domain.Policy) error { return s.createErr }
func (store) ForRoles(_ context.Context, roles []string) ([]*domain.Policy, error) {
	for _, r := range roles {
		if r == "platform-admin" {
			return []*domain.Policy{{Role: r, ResourcePattern: application.PolicyAdminResource, ActionPattern: "authz:policy:create", Effect: domain.EffectAllow}}, nil
		}
	}
	return nil, nil
}
func (store) Count(context.Context) (int, error)                       { return 1, nil }
func (store) WildcardAllows(context.Context) ([]*domain.Policy, error) { return nil, nil }

func post(t *testing.T, s domain.PolicyRepository, roles []string) *httptest.ResponseRecorder {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"name": "p", "role": "dba", "resourcePattern": "vault:account:a", "actionPattern": "vault:account:read", "effect": "allow", "createdBy": "u", "actorRoles": roles})
	rec := httptest.NewRecorder()
	interfaces.NewHTTPServer(application.NewAuthorizationService(s)).Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/authz/v1/policies", bytes.NewReader(b)))
	return rec
}

func TestCreatePolicy_ARefusalSaysWhy_ADuplicateIs409_AFailureNamesNothing(t *testing.T) {
	failing := store{createErr: errors.New(`pq: could not connect to server at "10.9.8.1", port 5432`)}
	if rec := post(t, failing, []string{"platform-admin"}); rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "10.9.8.1") || strings.Contains(rec.Body.String(), "pq:") {
		t.Fatalf("a failing store: %d %q", rec.Code, rec.Body.String())
	}
	if rec := post(t, store{createErr: domain.ErrAlreadyExists}, []string{"platform-admin"}); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "already exists") {
		t.Fatalf("a duplicate: %d %q", rec.Code, rec.Body.String())
	}
	if rec := post(t, store{}, []string{"dba"}); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "access denied") {
		t.Fatalf("a refusal: %d %q", rec.Code, rec.Body.String())
	}
	if rec := post(t, store{}, []string{"platform-admin"}); rec.Code != http.StatusCreated {
		t.Fatalf("an admin: %d %q", rec.Code, rec.Body.String())
	}
}

func TestCreatePolicy_RequiresExplicitActionPattern(t *testing.T) {
	var captured *domain.Policy
	st := captureStore{store: store{}, captured: &captured}
	rec := post(t, st, []string{"platform-admin"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%q", rec.Code, rec.Body.String())
	}
	if captured == nil || captured.ActionPattern != "vault:account:read" {
		t.Fatalf("action pattern not persisted: %+v", captured)
	}

	// A wildcard is still possible, but only as an explicit administrative choice.
	wildcardBody := []byte(`{"name":"explicit-wildcard","role":"dba","resourcePattern":"vault:account:*","actionPattern":"*","effect":"allow","actorRoles":["platform-admin"]}`)
	rec = httptest.NewRecorder()
	interfaces.NewHTTPServer(application.NewAuthorizationService(captureStore{store: store{}, captured: &captured})).Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/authz/v1/policies", bytes.NewReader(wildcardBody)))
	if rec.Code != http.StatusCreated || captured == nil || captured.ActionPattern != "*" {
		t.Fatalf("explicit wildcard should be accepted: status=%d policy=%+v", rec.Code, captured)
	}

	// Omission must fail closed rather than silently granting every action.
	b, _ := json.Marshal(map[string]any{"name": "missing", "role": "dba", "resourcePattern": "vault:account:a", "effect": "allow", "actorRoles": []string{"platform-admin"}})
	captured = nil
	rec = httptest.NewRecorder()
	interfaces.NewHTTPServer(application.NewAuthorizationService(captureStore{store: store{}, captured: &captured})).Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/authz/v1/policies", bytes.NewReader(b)))
	if rec.Code != http.StatusBadRequest || captured != nil {
		t.Fatalf("missing action pattern must be rejected without creating a policy: status=%d policy=%+v", rec.Code, captured)
	}

	captured = nil
	b, _ = json.Marshal(map[string]any{"name": "empty", "role": "dba", "resourcePattern": "vault:account:a", "actionPattern": "", "effect": "allow", "actorRoles": []string{"platform-admin"}})
	rec = httptest.NewRecorder()
	interfaces.NewHTTPServer(application.NewAuthorizationService(captureStore{store: store{}, captured: &captured})).Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/authz/v1/policies", bytes.NewReader(b)))
	if rec.Code != http.StatusBadRequest || captured != nil {
		t.Fatalf("explicit empty action pattern must be rejected without creating a policy: status=%d policy=%+v", rec.Code, captured)
	}

	captured = nil
	b = []byte(`{"name":"null","role":"dba","resourcePattern":"vault:account:a","actionPattern":null,"effect":"allow","actorRoles":["platform-admin"]}`)
	rec = httptest.NewRecorder()
	interfaces.NewHTTPServer(application.NewAuthorizationService(captureStore{store: store{}, captured: &captured})).Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/authz/v1/policies", bytes.NewReader(b)))
	if rec.Code != http.StatusBadRequest || captured != nil {
		t.Fatalf("explicit null action pattern must be rejected without creating a policy: status=%d policy=%+v", rec.Code, captured)
	}
}

type captureStore struct {
	store
	captured **domain.Policy
}

func (s captureStore) Create(_ context.Context, p *domain.Policy) error {
	*s.captured = p
	return s.store.createErr
}

func TestCreatePolicy_InvalidPatternReturnsBadRequest(t *testing.T) {
	b, _ := json.Marshal(map[string]any{"name": "bad", "role": "dba", "resourcePattern": "vault:account:*", "actionPattern": "audit:*:read", "effect": "allow", "actorRoles": []string{"platform-admin"}})
	rec := httptest.NewRecorder()
	interfaces.NewHTTPServer(application.NewAuthorizationService(store{})).Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/authz/v1/policies", bytes.NewReader(b)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%q", rec.Code, rec.Body.String())
	}
}

// ADR-0131: POST /authz/v1/capabilities answers booleans in order, refuses a malformed or
// unbounded list with 400, and a failing store with a 503 that names nothing of it.
func TestCapabilities_AnswersInOrder_RefusesMalformed_FailsClosed(t *testing.T) {
	call := func(s domain.PolicyRepository, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		interfaces.NewHTTPServer(application.NewAuthorizationService(s)).Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/authz/v1/capabilities", strings.NewReader(body)))
		return rec
	}
	rec := call(store{}, `{"actor_roles":["platform-admin"],"queries":[{"resource":"authz:policy-admin","action":"authz:policy:create"},{"resource":"vault:account-admin:","action":"vault:account:rotate","prefix":true}]}`)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"allowed":[true,false]}` || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("answer: %d %q %q", rec.Code, rec.Body.String(), rec.Header().Get("Cache-Control"))
	}
	for name, body := range map[string]string{
		"no query":      `{"actor_roles":["platform-admin"],"queries":[]}`,
		"unknown field": `{"actor_roles":[],"queries":[{"resource":"r","action":"a"}],"reason":"x"}`,
		"empty action":  `{"actor_roles":[],"queries":[{"resource":"r","action":""}]}`,
		"not json":      `allowed please`,
		"too many":      `{"actor_roles":[],"queries":[` + strings.Repeat(`{"resource":"r","action":"a"},`, application.MaxCapabilityQueries) + `{"resource":"r","action":"a"}]}`,
	} {
		if rec := call(store{}, body); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	rec = call(failingStore{}, `{"actor_roles":["platform-admin"],"queries":[{"resource":"r","action":"a"}]}`)
	if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "unreachable") {
		t.Fatalf("failing store: %d %q", rec.Code, rec.Body.String())
	}
	get := httptest.NewRecorder()
	interfaces.NewHTTPServer(application.NewAuthorizationService(store{})).Routes().ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/authz/v1/capabilities", nil))
	if get.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET: %d", get.Code)
	}
}

type failingStore struct{ store }

func (failingStore) ForRoles(context.Context, []string) ([]*domain.Policy, error) {
	return nil, errors.New("policy store unreachable")
}

// ADR-0191: an allow that would cover break-glass without naming it is refused with a 400 that
// says why; the Gateway relays it to the administrator.
func TestCreatePolicy_AnUnnamedBreakGlassAllowIs400AndSaysWhy(t *testing.T) {
	b, _ := json.Marshal(map[string]any{"name": "broad", "role": "ops", "resourcePattern": "*", "actionPattern": "*", "effect": "allow", "actorRoles": []string{"platform-admin"}})
	rec := httptest.NewRecorder()
	interfaces.NewHTTPServer(application.NewAuthorizationService(store{})).Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/authz/v1/policies", bytes.NewReader(b)))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "breakglass-approve:") {
		t.Fatalf("status=%d body=%q", rec.Code, rec.Body.String())
	}
}
