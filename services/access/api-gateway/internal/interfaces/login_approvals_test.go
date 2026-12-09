package interfaces_test

// ADR-0179 at the Gateway: the screen that asks names neither its application nor its address —
// the Gateway derives both (the Referer of its own host, the client address); the start is in the
// login budget, the poll is not but carries the server's Retry-After; the approving session sees
// and decides only for the verified token's account, through an answer read strictly, so a number
// or any other field the authentication service would add never reaches it.

import (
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

type approvalUpstream struct {
	calls        int
	method, path string
	body         string
	status       int
	cacheControl string
	retryAfter   string
	answer       string
}

func (f *approvalUpstream) gateway(t *testing.T, logins int) http.Handler {
	t.Helper()
	auth := newFakeTokenVerifierServer(t, "good-token", "user-verified", "alice", []string{"dba"})
	t.Cleanup(auth.Close)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls++
		f.method, f.path = r.Method, r.URL.EscapedPath()
		b, _ := io.ReadAll(r.Body)
		f.body = string(b)
		if f.cacheControl != "" {
			w.Header().Set("Cache-Control", f.cacheControl)
		}
		if f.retryAfter != "" {
			w.Header().Set("Retry-After", f.retryAfter)
		}
		w.WriteHeader(f.status)
		_, _ = w.Write([]byte(f.answer))
	}))
	t.Cleanup(upstream.Close)
	return interfaces.NewGatewayServer(&infrastructure.AuthenticationHTTPClient{BaseURL: auth.URL}, application.NewRateLimiter(100, time.Minute), application.NewRateLimiter(logins, time.Minute), upstream.URL, "", "", "", "").Routes()
}

func approvalCall(gw http.Handler, method, target, referer, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.RemoteAddr = "198.51.100.23:40000"
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	gw.ServeHTTP(rec, req)
	return rec
}

func TestLoginApprovalStart_TheGatewayNamesTheApplicationAndTheAddress_NeverTheClient(t *testing.T) {
	f := &approvalUpstream{status: http.StatusOK, answer: `{"number":"42","expiresIn":120}`}
	gw := f.gateway(t, 100)
	for _, c := range []struct{ referer, want string }{
		{"http://example.com/portal/login", "user"},
		{"http://example.com/", "admin"},
		{"http://example.com/ui/login", "admin"},
		{"https://elsewhere.test/portal/login", "unknown"}, // another site's page does not pass for ours
		{"", "unknown"},
	} {
		rec := approvalCall(gw, http.MethodPost, "/auth/mfa/push/start", c.referer, "", `{"challenge":"ch-1"}`)
		var sent map[string]string
		if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || json.Unmarshal([]byte(f.body), &sent) != nil {
			t.Fatalf("%q: %d %s, upstream %q", c.referer, rec.Code, rec.Body, f.body)
		}
		if f.path != "/auth/v1/mfa/push/start" || len(sent) != 3 || sent["challenge"] != "ch-1" || sent["application"] != c.want || sent["sourceAddress"] != "198.51.100.23" {
			t.Fatalf("%q: upstream %s %v, want application %s from 198.51.100.23", c.referer, f.path, sent, c.want)
		}
		if strings.TrimSpace(rec.Body.String()) != `{"number":"42","expiresIn":120}` {
			t.Fatalf("%q: the number is not relayed to the screen that asked: %s", c.referer, rec.Body)
		}
	}

	before := f.calls
	for _, body := range []string{
		`{"challenge":"ch-1","application":"admin"}`,
		`{"challenge":"ch-1","sourceAddress":"10.0.0.1"}`,
		`{"challenge":""}`,
		`{"challenge":"` + strings.Repeat("c", 129) + `"}`,
		`not json`,
	} {
		if rec := approvalCall(gw, http.MethodPost, "/auth/mfa/push/start", "", "", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", body, rec.Code)
		}
	}
	if rec := approvalCall(gw, http.MethodGet, "/auth/mfa/push/start", "", "", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", rec.Code)
	}
	if f.calls != before {
		t.Fatalf("a refused start reached the authentication service %d times", f.calls-before)
	}
}

func TestLoginApprovalStart_IsInTheLoginBudget_ThePollIsNot(t *testing.T) {
	f := &approvalUpstream{status: http.StatusAccepted, answer: `{"status":"pending"}`}
	gw := f.gateway(t, 1)
	if rec := approvalCall(gw, http.MethodPost, "/auth/mfa/push/start", "", "", `{"challenge":"ch"}`); rec.Code != http.StatusAccepted {
		t.Fatalf("first start: %d", rec.Code)
	}
	rec := approvalCall(gw, http.MethodPost, "/auth/mfa/push/start", "", "", `{"challenge":"ch"}`)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("a start beyond the budget: %d %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	for i := 0; i < 3; i++ {
		rec := approvalCall(gw, http.MethodPost, "/auth/mfa/push/poll", "", "", `{"challenge":"ch"}`)
		if rec.Code != http.StatusAccepted || strings.TrimSpace(rec.Body.String()) != `{"status":"pending"}` {
			t.Fatalf("poll %d beyond the login budget: %d %s", i+1, rec.Code, rec.Body)
		}
	}
	if f.path != "/auth/v1/mfa/push/poll" || f.body != `{"challenge":"ch"}` {
		t.Fatalf("the poll body is not rebuilt: %s %q", f.path, f.body)
	}
}

func TestLoginApprovalPoll_TheServersPaceAndFailuresAreRelayedNotItsErrors(t *testing.T) {
	f := &approvalUpstream{status: http.StatusTooManyRequests, retryAfter: "1", answer: "poll too frequent"}
	gw := f.gateway(t, 100)
	rec := approvalCall(gw, http.MethodPost, "/auth/mfa/push/poll", "", "", `{"challenge":"ch"}`)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "1" {
		t.Fatalf("the server's pace: %d %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	f.status, f.retryAfter, f.answer = http.StatusInternalServerError, "", "pq: connection refused at db.internal"
	rec = approvalCall(gw, http.MethodPost, "/auth/mfa/push/poll", "", "", `{"challenge":"ch"}`)
	if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "db.internal") {
		t.Fatalf("an internal failure: %d %s", rec.Code, rec.Body)
	}
	before := f.calls
	for _, body := range []string{`{"challenge":"ch","userId":"x"}`, `{"challenge":""}`, `[]`} {
		if rec := approvalCall(gw, http.MethodPost, "/auth/mfa/push/poll", "", "", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", body, rec.Code)
		}
	}
	if f.calls != before {
		t.Fatal("a refused poll reached the authentication service")
	}
}

const onePending = `{"items":[{"id":"la_abcdefghijklmnop","requestedAt":"2026-12-09T10:00:00Z","expiresAt":"2026-12-09T10:02:00Z","application":"user","sourceAddress":"198.51.100.23"}]}`

func TestMeLoginApprovals_TheTokensAccount_ReadStrictly(t *testing.T) {
	f := &approvalUpstream{status: http.StatusOK, cacheControl: "no-store", answer: onePending}
	gw := f.gateway(t, 100)
	rec := approvalCall(gw, http.MethodGet, "/auth/me/login-approvals", "", "good-token", "")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || rec.Body.String() != onePending {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if f.method != http.MethodGet || f.path != "/auth/v1/internal/users/user-verified/login-approvals" {
		t.Fatalf("upstream %s %s", f.method, f.path)
	}
	item := `{"id":"la_abcdefghijklmnop","requestedAt":"2026-12-09T10:00:00Z","expiresAt":"2026-12-09T10:02:00Z","application":"user","sourceAddress":"198.51.100.23"`
	for _, answer := range []string{
		`{"items":[` + item + `,"number":"42"}]}`, // the number never reaches the approving session
		`{"items":[` + item + `,"challenge":"ch"}]}`,
		`{"items":[` + item + `},` + item + `}]}`, // one pending approval per account
		strings.Replace(onePending, `"user"`, `"root"`, 1),
		strings.Replace(onePending, `198.51.100.23`, `a\nb`, 1),
		strings.Replace(onePending, `10:02:00Z`, `09:59:00Z`, 1),
		strings.Replace(onePending, `la_abcdefghijklmnop`, `la`, 1),
		`{"items":null}`,
		`{}`,
		`{"items":[]}{"items":[]}x`,
		onePending + `{"number":"42"}`, // a second value is never relayed unread
	} {
		f.answer = answer
		if rec := approvalCall(gw, http.MethodGet, "/auth/me/login-approvals", "", "good-token", ""); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: %d %s, want 503", answer, rec.Code, rec.Body)
		}
	}
	f.answer, f.cacheControl = onePending, ""
	if rec := approvalCall(gw, http.MethodGet, "/auth/me/login-approvals", "", "good-token", ""); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("an answer not marked no-store: %d", rec.Code)
	}
	f.cacheControl, f.status = "no-store", http.StatusNotFound
	if rec := approvalCall(gw, http.MethodGet, "/auth/me/login-approvals", "", "good-token", ""); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("a refusal upstream: %d", rec.Code)
	}
	before := f.calls
	if rec := approvalCall(gw, http.MethodGet, "/auth/me/login-approvals", "", "", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("no token: %d", rec.Code)
	}
	if rec := approvalCall(gw, http.MethodGet, "/auth/me/login-approvals?user=bob", "", "good-token", ""); rec.Code != http.StatusBadRequest {
		t.Errorf("a query: %d", rec.Code)
	}
	if f.calls != before {
		t.Fatal("a refused list reached the authentication service")
	}
}

func TestMeLoginApprovalDecision_ForTheTokensAccount_BodyRebuilt_PathConfined(t *testing.T) {
	f := &approvalUpstream{status: http.StatusNoContent}
	gw := f.gateway(t, 100)
	rec := approvalCall(gw, http.MethodPost, "/auth/me/login-approvals/la_abcdefghijklmnop", "", "good-token", `{"decision":"approve","number":"42"}`)
	if rec.Code != http.StatusNoContent || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if f.method != http.MethodPost || f.path != "/auth/v1/internal/users/user-verified/login-approvals/la_abcdefghijklmnop" || f.body != `{"decision":"approve","number":"42"}` {
		t.Fatalf("upstream %s %s %q", f.method, f.path, f.body)
	}
	before := f.calls
	for _, c := range []struct {
		target, body string
		want         int
	}{
		{"/auth/me/login-approvals/la_x%2Fbob", `{"decision":"deny"}`, http.StatusNotFound},
		{"/auth/me/login-approvals/", `{"decision":"deny"}`, http.StatusNotFound},
		{"/auth/me/login-approvals/la_" + strings.Repeat("x", 62), `{"decision":"deny"}`, http.StatusNotFound},
		{"/auth/me/login-approvals/la_abcdefghijklmnop", `{"decision":"maybe"}`, http.StatusBadRequest},
		{"/auth/me/login-approvals/la_abcdefghijklmnop", `{"decision":"approve","number":"123"}`, http.StatusBadRequest},
		{"/auth/me/login-approvals/la_abcdefghijklmnop", `{"decision":"deny","userId":"bob"}`, http.StatusBadRequest},
	} {
		if rec := approvalCall(gw, http.MethodPost, c.target, "", "good-token", c.body); rec.Code != c.want {
			t.Errorf("%s %s: %d, want %d", c.target, c.body, rec.Code, c.want)
		}
	}
	if rec := approvalCall(gw, http.MethodPost, "/auth/me/login-approvals/la_abcdefghijklmnop", "", "", `{"decision":"deny"}`); rec.Code != http.StatusUnauthorized {
		t.Errorf("no token: %d", rec.Code)
	}
	if f.calls != before {
		t.Fatalf("a refused decision reached the authentication service %d times", f.calls-before)
	}
	f.status = http.StatusNotFound
	if rec := approvalCall(gw, http.MethodPost, "/auth/me/login-approvals/la_abcdefghijklmnop", "", "good-token", `{"decision":"deny"}`); rec.Code != http.StatusNotFound {
		t.Errorf("no pending approval: %d", rec.Code)
	}
	f.status = http.StatusInternalServerError
	if rec := approvalCall(gw, http.MethodPost, "/auth/me/login-approvals/la_abcdefghijklmnop", "", "good-token", `{"decision":"deny"}`); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("an internal failure: %d", rec.Code)
	}
}
