package interfaces_test

// ADR-0244 at the Gateway: only the routes of SCIM go through, bounded, with the secret and nothing
// else of what came; and they spend no other budget than their own.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/api-gateway/internal/application"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/interfaces"
)

const (
	aPerson = "person_0123456789abcdef"
	aGroup  = "group_0123456789abcdef"
)

func scimGateway(t *testing.T, limiter *application.RateLimiter, answer http.HandlerFunc) http.Handler {
	t.Helper()
	auth := httptest.NewServer(answer)
	t.Cleanup(auth.Close)
	return interfaces.NewGatewayServer(nil, application.NewRateLimiter(1, time.Minute), application.NewRateLimiter(1, time.Minute), auth.URL, "", "", "", "").WithSCIMLimiter(limiter).Routes()
}

func scimRequest(gw http.Handler, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer s")
	req.Header.Set("Cookie", "c=1")
	req.Header.Set("X-Forwarded-For", "9.9.9.9")
	rec := httptest.NewRecorder()
	gw.ServeHTTP(rec, req)
	return rec
}

func TestSCIM_PassesItsRoutesOn(t *testing.T) {
	var seen string
	gw := scimGateway(t, nil, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		seen = r.Method + " " + r.URL.RequestURI() + " " + string(b)
		if r.Header.Get("Authorization") != "Bearer s" || r.Header.Get("Cookie") != "" {
			t.Errorf("headers %v", r.Header)
		}
		w.Header().Set("Content-Type", "application/scim+json")
		w.Header().Set("Location", "/scim/v2/Users/x")
		w.Header().Set("X-Internal", "1")
		w.Header().Set("Retry-After", "600")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"id": "x"}`)
	})
	for _, c := range [][4]string{
		{"GET", "/scim/v2/ServiceProviderConfig", "", "GET /auth/v1/scim/v2/ServiceProviderConfig "},
		{"GET", "/scim/v2/ResourceTypes", "", "GET /auth/v1/scim/v2/ResourceTypes "},
		{"GET", "/scim/v2/Schemas", "", "GET /auth/v1/scim/v2/Schemas "},
		{"GET", "/scim/v2/Users?filter=userName+eq+%22a%22&startIndex=1&count=2&attributes=x", "", "GET /auth/v1/scim/v2/Users?count=2&filter=userName+eq+%22a%22&startIndex=1 "},
		{"POST", "/scim/v2/Users", `{"a":1}`, `POST /auth/v1/scim/v2/Users {"a":1}`},
		{"GET", "/scim/v2/Users/" + aPerson, "", "GET /auth/v1/scim/v2/Users/" + aPerson + " "},
		{"PUT", "/scim/v2/Users/" + aPerson, "x", "PUT /auth/v1/scim/v2/Users/" + aPerson + " x"},
		{"PATCH", "/scim/v2/Users/" + aPerson, "x", "PATCH /auth/v1/scim/v2/Users/" + aPerson + " x"},
		{"DELETE", "/scim/v2/Users/" + aPerson, "", "DELETE /auth/v1/scim/v2/Users/" + aPerson + " "},
		{"GET", "/scim/v2/Groups?filter=displayName+eq+%22a%22&excludedAttributes=members", "", "GET /auth/v1/scim/v2/Groups?excludedAttributes=members&filter=displayName+eq+%22a%22 "},
		{"POST", "/scim/v2/Groups", "x", "POST /auth/v1/scim/v2/Groups x"},
		{"GET", "/scim/v2/Groups/" + aGroup, "", "GET /auth/v1/scim/v2/Groups/" + aGroup + " "},
		{"PUT", "/scim/v2/Groups/" + aGroup, "x", "PUT /auth/v1/scim/v2/Groups/" + aGroup + " x"},
		{"PATCH", "/scim/v2/Groups/" + aGroup, "x", "PATCH /auth/v1/scim/v2/Groups/" + aGroup + " x"},
		{"DELETE", "/scim/v2/Groups/" + aGroup, "", "DELETE /auth/v1/scim/v2/Groups/" + aGroup + " "},
	} {
		rec := scimRequest(gw, c[0], c[1], c[2])
		if seen != c[3] {
			t.Errorf("%v: passed on %q", c, seen)
		}
		if rec.Code != 201 || rec.Body.String() != `{"id": "x"}` || rec.Header().Get("Location") != "/scim/v2/Users/x" || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("X-Internal") != "" || rec.Header().Get("Retry-After") != "600" {
			t.Errorf("%v: %d %s %v", c, rec.Code, rec.Body, rec.Header())
		}
	}
}

func scimStatus(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var out struct{ Status string }
	if json.Unmarshal(rec.Body.Bytes(), &out) != nil || rec.Header().Get("Content-Type") != "application/scim+json" {
		t.Fatalf("not a SCIM answer: %d %s", rec.Code, rec.Body)
	}
	return out.Status
}

func TestSCIM_NothingElseGoesThrough(t *testing.T) {
	gw := scimGateway(t, nil, func(_ http.ResponseWriter, r *http.Request) { t.Errorf("passed on: %s %s", r.Method, r.URL) })
	for _, c := range [][2]string{
		{"GET", "/scim/v2/Groups/x"}, {"GET", "/scim/v2/Groups/group_..%2F..%2Fverify"}, {"GET", "/scim/v2/Users/" + aPerson + "0"}, {"DELETE", "/scim/v2/Groups"}, {"POST", "/scim/v2/Bulk"}, {"GET", "/scim/v2/Me"}, {"GET", "/scim/v2/"}, {"GET", "/scim/"}, {"DELETE", "/scim/v2/Users"},
		{"GET", "/scim/v2/Users/x"}, {"GET", "/scim/v2/Users/" + aPerson + "/x"}, {"GET", "/scim/v2/Users/..%2F..%2Fverify"}, {"GET", "/scim/v2/Users/" + aPerson + "%0A"}, {"POST", "/scim/v2/tokens"},
	} {
		if rec := scimRequest(gw, c[0], c[1], ""); rec.Code != 404 || scimStatus(t, rec) != "404" {
			t.Errorf("%v: %d", c, rec.Code)
		}
	}
	if rec := scimRequest(gw, "POST", "/scim/v2/Users", strings.Repeat("x", 64<<10+1)); rec.Code != 413 || scimStatus(t, rec) != "413" {
		t.Errorf("too long: %d", rec.Code)
	}
}

func TestSCIM_WhatIsNotAnAnswerIsAFailureToRetry(t *testing.T) {
	for name, answer := range map[string]http.HandlerFunc{
		"plain text": func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "connect 10.1.2.3", 403) },
		"too long": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/scim+json")
			_, _ = io.WriteString(w, strings.Repeat("x", 1<<20+1))
		},
		"cut in half": func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) },
	} {
		rec := scimRequest(scimGateway(t, nil, answer), "GET", "/scim/v2/Users", "")
		if rec.Code != 503 || scimStatus(t, rec) != "503" || strings.Contains(rec.Body.String(), "10.1.2.3") {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	gone := scimGateway(t, nil, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	if rec := scimRequest(gone, "DELETE", "/scim/v2/Users/"+aPerson, ""); rec.Code != 204 || rec.Body.Len() != 0 {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}

func TestSCIM_ItsBudgetIsItsOwn(t *testing.T) {
	passed := 0
	gw := scimGateway(t, application.NewSCIMLimiter(3, 1), func(w http.ResponseWriter, _ *http.Request) { passed++; w.WriteHeader(204) })
	for i, want := range []int{204, 404, 204, 429, 429} { // the unknown route is counted; the other budgets hold 1
		path := "/scim/v2/Users/" + aPerson
		if i == 1 {
			path = "/scim/v2/Me"
		}
		rec := scimRequest(gw, "DELETE", path, "")
		if rec.Code != want {
			t.Fatalf("request %d: %d, want %d", i, rec.Code, want)
		}
		if want == 429 && (rec.Header().Get("Retry-After") == "" || scimStatus(t, rec) != "429") {
			t.Fatal("no Retry-After")
		}
	}
	if passed != 2 {
		t.Fatalf("%d passed on", passed)
	}
	if burst := application.DefaultSCIMBurst; burst < 100 {
		t.Fatalf("a first synchronization does not fit: %d", burst)
	}
}
