package interfaces_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/interfaces"
)

func post(h http.Handler, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/audit/v1/emit-event", strings.NewReader(body)))
	return rec
}

// ADR-0025: what the HTTP layer answers for each way an event is not taken.
func TestHTTP_EmitEventAnswersForWhatItRefuses(t *testing.T) {
	h := interfaces.NewHTTPServer(application.NewAuditService(infrastructure.NewInMemoryStore())).Routes()

	if rec := post(h, `{"actor_id":"u_1","action":"session.read","resource_type":"session","resource_id":"s1","success":true}`); rec.Code != http.StatusOK {
		t.Fatalf("a valid event: %d %s", rec.Code, rec.Body)
	}
	rec := post(h, `{"actor_id":"u_1","action":"session.read","resource_type":"session","resource_id":"SECRETVALUE`+strings.Repeat("x", 300)+`","success":true}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "resource_id") || strings.Contains(rec.Body.String(), "SECRETVALUE") {
		t.Fatalf("an invalid field: %d %q, want 400 naming the field and not the value", rec.Code, rec.Body)
	}
	for _, body := range []string{`{"actor_id": SECRETVALUE}`, `{"success":"SECRETVALUE"}`, `{"actor_id":42}`} {
		rec = post(h, body)
		if rec.Code != http.StatusBadRequest || strings.Contains(rec.Body.String(), "SECRETVALUE") ||
			strings.Contains(rec.Body.String(), "Go struct") || strings.Contains(rec.Body.String(), "emitEventRequest") {
			t.Fatalf("%s: %d %q, want a 400 that quotes neither the body nor the code", body, rec.Code, rec.Body)
		}
	}
	big := `{"actor_id":"u_1","action":"session.read","resource_type":"session","resource_id":"s1","pad":"` + strings.Repeat("p", 17<<10) + `"}`
	if rec := post(h, big); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("a 17 KiB body: %d, want 413", rec.Code)
	}
	near := `{"actor_id":"u_1","action":"session.read","resource_type":"session","resource_id":"s1","pad":"` + strings.Repeat("p", 15<<10) + `"}`
	if rec := post(h, near); rec.Code != http.StatusOK {
		t.Fatalf("a 15 KiB body: %d %s, want 200 (the bound is 16 KiB)", rec.Code, rec.Body)
	}
	for _, m := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(m, "/audit/v1/emit-event", nil))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s: %d, want 405", m, rec.Code)
		}
	}
}

func TestHTTP_EmitEventPersistsProtectedDetails(t *testing.T) {
	store := infrastructure.NewInMemoryStore()
	h := interfaces.NewHTTPServer(application.NewAuditService(store)).Routes()
	rec := post(h, `{"actor_id":"u_1","action":"session.approval_requested","resource_type":"session","resource_id":"s1","details":{"ticket":"CHG0001234"},"success":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %q", rec.Code, rec.Body.String())
	}
	event, err := store.Last(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if event.HashVersion != domain.HashV4 || event.Details["ticket"] != "CHG0001234" {
		t.Fatalf("the event did not retain protected details: %+v", event)
	}
}

type failingStore struct{ *infrastructure.InMemoryStore }

func (failingStore) Append(context.Context, *domain.Event) error {
	return errors.New("pq: relation audit_events at 10.0.0.5:5432 is gone")
}

func TestHTTP_AStoreFailureIsGenericToTheEmitter_AndInTheLog(t *testing.T) {
	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)
	h := interfaces.NewHTTPServer(application.NewAuditService(failingStore{infrastructure.NewInMemoryStore()})).Routes()
	rec := post(h, `{"actor_id":"u_1","action":"session.read","resource_type":"session","resource_id":"s1","success":true}`)
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "10.0.0.5") {
		t.Fatalf("%d %q, want a generic 500", rec.Code, rec.Body)
	}
	if !strings.Contains(logs.String(), "10.0.0.5") {
		t.Fatalf("the cause is not in the log: %q", logs.String())
	}
}

// Who wrote an event is the certificate's (ADR-0027): an "emitter" in the body is not read.
func TestHTTP_TheEmitterIsTheCertificatesNotTheBodys(t *testing.T) {
	store := infrastructure.NewInMemoryStore()
	h := interfaces.NewHTTPServer(application.NewAuditService(store)).Routes()
	body := `{"actor_id":"u_1","action":"session.read","resource_type":"session","resource_id":"s1","success":true,"emitter":"session-broker"}`
	for _, caller := range []string{"command-recorder", ""} {
		req := httptest.NewRequest(http.MethodPost, "/audit/v1/emit-event", strings.NewReader(body))
		if caller != "" {
			req = req.WithContext(mtls.WithCaller(req.Context(), caller))
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		last, _ := store.Last(context.Background())
		if last.Emitter != caller {
			t.Fatalf("emitter %q, want the certificate's %q", last.Emitter, caller)
		}
	}
}

type fullDetectionStore struct{ *infrastructure.InMemoryStore }

func (fullDetectionStore) AppendWithDetection(context.Context, *domain.Event, string) error {
	return domain.ErrSessionAlertOutboxFull
}

func TestHTTP_AFullDetectionOutboxRefusesTheSourceEventWith503(t *testing.T) {
	store := fullDetectionStore{infrastructure.NewInMemoryStore()}
	h := interfaces.NewHTTPServer(application.NewAuditService(store)).Routes()
	req := httptest.NewRequest(http.MethodPost, "/audit/v1/emit-event", strings.NewReader(`{"actor_id":"u_1","action":"session.breakglass_requested","resource_type":"session","resource_id":"s1","success":true}`))
	req = req.WithContext(mtls.WithCaller(req.Context(), "session-broker"))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "731947201") {
		t.Fatalf("%d %q, want generic 503", rec.Code, rec.Body.String())
	}
	last, err := store.Last(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if last != nil {
		t.Fatalf("source event was appended despite the full outbox: %+v", last)
	}
}

type unreadableAnchors struct{}

func (unreadableAnchors) Append(context.Context, domain.Anchor) error { return nil }
func (unreadableAnchors) All(context.Context) ([]domain.Anchor, error) {
	return nil, errors.New("open /secret/path/anchors.jsonl: permission denied")
}
func (unreadableAnchors) AppendCheckpoint(context.Context, domain.Checkpoint) error { return nil }
func (unreadableAnchors) Checkpoints(context.Context) ([]domain.Checkpoint, error) {
	return nil, errors.New("open /secret/path/anchors.jsonl: permission denied")
}

type unreadableStore struct{ *infrastructure.InMemoryStore }

func (unreadableStore) Snapshot(context.Context, func(domain.ChainReader) error) error {
	return fmt.Errorf("%w: dial tcp 10.0.0.7:5432", domain.ErrAuditStoreUnavailable)
}

// A database that does not answer is not a chain that was altered.
func TestHTTP_VerifyChainWithoutItsDatabaseIs503(t *testing.T) {
	log.SetOutput(io.Discard)
	defer log.SetOutput(os.Stderr)
	h := interfaces.NewHTTPServer(application.NewAuditService(unreadableStore{infrastructure.NewInMemoryStore()})).Routes()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/audit/v1/verify-chain", nil))
	if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "10.0.0.7") {
		t.Fatalf("%d %q, want a 503 that does not name the database", rec.Code, rec.Body)
	}
}

// Anchors that cannot be read are a 503, not a verdict, and the path stays in the log (ADR-0028).
func TestHTTP_VerifyChainWithUnreadableAnchorsIs503(t *testing.T) {
	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)
	h := interfaces.NewHTTPServer(application.NewAuditService(infrastructure.NewInMemoryStore()).WithAnchors(unreadableAnchors{})).Routes()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/audit/v1/verify-chain", nil))
	if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "/secret/path") {
		t.Fatalf("%d %q, want a 503 that does not name the path", rec.Code, rec.Body)
	}
	if !strings.Contains(logs.String(), "/secret/path") {
		t.Fatalf("the cause is not in the log: %q", logs.String())
	}
}

func TestHTTP_SecretInjectionReconciliationIsReadOnlyAndNoStore(t *testing.T) {
	store := infrastructure.NewInMemoryStore()
	svc := application.NewAuditService(store)
	for _, event := range []struct {
		action, id string
		success    bool
	}{
		{"session.secret_injection_started", "0123456789abcdef0123456789abcdef", true},
		{"session.secret_injected", "0123456789abcdef0123456789abcdef", true},
	} {
		if _, err := svc.EmitEventAsWithDetails(context.Background(), "ssh-proxy", "operator-1", event.action, "session", "session-1",
			map[string]string{"injection_id": event.id, "protocol": "ssh", "account_id": "account-1"}, event.success); err != nil {
			t.Fatal(err)
		}
	}
	before, _ := store.All(context.Background())
	h := interfaces.NewHTTPServer(svc).Routes()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/audit/v1/secret-injections?limit=10", nil))
	body := rec.Body.String()
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || !strings.Contains(body, `"status":"completed"`) {
		t.Fatalf("%d headers=%v body=%s", rec.Code, rec.Header(), body)
	}
	for _, forbidden := range []string{"secret-value", `"credential"`, `"vault_scope"`, `"mfa_grant"`, `"mfa_proof"`, `"typed_content"`} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("sensitive field %q leaked in reconciliation projection: %s", forbidden, body)
		}
	}
	after, _ := store.All(context.Background())
	if len(after) != len(before) {
		t.Fatalf("GET mutated audit chain: %d -> %d", len(before), len(after))
	}
}

func TestHTTP_SecretInjectionReconciliationBoundsAndMethods(t *testing.T) {
	h := interfaces.NewHTTPServer(application.NewAuditService(infrastructure.NewInMemoryStore())).Routes()
	for _, path := range []string{"/audit/v1/secret-injections?limit=0", "/audit/v1/secret-injections?limit=501", "/audit/v1/secret-injections?limit=invalid", "/audit/v1/secret-injections?before=short", "/audit/v1/secret-injections?before=ABCDEF0123456789ABCDEF0123456789"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d %q", path, rec.Code, rec.Body.String())
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/audit/v1/secret-injections", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST: %d, want 405", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/audit/v1/secret-injections?before=ffffffffffffffffffffffffffffffff", nil))
	if rec.Code != http.StatusConflict {
		t.Fatalf("unknown cursor: %d %q, want 409", rec.Code, rec.Body.String())
	}
}
