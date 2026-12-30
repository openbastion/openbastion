package interfaces_test

// ADR-0243 at the Gateway: the answer of a SAML provider is passed on unread, and the browser goes
// back to one of our two pages, whatever anyone says.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/api-gateway/internal/application"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/interfaces"
)

const samlForm = "application/x-www-form-urlencoded"

func samlTestGateway(t *testing.T, budget int, answer func(path string, body map[string]any) (int, string)) http.Handler {
	t.Helper()
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		status, body := answer(r.URL.Path, m)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(auth.Close)
	return interfaces.NewGatewayServer(nil, application.NewRateLimiter(1000, time.Minute), application.NewRateLimiter(budget, time.Minute), auth.URL, "", "", "", "").Routes()
}

func samlPost(gw http.Handler, path, contentType, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	rec := httptest.NewRecorder()
	gw.ServeHTTP(rec, req)
	return rec
}

func TestSAMLReturn_IsAlwaysOneOfOurPages(t *testing.T) {
	code := strings.Repeat("c", 43)
	for name, c := range map[string]struct {
		status   int
		answer   string
		want     int
		location string
	}{
		"Admin UI":                    {200, `{"application":"admin-ui","code":"` + code + `"}`, 303, "/ui/saml/callback?code=" + code},
		"User Portal":                 {200, `{"application":"user-portal","code":"` + code + `"}`, 303, "/portal/saml/callback?code=" + code},
		"refused":                     {200, `{"application":"user-portal","error":"refused"}`, 303, "/portal/saml/callback?error=refused"},
		"no role":                     {200, `{"application":"admin-ui","error":"no_role"}`, 303, "/ui/saml/callback?error=no_role"},
		"an application of no page":   {200, `{"application":"//evil.example","code":"` + code + `"}`, 503, ""},
		"an error of no list":         {200, `{"application":"admin-ui","error":"<b>x"}`, 503, ""},
		"a code that is not one":      {200, `{"application":"admin-ui","code":"x&error=y"}`, 503, ""},
		"neither a code nor an error": {200, `{"application":"admin-ui"}`, 503, ""},
		"an unknown provider":         {404, `no such identity provider`, 404, ""},
		"the service is down":         {500, `x`, 503, ""},
	} {
		t.Run(name, func(t *testing.T) {
			gw := samlTestGateway(t, 100, func(path string, body map[string]any) (int, string) {
				if path != "/auth/v1/saml/response" || body["provider"] != "corp" || body["response"] != "PHg+" || len(body) != 2 {
					t.Errorf("passed on to %s: %v", path, body)
				}
				return c.status, c.answer
			})
			rec := samlPost(gw, "/auth/saml/corp/acs", samlForm, url.Values{"SAMLResponse": {"PHg+"}, "RelayState": {"https://evil.example"}}.Encode())
			if rec.Code != c.want || rec.Header().Get("Location") != c.location {
				t.Fatalf("%d to %q, want %d to %q", rec.Code, rec.Header().Get("Location"), c.want, c.location)
			}
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("the answer can be cached")
			}
		})
	}
}

func TestSAMLReturn_WhatIsNotOneResponseIsNotPassedOn(t *testing.T) {
	gw := samlTestGateway(t, 100, func(path string, _ map[string]any) (int, string) {
		t.Errorf("passed on to %s", path)
		return 200, `{}`
	})
	for name, c := range map[string]struct {
		path, contentType, body string
		want                    int
	}{
		"JSON":                {"/auth/saml/corp/acs", "application/json", `{"SAMLResponse":"x"}`, 415},
		"no response":         {"/auth/saml/corp/acs", samlForm, "a=b", 400},
		"two responses":       {"/auth/saml/corp/acs", samlForm, "SAMLResponse=a&SAMLResponse=b", 400},
		"a form that is none": {"/auth/saml/corp/acs", samlForm, "SAMLResponse=%zz", 400},
		"more than 256 KiB":   {"/auth/saml/corp/acs", samlForm, "SAMLResponse=" + strings.Repeat("a", 256<<10), 413},
		"a provider of no id": {"/auth/saml/Corp%21/acs", samlForm, "SAMLResponse=a", 404},
		"start, not JSON":     {"/auth/saml/start", "application/json", "x", 400},
		"finish elsewhere":    {"/auth/saml/finish", "application/json", `{"code":"c","application":"wiki"}`, 400},
	} {
		if rec := samlPost(gw, c.path, c.contentType, c.body); rec.Code != c.want {
			t.Errorf("%s: %d, want %d", name, rec.Code, c.want)
		}
	}
}

func TestSAMLStartAndFinish_PassOnlyTheirFields(t *testing.T) {
	var got map[string]any
	gw := samlTestGateway(t, 100, func(_ string, body map[string]any) (int, string) { got = body; return 200, `{"accessToken":"t"}` })
	for path, fields := range map[string][]string{"/auth/saml/start": {"provider", "application", "browserChallenge"}, "/auth/saml/finish": {"code", "application", "browserSecret"}} {
		in := map[string]string{"subject": "root", "roles": "x"}
		for _, f := range fields {
			in[f] = "user-portal"
		}
		b, _ := json.Marshal(in)
		if rec := samlPost(gw, path, "application/json", string(b)); rec.Code != 200 || len(got) != len(fields) {
			t.Fatalf("%s: %d, passed %v", path, rec.Code, got)
		}
		for _, f := range fields {
			if got[f] != "user-portal" {
				t.Fatalf("%s: %s = %v", path, f, got[f])
			}
		}
	}
}

func TestSAML_EveryStepTakesFromTheLoginBudget(t *testing.T) {
	for path, body := range map[string]string{"/auth/saml/start": `{}`, "/auth/saml/corp/acs": "SAMLResponse=a", "/auth/saml/finish": `{}`} {
		passed := 0
		gw := samlTestGateway(t, 1, func(string, map[string]any) (int, string) { passed++; return 200, `{}` })
		samlPost(gw, path, samlForm, body)
		if rec := samlPost(gw, path, samlForm, body); rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" || passed != 1 {
			t.Errorf("%s beyond the budget: %d, %d passed on", path, rec.Code, passed)
		}
	}
}
