package interfaces_test

// GET /me/sessions (ADR-0161 § 2): the requester is the token's, the client gives the page alone,
// and no page holding another requester's session is relayed.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/api-gateway/internal/application"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/interfaces"
)

const mySessionsPage = `{"sessions":[{"id":"s1","status":"active","requestedBy":"user-verified","privilegedAccountId":"acc"}],"next":"Y3Vyc29y"}`

func meSessionsGateway(t *testing.T, status int, body string) (http.Handler, *[]string) {
	t.Helper()
	auth := newFakeTokenVerifierServer(t, "good-token", "user-verified", "alice", []string{"dba"})
	t.Cleanup(auth.Close)
	var asked []string
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.URL.String())
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(broker.Close)
	gw := interfaces.NewGatewayServer(&infrastructure.AuthenticationHTTPClient{BaseURL: auth.URL}, application.NewRateLimiter(100, time.Minute), application.NewRateLimiter(100, time.Minute), auth.URL, broker.URL, "", "", "")
	return gw.Routes(), &asked
}

func getMeSessions(h http.Handler, method, query, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/me/sessions"+query, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestMeSessions_TheTokensUser_AndThePageAsked(t *testing.T) {
	h, asked := meSessionsGateway(t, http.StatusOK, mySessionsPage)
	rec := getMeSessions(h, http.MethodGet, "?limit=20&status=active&before=Y3Vyc29y", "good-token")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || rec.Body.String() != mySessionsPage {
		t.Fatalf("%d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	if len(*asked) != 1 || (*asked)[0] != "GET /sessions/mine?callerId=user-verified&cursor=Y3Vyc29y&limit=20&status=active" {
		t.Fatalf("Broker asked %v", *asked)
	}
}

func TestMeSessions_TakesNoRequesterFromTheClient(t *testing.T) {
	for _, q := range []string{"?callerId=u_bob", "?requestedBy=u_bob", "?limit=0", "?limit=101", "?limit=x", "?status=approved", "?limit=10&limit=20", "?before=", "?before=" + strings.Repeat("a", 257)} {
		h, asked := meSessionsGateway(t, http.StatusOK, mySessionsPage)
		if rec := getMeSessions(h, http.MethodGet, q, "good-token"); rec.Code != http.StatusBadRequest || len(*asked) != 0 {
			t.Errorf("%s: %d, %d Broker call(s); want 400 and none", q, rec.Code, len(*asked))
		}
	}
	h, asked := meSessionsGateway(t, http.StatusOK, mySessionsPage)
	if rec := getMeSessions(h, http.MethodGet, "", ""); rec.Code != http.StatusUnauthorized || len(*asked) != 0 {
		t.Fatalf("no token: %d", rec.Code)
	}
	if rec := getMeSessions(h, http.MethodPost, "", "good-token"); rec.Code != http.StatusMethodNotAllowed || len(*asked) != 0 {
		t.Fatalf("POST: %d", rec.Code)
	}
}

func TestMeSessions_RelaysNoPageItCannotVouchFor(t *testing.T) {
	for name, tc := range map[string]struct {
		status   int
		body     string
		wantCode int
		wantBody string
	}{
		"another requester's session":    {http.StatusOK, `{"sessions":[{"id":"s9","requestedBy":"u_bob"}],"next":""}`, http.StatusServiceUnavailable, "sessions unavailable"},
		"one they opened for somebody":   {http.StatusOK, `{"sessions":[{"id":"s9","requestedBy":"user-verified","onBehalfOf":"u_bob"}],"next":""}`, http.StatusServiceUnavailable, "sessions unavailable"},
		"a session with no requester":    {http.StatusOK, `{"sessions":[{"id":"s9"}],"next":""}`, http.StatusServiceUnavailable, "sessions unavailable"},
		"no list":                        {http.StatusOK, `{"next":""}`, http.StatusServiceUnavailable, "sessions unavailable"},
		"no cursor field":                {http.StatusOK, `{"sessions":[]}`, http.StatusServiceUnavailable, "sessions unavailable"},
		"not JSON":                       {http.StatusOK, `<html>`, http.StatusServiceUnavailable, "sessions unavailable"},
		"a row not attested":             {http.StatusServiceUnavailable, "Service Unavailable", http.StatusServiceUnavailable, "sessions unavailable"},
		"a cursor the Broker refuses":    {http.StatusBadRequest, "cursor is the one a page gave", http.StatusBadRequest, "this cursor is not one a page gave"},
		"the Broker refuses the Gateway": {http.StatusForbidden, "caller refused", http.StatusServiceUnavailable, "sessions unavailable"},
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := meSessionsGateway(t, tc.status, tc.body)
			rec := getMeSessions(h, http.MethodGet, "", "good-token")
			if rec.Code != tc.wantCode || strings.TrimSpace(rec.Body.String()) != tc.wantBody {
				t.Fatalf("%d %q, want %d %q", rec.Code, rec.Body, tc.wantCode, tc.wantBody)
			}
		})
	}
}

// A session an administrator opened for the caller is the caller's (ADR-0207): the page is relayed with
// both names.
func TestMeSessions_RelaysASessionOpenedForTheCaller(t *testing.T) {
	const page = `{"sessions":[{"id":"s1","requestedBy":"u_admin","onBehalfOf":"user-verified"}],"next":""}`
	h, _ := meSessionsGateway(t, http.StatusOK, page)
	if rec := getMeSessions(h, http.MethodGet, "", "good-token"); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != page {
		t.Fatalf("%d %q", rec.Code, rec.Body)
	}
}
