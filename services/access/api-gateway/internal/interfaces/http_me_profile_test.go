package interfaces_test

// GET /me/profile (ADR-0163, increment 4): the verified token's user, as the Authentication
// Service knows them now, read strictly.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/api-gateway/internal/application"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/interfaces"
)

const profileBody = `{"user_id":"user-verified","exists":true,"active":true,"username":"alice","display_name":"Alice A.","identity_source":"oidc","roles":["dba","auditor"],` +
	`"mfa":{"totp":true,"security_keys":[{"created_at":"2026-10-01T09:00:00Z","last_used_at":"2026-12-04T08:30:00Z"},{"created_at":"2026-11-20T10:00:00Z"}]}}`

type profileFixture struct {
	calls        int
	path         string
	status       int
	cacheControl string
	body         string
}

func (f *profileFixture) gateway(t *testing.T) http.Handler {
	t.Helper()
	auth := newFakeTokenVerifierServer(t, "good-token", "user-verified", "alice", []string{"dba"})
	t.Cleanup(auth.Close)
	profiles := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls++
		f.path = r.Method + " " + r.URL.RequestURI()
		if f.cacheControl != "" {
			w.Header().Set("Cache-Control", f.cacheControl)
		}
		w.WriteHeader(f.status)
		_, _ = w.Write([]byte(f.body))
	}))
	t.Cleanup(profiles.Close)
	return interfaces.NewGatewayServer(&infrastructure.AuthenticationHTTPClient{BaseURL: auth.URL}, application.NewRateLimiter(100, time.Minute), application.NewRateLimiter(100, time.Minute), profiles.URL, "", "", "", "").Routes()
}

func okProfile() *profileFixture {
	return &profileFixture{status: http.StatusOK, cacheControl: "no-store", body: profileBody}
}

func getProfile(gw http.Handler, method, target, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	gw.ServeHTTP(rec, req)
	return rec
}

func TestMeProfile_TheTokensUser_InThePublicSpelling(t *testing.T) {
	f := okProfile()
	rec := getProfile(f.gateway(t), http.MethodGet, "/me/profile", "good-token")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("%d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	if f.path != "GET /auth/v1/internal/users/user-verified/profile" {
		t.Fatalf("upstream %s", f.path)
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 6 || got["id"] != "user-verified" || got["username"] != "alice" || got["displayName"] != "Alice A." || got["identitySource"] != "oidc" {
		t.Fatalf("identity %s", rec.Body)
	}
	mfa, _ := got["mfa"].(map[string]any)
	keys, _ := mfa["securityKeys"].([]any)
	if mfa["totp"] != true || len(keys) != 2 {
		t.Fatalf("mfa %s", rec.Body)
	}
	first, _ := keys[0].(map[string]any)
	second, _ := keys[1].(map[string]any)
	if first["lastUsedAt"] != "2026-12-04T08:30:00Z" || len(second) != 1 || second["createdAt"] != "2026-11-20T10:00:00Z" {
		t.Fatalf("keys %s", rec.Body)
	}
	if strings.Contains(rec.Body.String(), "_") {
		t.Fatalf("the internal spelling leaked: %s", rec.Body)
	}
}

func TestMeProfile_NoParameter_NoOtherMethod_NoToken(t *testing.T) {
	gw := okProfile()
	h := gw.gateway(t)
	for name, c := range map[string]struct {
		method, target, token string
		want                  int
	}{
		"another user":  {http.MethodGet, "/me/profile?user_id=u-bob", "good-token", http.StatusBadRequest},
		"any parameter": {http.MethodGet, "/me/profile?x=1", "good-token", http.StatusBadRequest},
		"POST":          {http.MethodPost, "/me/profile", "good-token", http.StatusMethodNotAllowed},
		"no token":      {http.MethodGet, "/me/profile", "", http.StatusUnauthorized},
		"bad token":     {http.MethodGet, "/me/profile", "forged", http.StatusUnauthorized},
	} {
		if rec := getProfile(h, c.method, c.target, c.token); rec.Code != c.want {
			t.Fatalf("%s: %d", name, rec.Code)
		}
	}
	if gw.calls != 0 {
		t.Fatalf("%d upstream calls for refused requests", gw.calls)
	}
}

func TestMeProfile_AnAccountGoneSinceTheTokenIs401(t *testing.T) {
	for name, body := range map[string]string{
		"disabled": `{"user_id":"user-verified","exists":true,"active":false}`,
		"unknown":  `{"user_id":"user-verified","exists":false,"active":false}`,
	} {
		f := &profileFixture{status: http.StatusOK, cacheControl: "no-store", body: body}
		if rec := getProfile(f.gateway(t), http.MethodGet, "/me/profile", "good-token"); rec.Code != http.StatusUnauthorized || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: %d", name, rec.Code)
		}
	}
}

// An answer out of the contract is 503, not a part of a profile; another user's profile above all.
func TestMeProfile_AnAnswerOutOfTheContractIs503(t *testing.T) {
	r := func(a, b string) string {
		if !strings.Contains(profileBody, a) {
			t.Fatalf("fixture lacks %q", a)
		}
		return strings.Replace(profileBody, a, b, 1)
	}
	long := strings.Repeat("x", 1025)
	keys := func(n int) string {
		return strings.TrimSuffix(strings.Repeat(`{"created_at":"2026-11-20T10:00:00Z"},`, n), ",")
	}
	for name, c := range map[string]struct {
		status       int
		cacheControl string
		body         string
	}{
		"another user":      {200, "no-store", r(`"user_id":"user-verified"`, `"user_id":"u-bob"`)},
		"no user":           {200, "no-store", r(`"user_id":"user-verified",`, ``)},
		"no exists":         {200, "no-store", r(`"exists":true,`, ``)},
		"no active":         {200, "no-store", r(`"active":true,`, ``)},
		"unknown field":     {200, "no-store", r(`"username":"alice"`, `"username":"alice","password_hash":"x"`)},
		"key identifier":    {200, "no-store", r(`{"created_at":"2026-11-20T10:00:00Z"}`, `{"created_at":"2026-11-20T10:00:00Z","key_id":"a2V5"}`)},
		"odd source":        {200, "no-store", r(`"oidc"`, `"kerberos"`)},
		"empty username":    {200, "no-store", r(`"username":"alice"`, `"username":""`)},
		"long display name": {200, "no-store", r(`"Alice A."`, `"`+long+`"`)},
		"empty role":        {200, "no-store", r(`"dba"`, `""`)},
		"no roles":          {200, "no-store", r(`"roles":["dba","auditor"],`, ``)},
		"no mfa":            {200, "no-store", `{"user_id":"user-verified","exists":true,"active":true,"username":"alice","display_name":"","identity_source":"local","roles":[]}`},
		"no totp":           {200, "no-store", r(`"totp":true,`, ``)},
		"no keys":           {200, "no-store", r(`,"security_keys":[{"created_at":"2026-10-01T09:00:00Z","last_used_at":"2026-12-04T08:30:00Z"},{"created_at":"2026-11-20T10:00:00Z"}]`, ``)},
		"key without date":  {200, "no-store", r(`{"created_at":"2026-11-20T10:00:00Z"}`, `{}`)},
		"17 keys":           {200, "no-store", r(`{"created_at":"2026-11-20T10:00:00Z"}`, keys(16))}, // with the first: 17
		"two documents":     {200, "no-store", profileBody + profileBody},
		"not JSON":          {200, "no-store", `<html>`},
		"too large":         {200, "no-store", profileBody + strings.Repeat(" ", 64<<10)},
		"no no-store":       {200, "", profileBody},
		"bad request":       {400, "no-store", `invalid user identifier`},
		"unavailable":       {503, "no-store", `user profile unavailable: database`},
		"not found":         {404, "no-store", ``},
		"created":           {201, "no-store", profileBody},
	} {
		f := &profileFixture{status: c.status, cacheControl: c.cacheControl, body: c.body}
		rec := getProfile(f.gateway(t), http.MethodGet, "/me/profile", "good-token")
		if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "alice") || strings.Contains(rec.Body.String(), "database") {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	// Exactly 16 keys: relayed.
	f16 := &profileFixture{status: 200, cacheControl: "no-store", body: r(`{"created_at":"2026-11-20T10:00:00Z"}`, keys(15))}
	if rec := getProfile(f16.gateway(t), http.MethodGet, "/me/profile", "good-token"); rec.Code != http.StatusOK {
		t.Fatalf("16 keys: %d %s", rec.Code, rec.Body)
	}
	// No second factor at all, and no display name: still a profile.
	f := &profileFixture{status: 200, cacheControl: "no-store", body: `{"user_id":"user-verified","exists":true,"active":true,"username":"alice","identity_source":"local","roles":[],"mfa":{"totp":false,"security_keys":[]}}`}
	rec := getProfile(f.gateway(t), http.MethodGet, "/me/profile", "good-token")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"securityKeys":[]`) || !strings.Contains(rec.Body.String(), `"roles":[]`) {
		t.Fatalf("a bare profile: %d %s", rec.Code, rec.Body)
	}
}
