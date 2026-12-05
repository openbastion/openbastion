package interfaces

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
)

// ADR-0163: POST /audit/v1/me/activity, the Gateway's read of a user's own activity.

func postMyActivity(t *testing.T, svc *application.AuditService, method, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "/audit/v1/me/activity", strings.NewReader(body))
	req = req.WithContext(mtls.WithCaller(req.Context(), mtls.APIGateway))
	rec := httptest.NewRecorder()
	NewHTTPServer(svc).Routes().ServeHTTP(rec, req)
	return rec
}

func TestMyActivityRoute_ServesTheProjection_NoStore_AndNoDetail(t *testing.T) {
	store := infrastructure.NewInMemoryStore()
	svc := application.NewAuditService(store)
	ctx := context.Background()
	if _, err := svc.EmitEventAsWithDetails(ctx, "session-broker", "u-alice", "session.create", "session", "s1", map[string]string{"ticket": "CHG-secret-ref", "protocol": "ssh"}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.EmitEventAsWithDetails(ctx, "authentication", "", "auth.login_refused", "login", "alice", map[string]string{"address": "203.0.113.9"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.EmitEventAs(ctx, "session-broker", "u-bob", "session.create", "session", "s2", true); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	now := time.Now().UTC().Truncate(time.Microsecond)
	body := `{"actor_id":"u-alice","login_name":"alice","from":"` + now.Add(-time.Hour).Format(time.RFC3339Nano) + `","to":"` + now.Format(time.RFC3339Nano) + `"}`
	rec := postMyActivity(t, svc, http.MethodPost, body)
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("%d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	raw := rec.Body.String()
	for _, leak := range []string{"CHG-secret-ref", "203.0.113.9", "u-bob", "s2", "protocol", "details", "hash", "emitter"} {
		if strings.Contains(raw, leak) {
			t.Fatalf("the answer holds %q: %s", leak, raw)
		}
	}
	var got struct {
		Events    []map[string]any `json:"events"`
		Truncated *bool            `json:"truncated"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || len(got.Events) != 2 || got.Truncated == nil || *got.Truncated {
		t.Fatalf("%v %s", err, raw)
	}
	// Six fields, no more: the projection is closed (ADR-0163 §2).
	for _, e := range got.Events {
		if len(e) != 6 {
			t.Fatalf("event with %d fields: %v", len(e), e)
		}
		for _, k := range []string{"id", "at", "action", "result", "resource_type", "resource_id"} {
			if _, ok := e[k]; !ok {
				t.Fatalf("event without %s: %v", k, e)
			}
		}
	}
	if got.Events[0]["action"] != "auth.login_refused" || got.Events[0]["result"] != "failure" || got.Events[1]["action"] != "session.create" {
		t.Fatalf("order or projection: %s", raw)
	}
	// The read wrote nothing.
	if all, _ := store.All(ctx); len(all) != 3 {
		t.Fatalf("the read wrote %d events", len(all)-3)
	}
}

func TestMyActivityRoute_RefusesWhatIsOutOfShape(t *testing.T) {
	svc := application.NewAuditService(infrastructure.NewInMemoryStore())
	now := time.Now().UTC()
	from, to := now.Add(-2*time.Hour).Format(time.RFC3339), now.Add(-time.Hour).Format(time.RFC3339)
	ok := `{"actor_id":"u-alice","login_name":"alice","from":"` + from + `","to":"` + to + `"}`
	if rec := postMyActivity(t, svc, http.MethodPost, ok); rec.Code != http.StatusOK {
		t.Fatalf("the well-formed request: %d %s", rec.Code, rec.Body)
	}
	if rec := postMyActivity(t, svc, http.MethodGet, ok); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET: %d", rec.Code)
	}
	for name, body := range map[string]string{
		"unknown field":     `{"actor_id":"u-alice","login_name":"alice","from":"` + from + `","to":"` + to + `","actor":"u-bob"}`,
		"no actor":          `{"login_name":"alice","from":"` + from + `","to":"` + to + `"}`,
		"control in name":   `{"actor_id":"u-alice","login_name":"al\u0001ice","from":"` + from + `","to":"` + to + `"}`,
		"date not RFC 3339": `{"actor_id":"u-alice","from":"yesterday","to":"` + to + `"}`,
		"period too long":   `{"actor_id":"u-alice","from":"` + now.Add(-32*24*time.Hour).Format(time.RFC3339) + `","to":"` + to + `"}`,
		"period in future":  `{"actor_id":"u-alice","from":"` + from + `","to":"` + now.Add(time.Hour).Format(time.RFC3339) + `"}`,
		"not JSON":          `actor_id=u-alice`,
		"body too large":    `{"actor_id":"` + strings.Repeat("a", 5000) + `"}`,
	} {
		if rec := postMyActivity(t, svc, http.MethodPost, body); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
}

// A chain changed under the service: nothing is served, not the part that still verifies.
func TestMyActivityRoute_AnUnverifiableHistoryIs503_NotAPartialList(t *testing.T) {
	store := infrastructure.NewInMemoryStore()
	svc := application.NewAuditService(store)
	ctx := context.Background()
	if _, err := svc.EmitEventAs(ctx, "session-broker", "u-alice", "session.create", "session", "s1", true); err != nil {
		t.Fatal(err)
	}
	all, _ := store.All(ctx)
	all[0].Action = "session.terminate"
	time.Sleep(2 * time.Millisecond)
	now := time.Now().UTC()
	body := `{"actor_id":"u-alice","from":"` + now.Add(-time.Hour).Format(time.RFC3339) + `","to":"` + now.Add(-time.Millisecond).Format(time.RFC3339Nano) + `"}`
	rec := postMyActivity(t, svc, http.MethodPost, body)
	if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "session") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}
