package infrastructure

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

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

func TestEstablishDatabaseSession_SendsFiveFieldsAndReadsTheRefusals(t *testing.T) {
	var sent map[string]any
	status, answer := http.StatusOK, `{"proxy_endpoint":"db:8092","connection_ticket":"t"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		sent = nil
		_ = json.Unmarshal(data, &sent)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	defer srv.Close()
	pool, err := NewProxyPool([]ProxyInstance{{Name: "one", Client: &ProxyClientHTTPClient{BaseURL: srv.URL}}})
	if err != nil {
		t.Fatal(err)
	}
	router, err := NewProtocolProxyRouter(map[string]*ProxyPool{"ssh": pool, "vnc": pool, "postgresql": pool})
	if err != nil {
		t.Fatal(err)
	}
	establish := func(protocol string) (string, string, error) {
		return router.EstablishDatabaseSession(context.Background(), "s1", "alice", protocol, "scope", time.Minute)
	}
	if endpoint, ticket, err := establish("postgresql"); err != nil || endpoint != "db:8092" || ticket != "t" {
		t.Fatalf("%q %q %v", endpoint, ticket, err)
	}
	if len(sent) != 5 || sent["session_id"] != "s1" || sent["actor_id"] != "alice" || sent["protocol"] != "postgresql" || sent["vault_scope_token"] != "scope" || sent["ttl_seconds"] != 60.0 {
		t.Fatalf("sent %v", sent)
	}
	sent = nil
	for _, protocol := range []string{"ssh", "vnc", "rdp", "sqlserver"} {
		if _, _, err := establish(protocol); err == nil || sent != nil {
			t.Errorf("%s reached a database proxy: %v", protocol, err)
		}
	}
	for _, tt := range []struct {
		status int
		answer string
		want   error
	}{
		{http.StatusServiceUnavailable, "recording unavailable\n", domain.ErrRecordingUnavailable},
		{http.StatusConflict, "database engine disabled\n", domain.ErrDatabaseEngineDisabled},
		{http.StatusServiceUnavailable, "no backend", nil},
		{http.StatusOK, `{"proxy_endpoint":"db:8092"}`, nil},
	} {
		status, answer = tt.status, tt.answer
		_, _, err := establish("postgresql")
		if err == nil || (tt.want != nil && !errors.Is(err, tt.want)) || (tt.want == nil && errors.Is(err, domain.ErrRecordingUnavailable)) || strings.Contains(err.Error(), "scope") {
			t.Errorf("%d %q: %v", tt.status, tt.answer, err)
		}
	}
}
