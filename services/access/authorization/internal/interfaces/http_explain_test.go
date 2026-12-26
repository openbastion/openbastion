package interfaces_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authorization/internal/application"
	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
	"github.com/openbastion/openbastion/services/access/authorization/internal/infrastructure"
	"github.com/openbastion/openbastion/services/access/authorization/internal/interfaces"
)

// The words of the three answers, as the Gateway relays them (ADR-0225).
func TestReadings_WhatTheClientReads(t *testing.T) {
	s, a := infrastructure.NewInMemoryStore(), &audit{}
	at := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	for _, p := range []domain.Policy{
		{ID: "p1", Name: "read", Role: "admin", ResourcePattern: application.PolicyAdminResource, ActionPattern: "authz:*", Effect: "allow", CreatedBy: "boss", CreatedAt: at},
		{ID: "p2", Name: "stop", Role: "ops", ResourcePattern: "vault:*", ActionPattern: "open", Effect: "deny", CreatedBy: "boss", CreatedAt: at},
	} {
		if err := s.Create(context.Background(), &p, func() error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	routes := interfaces.NewHTTPServer(application.NewAuthorizationService(s, a)).Routes()
	call := func(route, body string) (int, string) {
		rec := httptest.NewRecorder()
		routes.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/authz/v1/policies/"+route, strings.NewReader(body)))
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: may be kept", route)
		}
		return rec.Code, strings.TrimSpace(rec.Body.String())
	}
	const who = `"actorId":"u","actorRoles":["admin"]`
	const p2 = `{"id":"p2","name":"stop","role":"ops","resourcePattern":"vault:*","actionPattern":"open","effect":"deny","createdBy":"boss","createdAt":"2026-12-24T10:00:00Z"}`
	for _, tc := range []struct {
		route, body string
		status      int
		want        string
	}{
		{"list", `{` + who + `,"role":"ops","page":1,"pageSize":50}`, 200, `{"page":1,"pageSize":50,"totalItems":1,"items":[` + p2 + `]}`},
		{"list", `{` + who + `,"role":"none","page":1,"pageSize":50}`, 200, `{"page":1,"pageSize":50,"totalItems":0,"items":[]}`},
		{"list", `{` + who + `,"page":1,"pageSize":500}`, 400, "out of its bounds"},
		{"explain", `{` + who + `,"roles":["ops"],"resource":"vault:x","action":"open"}`, 200,
			`{"allowed":false,"outcome":"denied_by_policy","roles":["ops"],"policies":[{"policy":` + p2 + `,"part":"decides"}],"totalPolicies":1}`},
		{"explain", `{` + who + `,"userId":"usr_1","roles":[],"resource":"vault:x","action":"open"}`, 200, `{"allowed":false,"outcome":"no_policy","roles":[],"policies":[],"totalPolicies":0}`},
		{"explain", `{` + who + `,"roles":["ops"],"resource":"vault:x","action":"open","why":1}`, 400, "not of this route"},
		{"simulate", `{` + who + `,"policy":{"name":"n","role":"ops","resourcePattern":"vault:x","actionPattern":"open","effect":"allow"},"questions":[{"roles":["ops"],"resource":"vault:x","action":"open"}]}`, 200,
			`{"overlaps":{"sameRole":{"policies":[` + p2 + `],"total":1},"otherRoles":{"policies":[],"total":0}},"questions":[{"before":{"allowed":false,"outcome":"denied_by_policy"},"after":{"allowed":false,"outcome":"denied_by_policy"}}]}`},
		{"simulate", `{` + who + `,"policy":{"name":"n","role":"ops","resourcePattern":"vault:x","actionPattern":"open","effect":"deny"}}`, 200,
			`{"redundant":` + p2 + `,"overlaps":{"sameRole":{"policies":[],"total":0},"otherRoles":{"policies":[],"total":0}},"questions":[]}`},
		{"simulate", `{` + who + `,"policy":{"name":"n","role":"ops","resourcePattern":"vault:x","actionPattern":"open","effect":"no"}}`, 200, `{"refusal":"invalid_effect",`},
		{"list", `{"actorId":"u","actorRoles":["ops"],"page":1,"pageSize":50}`, 403, "access denied"},
		{"simulate", `{` + who + `,"withdraw":"p2","questions":[{"roles":["ops"],"resource":"vault:x","action":"open"}]}`, 200,
			`{"overlaps":{"sameRole":{"policies":[],"total":0},"otherRoles":{"policies":[],"total":0}},"questions":[{"before":{"allowed":false,"outcome":"denied_by_policy"},"after":{"allowed":false,"outcome":"no_policy"}}]}`},
		{"simulate", `{` + who + `,"withdraw":"p9"}`, 200, `{"refusal":"not_found",`},
		{"simulate", `{` + who + `,"withdraw":""}`, 400, "identifier"},
		{"simulate", `{` + who + `}`, 400, "either policy or withdraw"},
		{"simulate", `{` + who + `,"withdraw":"p2","policy":{"name":"n"}}`, 400, "either policy or withdraw"},
	} {
		status, got := call(tc.route, tc.body)
		if status != tc.status || !strings.Contains(got, tc.want) || status == 200 && !json.Valid([]byte(got)) {
			t.Errorf("%s %s: %d %s", tc.route, tc.body, status, got)
		}
	}
	a.down = true
	if status, got := call("list", `{`+who+`,"page":1,"pageSize":50}`); status != 503 || strings.Contains(got, "p2") || strings.Contains(got, "10.9.8.2") {
		t.Errorf("without the audit: %d %s", status, got)
	}
}

// proofs answers a withdrawal with err.
type proofs struct {
	err error
	got string
}

func (p *proofs) Prove(_ context.Context, _ domain.Withdrawal, proof []byte) error {
	p.got = string(proof)
	return p.err
}

// The words of a withdrawal, as the Gateway relays them (ADR-0231).
func (p *proofs) ProveCreation(_ context.Context, actorID string, c domain.Policy, proof []byte) error {
	p.got = actorID + " " + c.Name + " " + string(proof)
	return p.err
}

// ADR-0232: the author is asked for a proof by a 428, and what refuses it is one word.
func TestCreatePolicy_WhatTheClientReadsOfTheSecondFactor(t *testing.T) {
	s, asked := infrastructure.NewInMemoryStore(), &proofs{}
	if err := s.Create(context.Background(), &domain.Policy{ID: "p1", Role: "admin", ResourcePattern: application.PolicyAdminResource, ActionPattern: "*", Effect: "allow"}, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	routes := interfaces.NewHTTPServer(application.NewAuthorizationService(s, &audit{}).WithProofs(asked)).Routes()
	step := func(more string, err error, status int, want, sent string) http.Header {
		t.Helper()
		asked.err, asked.got = err, ""
		rec := httptest.NewRecorder()
		routes.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/authz/v1/policies", strings.NewReader(
			`{"name":"n","role":"ops","resourcePattern":"vault:x","actionPattern":"open","effect":"allow","createdBy":"alice","actorId":"usr_a","actorRoles":["admin"]`+more+`}`)))
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != status || !strings.HasPrefix(got, want) || asked.got != sent {
			t.Fatalf("%s: %d %s, asked %q", more, rec.Code, got, asked.got)
		}
		return rec.Header()
	}
	step(`,"proof":null`, &application.ProofRequiredError{Challenge: "c", ExpiresIn: 120, Factors: []string{"totp"}}, 428, `{"challenge":"c","expiresIn":120,"factors":["totp"]}`, "usr_a n ")
	step("", &application.ProofRefusedError{Word: "second_factor_not_enrolled"}, 403, "second_factor_not_enrolled", "usr_a n ")
	if h := step("", &application.ProofLockedError{RetryAfter: 1500 * time.Millisecond}, 429, "second_factor_locked", "usr_a n "); h.Get("Retry-After") != "2" {
		t.Fatalf("Retry-After %q", h.Get("Retry-After"))
	}
	step("", errors.New("dial 10.9.8.2"), 503, "the policy was not created: a dependency is unavailable", "usr_a n ")
	step(`,"proof":{"code":"1"}`, nil, 201, `{"id":"`, `usr_a n {"code":"1"}`)
}

func TestWithdraw_WhatTheClientReads(t *testing.T) {
	s, a, asked := infrastructure.NewInMemoryStore(), &audit{}, &proofs{}
	for _, p := range []domain.Policy{
		{ID: "p1", Name: "all", Role: "admin", ResourcePattern: application.PolicyAdminResource, ActionPattern: "authz:*", Effect: "allow"},
		{ID: "p2", Name: "stop", Role: "ops", ResourcePattern: "vault:*", ActionPattern: "open", Effect: "deny"},
	} {
		if err := s.Create(context.Background(), &p, func() error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	routes := interfaces.NewHTTPServer(application.NewAuthorizationService(s, a).WithProofs(asked)).Routes()
	step := func(id, body string, err error, status int, want string) http.Header {
		t.Helper()
		asked.err, asked.got = err, "nothing"
		rec := httptest.NewRecorder()
		routes.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/authz/v1/policies/"+id+"/withdraw", strings.NewReader(body)))
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != status || !strings.HasPrefix(got, want) || want == "" || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s %s: %d %s, want %d %s", id, body, rec.Code, got, status, want)
		}
		return rec.Header()
	}
	const who = `{"actorId":"u","actorRoles":["admin"],"reason":"the incident is over"`
	step("p2", `{"actorId":"u","actorRoles":["ops"],"reason":"the incident is over"}`, nil, 403, "forbidden")
	step("p2", `{"actorId":"u","actorRoles":["admin"],"reason":"short"}`, nil, 400, "the reason must be")
	step("p2", who+`,"force":true}`, nil, 400, "the body cannot be read")
	step("p9", who+`}`, nil, 404, "no_such_policy")
	step("p1", who+`}`, nil, 409, "locks_author_out")
	step("p2", who+`,"proof":null}`, &application.ProofRequiredError{Challenge: "c", ExpiresIn: 120, Factors: []string{"webauthn"}, WebAuthn: []byte(`{"k":1}`)}, 428,
		`{"challenge":"c","expiresIn":120,"factors":["webauthn"],"webauthn":{"k":1}}`)
	if asked.got != "" {
		t.Fatalf("a null proof was sent as %q", asked.got)
	}
	step("p2", who+`}`, &application.ProofRefusedError{Word: "second_factor_refused"}, 403, "second_factor_refused")
	if h := step("p2", who+`}`, &application.ProofLockedError{RetryAfter: 1500 * time.Millisecond}, 429, "second_factor_locked"); h.Get("Retry-After") != "2" {
		t.Fatalf("Retry-After %q", h.Get("Retry-After"))
	}
	step("p2", who+`}`, errors.New("dial 10.9.8.2"), 503, "the policy was not withdrawn: a dependency is unavailable")
	a.down = true
	step("p2", who+`}`, nil, 503, "the policy was not withdrawn: a dependency is unavailable")
	a.down = false
	step("p2", who+`,"proof":{"code":"1"}}`, nil, 200, `{"id":"p2","name":"stop","role":"ops",`)
	if asked.got != `{"code":"1"}` {
		t.Fatalf("the proof was sent as %q", asked.got)
	}
	step("p2", who+`}`, nil, 404, "no_such_policy")
}
