package integration_test

// ADR-0179 on real processes: a login's challenge offers the approval only when MFA_PUSH_APPROVAL
// is on; the screen that asks gets a two-digit number, the Gateway names its application and
// address; the account's open session sees the request — not the number — and approves it only by
// typing that number; another account neither sees nor decides it; a wrong number refuses the
// login; an approval gives one token, once; the poll is paced by the server; every step is in the
// audit; no challenge is in a log. A configuration out of its bounds stops the service.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLoginApproval_TheOpenSessionApprovesByTypingTheNumber_OnceAndForItsAccountOnly(t *testing.T) {
	root := repoRoot(t)
	authnBin := buildBinary(t, root, "./services/access/authentication/cmd/authentication", "authentication-179")
	gatewayBin := buildBinary(t, root, "./services/access/api-gateway/cmd/api-gateway", "api-gateway-179")
	base := []string{"SKIP_DEMO_SEED=1", "AUDIT_URL=" + auditSinkURL()}
	withMFA := append(append([]string{}, base...), "MFA_REQUIRED_ROLES=dba", "MFA_SECRET_KEY_HEX="+testKMSKeyHex(t))

	t.Run("a value out of its bounds, or an approval without a second factor, stops the service", func(t *testing.T) {
		for name, env := range map[string][]string{
			"an unknown value":       append(append([]string{}, withMFA...), "MFA_PUSH_APPROVAL=yes"),
			"without required roles": append(append([]string{}, base...), "MFA_PUSH_APPROVAL=on"),
		} {
			out := runUntilExit(t, root, authnBin, append([]string{"PORT=19522"}, env...)...)
			if !strings.Contains(out, "MFA_PUSH_APPROVAL") || !strings.Contains(out, "refusing to start") {
				t.Fatalf("%s: the refusal does not name the variable:\n%s", name, out)
			}
		}
	})

	authn := startService(t, root, authnBin, "19520", append(append([]string{}, withMFA...), "MFA_PUSH_APPROVAL=on")...)
	gateway := startService(t, root, gatewayBin, "19521", "AUTHENTICATION_URL="+authn.baseURL, "CLIENT_LOGIN_BURST=100")
	alice := fmt.Sprintf("dba-%d", time.Now().UnixNano())
	_, openSession := enrollTOTPThroughGateway(t, authn.baseURL, gateway.baseURL, alice, "dba")
	other := fmt.Sprintf("auditor-%d", time.Now().UnixNano())
	if s, out := postJSONTo(t, authn.baseURL+"/auth/v1/users", map[string]any{"username": other, "displayName": other, "password": "pw-" + other, "roles": []string{"session-auditor"}}); s != http.StatusCreated {
		t.Fatalf("create: %d %v", s, out)
	}
	s, out := postJSONTo(t, gateway.baseURL+"/auth/login", map[string]string{"username": other, "password": "pw-" + other})
	otherSession, _ := out["accessToken"].(string)
	if s != http.StatusOK || otherSession == "" {
		t.Fatalf("a role without a second factor: %d %v", s, out)
	}

	var challenges []string
	challenge := func() string {
		t.Helper()
		s, out := postJSONTo(t, gateway.baseURL+"/auth/login", map[string]string{"username": alice, "password": "pw-" + alice})
		var factors []string
		for _, f := range out["factors"].([]any) {
			factors = append(factors, f.(string))
		}
		if s != http.StatusUnauthorized || out["mfa"] != "required" || !slices.Contains(factors, "push") {
			t.Fatalf("the challenge does not offer the approval: %d %v", s, out)
		}
		challenges = append(challenges, out["challenge"].(string))
		return out["challenge"].(string)
	}
	start := func(ch string) string {
		t.Helper()
		resp, raw := gatewayDo(t, http.MethodPost, gateway.baseURL+"/auth/mfa/push/start", "", "", gateway.baseURL+"/portal/login", fmt.Sprintf(`{"challenge":%q}`, ch))
		var got struct {
			Number    string
			ExpiresIn int
		}
		if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(raw), &got) != nil || len(got.Number) != 2 || got.ExpiresIn != 120 {
			t.Fatalf("start: %d %s", resp.StatusCode, raw)
		}
		return got.Number
	}
	pending := func(token string) (string, []map[string]any) {
		t.Helper()
		resp, raw := gatewayDo(t, http.MethodGet, gateway.baseURL+"/auth/me/login-approvals", token, "", "", "")
		var got struct{ Items []map[string]any }
		if resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "no-store" || json.Unmarshal([]byte(raw), &got) != nil {
			t.Fatalf("GET /auth/me/login-approvals: %d %s", resp.StatusCode, raw)
		}
		return raw, got.Items
	}
	decide := func(token, id, body string) int {
		t.Helper()
		resp, _ := gatewayDo(t, http.MethodPost, gateway.baseURL+"/auth/me/login-approvals/"+id, token, "", "", body)
		return resp.StatusCode
	}
	// poll asks until the server answers something other than "pending" or "too soon": it paces
	// the poll at one a second for a challenge.
	poll := func(ch string) (int, string) {
		t.Helper()
		var status int
		var raw string
		waitUntil(t, 10*time.Second, "the approval is decided", func() bool {
			var resp *http.Response
			resp, raw = gatewayDo(t, http.MethodPost, gateway.baseURL+"/auth/mfa/push/poll", "", "", "", fmt.Sprintf(`{"challenge":%q}`, ch))
			status = resp.StatusCode
			return status != http.StatusAccepted && status != http.StatusTooManyRequests
		})
		return status, raw
	}

	var deniedID, approvedID string
	t.Run("a wrong number refuses the login", func(t *testing.T) {
		ch := challenge()
		number := start(ch)
		resp, raw := gatewayDo(t, http.MethodPost, gateway.baseURL+"/auth/mfa/push/poll", "", "", "", fmt.Sprintf(`{"challenge":%q}`, ch))
		if resp.StatusCode != http.StatusAccepted || !strings.Contains(raw, "pending") {
			t.Fatalf("before any decision: %d %s", resp.StatusCode, raw)
		}
		raw, items := pending(openSession)
		if len(items) != 1 || items[0]["application"] != "user" || items[0]["sourceAddress"] != "127.0.0.1" {
			t.Fatalf("the open session's request: %s", raw)
		}
		if strings.Contains(raw, "number") || strings.Contains(raw, ch) {
			t.Fatalf("the approving session is told the number or the challenge: %s", raw)
		}
		deniedID = items[0]["id"].(string)
		if _, others := pending(otherSession); len(others) != 0 {
			t.Fatalf("another account sees alice's request: %v", others)
		}
		if got := decide(otherSession, deniedID, fmt.Sprintf(`{"decision":"approve","number":%q}`, number)); got != http.StatusNotFound {
			t.Fatalf("another account approves alice's login: %d, want 404", got)
		}
		wrong := "00"
		if number == wrong {
			wrong = "99"
		}
		if got := decide(openSession, deniedID, fmt.Sprintf(`{"decision":"approve","number":%q}`, wrong)); got != http.StatusNoContent {
			t.Fatalf("the decision: %d", got)
		}
		if s, raw := poll(ch); s != http.StatusUnauthorized || strings.Contains(raw, "accessToken") {
			t.Fatalf("a wrong number: %d %s", s, raw)
		}
	})

	t.Run("the right number gives one token, once", func(t *testing.T) {
		ch := challenge()
		number := start(ch)
		_, items := pending(openSession)
		if len(items) != 1 {
			t.Fatalf("pending: %v", items)
		}
		approvedID = items[0]["id"].(string)
		if got := decide(openSession, approvedID, fmt.Sprintf(`{"decision":"approve","number":%q}`, number)); got != http.StatusNoContent {
			t.Fatalf("approve: %d", got)
		}
		if got := decide(openSession, approvedID, `{"decision":"deny"}`); got != http.StatusNotFound {
			t.Fatalf("a second decision: %d, want 404", got)
		}
		s, raw := poll(ch)
		var token struct{ AccessToken string }
		if s != http.StatusOK || json.Unmarshal([]byte(raw), &token) != nil || token.AccessToken == "" {
			t.Fatalf("approved: %d %s", s, raw)
		}
		if username, _ := whoIs(t, authn.baseURL, token.AccessToken); username != alice {
			t.Fatalf("the token is %s's", username)
		}
		if s, raw := poll(ch); s != http.StatusUnauthorized {
			t.Fatalf("a second token from one approval: %d %s", s, raw)
		}
	})

	t.Run("every step is in the audit", func(t *testing.T) {
		for id, want := range map[string][]string{
			deniedID:   {"auth.push_requested", "auth.push_denied"},
			approvedID: {"auth.push_requested", "auth.push_approved"},
		} {
			var got []string
			for _, e := range sunk(id) {
				if e.Success {
					got = append(got, e.Action)
				}
			}
			for _, action := range want {
				if !slices.Contains(got, action) {
					t.Fatalf("%s: the audit has %v, lacks %s", id, got, action)
				}
			}
		}
	})

	for _, ch := range challenges {
		for name, svc := range map[string]*runningService{"authentication": authn, "gateway": gateway} {
			if strings.Contains(svc.out.String(), ch) {
				t.Fatalf("a login challenge is in the %s log", name)
			}
		}
	}
}

func TestLoginApproval_OffTheChallengeOffersNoApproval_AndTheRoutesAre404(t *testing.T) {
	root := repoRoot(t)
	authnBin := buildBinary(t, root, "./services/access/authentication/cmd/authentication", "authentication-179")
	gatewayBin := buildBinary(t, root, "./services/access/api-gateway/cmd/api-gateway", "api-gateway-179")
	authn := startService(t, root, authnBin, "19523", "SKIP_DEMO_SEED=1", "AUDIT_URL="+auditSinkURL(), "MFA_REQUIRED_ROLES=dba", "MFA_SECRET_KEY_HEX="+testKMSKeyHex(t))
	gateway := startService(t, root, gatewayBin, "19524", "AUTHENTICATION_URL="+authn.baseURL, "CLIENT_LOGIN_BURST=100")
	alice := fmt.Sprintf("dba-%d", time.Now().UnixNano())
	_, session := enrollTOTPThroughGateway(t, authn.baseURL, gateway.baseURL, alice, "dba")
	s, out := postJSONTo(t, gateway.baseURL+"/auth/login", map[string]string{"username": alice, "password": "pw-" + alice})
	if s != http.StatusUnauthorized || out["challenge"] == nil || fmt.Sprint(out["factors"]) != "[totp]" {
		t.Fatalf("off, the challenge offers the approval: %d %v", s, out)
	}
	if resp, raw := gatewayDo(t, http.MethodPost, gateway.baseURL+"/auth/mfa/push/start", "", "", "", fmt.Sprintf(`{"challenge":%q}`, out["challenge"])); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("off, start: %d %s", resp.StatusCode, raw)
	}
	if resp, raw := gatewayDo(t, http.MethodGet, gateway.baseURL+"/auth/me/login-approvals", session, "", "", ""); resp.StatusCode == http.StatusOK {
		t.Fatalf("off, the list answers: %d %s", resp.StatusCode, raw)
	}
}
