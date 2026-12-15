package infrastructure_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/openbastion/openbastion/pkg/sshtunnel"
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
