package interfaces_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// ADR-0250: who administers the sites is the verified user, and an account names a site that exists.
func TestSites_AreForwardedUnderTheVerifiedIdentity(t *testing.T) {
	const token = "tok-admin"
	authSrv := newFakeTokenVerifierServer(t, token, "user_admin", "admin1", []string{"vault-admin"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	var got, onboarded *http.Request
	var body map[string]any
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, body = r, nil
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch r.URL.EscapedPath() {
		case "/agents/v1/sites/paris":
			w.WriteHeader(http.StatusNoContent)
		case "/agents/v1/sites/broken":
			w.WriteHeader(http.StatusInternalServerError)
		case "/agents/v1/sites":
			w.WriteHeader(http.StatusCreated)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer control.Close()
	vault := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { onboarded = r; w.WriteHeader(http.StatusCreated) }))
	defer vault.Close()
	gateway := newTestGateway(t, authSrv.URL, broker.srv.URL, vault.URL, "")
	call := func(method, path, sent, bearer string) *httptest.ResponseRecorder {
		got, body, onboarded = nil, nil, nil
		req := httptest.NewRequest(method, path, strings.NewReader(sent))
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		rec := httptest.NewRecorder()
		gateway.Routes().ServeHTTP(rec, req)
		return rec
	}

	// Without Agent Control there is no site, and an account cannot name one.
	for _, r := range [][3]string{{"GET", "/sites", ""}, {"POST", "/sites", `{"name":"paris"}`}, {"POST", "/sites/paris/agents/a1/revocation", ""}, {"POST", "/vault/accounts", `{"id":"a","site":"paris"}`}} {
		if rec := call(r[0], r[1], r[2], token); rec.Code != http.StatusNotImplemented || onboarded != nil {
			t.Errorf("%s %s without Agent Control: %d", r[0], r[1], rec.Code)
		}
	}
	gateway.WithAgentControlURL(control.URL)

	call("GET", "/sites?actorRoles=root", "", token)
	if got == nil || got.URL.Path != "/agents/v1/sites" || got.URL.Query().Encode() != "actorRoles=vault-admin" {
		t.Fatalf("%+v", got)
	}
	for path, sent := range map[string]string{"/sites": `{"name":"paris","actorId":"somebody","actorRoles":["root"]}`, "/sites/paris/agents": `{"name":"a1","actorId":"x"}`,
		"/sites/paris/agents/a1/enrollment": "", "/sites/paris/agents/a1/revocation": ""} {
		rec := call("POST", path, sent, token)
		if got == nil || got.URL.Path != "/agents/v1"+path || body["actorId"] != "user_admin" || len(body["actorRoles"].([]any)) != 1 || body["actorRoles"].([]any)[0] != "vault-admin" {
			t.Fatalf("%s: %+v %v", path, got, body)
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: an answer that may hold a token can be cached", path)
		}
	}
	for _, tc := range []struct {
		method, path, body, bearer string
		want                       int
	}{
		{"DELETE", "/sites", "", token, 405}, {"GET", "/sites/paris/agents", "", token, 405}, {"POST", "/sites/paris/agents/a1/other", "{}", token, 404},
		{"POST", "/agents/v1/tunnels", "{}", token, 404}, {"GET", "/sites", "", "", 401}, {"POST", "/sites/paris/agents/a1/revocation", "", "", 401},
		{"POST", "/sites", `{"name":"` + strings.Repeat("a", 20<<10) + `"}`, token, 400},
	} {
		if rec := call(tc.method, tc.path, tc.body, tc.bearer); rec.Code != tc.want || got != nil {
			t.Errorf("%s %s: %d, want %d; reached Agent Control: %t", tc.method, tc.path, rec.Code, tc.want, got != nil)
		}
	}

	for sent, want := range map[string]int{
		`{"id":"a","site":"paris"}`: 201, `{"id":"a"}`: 201, `{"id":"a","site":""}`: 201,
		`{"id":"a","site":"rome"}`: 400, `{"id":"a","Site":"rome"}`: 400, `{"id":"a","site":"paris","SITE":"rome"}`: 400,
		`{"id":"a","site":"paris/../x"}`: 400, `{"id":"a","site":"broken"}`: 502,
	} {
		if rec := call("POST", "/vault/accounts", sent, token); rec.Code != want || (onboarded != nil) != (want == 201) {
			t.Errorf("%s: %d, want %d; reached the Vault: %t", sent, rec.Code, want, onboarded != nil)
		}
	}
}
