package infrastructure_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/services/proxy/rdp-vnc-proxy/internal/infrastructure"
)

func TestTakeoverEndHTTPClientReportsOnlyBoundProxyFacts(t *testing.T) {
	var got map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/internal/v1/takeover-ended" {
			t.Errorf("request=%s %s", r.Method, r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	client := &infrastructure.TakeoverEndHTTPClient{BaseURL: server.URL, Client: server.Client()}
	leaseID := "lease_" + strings.Repeat("a", 64)
	if err := client.ReportTakeoverEnded(context.Background(), "session-1", "tak-1", leaseID, "admin_disconnected"); err != nil {
		t.Fatal(err)
	}
	if got["session_id"] != "session-1" || got["request_id"] != "tak-1" || got["lease_id"] != leaseID || got["reason_code"] != "admin_disconnected" {
		t.Fatalf("report=%#v", got)
	}
	if err := client.ReportTakeoverEnded(context.Background(), "session-1", "tak-1", leaseID, "caller_duration=123"); err == nil {
		t.Fatal("caller-supplied duration/reason accepted")
	}
}
