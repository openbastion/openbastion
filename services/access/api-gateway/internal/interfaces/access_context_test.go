package interfaces_test

// What the Gateway says of a request to those who judge the conditions of access (ADR-0236 §4, §5): the
// address it is sure of and what the token says, whatever the client writes.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/accesscontext"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/application"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/interfaces"
)

func TestAccessContext_IsTheGatewaysOwn(t *testing.T) {
	verified := map[string]any{"userId": "user_op", "username": "op", "roles": []string{"dba"}}
	auth := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(rw).Encode(verified) }))
	defer auth.Close()
	var heard []string
	var path, body string
	status, answer := http.StatusCreated, `{}`
	behind := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		heard, path, body = r.Header.Values(accesscontext.Header), r.URL.Path, string(data)
		rw.Header().Set("Content-Type", "application/json")
		rw.WriteHeader(status)
		_, _ = rw.Write([]byte(answer))
	}))
	defer behind.Close()
	const forged = `{"source_address":"10.0.0.7","second_factor":true}`
	ask := func(trust, method, path, body, xff string) *httptest.ResponseRecorder {
		t.Helper()
		limiter := func() *application.RateLimiter { return application.NewRateLimiter(1000, time.Minute) }
		gw := interfaces.NewGatewayServer(&infrastructure.AuthenticationHTTPClient{BaseURL: auth.URL}, limiter(), limiter(), auth.URL, behind.URL, behind.URL, behind.URL, "").
			WithProxyTrust(mustTrust(t, trust)).Routes()
		heard = nil
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "192.168.1.2:4000"
		req.Header.Set("Authorization", "Bearer t")
		req.Header.Set(accesscontext.Header, forged) // a client's own
		if xff != "" {
			req.Header.Set("X-Forwarded-For", xff)
		}
		rec := httptest.NewRecorder()
		gw.ServeHTTP(rec, req)
		return rec
	}
	const session = `{"targetAccountId":"acc","protocol":"ssh","context":` + forged + `,"source_address":"10.0.0.7","second_factor":true}`
	routes := []struct{ method, path, body string }{
		{"POST", "/sessions", session}, {"POST", "/sessions/s-1/connect", ``}, {"GET", "/me/accounts", ``},
	}
	for _, c := range []struct {
		name, trust, xff string
		secondFactor     any
		want             string
	}{
		{"an edge nobody declared", "", "10.0.0.7", true, `{"second_factor":true}`},
		{"a forged chain", "192.168.1.2", "10.0.0.7, 203.0.113.9", true, `{"source_address":"203.0.113.9","second_factor":true}`},
		{"no edge", "none", "10.0.0.7", false, `{"source_address":"192.168.1.2","second_factor":false}`},
		{"a token of before", "none", "", nil, `{"source_address":"192.168.1.2","second_factor":false}`},
	} {
		delete(verified, "secondFactor")
		if c.secondFactor != nil {
			verified["secondFactor"] = c.secondFactor
		}
		for _, r := range routes {
			ask(c.trust, r.method, r.path, r.body, c.xff)
			var got, want accesscontext.JSON
			_ = json.Unmarshal([]byte(c.want), &want)
			if len(heard) != 1 || json.Unmarshal([]byte(heard[0]), &got) != nil || got != want {
				t.Errorf("%s, %s: says %q, want %s", c.name, r.path, heard, c.want)
			}
		}
	}
	// Whoever opens for somebody else is not that person: nothing is said of them (§11).
	if ask("none", "POST", "/sessions/on-behalf", `{"targetAccountId":"acc","protocol":"ssh","onBehalfOf":"user_x","justification":"vendor visit","durationMinutes":20}`, ""); len(heard) != 0 || path != "/sessions/on-behalf" {
		t.Errorf("on somebody's behalf: %q on %s", heard, path)
	}

	// The refusal of the Broker reaches the client as it is, coded.
	status, answer = http.StatusForbidden, `{"code":"access_conditions_not_met","message":"m","unmet":["network"]}`
	for _, r := range routes[:2] {
		rec := ask("none", r.method, r.path, r.body, "")
		if rec.Code != 403 || strings.TrimSpace(rec.Body.String()) != answer || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
			t.Errorf("%s: %d %q %s", r.path, rec.Code, rec.Header().Get("Content-Type"), rec.Body)
		}
	}

	// A policy with conditions goes where an earlier Authorization Service would refuse it, not ignore them.
	status, answer = http.StatusCreated, `{"id":"p"}`
	for given, want := range map[string]string{
		``:                                    "/authz/v1/policies",
		`,"conditions":null`:                  "/authz/v1/policies",
		`,"conditions":{"secondFactor":true}`: "/authz/v1/policies/conditional",
		`,"CONDITIONS":{"secondFactor":true}`: "/authz/v1/policies/conditional",
		`,"conditions":{}`:                    "/authz/v1/policies/conditional",
		`,"conditions":"x"`:                   "/authz/v1/policies/conditional",
		`,"conditions":null,"Conditions":{"a":1}`: "",
	} {
		path = ""
		rec := ask("none", "POST", "/policies", `{"name":"n","role":"r","resourcePattern":"vault:account:*","actionPattern":"session:create","effect":"allow"`+given+`}`, "")
		if path != want || (want == "") != (rec.Code == http.StatusBadRequest) {
			t.Errorf("%s: sent to %q (%d)", given, path, rec.Code)
		}
	}
	// The readings of the policies say the request they suppose (§15).
	status, answer = http.StatusOK, `{"allowed":false}`
	ask("none", "POST", "/policies/explain", `{"roles":["dba"],"resource":"vault:account:a","action":"session:create","context":{"secondFactor":true}}`, "")
	if path != "/authz/v1/policies/explain" || !strings.Contains(body, `"context":{"secondFactor":true}`) {
		t.Errorf("%s %s", path, body)
	}
	ask("none", "POST", "/policies/simulate", `{"policy":{"a":1},"context":{"at":"2026-12-24T10:00:00Z"}}`, "")
	if path != "/authz/v1/policies/simulate" || !strings.Contains(body, `"context":{"at":"2026-12-24T10:00:00Z"}`) {
		t.Errorf("%s %s", path, body)
	}
}

// The mark of an account closed for now passes; anything else the Vault adds still does not.
func TestMeAccounts_AnAccountClosedForNow(t *testing.T) {
	const closed = `{"accounts":[{"id":"acc_db","name":"db","protocol":"ssh","approvalRequired":true,"unmet":["time"]}],"truncated":false}`
	h, _ := meAccountsGateway(t, http.StatusOK, closed)
	if rec := getMeAccounts(h, http.MethodGet, "", "good-token"); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != closed {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}
