package infrastructure_test

// The Vault's refusals are read by their stable code, never their text (ADR-0042).

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

// An account that makes one for each session is told whose it is and when it ends (ADR-0240); a request
// that does not say both names neither.
func TestVaultClient_SaysWhoseSessionAndWhenItEnds(t *testing.T) {
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body = string(raw)
		_, _ = w.Write([]byte(`{"scope_token":"t"}`))
	}))
	defer srv.Close()
	client := &infrastructure.VaultAuthorizationHTTPClient{BaseURL: srv.URL}
	request := application.ScopeRequest{SessionID: "s", AccountID: "acc", ProxyServiceID: "database-proxy", TTL: time.Minute}
	const plain = `{"session_id":"s","privileged_account_id":"acc","proxy_service_id":"database-proxy","ttl_seconds":60`
	if _, _, err := client.AuthorizeScope(context.Background(), request); err != nil || body != plain+"}" {
		t.Errorf("%v, sent %s", err, body)
	}
	request.OperatorID, request.SessionEndsAt = "alice", time.Unix(1700000000, 0).UTC()
	if _, _, err := client.AuthorizeScope(context.Background(), request); err != nil || body != plain+`,"operator_id":"alice","session_ends_at":"2023-11-14T22:13:20Z"}` {
		t.Errorf("%v, sent %s", err, body)
	}
}

func TestVaultClient_ReadsTheRefusalCode_NotTheText(t *testing.T) {
	answer := func(status int, body string) error {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Cache-Control") != "no-store" {
				t.Errorf("Cache-Control=%q", r.Header.Get("Cache-Control"))
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}))
		defer srv.Close()
		_, _, err := (&infrastructure.VaultAuthorizationHTTPClient{BaseURL: srv.URL}).AuthorizeScope(context.Background(), application.ScopeRequest{SessionID: "s", AccountID: "acc", ProxyServiceID: "ssh-proxy", TTL: time.Minute})
		return err
	}
	if err := answer(http.StatusConflict, `{"code":"no_pinned_host_key","error":"the account has no pinned host key at 10.1.2.3"}`); !errors.Is(err, domain.ErrAccountNotPinned) {
		t.Fatalf("no_pinned_host_key: %v", err)
	}
	if err := answer(http.StatusConflict, `{"code":"creator_never_given","error":"x"}`); !errors.Is(err, domain.ErrAccountCreator) {
		t.Fatalf("creator_never_given: %v", err)
	}
	if err := answer(http.StatusConflict, `{"code":"session_ended","error":"x"}`); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("session_ended: %v", err)
	}
	if err := answer(http.StatusConflict, `{"code":"no_pinned_tls_pin","error":"the graphical account has no pinned TLS certificate and target domain"}`); !errors.Is(err, domain.ErrAccountTLSNotPinned) {
		t.Fatalf("no_pinned_tls_pin: %v", err)
	}
	for name, c := range map[string]struct {
		status int
		body   string
	}{
		"another 409 code":                      {http.StatusConflict, `{"code":"something_else","error":"x"}`},
		"a 403 with the code":                   {http.StatusForbidden, `{"code":"no_pinned_host_key","error":"x"}`},
		"the code of a creator on wrong status": {http.StatusForbidden, `{"code":"creator_never_given","error":"x"}`},
		"a 409 TLS code on wrong status":        {http.StatusForbidden, `{"code":"no_pinned_tls_pin","error":"x"}`},
		"a text body":                           {http.StatusConflict, "the account has no pinned host key"},
		"a refusal whose text leaks":            {http.StatusForbidden, `{"code":"refused","error":"dial tcp 10.1.2.3:5432"}`},
	} {
		err := answer(c.status, c.body)
		if err == nil || errors.Is(err, domain.ErrAccountNotPinned) || strings.Contains(err.Error(), "10.1.2.3") {
			t.Fatalf("%s: %v", name, err)
		}
	}
}
