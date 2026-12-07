package interfaces_test

// ADR-0180: /auth/discover is in the budget of requests per address, not the login budget; its
// body is rebuilt and bounded; its answer read strictly. /auth/oidc/start passes loginHint on,
// bounded.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/api-gateway/internal/application"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/interfaces"
)

type discoverUpstream struct {
	mu     sync.Mutex
	bodies []map[string]any
	paths  []string
	answer string
}

func (u *discoverUpstream) server(t *testing.T) *httptest.Server {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		u.mu.Lock()
		u.bodies = append(u.bodies, m)
		u.paths = append(u.paths, r.URL.Path)
		answer := u.answer
		u.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(ts.Close)
	return ts
}

func (u *discoverUpstream) calls() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.bodies)
}

func discoverGateway(t *testing.T, up *discoverUpstream, requests, logins int) http.Handler {
	return interfaces.NewGatewayServer(nil, application.NewRateLimiter(requests, time.Minute), application.NewRateLimiter(logins, time.Minute),
		up.server(t).URL, "", "", "", "").Routes()
}

func send(gw http.Handler, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	gw.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
	return rec
}

func TestDiscover_TheAnswerIsPassedOnAndTheBodyRebuilt(t *testing.T) {
	up := &discoverUpstream{answer: `{"method":"oidc","provider":"corp"}`}
	gw := discoverGateway(t, up, 1000, 1000)
	rec := send(gw, "/auth/discover", `{"identifier":"alice@example.com","application":"user-portal","password":"x"}`)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"method":"oidc","provider":"corp"}` || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %s %v", rec.Code, rec.Body, rec.Header())
	}
	up.mu.Lock()
	body, path := up.bodies[0], up.paths[0]
	up.mu.Unlock()
	if path != "/auth/v1/discover" || body["identifier"] != "alice@example.com" || body["application"] != "user-portal" || len(body) != 2 {
		t.Fatalf("the service received %s %v", path, body)
	}
	up.answer = `{"method":"password"}`
	if rec := send(gw, "/auth/discover", `{"identifier":""}`); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"method":"password"}` {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	// The provider of the OIDC_* variables has the ID "": still named.
	up.answer = `{"method":"oidc","provider":""}`
	if rec := send(gw, "/auth/discover", `{"identifier":"a@example.com"}`); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"method":"oidc","provider":""}` {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestDiscover_WhatIsNotADiscoveryStopsAtTheGateway(t *testing.T) {
	up := &discoverUpstream{answer: `{"method":"password"}`}
	gw := discoverGateway(t, up, 1000, 1000)
	for _, body := range []string{`{}`, `not json`, `{"identifier":"` + strings.Repeat("a", 257) + `"}`, `{"identifier":"a","application":"portal"}`} {
		if rec := send(gw, "/auth/discover", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%.40s: %d, want 400", body, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	gw.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/discover", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", rec.Code)
	}
	if n := up.calls(); n != 0 {
		t.Fatalf("%d refused discoveries reached the service", n)
	}
	if rec := send(gw, "/auth/discover", `{"identifier":"`+strings.Repeat("a", 256)+`"}`); rec.Code != http.StatusOK {
		t.Fatalf("256 bytes: %d", rec.Code)
	}
}

// An answer that is not one of the two shapes is not passed on: 503.
func TestDiscover_AnAnswerOfAnotherShapeIs503(t *testing.T) {
	for _, answer := range []string{
		`{"method":"saml"}`,
		`{"method":"password","provider":"corp"}`,
		`{"method":"oidc"}`,
		`{"method":"oidc","provider":"https://evil.example"}`,
		`{"method":"oidc","provider":"corp","account":"alice"}`,
		`not json`,
	} {
		gw := discoverGateway(t, &discoverUpstream{answer: answer}, 1000, 1000)
		if rec := send(gw, "/auth/discover", `{"identifier":"a@example.com"}`); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: %d %s, want 503", answer, rec.Code, rec.Body)
		}
	}
}

// The budget is the one of requests: discoveries do not use up the logins, and run out with the
// requests.
func TestDiscover_IsInTheRequestBudgetNotTheLoginOne(t *testing.T) {
	up := &discoverUpstream{answer: `{"method":"password"}`}
	gw := discoverGateway(t, up, 3, 1)
	for i := 0; i < 3; i++ {
		if rec := send(gw, "/auth/discover", `{"identifier":"a"}`); rec.Code != http.StatusOK {
			t.Fatalf("discovery %d: %d — the login budget of 1 is not the discovery's", i+1, rec.Code)
		}
	}
	rec := send(gw, "/auth/discover", `{"identifier":"a"}`)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("the 4th discovery of a budget of 3: %d", rec.Code)
	}
	if rec := send(gw, "/auth/oidc/start", `{"provider":"corp"}`); rec.Code == http.StatusTooManyRequests {
		t.Fatal("the discoveries used up the login budget")
	}
}

func TestOIDCStart_TheLoginHintIsPassedOn_Bounded(t *testing.T) {
	up := &discoverUpstream{answer: `{}`}
	gw := discoverGateway(t, up, 1000, 1000)
	if rec := send(gw, "/auth/oidc/start", `{"provider":"corp","loginHint":"alice@example.com"}`); rec.Code != http.StatusOK {
		t.Fatalf("%d", rec.Code)
	}
	up.mu.Lock()
	got := up.bodies[0]["loginHint"]
	up.mu.Unlock()
	if got != "alice@example.com" {
		t.Fatalf("the service received loginHint %v", got)
	}
	for _, hint := range []string{strings.Repeat("a", 257), `alice\n`, `alice\u0000`} {
		if rec := send(gw, "/auth/oidc/start", `{"provider":"corp","loginHint":"`+hint+`"}`); rec.Code != http.StatusBadRequest {
			t.Errorf("hint %.20q: %d, want 400", hint, rec.Code)
		}
	}
	if n := up.calls(); n != 1 {
		t.Fatalf("%d starts reached the service, want 1", n)
	}
}
