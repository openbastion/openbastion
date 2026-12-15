package infrastructure_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/infrastructure"
)

func TestAuditHTTPClient_EmitsAttributedTunnelEventWithDetails(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/audit/v1/emit-event" || r.Method != http.MethodPost {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	client := &infrastructure.AuditHTTPClient{BaseURL: srv.URL}
	err := client.EmitEventWithDetails(context.Background(), "operator-17", "session.tunnel_opened", "session", "session-1", map[string]string{
		"account_id": "prod-ssh-01", "destination_host": "db.internal", "destination_port": "5432", "transport": "tcp", "policy_sha256": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if body["actor_id"] != "operator-17" || body["action"] != "session.tunnel_opened" || body["resource_id"] != "session-1" || body["success"] != true {
		t.Fatalf("audit event envelope = %v", body)
	}
	details, _ := body["details"].(map[string]any)
	if details["account_id"] != "prod-ssh-01" || details["destination_host"] != "db.internal" || details["destination_port"] != "5432" || details["transport"] != "tcp" || details["policy_sha256"] == nil {
		t.Fatalf("audit event details = %v", details)
	}
}

func TestAuditHTTPClient_RejectsUnboundedOrUnattributedTunnelEvent(t *testing.T) {
	client := &infrastructure.AuditHTTPClient{BaseURL: "http://127.0.0.1:1"}
	for _, tc := range []struct {
		actor   string
		details map[string]string
	}{
		{"", map[string]string{"reason": "not_authorized"}},
		{"operator", map[string]string{"reason": "line1\nline2"}},
		{"operator", map[string]string{"reason": string(make([]byte, 257))}},
	} {
		if err := client.EmitEventWithDetails(context.Background(), tc.actor, "session.tunnel_refused", "session", "session-1", tc.details, false); err == nil {
			t.Fatalf("invalid audit event accepted: %+v", tc)
		}
	}
}
