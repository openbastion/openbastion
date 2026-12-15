package infrastructure_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/openbastion/openbastion/services/vault/password-vault/internal/infrastructure"
)

func TestAuditHTTPClient_EmitsSSHPolicyDigestInSignedEventDetails(t *testing.T) {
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
	err := client.EmitEventWithDetails(context.Background(), "operator-17", "vault.ssh_tunnel_policy_set", "account", "prod-ssh-01", map[string]string{
		"destination_count": "2", "policy_sha256": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if body["actor_id"] != "operator-17" || body["action"] != "vault.ssh_tunnel_policy_set" || body["success"] != true {
		t.Fatalf("audit envelope = %v", body)
	}
	details, _ := body["details"].(map[string]any)
	if details["destination_count"] != "2" || details["policy_sha256"] == nil {
		t.Fatalf("audit details = %v", details)
	}
}
