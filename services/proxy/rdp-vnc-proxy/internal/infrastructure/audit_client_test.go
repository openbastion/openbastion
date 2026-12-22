package infrastructure_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/services/proxy/rdp-vnc-proxy/internal/infrastructure"
)

func TestAuditHTTPClientUsesAuditIngestionContract(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/audit/v1/emit-event" || r.Method != http.MethodPost {
			t.Errorf("request=%s %s", r.Method, r.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		for _, key := range []string{"actor_id", "action", "resource_type", "resource_id", "success"} {
			if _, ok := body[key]; !ok {
				t.Errorf("missing audit field %q: %v", key, body)
			}
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	c := &infrastructure.AuditHTTPClient{BaseURL: srv.URL, Client: srv.Client()}
	if err := c.EmitEvent(context.Background(), "session.recording_unavailable", "session", "s1", false); err != nil {
		t.Fatal(err)
	}
}

func TestAuditClient_AttributesScreenInputWithoutRawPayload(t *testing.T) {
	var got struct {
		ActorID      string            `json:"actor_id"`
		Action       string            `json:"action"`
		ResourceType string            `json:"resource_type"`
		ResourceID   string            `json:"resource_id"`
		Success      bool              `json:"success"`
		Details      map[string]string `json:"details"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/audit/v1/emit-event" {
			t.Errorf("path=%s", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	client := &infrastructure.AuditHTTPClient{BaseURL: server.URL, Client: server.Client()}
	evidence := proxycore.ScreenInputEvidence{SessionID: "session-1", Protocol: "rdp", AccountID: "account-1", ActorKind: "administrator", ActorUserID: "admin-1", TakeoverRequestID: "tak-1", TakeoverMode: "exclusive", Sequence: 9, Kind: "key", SHA256: strings.Repeat("a", 64)}
	if err := client.AuditScreenInput(context.Background(), evidence); err != nil {
		t.Fatal(err)
	}
	if got.ActorID != "admin-1" || got.Action != "session.screen_input_attempted" || got.ResourceID != "session-1" || got.Details["actor_kind"] != "administrator" || got.Details["takeover_request_id"] != "tak-1" || got.Details["input_sha256"] != evidence.SHA256 {
		t.Fatalf("audit event=%+v", got)
	}
	if len(got.Details) != 8 {
		t.Fatalf("unexpected audit metadata: %+v", got.Details)
	}
}
