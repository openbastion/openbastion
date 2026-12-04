package interfaces_test

// GET /me/accounts (ADR-0161): the roles are the token's, nothing comes from the client, and only
// the catalogue's own fields are relayed.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/api-gateway/internal/application"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/interfaces"
)

const catalogueBody = `{"accounts":[{"id":"acc_db","name":"db","protocol":"ssh","approvalRequired":true}],"truncated":false}`

func meAccountsGateway(t *testing.T, status int, body string) (http.Handler, *[]string) {
	t.Helper()
	auth := newFakeTokenVerifierServer(t, "good-token", "user-verified", "alice", []string{"dba", "oncall"})
	t.Cleanup(auth.Close)
	var asked []string
	vault := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.URL.String())
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(vault.Close)
	gw := interfaces.NewGatewayServer(&infrastructure.AuthenticationHTTPClient{BaseURL: auth.URL}, application.NewRateLimiter(100, time.Minute), application.NewRateLimiter(100, time.Minute), auth.URL, "", vault.URL, "", "")
	return gw.Routes(), &asked
}

func getMeAccounts(h http.Handler, method, query, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/me/accounts"+query, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestMeAccounts_TheTokensRoles_AndTheCatalogueAsTheVaultDecided(t *testing.T) {
	h, asked := meAccountsGateway(t, http.StatusOK, catalogueBody)
	rec := getMeAccounts(h, http.MethodGet, "", "good-token")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || strings.TrimSpace(rec.Body.String()) != catalogueBody {
		t.Fatalf("%d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	if len(*asked) != 1 || (*asked)[0] != "GET /vault/v1/usable-accounts?actorRoles=dba%2Concall" {
		t.Fatalf("Vault asked %v, want the token's roles and nothing else", *asked)
	}
}

func TestMeAccounts_TakesNothingFromTheClient(t *testing.T) {
	for _, q := range []string{"?actorRoles=platform-admin", "?requestedBy=bob", "?page=2"} {
		h, asked := meAccountsGateway(t, http.StatusOK, catalogueBody)
		if rec := getMeAccounts(h, http.MethodGet, q, "good-token"); rec.Code != http.StatusBadRequest || len(*asked) != 0 {
			t.Errorf("%s: %d, %d Vault call(s); want 400 and none", q, rec.Code, len(*asked))
		}
	}
	h, asked := meAccountsGateway(t, http.StatusOK, catalogueBody)
	if rec := getMeAccounts(h, http.MethodPost, "", "good-token"); rec.Code != http.StatusMethodNotAllowed || len(*asked) != 0 {
		t.Fatalf("POST: %d", rec.Code)
	}
	if rec := getMeAccounts(h, http.MethodGet, "", ""); rec.Code != http.StatusUnauthorized || len(*asked) != 0 {
		t.Fatalf("no token: %d", rec.Code)
	}
}

func TestMeAccounts_FailsClosed_AndRelaysNoOtherField(t *testing.T) {
	for name, tc := range map[string]struct {
		status   int
		body     string
		wantCode int
		wantBody string
	}{
		"a target in the answer":   {http.StatusOK, `{"accounts":[{"id":"a","name":"a","protocol":"ssh","approvalRequired":false,"targetHost":"10.1.2.3:22"}],"truncated":false}`, http.StatusServiceUnavailable, "accounts unavailable"},
		"no list":                  {http.StatusOK, `{"truncated":false}`, http.StatusServiceUnavailable, "accounts unavailable"},
		"not JSON":                 {http.StatusOK, `<html>`, http.StatusServiceUnavailable, "accounts unavailable"},
		"Authorization down":       {http.StatusServiceUnavailable, "dial tcp 10.9.8.3:8083", http.StatusServiceUnavailable, "accounts unavailable"},
		"too many accounts":        {http.StatusUnprocessableEntity, "x", http.StatusUnprocessableEntity, "too_many_accounts"},
		"the Vault refuses a role": {http.StatusForbidden, "caller refused", http.StatusServiceUnavailable, "accounts unavailable"},
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := meAccountsGateway(t, tc.status, tc.body)
			rec := getMeAccounts(h, http.MethodGet, "", "good-token")
			if rec.Code != tc.wantCode || strings.TrimSpace(rec.Body.String()) != tc.wantBody {
				t.Fatalf("%d %q, want %d %q", rec.Code, rec.Body, tc.wantCode, tc.wantBody)
			}
		})
	}
}
