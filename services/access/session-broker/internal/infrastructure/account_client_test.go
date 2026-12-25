package infrastructure_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/openbastion/openbastion/pkg/commandpolicy"
	"github.com/openbastion/openbastion/pkg/sshtunnel"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

func TestAccountLookup_GetSSHTunnelPolicyNormalizesVaultMetadata(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{"sshTunnelPolicy":{"destinations":[{"host":"DB.INTERNAL.","port":5432},{"host":"10.20.30.40","port":8443}]}}`))
	}))
	defer srv.Close()
	client := &infrastructure.AccountLookupHTTPClient{BaseURL: srv.URL}
	policy, err := client.GetSSHTunnelPolicy(context.Background(), "account-1")
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/vault/v1/accounts/account-1" || len(policy.Destinations) != 2 || policy.Destinations[0] != (sshtunnel.Destination{Host: "db.internal", Port: 5432}) {
		t.Fatalf("path=%q policy=%+v", gotPath, policy)
	}
}

func TestAccountLookup_GetSSHTunnelPolicyFailsClosedOnMalformedStoredPolicy(t *testing.T) {
	for _, body := range []string{
		`{"sshTunnelPolicy":{"destinations":[{"host":"*","port":22}]}}`,
		`{"sshTunnelPolicy":{"destinations":[{"host":"db.internal","port":5432},{"host":"DB.INTERNAL.","port":5432}]}}`,
		`{"sshTunnelPolicy":{"destinations":[{"host":"db.internal","port":0}]}}`,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))
		client := &infrastructure.AccountLookupHTTPClient{BaseURL: srv.URL}
		if _, err := client.GetSSHTunnelPolicy(context.Background(), "account-1"); err == nil {
			t.Errorf("malformed policy accepted: %s", body)
		}
		srv.Close()
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	defer srv.Close()
	if _, err := (&infrastructure.AccountLookupHTTPClient{BaseURL: srv.URL}).GetSSHTunnelPolicy(context.Background(), "account-1"); err == nil {
		t.Fatal("Vault outage was treated as an empty allowlist")
	}
}

func TestAccountLookup_GetShadowPolicyUsesBrokerOnlyBoundRoute(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.EscapedPath() != "/vault/v1/shadow-policy/acc%2F1" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.EscapedPath())
		}
		_, _ = w.Write([]byte(`{"account_id":"acc/1","enabled":true,"consent_required":true,"default_duration_minutes":30,"max_duration_minutes":60,"takeover_max_minutes":5}`))
	}))
	defer srv.Close()
	got, err := (&infrastructure.AccountLookupHTTPClient{BaseURL: srv.URL}).GetShadowPolicy(context.Background(), "acc/1")
	want := domain.ShadowPolicy{Enabled: true, ConsentRequired: true, DefaultDurationMinutes: 30, TakeoverMaxMinutes: 5}
	if err != nil || got != want {
		t.Fatalf("policy=%+v err=%v; want %+v", got, err, want)
	}
}

func TestAccountLookup_GetShadowPolicyRefusesMismatchedBindingOrHardLimit(t *testing.T) {
	for _, body := range []string{
		`{"account_id":"other","enabled":true,"consent_required":true,"default_duration_minutes":30,"max_duration_minutes":60}`,
		`{"account_id":"acc-1","enabled":true,"consent_required":true,"default_duration_minutes":30,"max_duration_minutes":90}`,
		`{"account_id":"acc-1","enabled":true,"consent_required":true,"default_duration_minutes":0,"max_duration_minutes":60}`,
		`{"account_id":"acc-1","enabled":true,"consent_required":true,"default_duration_minutes":30,"max_duration_minutes":60,"takeover_max_minutes":16}`,
		`{"account_id":"acc-1","enabled":true,"consent_required":true,"default_duration_minutes":30,"max_duration_minutes":60,"takeover_max_minutes":-1}`,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) }))
		_, err := (&infrastructure.AccountLookupHTTPClient{BaseURL: srv.URL}).GetShadowPolicy(context.Background(), "acc-1")
		srv.Close()
		if err == nil {
			t.Fatalf("accepted invalid policy response %s", body)
		}
	}
}

// ADR-0228 § 10: the Broker opens a session under the policy the Vault says, and none is not the
// same as nothing said.
func TestAccountLookup_GetCommandPolicyIsReadOrRefused(t *testing.T) {
	read := func(status int, body string) (commandpolicy.Policy, error) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/vault/v1/accounts/account-1" {
				t.Errorf("asked %s", r.URL.Path)
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}))
		defer srv.Close()
		return (&infrastructure.AccountLookupHTTPClient{BaseURL: srv.URL}).GetCommandPolicy(context.Background(), "account-1")
	}
	if p, err := read(http.StatusOK, `{"commandPolicy":{"default":"allow","rules":[]}}`); err != nil || !p.Empty() {
		t.Fatalf("empty policy: %+v, %v", p, err)
	}
	p, err := read(http.StatusOK, `{"commandPolicy":{"default":"deny","rules":[{"program":"systemctl","words":["status"],"outcome":"allow"}]}}`)
	if err != nil || p.Default != commandpolicy.Deny || len(p.Rules) != 1 || p.Rules[0].Words[0] != "status" {
		t.Fatalf("%+v, %v", p, err)
	}
	for name, body := range map[string]string{
		"a Vault that does not know the policy": `{"id":"account-1"}`,
		"null":                                  `{"commandPolicy":null}`,
		"an outcome not enforced here":          `{"commandPolicy":{"default":"allow","rules":[{"program":"rm","words":[],"outcome":"review"}]}}`,
		"not JSON":                              `{`,
	} {
		if p, err := read(http.StatusOK, body); err == nil {
			t.Errorf("%s: read as %+v", name, p)
		}
	}
	if _, err := read(http.StatusServiceUnavailable, `{"commandPolicy":{"default":"allow","rules":[]}}`); err == nil {
		t.Error("a Vault that is down was read")
	}
}
