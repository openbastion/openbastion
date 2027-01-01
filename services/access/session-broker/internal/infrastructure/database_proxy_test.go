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

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

func TestEstablishVaultTargetSession_SendsFiveFieldsAndReadsTheRefusals(t *testing.T) {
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
	var commands domain.AccountCommands
	establish := func(protocol string) (string, string, error) {
		return router.EstablishVaultTargetSession(context.Background(), "s1", "alice", protocol, "", "scope", time.Minute, commands)
	}
	if endpoint, ticket, err := establish("postgresql"); err != nil || endpoint != "db:8092" || ticket != "t" {
		t.Fatalf("%q %q %v", endpoint, ticket, err)
	}
	if len(sent) != 5 || sent["session_id"] != "s1" || sent["actor_id"] != "alice" || sent["protocol"] != "postgresql" || sent["vault_scope_token"] != "scope" || sent["ttl_seconds"] != 60.0 {
		t.Fatalf("sent %v", sent)
	}
	native := func(protocol string) (string, string, time.Time, error) {
		return router.EstablishNativeDatabaseSession(context.Background(), "s1", "alice", protocol, "", "scope", time.Minute)
	}
	// The proxy of an earlier version answers with a ticket of the workbench: nobody is given it.
	if _, _, _, err := native("postgresql"); err == nil || sent["native"] != true || len(sent) != 6 {
		t.Fatalf("%v, sent %v", err, sent)
	}
	// ADR-0238 (c): a command policy goes whole, and a proxy that does not say that it applies it opens nothing.
	commands = domain.AccountCommands{AccountID: "acc1", Policy: cmdpolicy.Policy{Rules: []cmdpolicy.Rule{{Command: "reboot", Outcome: cmdpolicy.Deny}}, Otherwise: cmdpolicy.Allow}}
	if _, ticket, err := establish("postgresql"); err == nil || ticket != "" || len(sent) != 7 || sent["account_id"] != "acc1" || sent["command_policy"] == nil {
		t.Fatalf("%q %v, sent %v", ticket, err, sent)
	}
	digest, _ := commands.Policy.Digest()
	workbenchAnswer := answer
	answer = `{"proxy_endpoint":"db:8092","connection_ticket":"t","command_policy_sha256":"` + digest + `"}`
	if _, ticket, err := establish("postgresql"); err != nil || ticket != "t" {
		t.Fatalf("%q %v", ticket, err)
	}
	commands = domain.AccountCommands{AccountID: "acc1", Policy: cmdpolicy.Policy{Otherwise: cmdpolicy.Allow}}
	if _, _, err := establish("postgresql"); err == nil || len(sent) != 5 {
		t.Fatalf("a policy that was not asked for: %v, sent %v", err, sent)
	}
	commands = domain.AccountCommands{}
	answer = `{"proxy_endpoint":"public:5433","connection_ticket":"n","ticket_expires_at":"2030-01-02T03:04:05Z","native":true}`
	if endpoint, ticket, ends, err := native("postgresql"); err != nil || endpoint != "public:5433" || ticket != "n" || ends.Year() != 2030 {
		t.Fatalf("%q %q %v %v", endpoint, ticket, ends, err)
	}
	status, answer = http.StatusConflict, "native database clients disabled\n"
	if _, _, _, err := native("postgresql"); !errors.Is(err, domain.ErrNativeClientsDisabled) {
		t.Fatal(err)
	}
	status, answer, sent = http.StatusOK, workbenchAnswer, nil
	if _, _, _, err := native("mysql"); err == nil || sent != nil {
		t.Fatalf("MySQL: %v", err)
	}
	for _, protocol := range []string{"ssh", "vnc", "rdp", "oracle"} {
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
		{http.StatusConflict, "kubernetes sessions disabled\n", domain.ErrKubernetesDisabled},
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
