package interfaces_test

// GET /reports/privileged-activity (ADR-0160, increment 3): a facade on the Audit Service's
// report, under its own permission, with the reader taken from the verified token.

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
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/interfaces"
)

const reportBody = `{"report":{"version":1,"events_in_period":0},"report_digest":"ab","as_of":"2026-12-01T00:00:00Z"}`

type reportFixture struct {
	authzBody  map[string]any
	authzAllow bool
	authzDown  bool
	auditCalls int
	auditBody  map[string]any
	auditPath  string
	// audit answers with this status, Cache-Control and body.
	status       int
	cacheControl string
	body         string
	retryAfter   string
}

func (f *reportFixture) gateway(t *testing.T) http.Handler {
	t.Helper()
	auth := newFakeTokenVerifierServer(t, "good-token", "user-verified", "alice", []string{"auditor"})
	t.Cleanup(auth.Close)
	authz := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if f.authzDown {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		if r.URL.Path != "/authz/v1/capabilities" || r.Method != http.MethodPost {
			t.Errorf("Authorization request %s %s", r.Method, r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&f.authzBody)
		w.Header().Set("Content-Type", "application/json")
		if f.authzAllow {
			_, _ = w.Write([]byte(`{"allowed":[true]}`))
		} else {
			_, _ = w.Write([]byte(`{"allowed":[false]}`))
		}
	}))
	t.Cleanup(authz.Close)
	audit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.auditCalls++
		f.auditPath = r.Method + " " + r.URL.String()
		data, _ := io.ReadAll(r.Body)
		f.auditBody = nil
		_ = json.Unmarshal(data, &f.auditBody)
		if f.cacheControl != "" {
			w.Header().Set("Cache-Control", f.cacheControl)
		}
		if f.retryAfter != "" {
			w.Header().Set("Retry-After", f.retryAfter)
		}
		w.WriteHeader(f.status)
		_, _ = w.Write([]byte(f.body))
	}))
	t.Cleanup(audit.Close)
	return interfaces.NewGatewayServer(&infrastructure.AuthenticationHTTPClient{BaseURL: auth.URL}, application.NewRateLimiter(100, time.Minute), application.NewRateLimiter(100, time.Minute), auth.URL, "", "", authz.URL, "").
		WithAuditServiceURL(audit.URL).Routes()
}

func okFixture() *reportFixture {
	return &reportFixture{authzAllow: true, status: http.StatusOK, cacheControl: "no-store", body: reportBody}
}

func getReport(gw http.Handler, method, query, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/reports/privileged-activity"+query, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	gw.ServeHTTP(rec, req)
	return rec
}

const goodPeriod = "?from=2026-11-01T00:00:00Z&to=2026-12-01T00:00:00%2B01:00"

func TestActivityReport_TheReaderAndTheRolesAreTheTokens_AndOnlyThePeriodIsRelayed(t *testing.T) {
	f := okFixture()
	rec := getReport(f.gateway(t), http.MethodGet, goodPeriod, "good-token")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("response %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	if rec.Body.String() != reportBody {
		t.Fatalf("body %s, want the Audit Service's report as it is", rec.Body)
	}
	queries, _ := f.authzBody["queries"].([]any)
	if len(queries) != 1 {
		t.Fatalf("authorization queries %#v", f.authzBody)
	}
	q, _ := queries[0].(map[string]any)
	if q["resource"] != "audit:activity-report:all" || q["action"] != "audit:activity-report:read" || q["prefix"] == true {
		t.Fatalf("authorization query %#v, want the exact resource and action", q)
	}
	if roles, _ := f.authzBody["actor_roles"].([]any); len(roles) != 1 || roles[0] != "auditor" {
		t.Fatalf("roles %#v, want the verified token's", f.authzBody["actor_roles"])
	}
	if f.auditPath != "POST /audit/v1/reports/privileged-activity" {
		t.Fatalf("Audit request %s", f.auditPath)
	}
	want := map[string]any{"from": "2026-11-01T00:00:00Z", "to": "2026-11-30T23:00:00Z", "actor_id": "user-verified"}
	if len(f.auditBody) != len(want) {
		t.Fatalf("Audit body %v, want exactly %v", f.auditBody, want)
	}
	for k, v := range want {
		if f.auditBody[k] != v {
			t.Fatalf("Audit body %v, want %v", f.auditBody, want)
		}
	}
}

func TestActivityReport_RefusesAnythingButFromAndTo_BeforeAskingAnyone(t *testing.T) {
	for name, query := range map[string]string{
		"no period":              "",
		"no to":                  "?from=2026-11-01T00:00:00Z",
		"a forged reader":        goodPeriod + "&actor_id=mallory",
		"from twice":             goodPeriod + "&from=2026-10-01T00:00:00Z",
		"not a time":             "?from=yesterday&to=2026-12-01T00:00:00Z",
		"a date without a time":  "?from=2026-11-01&to=2026-12-01",
		"an empty from":          "?from=&to=2026-12-01T00:00:00Z",
		"an over-long parameter": "?from=" + url.QueryEscape("2026-11-01T00:00:00.000000000"+strings.Repeat("0", 40)+"Z") + "&to=2026-12-01T00:00:00Z",
	} {
		t.Run(name, func(t *testing.T) {
			f := okFixture()
			rec := getReport(f.gateway(t), http.MethodGet, query, "good-token")
			if rec.Code != http.StatusBadRequest || f.auditCalls != 0 || f.authzBody != nil {
				t.Fatalf("%q: %d, %d Audit call(s), authorization asked %v", query, rec.Code, f.auditCalls, f.authzBody != nil)
			}
		})
	}
}

func TestActivityReport_WithoutThePolicy_403_AndTheAuditServiceIsNotAsked(t *testing.T) {
	f := okFixture()
	f.authzAllow = false
	rec := getReport(f.gateway(t), http.MethodGet, goodPeriod, "good-token")
	if rec.Code != http.StatusForbidden || f.auditCalls != 0 || strings.Contains(rec.Body.String(), "report") {
		t.Fatalf("no policy: %d, %d Audit call(s), body %s", rec.Code, f.auditCalls, rec.Body)
	}
}

func TestActivityReport_FailsClosed(t *testing.T) {
	cases := map[string]struct {
		change   func(*reportFixture)
		wantCode int
		wantBody string
	}{
		"no token":                  {func(*reportFixture) {}, http.StatusUnauthorized, ""},
		"Authorization unreachable": {func(f *reportFixture) { f.authzDown = true }, http.StatusServiceUnavailable, "authorization unavailable"},
		"the chain does not verify": {func(f *reportFixture) {
			f.status, f.cacheControl, f.body = http.StatusServiceUnavailable, "", "chain broken at event e42"
		}, http.StatusServiceUnavailable, "activity report unavailable"},
		"a period the Audit Service refuses": {func(f *reportFixture) {
			f.status, f.body = http.StatusBadRequest, "internal detail"
		}, http.StatusBadRequest, "the period must be closed, in the past, and at most 92 days long"},
		"too many events": {func(f *reportFixture) { f.status, f.body = http.StatusUnprocessableEntity, "x" }, http.StatusUnprocessableEntity, "range_too_large"},
		"a report the Audit Service let a cache keep": {func(f *reportFixture) { f.cacheControl = "max-age=60" }, http.StatusServiceUnavailable, "activity report unavailable"},
		"not JSON":                           {func(f *reportFixture) { f.body = "<html>" }, http.StatusServiceUnavailable, "activity report unavailable"},
		"valid JSON one byte over the bound": {func(f *reportFixture) { f.body = `"` + strings.Repeat("a", 1<<20-1) + `"` }, http.StatusServiceUnavailable, "activity report unavailable"},
		"an unexpected Audit status":         {func(f *reportFixture) { f.status, f.body = http.StatusForbidden, "caller refused" }, http.StatusServiceUnavailable, "activity report unavailable"},
		"too many reports at once": {func(f *reportFixture) {
			f.status, f.body, f.retryAfter = http.StatusTooManyRequests, "report_busy", "10"
		}, http.StatusTooManyRequests, "report_busy"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := okFixture()
			tc.change(f)
			token := "good-token"
			if name == "no token" {
				token = ""
			}
			rec := getReport(f.gateway(t), http.MethodGet, goodPeriod, token)
			if rec.Code != tc.wantCode {
				t.Fatalf("%d %s, want %d", rec.Code, rec.Body, tc.wantCode)
			}
			if tc.wantBody != "" && strings.TrimSpace(rec.Body.String()) != tc.wantBody {
				t.Fatalf("body %q, want %q: the Audit Service's words are not relayed", rec.Body, tc.wantBody)
			}
			if rec.Header().Get("Cache-Control") != "no-store" && name != "no token" {
				t.Fatalf("Cache-Control %q", rec.Header().Get("Cache-Control"))
			}
		})
	}
}

func TestActivityReport_Busy_RetryAfterIsBounded(t *testing.T) {
	for given, want := range map[string]string{"7": "7", "": "10", "86400": "10", "soon": "10"} {
		f := okFixture()
		f.status, f.body, f.retryAfter = http.StatusTooManyRequests, "report_busy", given
		rec := getReport(f.gateway(t), http.MethodGet, goodPeriod, "good-token")
		if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != want {
			t.Fatalf("Retry-After %q from the Audit Service: %d %q, want %q", given, rec.Code, rec.Header().Get("Retry-After"), want)
		}
	}
}

func TestActivityReport_OnlyGET(t *testing.T) {
	f := okFixture()
	rec := getReport(f.gateway(t), http.MethodPost, goodPeriod, "good-token")
	if rec.Code != http.StatusMethodNotAllowed || f.auditCalls != 0 {
		t.Fatalf("POST: %d, %d Audit call(s)", rec.Code, f.auditCalls)
	}
}
