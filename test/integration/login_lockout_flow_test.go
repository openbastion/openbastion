package integration_test

// ADR-0181 on real processes: the Authentication Service locks a login identifier after too many
// failures, whether an account holds it or not; through the API Gateway, a locked identifier is a
// 429 with Retry-After and {"error":"locked"}, a right password included; the administrator's
// route lifts it; a configuration out of its bounds stops the service.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestLoginLockout_ALockedIdentifierIsRefusedThroughTheGateway_AndTheAdministratorLiftsIt(t *testing.T) {
	root := repoRoot(t)
	authnBin := buildBinary(t, root, "./services/access/authentication/cmd/authentication", "authentication-lockout")
	gatewayBin := buildBinary(t, root, "./services/access/api-gateway/cmd/api-gateway", "api-gateway-lockout")

	t.Run("a lockout out of its bounds stops the service", func(t *testing.T) {
		for _, env := range [][]string{{"LOGIN_LOCKOUT_THRESHOLD=2"}, {"LOGIN_LOCKOUT_DURATION=25h"}, {"LOGIN_LOCKOUT_WINDOW=soon"}} {
			out := runUntilExit(t, root, authnBin, append([]string{"PORT=19683", "SKIP_DEMO_SEED=1", "AUDIT_URL=" + auditSinkURL()}, env...)...)
			if !strings.Contains(out, "LOGIN_LOCKOUT_") || !strings.Contains(out, "refusing to start") {
				t.Fatalf("%v: the refusal does not name the variable:\n%s", env, out)
			}
		}
	})

	authn := startService(t, root, authnBin, "19681", "SKIP_DEMO_SEED=1", "LOGIN_LOCKOUT_THRESHOLD=3", "LOGIN_LOCKOUT_DURATION=10m")
	// The Gateway's budget per address is opened wide: what is under test is the lock that holds
	// whatever the address (ADR-0014 slows one address; this stops one identifier).
	gateway := startService(t, root, gatewayBin, "19682", "AUTHENTICATION_URL="+authn.baseURL, "CLIENT_LOGIN_BURST=100")
	user := fmt.Sprintf("dba-%d", time.Now().UnixNano())
	if s, out := postJSONTo(t, authn.baseURL+"/auth/v1/users", map[string]any{"username": user, "displayName": user, "password": "pw-right", "roles": []string{"dba"}}); s != http.StatusCreated {
		t.Fatalf("create: %d %v", s, out)
	}
	login := func(name, password string) (*http.Response, string) {
		t.Helper()
		raw, _ := json.Marshal(map[string]string{"username": name, "password": password})
		resp, err := http.Post(gateway.baseURL+"/auth/login", "application/json", bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp, string(body)
	}
	ghost := "ghost-" + user
	for i := 0; i < 3; i++ {
		for _, name := range []string{user, strings.ToUpper(ghost)} {
			if resp, body := login(name, "wrong"); resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("failure %d of %s: %d %s", i+1, name, resp.StatusCode, body)
			}
		}
	}
	for _, c := range []struct{ name, password string }{{user, "pw-right"}, {ghost, "anything"}} {
		resp, body := login(c.name, c.password)
		var got struct {
			Error      string `json:"error"`
			RetryAfter int    `json:"retryAfter"`
		}
		_ = json.Unmarshal([]byte(body), &got)
		if resp.StatusCode != http.StatusTooManyRequests || got.Error != "locked" || got.RetryAfter < 590 || got.RetryAfter > 600 ||
			resp.Header.Get("Retry-After") != fmt.Sprint(got.RetryAfter) || strings.Contains(body, "accessToken") {
			t.Fatalf("%s while locked: %d %v %s", c.name, resp.StatusCode, resp.Header, body)
		}
	}
	if s, out := postJSONTo(t, authn.baseURL+"/auth/v1/lockout/clear", map[string]string{"source": "local", "loginName": user}); s != http.StatusOK || out["cleared"] != true {
		t.Fatalf("unlock: %d %v", s, out)
	}
	if resp, body := login(user, "pw-right"); resp.StatusCode != http.StatusOK || !strings.Contains(body, "accessToken") {
		t.Fatalf("after the unlock: %d %s", resp.StatusCode, body)
	}
	// The identifier without an account is still locked: an unlock is one identifier's.
	if resp, _ := login(ghost, "anything"); resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("the other identifier: %d", resp.StatusCode)
	}
	if !strings.Contains(authn.out.String(), "is locked for 10m0s after 3 failures") {
		t.Fatalf("the service does not say its lockout:\n%s", authn.out.String())
	}
	if strings.Contains(authn.out.String(), "pw-right") || strings.Contains(authn.out.String(), "wrong\"") {
		t.Fatal("a password in the service's log")
	}
}
