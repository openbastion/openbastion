package infrastructure

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestShadowEndHTTPClientRetriesUntilBrokerAcknowledgesAndSendsNoDuration(t *testing.T) {
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/internal/v1/shadow-ended" {
			t.Errorf("route %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("cache header %q", r.Header.Get("Cache-Control"))
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if len(body) != 3 || body["session_id"] != "s1" || body["request_id"] != "r1" || (body["reason_code"] != "observer_closed" && body["reason_code"] != "lease_expired") {
			t.Errorf("unexpected callback body: %+v", body)
		}
		if attempts.Add(1) == 1 {
			http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	client := &ShadowEndHTTPClient{BaseURL: server.URL, Client: server.Client()}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := client.ReportShadowEnded(ctx, "s1", "r1", "observer_closed"); err != nil {
		t.Fatal(err)
	}
	if err := client.ReportShadowEnded(ctx, "s1", "r1", "lease_expired"); err != nil {
		t.Fatalf("lease expiry callback rejected: %v", err)
	}
	if attempts.Load() != 3 {
		t.Fatalf("attempts=%d", attempts.Load())
	}
}

func TestShadowEndHTTPClientRejectsUntrustedReasonCode(t *testing.T) {
	client := &ShadowEndHTTPClient{BaseURL: "https://broker.invalid", Client: http.DefaultClient}
	if err := client.ReportShadowEnded(context.Background(), "s", "r", "caller-supplied-duration"); err == nil {
		t.Fatal("untrusted reason code accepted")
	}
}
