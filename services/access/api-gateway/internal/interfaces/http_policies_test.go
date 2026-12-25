package interfaces_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/api-gateway/internal/application"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/interfaces"
)

// ADR-0225 at the Gateway: who asks is the token's, the roles of an account are the directory's, and
// what is not of a route is refused before anything is asked.
func TestPolicyReadings(t *testing.T) {
	var asked, answer string
	status, mayReadUsers, account := 200, true, bobAccount
	auth := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth/v1/verify":
			_ = json.NewEncoder(rw).Encode(map[string]any{"userId": "user_op", "username": "op", "roles": []string{"admins"}})
		case "/auth/v1/internal/accounts/user_bob":
			rw.Header().Set("Cache-Control", "no-store")
			_, _ = rw.Write([]byte(account))
		default:
			http.Error(rw, "no_such_account", http.StatusNotFound)
		}
	}))
	defer auth.Close()
	authz := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path == "/authz/v1/capabilities" {
			if !strings.Contains(string(body), `"directory:user:read"`) {
				t.Errorf("asked for %s", body)
			}
			_ = json.NewEncoder(rw).Encode(map[string]any{"allowed": []bool{mayReadUsers}})
			return
		}
		asked = strings.TrimPrefix(r.URL.Path, "/authz/v1/policies/") + " " + string(body)
		if status != 200 {
			http.Error(rw, "the reason", status)
			return
		}
		_, _ = rw.Write([]byte(answer))
	}))
	defer authz.Close()
	gw := interfaces.NewGatewayServer(&infrastructure.AuthenticationHTTPClient{BaseURL: auth.URL},
		application.NewRateLimiter(1000, time.Minute), application.NewRateLimiter(1000, time.Minute), auth.URL, "", "", authz.URL, "").
		WithSessionActionLimiter(application.NewRateLimiter(1000, time.Minute)).
		WithHTTPClient(http.DefaultClient).Routes()
	call := func(method, path, body string) (int, string) {
		t.Helper()
		asked = ""
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer t")
		rec := httptest.NewRecorder()
		gw.ServeHTTP(rec, req)
		if rec.Code != 405 && rec.Header().Get("Cache-Control") != "no-store" && asked != "" {
			t.Errorf("%s %s: may be kept", method, path)
		}
		return rec.Code, strings.TrimSpace(rec.Body.String())
	}
	const who = `{"actorId":"user_op","actorRoles":["admins"],`
	answer = `{"allowed":true}`
	for _, tc := range []struct {
		method, path, body string
		status             int
		asked, says        string
	}{
		{"GET", "/policies", "", 200, `list ` + who + `"role":"","effect":"","page":1,"pageSize":50}`, `{"allowed":true}`},
		{"GET", "/policies?page=2&pageSize=100&role=dba&effect=deny", "", 200, `list ` + who + `"role":"dba","effect":"deny","page":2,"pageSize":100}`, ""},
		{"GET", "/policies?name=x", "", 400, "", "only page"},
		{"GET", "/policies?role=a&role=b", "", 400, "", "only page"},
		{"GET", "/policies?role=", "", 400, "", "only page"},
		{"GET", "/policies?page=x", "", 400, "", "only page"},
		{"GET", "/policies?page=1;role=b", "", 400, "", "only page"},
		{"DELETE", "/policies", "", 405, "", ""},
		{"GET", "/policies/explain", "", 405, "", ""},
		{"GET", "/policies/simulate", "", 405, "", ""},
		{"POST", "/policies/explain", `{"roles":["dba"],"resource":"r","action":"a"}`, 200, `explain ` + who + `"userId":"","roles":["dba"],"resource":"r","action":"a"}`, `{"allowed":true}`},
		{"POST", "/policies/explain", `{"userId":"user_bob","resource":"r","action":"a"}`, 200, `explain ` + who + `"userId":"user_bob","roles":["dba","platform-admin"],"resource":"r","action":"a"}`,
			`{"allowed":true,"userActive":true,"userId":"user_bob"}`},
		{"POST", "/policies/explain", `{"userId":"user_none","resource":"r","action":"a"}`, 404, "", "no_such_account"},
		{"POST", "/policies/explain", `{"userId":"../x","resource":"r","action":"a"}`, 400, "", "either"},
		{"POST", "/policies/explain", `{"resource":"r","action":"a"}`, 400, "", "either"},
		{"POST", "/policies/explain", `{"userId":"user_bob","roles":["dba"],"resource":"r","action":"a"}`, 400, "", "either"},
		{"POST", "/policies/explain", `{"roles":["dba"],"resource":"r","action":"a","actorId":"boss"}`, 400, "", "not of this route"},
		{"POST", "/policies/explain", `{"roles":["dba"],"resource":"` + strings.Repeat("r", 64<<10) + `","action":"a"}`, 400, "", "cannot be read"},
		{"POST", "/policies/explain?x=1", `{"roles":["dba"],"resource":"r","action":"a"}`, 400, "", ""},
		{"POST", "/policies/simulate", `{"policy":{"name":"n"},"questions":[{"roles":["x"]}]}`, 200, `simulate ` + who + `"policy":{"name":"n"},"questions":[{"roles":["x"]}]}`, ""},
		{"POST", "/policies/simulate", `{"policy":{"name":"n"}}`, 200, `simulate ` + who + `"policy":{"name":"n"}}`, ""},
		{"POST", "/policies/simulate", `{"questions":[]}`, 400, "", "either policy or withdraw"},
		{"POST", "/policies/simulate", `{"withdraw":"p1","questions":[]}`, 200, `simulate ` + who + `"withdraw":"p1","questions":[]}`, ""},
		{"POST", "/policies/simulate", `{"withdraw":"p1","policy":{}}`, 400, "", "either policy or withdraw"},
		{"POST", "/policies/policy_1/withdraw", `{"reason":"it is over"}`, 200, `policy_1/withdraw ` + who + `"reason":"it is over"}`, `{"allowed":true}`},
		{"POST", "/policies/policy_1/withdraw", `{"reason":"it is over","proof":{"challenge":"c","factor":"totp","code":"1"}}`, 200,
			`policy_1/withdraw ` + who + `"reason":"it is over","proof":{"challenge":"c","factor":"totp","code":"1"}}`, ""},
		{"POST", "/policies/policy_1/withdraw", `{"reason":"it is over","actorId":"boss"}`, 400, "", "not of this route"},
		{"POST", "/policies/policy_1/withdraw", `{"reason":"it is over","ACTORROLES":["boss"]}`, 400, "", "not of this route"},
		{"POST", "/policies/policy_1/withdraw?x=1", `{"reason":"it is over"}`, 400, "", ""},
		{"POST", "/policies/a%2Fb/withdraw", `{"reason":"it is over"}`, 404, "", ""},
		{"GET", "/policies/policy_1/withdraw", "", 405, "", ""},
		{"DELETE", "/policies/policy_1", "", 404, "", ""},
		{"POST", "/policies/simulate", `{"policy":{},"actorRoles":["boss"]}`, 400, "", "not of this route"},
	} {
		got, says := call(tc.method, tc.path, tc.body)
		if got != tc.status || asked != tc.asked || !strings.Contains(says, tc.says) {
			t.Errorf("%s %s %.80s: %d %.200s, asked %.300s", tc.method, tc.path, tc.body, got, says, asked)
		}
	}

	const aboutBob = `{"userId":"user_bob","resource":"r","action":"a"}`
	account = strings.Replace(strings.Replace(bobAccount, `"active"`, `"disabled"`, 1), `"disabled_at":null`, `"disabled_at":"2026-12-24T10:00:00Z"`, 1)
	if got, says := call("POST", "/policies/explain", aboutBob); got != 200 || !strings.Contains(says, `"userActive":false`) {
		t.Errorf("a disabled account: %d %s", got, says)
	}
	mayReadUsers = false
	if got, _ := call("POST", "/policies/explain", aboutBob); got != 403 || asked != "" {
		t.Errorf("without the right to read accounts: %d, asked %s", got, asked)
	}
	for _, s := range [][2]int{{403, 403}, {404, 404}, {409, 409}, {428, 428}, {429, 429}, {500, 503}} {
		status = s[0]
		if got, says := call("POST", "/policies/policy_1/withdraw", `{"reason":"it is over"}`); got != s[1] || (s[1] < 500) != strings.Contains(says, "the reason") {
			t.Errorf("a withdrawal, upstream %d: %d %s", s[0], got, says)
		}
	}
	for _, s := range [][2]int{{403, 403}, {400, 400}, {503, 503}, {500, 503}} {
		status = s[0]
		if got, says := call("GET", "/policies", ""); got != s[1] || (s[1] < 500) != strings.Contains(says, "the reason") {
			t.Errorf("upstream %d: %d %s", s[0], got, says)
		}
	}
	status = 200
	for _, answer = range []string{"", "null", "[]", `{"a":`} {
		if got, _ := call("GET", "/policies", ""); got != 503 {
			t.Errorf("upstream %q: %d", answer, got)
		}
	}
}

// Each withdrawal is one of the user's costly gestures: past the budget it does not leave the Gateway.
func TestWithdrawPolicy_IsBudgeted(t *testing.T) {
	sent := 0
	up := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/v1/verify" {
			_ = json.NewEncoder(rw).Encode(map[string]any{"userId": "user_op", "username": "op", "roles": []string{"admins"}})
			return
		}
		sent++
		_, _ = rw.Write([]byte(`{}`))
	}))
	defer up.Close()
	gw := interfaces.NewGatewayServer(&infrastructure.AuthenticationHTTPClient{BaseURL: up.URL},
		application.NewRateLimiter(1000, time.Minute), application.NewRateLimiter(1000, time.Minute), up.URL, "", "", up.URL, "").
		WithSessionActionLimiter(application.NewRateLimiter(1, time.Hour)).WithHTTPClient(http.DefaultClient).Routes()
	for i, want := range []int{200, 429} {
		req := httptest.NewRequest(http.MethodPost, "/policies/p1/withdraw", strings.NewReader(`{"reason":"it is over"}`))
		req.Header.Set("Authorization", "Bearer t")
		rec := httptest.NewRecorder()
		gw.ServeHTTP(rec, req)
		if rec.Code != want || sent != 1 {
			t.Fatalf("withdrawal %d: %d, %d sent", i+1, rec.Code, sent)
		}
	}
}

// A change of the policies may be in the audit already, its proof spent: it is finished without its client.
func TestPolicyChange_IsFinishedWhenItsClientGoesAway(t *testing.T) {
	var leave context.CancelFunc
	finished := false
	up := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/v1/verify" {
			_ = json.NewEncoder(rw).Encode(map[string]any{"userId": "user_op", "username": "op", "roles": []string{"admins"}})
			return
		}
		_, _ = io.Copy(io.Discard, r.Body) // the server sees its client leave once the body is read
		leave()
		select {
		case <-r.Context().Done():
		case <-time.After(300 * time.Millisecond):
			finished = true
		}
		_, _ = rw.Write([]byte(`{}`))
	}))
	defer up.Close()
	gw := interfaces.NewGatewayServer(&infrastructure.AuthenticationHTTPClient{BaseURL: up.URL},
		application.NewRateLimiter(1000, time.Minute), application.NewRateLimiter(1000, time.Minute), up.URL, "", "", up.URL, "").
		WithSessionActionLimiter(application.NewRateLimiter(10, time.Hour)).WithHTTPClient(http.DefaultClient).Routes()
	for path, body := range map[string]string{"/policies": `{"name":"n"}`, "/policies/p1/withdraw": `{"reason":"it is over"}`} {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		leave = cancel
		finished = false
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)).WithContext(ctx)
		req.Header.Set("Authorization", "Bearer t")
		rec := httptest.NewRecorder()
		gw.ServeHTTP(rec, req)
		if !finished || rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: finished %v, %d %q", path, finished, rec.Code, rec.Header().Get("Cache-Control"))
		}
	}
}
