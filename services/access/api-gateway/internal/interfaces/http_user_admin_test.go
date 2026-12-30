package interfaces_test

// ADR-0229 §3 to §5 at the Gateway: each gesture has its right, each role its own, and who acts is the
// token's. The Authentication Service here records what it was asked, so that a refusal is one that
// never reached it.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/api-gateway/internal/application"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/interfaces"
)

type usersWorld struct {
	mu        sync.Mutex
	rights    map[string]bool // "action resource"
	asked     []string        // the same, in the order asked
	written   []string        // "METHOD path body" of what changes something
	answers   map[string]string
	others    map[string]string // other internal routes, by path
	read      []string          // the paths and queries of the GETs
	status    int               // of the writes
	header    http.Header
	audits    []map[string]any
	auditDown bool
	gw        http.Handler
}

const bobAccount = `{"id":"user_bob","username":"bob","display_name":"Bob","identity_source":"local","identity_provider":"","roles":["dba","platform-admin"],"state":"active","disabled_at":null,"revision":"r1"}`

func users(t *testing.T, budget int) *usersWorld {
	t.Helper()
	w := &usersWorld{rights: map[string]bool{}, status: 200, header: http.Header{"Cache-Control": {"no-store"}}, answers: map[string]string{
		"GET /user_bob": bobAccount, "GET /user_op": strings.ReplaceAll(bobAccount, "bob", "op"),
		"POST /search":                   `{"page":1,"page_size":50,"total":1,"accounts":[` + bobAccount + `]}`,
		"POST ":                          `{"account":` + bobAccount + `,"activation_code":"the-code","activation_code_expires_at":"2026-12-25T10:00:00Z"}`,
		"POST /user_bob/activation-code": `{"activation_code":"the-code","activation_code_expires_at":"2026-12-25T10:00:00Z"}`,
		"POST /user_bob/roles":           bobAccount, "POST /user_bob/enable": bobAccount, "POST /user_bob/disable": bobAccount,
	}}
	auth := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/v1/verify" {
			_ = json.NewEncoder(rw).Encode(map[string]any{"userId": "user_op", "username": "op", "roles": []string{"admins"}})
			return
		}
		body, _ := io.ReadAll(r.Body)
		w.mu.Lock()
		defer w.mu.Unlock()
		if r.Method == http.MethodGet {
			w.read = append(w.read, r.URL.String())
		}
		if answer, known := w.others[r.URL.Path]; known {
			rw.Header().Set("Cache-Control", "no-store")
			_, _ = rw.Write([]byte(answer))
			return
		}
		path, ok := strings.CutPrefix(r.URL.Path, "/auth/v1/internal/accounts")
		answer, known := w.answers[r.Method+" "+path]
		if !ok || !known {
			http.Error(rw, "no_such_account", http.StatusNotFound)
			return
		}
		status := 200
		if r.Method == http.MethodPost && path != "/search" {
			w.written = append(w.written, path+" "+string(body))
			status = w.status
		}
		for k, v := range w.header {
			rw.Header()[k] = v
		}
		rw.WriteHeader(status)
		_, _ = rw.Write([]byte(answer))
	}))
	authz := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		var in struct {
			ActorRoles []string `json:"actor_roles"`
			Queries    []struct{ Resource, Action string }
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		w.mu.Lock()
		defer w.mu.Unlock()
		if !reflect.DeepEqual(in.ActorRoles, []string{"admins"}) || r.URL.Path != "/authz/v1/capabilities" {
			t.Errorf("%s asked for %v", r.URL.Path, in.ActorRoles)
		}
		if w.rights == nil {
			http.Error(rw, "down", http.StatusInternalServerError)
			return
		}
		if len(in.Queries) > 100 {
			http.Error(rw, "too many", http.StatusBadRequest)
			return
		}
		out := make([]bool, len(in.Queries))
		for i, q := range in.Queries {
			w.asked = append(w.asked, q.Action+" "+q.Resource)
			out[i] = w.rights[q.Action+" "+q.Resource]
		}
		_ = json.NewEncoder(rw).Encode(map[string]any{"allowed": out})
	}))
	audit := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		var e map[string]any
		_ = json.NewDecoder(r.Body).Decode(&e)
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.auditDown {
			http.Error(rw, "down", http.StatusServiceUnavailable)
			return
		}
		w.audits = append(w.audits, e)
		_, _ = rw.Write([]byte(`{"event_id":"e"}`))
	}))
	t.Cleanup(func() { auth.Close(); authz.Close(); audit.Close() })
	w.gw = interfaces.NewGatewayServer(&infrastructure.AuthenticationHTTPClient{BaseURL: auth.URL},
		application.NewRateLimiter(1000, time.Minute), application.NewRateLimiter(1000, time.Minute), auth.URL, "", "", authz.URL, "").
		WithSessionActionLimiter(application.NewRateLimiter(budget, time.Minute)).
		WithHTTPClient(http.DefaultClient).WithAuditServiceURL(audit.URL).Routes()
	return w
}

func (w *usersWorld) allow(rights ...string) {
	for _, r := range rights {
		w.rights[r] = true
	}
}

func (w *usersWorld) do(method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer t")
	rec := httptest.NewRecorder()
	w.gw.ServeHTTP(rec, r)
	return rec
}

func (w *usersWorld) want(t *testing.T, rec *httptest.ResponseRecorder, status int, word string) {
	t.Helper()
	if rec.Code != status || !strings.Contains(rec.Body.String(), word) {
		t.Fatalf("%d %q, want %d %q", rec.Code, rec.Body, status, word)
	}
}

const (
	onUsers   = " directory:user-admin"
	assign    = "directory:role:assign directory:role:"
	asChange  = `{"revision":"r1","reason":"left the company"}`
	asNewUser = `{"username":"carol","displayName":"Carol","roles":["dba","ops"],"reason":"joined the team"}`
)

// userRoutes are every gesture, with the rights it needs: one missing refuses it.
var userRoutes = []struct {
	method, path, body string
	rights             []string
	upstream           string
	status             int
}{
	{"GET", "/directory/users/search?q=bo&state=active&page=1", "", []string{"directory:user:read" + onUsers}, "", 200},
	{"GET", "/directory/users/user_bob", "", []string{"directory:user:read" + onUsers}, "", 200},
	{"POST", "/directory/users", asNewUser, []string{"directory:user:create" + onUsers, assign + "dba", assign + "ops"},
		` {"actor_user_id":"user_op","username":"carol","display_name":"Carol","roles":["dba","ops"],"reason":"joined the team","proof":null}`, 201},
	{"PUT", "/directory/users/user_bob/roles", `{"revision":"r1","reason":"left the company","roles":["dba","ops"]}`,
		[]string{"directory:user:update" + onUsers, assign + "ops", assign + "platform-admin"},
		`/user_bob/roles {"actor_user_id":"user_op","revision":"r1","reason":"left the company","roles":["dba","ops"],"proof":null}`, 200},
	{"POST", "/directory/users/user_bob/disable", asChange, []string{"directory:user:disable" + onUsers},
		`/user_bob/disable {"actor_user_id":"user_op","revision":"r1","reason":"left the company","proof":null}`, 200},
	{"POST", "/directory/users/user_bob/enable", asChange, []string{"directory:user:enable" + onUsers, assign + "dba", assign + "platform-admin"},
		`/user_bob/enable {"actor_user_id":"user_op","revision":"r1","reason":"left the company","proof":null}`, 200},
	{"POST", "/directory/users/user_bob/activation-code", asChange, []string{"directory:user:reset" + onUsers, assign + "dba", assign + "platform-admin"},
		`/user_bob/activation-code {"actor_user_id":"user_op","revision":"r1","reason":"left the company","proof":null}`, 200},
}

func TestUserAdmin_EachGestureNeedsItsRight_AndThatOfEachRole(t *testing.T) {
	for _, c := range userRoutes {
		t.Run(c.method+" "+c.path, func(t *testing.T) {
			for missing := range c.rights {
				w := users(t, 100)
				w.allow(c.rights...)
				delete(w.rights, c.rights[missing])
				rec := w.do(c.method, c.path, c.body)
				if missing == 0 {
					w.want(t, rec, 403, "forbidden")
				} else {
					w.want(t, rec, 403, "role_not_assignable")
				}
				if len(w.written) != 0 {
					t.Fatalf("without %s: %v", c.rights[missing], w.written)
				}
				if c.method != "GET" && (len(w.audits) != 1 || w.audits[0]["action"] != "directory.user_change_refused" || w.audits[0]["success"] == true || w.audits[0]["actor_id"] != "user_op") {
					t.Fatalf("without %s: %v", c.rights[missing], w.audits)
				}
			}
			w := users(t, 100)
			w.allow(c.rights...)
			rec := w.do(c.method, c.path, c.body)
			w.want(t, rec, c.status, "")
			if !reflect.DeepEqual(w.asked, c.rights) {
				t.Fatalf("asked %v, want %v", w.asked, c.rights)
			}
			if c.upstream != "" && !reflect.DeepEqual(w.written, []string{c.upstream}) {
				t.Fatalf("sent %v", w.written)
			}
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("may be stored")
			}
			w.rights = nil
			w.written = nil
			w.want(t, w.do(c.method, c.path, c.body), 503, "authorization unavailable")
			if len(w.written) != 0 {
				t.Fatalf("Authorization down: %v", w.written)
			}
		})
	}
}

// The right is asked first: without it, an account that exists and one that does not are the same.
func TestUserAdmin_WithoutTheRight_NobodyLearnsWhoExists(t *testing.T) {
	w := users(t, 100)
	for _, c := range userRoutes {
		if !strings.Contains(c.path, "user_bob") {
			continue
		}
		a, b := w.do(c.method, c.path, c.body), w.do(c.method, strings.Replace(c.path, "user_bob", "nobody", 1), c.body)
		if a.Code != 403 || b.Code != 403 || a.Body.String() != b.Body.String() {
			t.Errorf("%s: %d %q, %d %q", c.path, a.Code, a.Body, b.Code, b.Body)
		}
	}
}

func TestUserAdmin_NobodyActsOnThemselves_NorOnAnotherState_NorInAnotherName(t *testing.T) {
	w := users(t, 100)
	for _, c := range userRoutes {
		w.allow(c.rights...)
	}
	for _, c := range userRoutes {
		if c.method == "GET" {
			continue
		}
		for _, field := range []string{`"actor_user_id":"user_eve",`, `"actorUserId":"user_eve",`, `"source":"local",`} {
			w.want(t, w.do(c.method, c.path, "{"+field+c.body[1:]), 400, "")
		}
		w.want(t, w.do(c.method, c.path, c.body+c.body), 400, "")
		if c.path == "/directory/users" {
			continue
		}
		w.want(t, w.do(c.method, strings.Replace(c.path, "user_bob", "user_op", 1), c.body), 403, "own_account")
		w.want(t, w.do(c.method, strings.Replace(c.path, "user_bob", "nobody", 1), c.body), 404, "no_such_account")
		w.want(t, w.do(c.method, c.path, strings.Replace(c.body, "r1", "r0", 1)), 409, "account_changed")
		w.want(t, w.do(c.method, c.path, strings.Replace(c.body, "r1", "", 1)), 400, "")
		w.want(t, w.do("DELETE", c.path, c.body), 405, "")
	}
	w.want(t, w.do("POST", "/directory/users/user_bob/disable", `{"revision":"r1","reason":"left the company","roles":[]}`), 400, "")
	w.want(t, w.do("PUT", "/directory/users/user_bob/roles", asChange), 400, "")
	w.want(t, w.do("POST", "/directory/users", `{"username":"carol","displayName":"Carol","reason":"joined the team"}`), 400, "")
	for _, path := range []string{"/directory/users/user_bob/password", "/directory/users/user_bob/roles/x", "/directory/users/", "/directory/users/a%2Fb"} {
		w.want(t, w.do("POST", path, asChange), 404, "")
	}
	for _, q := range []string{"?q=a&q=b", "?page=0", "?page=x", "?state=gone", "?q=", "?other=1", "?q=" + strings.Repeat("a", 129), "?q=%zz"} {
		w.want(t, w.do("GET", "/directory/users/search"+q, ""), 400, "")
	}
	if len(w.written) != 0 {
		t.Fatalf("%v", w.written)
	}
}

func TestUserAdmin_ALongListOfRolesIsAskedWhole(t *testing.T) {
	w := users(t, 100)
	w.allow("directory:user:create" + onUsers)
	roles := make([]string, 130)
	for i := range roles {
		roles[i] = fmt.Sprint("r", i)
		w.allow(assign + roles[i])
	}
	raw, _ := json.Marshal(roles)
	body := strings.Replace(asNewUser, `["dba","ops"]`, string(raw), 1)
	delete(w.rights, assign+"r129")
	w.want(t, w.do("POST", "/directory/users", body), 403, "role_not_assignable")
	w.allow(assign + "r129")
	w.want(t, w.do("POST", "/directory/users", body), 201, "the-code") // the Authentication Service bounds the list
}

func TestUserAdmin_TheProofIsAskedByA428_AndRelayedAsItIs(t *testing.T) {
	w := users(t, 100)
	w.allow("directory:user:reset"+onUsers, assign+"dba", assign+"platform-admin")
	const path = "/directory/users/user_bob/activation-code"
	w.status, w.answers["POST /user_bob/activation-code"] = 428, `{"challenge":"ch","expires_in":120,"factors":["webauthn"],"webauthn":{"publicKey":{}}}`
	rec := w.do("POST", path, asChange)
	if rec.Code != 428 || strings.TrimSpace(rec.Body.String()) != `{"challenge":"ch","expiresIn":120,"factors":["webauthn"],"webauthn":{"publicKey":{}}}` {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	w.written = nil
	w.status, w.answers["POST /user_bob/activation-code"] = 200, `{"activation_code":"the-code","activation_code_expires_at":"2026-12-25T10:00:00Z"}`
	rec = w.do("POST", path, asChange[:len(asChange)-1]+`,"proof":{"challenge":"ch","factor":"webauthn","webauthn":{"id":"k"}}}`)
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"activationCode":"the-code","expiresAt":"2026-12-25T10:00:00Z"}` {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if len(w.written) != 1 || !strings.Contains(w.written[0], `"proof":{"challenge":"ch","factor":"webauthn","webauthn":{"id":"k"}}`) {
		t.Fatalf("%v", w.written)
	}
}

func TestUserAdmin_WhatTheAuthenticationServiceAnswers(t *testing.T) {
	w := users(t, 1000)
	w.allow("directory:user:disable" + onUsers)
	const path, up = "/directory/users/user_bob/disable", "POST /user_bob/disable"
	for _, c := range []struct {
		status int
		answer string
		want   int
		word   string
	}{
		{409, "account_changed", 409, "account_changed"},
		{403, "second_factor_refused", 403, "second_factor_refused"},
		{400, "the reason must have 10 characters", 400, "the reason must have 10 characters"},
		{401, "caller refused", 503, "users unavailable"}, // never a 401: it would read as the token's
		{403, "caller not allowed", 503, "users unavailable"},
		{409, "own_account", 503, "users unavailable"},
		{500, "pq: secret detail", 503, "users unavailable"},
		{200, `{"id":"user_bob"}`, 503, "users unavailable"},
		{200, strings.Replace(bobAccount, "user_bob", "user_eve", 1), 503, "users unavailable"},
		{200, strings.Replace(bobAccount, `"id"`, `"password_hash":"x","id"`, 1), 503, "users unavailable"},
		{428, `{}`, 503, "users unavailable"},
		{429, "{}", 503, "users unavailable"},
	} {
		w.status, w.answers[up] = c.status, c.answer
		rec := w.do("POST", path, asChange)
		if rec.Code != c.want || strings.TrimSpace(rec.Body.String()) != c.word {
			t.Errorf("%d %q: %d %q", c.status, c.answer, rec.Code, rec.Body)
		}
	}
	w.status, w.answers[up], w.header = 200, bobAccount, http.Header{}
	if rec := w.do("POST", path, asChange); rec.Code != 503 {
		t.Errorf("an answer that may be stored: %d", rec.Code)
	}
	w.header, w.answers["GET /user_bob"] = http.Header{"Cache-Control": {"no-store"}}, strings.Replace(bobAccount, "user_bob", "user_eve", 1)
	if rec := w.do("POST", path, asChange); rec.Code != 503 {
		t.Errorf("another account read: %d", rec.Code)
	}
	w.answers["GET /user_bob"], w.answers[up] = bobAccount, "{}"
	w.status, w.header = 429, http.Header{"Retry-After": {"90"}, "Cache-Control": {"no-store"}}
	if rec := w.do("POST", path, asChange); rec.Code != 429 || rec.Header().Get("Retry-After") != "90" {
		t.Errorf("%d %v", rec.Code, rec.Header())
	}
}

// §10: the audit down does not keep an access open; §3: a write takes a token of the action budget.
func TestUserAdmin_DisablingDoesNotWaitForTheAudit_AndIsWithinTheBudget(t *testing.T) {
	w := users(t, 1)
	w.auditDown = true
	w.allow("directory:user:disable"+onUsers, "directory:user:read"+onUsers)
	w.want(t, w.do("GET", "/directory/users/user_bob", ""), 200, `"identitySource":"local"`)
	w.want(t, w.do("POST", "/directory/users/user_bob/disable", asChange), 200, "")
	w.want(t, w.do("POST", "/directory/users/user_bob/disable", asChange), 429, "")
	w.want(t, w.do("POST", "/directory/users", asNewUser), 429, "")
	w.want(t, w.do("GET", "/directory/users/user_bob", ""), 200, "")
	if len(w.written) != 1 {
		t.Fatalf("%v", w.written)
	}
}
