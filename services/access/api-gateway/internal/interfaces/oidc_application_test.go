package interfaces_test

// ADR-0169: the Gateway rebuilds the bodies of /auth/oidc/start and /auth/oidc/callback with the
// application in them, and only an application it knows.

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

func TestOIDC_TheApplicationIsPassedOn_AndAnUnknownOneIsRefused(t *testing.T) {
	var mu sync.Mutex
	var got []map[string]any
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		mu.Lock()
		got = append(got, m)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(auth.Close)
	gw := interfaces.NewGatewayServer(nil, application.NewRateLimiter(1000, time.Minute), application.NewRateLimiter(1000, time.Minute),
		auth.URL, "", "", "", "").Routes()
	post := func(path, body string) int {
		rec := httptest.NewRecorder()
		gw.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
		return rec.Code
	}

	for _, c := range []struct{ path, body, want string }{
		{"/auth/oidc/start", `{"provider":"corp","application":"user-portal"}`, "user-portal"},
		{"/auth/oidc/start", `{"provider":"corp","application":"admin-ui"}`, "admin-ui"},
		{"/auth/oidc/start", `{"provider":"corp"}`, ""},
		{"/auth/oidc/callback", `{"code":"c","state":"s","application":"user-portal"}`, "user-portal"},
		{"/auth/oidc/callback", `{"code":"c","state":"s"}`, ""},
	} {
		if code := post(c.path, c.body); code != http.StatusOK {
			t.Fatalf("%s %s: %d", c.path, c.body, code)
		}
		mu.Lock()
		last := got[len(got)-1]
		mu.Unlock()
		if a, _ := last["application"].(string); a != c.want {
			t.Fatalf("%s %s: the service received application %q, want %q", c.path, c.body, a, c.want)
		}
	}

	// Anything else stops at the Gateway; and nothing beyond the known fields is passed on.
	mu.Lock()
	before := len(got)
	mu.Unlock()
	for _, c := range []struct{ path, body string }{
		{"/auth/oidc/start", `{"provider":"corp","application":"portal"}`},
		{"/auth/oidc/start", `{"provider":"corp","application":"ADMIN-UI"}`},
		{"/auth/oidc/callback", `{"code":"c","state":"s","application":"user-portal "}`},
		{"/auth/oidc/callback", `{"code":"c","state":"s","application":"https://evil.example/cb"}`},
	} {
		if code := post(c.path, c.body); code != http.StatusBadRequest {
			t.Fatalf("%s %s: %d, want 400", c.path, c.body, code)
		}
	}
	mu.Lock()
	reached := len(got) != before
	mu.Unlock()
	if reached {
		t.Fatal("an unknown application reached the Authentication Service")
	}
	// ADR-0243 rule 6: the tab's digest, then its secret, reach the service that compares them.
	for _, c := range []struct{ path, body, field string }{
		{"/auth/oidc/start", `{"provider":"corp","browserChallenge":"digest"}`, "browserChallenge"},
		{"/auth/oidc/callback", `{"code":"c","state":"s","browserSecret":"digest"}`, "browserSecret"},
	} {
		if code := post(c.path, c.body); code != http.StatusOK {
			t.Fatalf("%s: %d", c.path, code)
		}
		mu.Lock()
		last := got[len(got)-1]
		mu.Unlock()
		if last[c.field] != "digest" {
			t.Fatalf("%s: the service received %v, without %s", c.path, last, c.field)
		}
	}
	if post("/auth/oidc/start", `{"provider":"corp","redirect_uri":"https://evil.example/cb"}`) != http.StatusOK {
		t.Fatal("start with an extra field")
	}
	mu.Lock()
	defer mu.Unlock()
	if _, ok := got[len(got)-1]["redirect_uri"]; ok {
		t.Fatal("a return URL from the request reached the Authentication Service")
	}
}

// The listing keeps each provider's applications, and only the names the Gateway knows.
func TestOIDC_TheListingKeepsTheApplications_OnlyTheKnownOnes(t *testing.T) {
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"enabled":true,"providers":[
			{"id":"corp","label":"Corp","applications":["admin-ui","user-portal","https://evil.example"],"issuer":"https://idp.example"},
			{"id":"partner","label":"Partner","applications":["admin-ui"]},
			{"id":"old","label":"Old"}]}`))
	}))
	t.Cleanup(auth.Close)
	gw := interfaces.NewGatewayServer(nil, application.NewRateLimiter(1000, time.Minute), application.NewRateLimiter(1000, time.Minute),
		auth.URL, "", "", "", "").Routes()
	rec := httptest.NewRecorder()
	gw.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/oidc", nil))
	want := `{"enabled":true,"providers":[{"id":"corp","label":"Corp","applications":["admin-ui","user-portal"]},{"id":"partner","label":"Partner","applications":["admin-ui"]},{"id":"old","label":"Old"}]}`
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Fatalf("listing\n got %s\nwant %s", got, want)
	}
}
