package interfaces_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// ADR-0242: who reads, adopts or sets aside is the verified user, whatever the client says.
func TestTargetDeclarations_AreForwardedUnderTheVerifiedIdentity(t *testing.T) {
	const token = "tok-admin"
	authSrv := newFakeTokenVerifierServer(t, token, "user_admin", "admin1", []string{"vault-admin"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	var got *http.Request
	var body map[string]any
	vault := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, body = r, nil
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte("read it again"))
	}))
	defer vault.Close()
	routes := newTestGateway(t, authSrv.URL, broker.srv.URL, vault.URL, "").Routes()
	call := func(method, path, sent, bearer string) *httptest.ResponseRecorder {
		got, body = nil, nil
		req := httptest.NewRequest(method, path, strings.NewReader(sent))
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		rec := httptest.NewRecorder()
		routes.ServeHTTP(rec, req)
		return rec
	}

	call("GET", "/vault/target-declarations?page=2&status=proposed,refused&actorRoles=root&other=1", "", token)
	if got == nil || got.URL.Path != "/vault/v1/target-declarations" || got.URL.Query().Encode() != "actorRoles=vault-admin&page=2&status=proposed%2Crefused" {
		t.Fatalf("%+v", got)
	}
	for _, decision := range []string{"adoption", "dismissal"} {
		rec := call("POST", "/vault/target-declarations/billing/web/"+decision, `{"digest":"d","actorId":"somebody","actor_roles":["root"]}`, token)
		if got == nil || got.URL.Path != "/vault/v1/target-declarations/billing/web/"+decision || body["digest"] != "d" || body["actorId"] != "user_admin" ||
			len(body) != 3 || body["actorRoles"].([]any)[0] != "vault-admin" {
			t.Fatalf("%s: %+v %v", decision, got, body)
		}
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "read it again") {
			t.Fatalf("%s: the refusal is not said: %d %s", decision, rec.Code, rec.Body)
		}
	}
	for _, tc := range []struct {
		method, path, body, bearer string
		want                       int
	}{
		{"POST", "/vault/target-declarations", "{}", token, 405},
		{"GET", "/vault/target-declarations/billing/web/adoption", "", token, 405},
		{"POST", "/vault/target-declarations/billing/web/other", "{}", token, 404},
		{"PUT", "/vault/declared-targets", "{}", token, 404}, // target-discovery's own route has no public form
		{"POST", "/vault/target-declarations/billing/web/adoption", `{"id":"` + strings.Repeat("a", 70<<10) + `"}`, token, 400},
		{"GET", "/vault/target-declarations", "", "", 401},
		{"POST", "/vault/target-declarations/billing/web/adoption", "{}", "", 401},
	} {
		if rec := call(tc.method, tc.path, tc.body, tc.bearer); rec.Code != tc.want || got != nil {
			t.Fatalf("%s %s: %d, want %d; reached the Vault: %t", tc.method, tc.path, rec.Code, tc.want, got != nil)
		}
	}
	// Each decision writes to the audit: they are charged to the budget of account actions.
	refused := false
	for range 200 {
		if refused = call("POST", "/vault/target-declarations/billing/web/dismissal", `{"digest":"d"}`, token).Code == http.StatusTooManyRequests; refused {
			break
		}
	}
	if !refused {
		t.Fatal("200 decisions in a row")
	}
}
