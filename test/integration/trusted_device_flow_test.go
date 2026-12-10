package integration_test

// ADR-0178 on real processes: a holder who asks for it at the second factor gets an HttpOnly,
// SameSite=Strict cookie bounded by MFA_TRUST_DEVICE_DAYS, never in the JSON; with it, the right
// password alone signs in, for that account only; an altered cookie, a wrong password or another
// account gets no token; the holder lists and revokes the device through the Gateway, and the
// revoked cookie spares nothing. While its identifier is locked (ADR-0181 §5), the right password
// with the account's own device still signs in, and nothing else does. A configuration out of its bounds stops the service. The cookie
// is never in a log.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"
)

// enrollTOTPThroughGateway creates user with the role, enrolls TOTP with an administrator's code
// through the Gateway, and returns the TOTP secret and the token the enrollment ends with.
func enrollTOTPThroughGateway(t *testing.T, authnURL, gatewayURL, user, role string) (secret, token string) {
	t.Helper()
	if s, out := postJSONTo(t, authnURL+"/auth/v1/users", map[string]any{"username": user, "displayName": user, "password": "pw-" + user, "roles": []string{role}}); s != http.StatusCreated {
		t.Fatalf("create %s: %d %v", user, s, out)
	}
	s, out := postJSONTo(t, gatewayURL+"/auth/login", map[string]string{"username": user, "password": "pw-" + user})
	if s != http.StatusUnauthorized || out["mfa"] != "enrollment_required" {
		t.Fatalf("%s: %d %v, want an enrollment", user, s, out)
	}
	_, issued := postJSONTo(t, authnURL+"/auth/v1/mfa/enrollment-codes", map[string]string{"source": "local", "loginName": user})
	_, e := postJSONTo(t, gatewayURL+"/auth/mfa/enroll", map[string]string{"challenge": out["challenge"].(string), "enrollmentCode": fmt.Sprint(issued["enrollmentCode"])})
	secret, _ = e["secret"].(string)
	s, done := postJSONTo(t, gatewayURL+"/auth/mfa/enroll/confirm", map[string]string{"challenge": out["challenge"].(string), "code": totpCode(t, secret, time.Now())})
	token, _ = done["accessToken"].(string)
	if s != http.StatusOK || token == "" {
		t.Fatalf("enroll %s: %d %v", user, s, done)
	}
	return secret, token
}

// gatewayDo sends one request to the Gateway with an optional bearer, cookie and Referer.
func gatewayDo(t *testing.T, method, url, token, cookie, referer, body string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp, string(raw)
}

func TestTrustedDevice_ASecondFactorSparedOnlyForItsAccount_UntilItsHolderRevokesIt(t *testing.T) {
	root := repoRoot(t)
	authnBin := buildBinary(t, root, "./services/access/authentication/cmd/authentication", "authentication-178")
	gatewayBin := buildBinary(t, root, "./services/access/api-gateway/cmd/api-gateway", "api-gateway-178")
	base := []string{"SKIP_DEMO_SEED=1", "AUDIT_URL=" + auditSinkURL()}
	withMFA := append(append([]string{}, base...), "MFA_REQUIRED_ROLES=dba", "MFA_SECRET_KEY_HEX="+testKMSKeyHex(t))

	t.Run("a duration out of its bounds, or a trust without a second factor, stops the service", func(t *testing.T) {
		for name, env := range map[string][]string{
			"31 days":          append(append([]string{}, withMFA...), "MFA_TRUST_DEVICE_DAYS=31"),
			"a negative value": append(append([]string{}, withMFA...), "MFA_TRUST_DEVICE_DAYS=-1"),
			"not a number":     append(append([]string{}, withMFA...), "MFA_TRUST_DEVICE_DAYS=week"),
			"without a factor": append(append([]string{}, base...), "MFA_TRUST_DEVICE_DAYS=7"),
		} {
			out := runUntilExit(t, root, authnBin, append([]string{"PORT=19512"}, env...)...)
			if !strings.Contains(out, "MFA_TRUST_DEVICE_DAYS") || !strings.Contains(out, "refusing to start") {
				t.Fatalf("%s: the refusal does not name the variable:\n%s", name, out)
			}
		}
	})

	authn := startService(t, root, authnBin, "19510", append(append([]string{}, withMFA...), "MFA_TRUST_DEVICE_DAYS=7", "LOGIN_LOCKOUT_THRESHOLD=3")...)
	gateway := startService(t, root, gatewayBin, "19511", "AUTHENTICATION_URL="+authn.baseURL, "CLIENT_LOGIN_BURST=100")
	alice := fmt.Sprintf("dba-a-%d", time.Now().UnixNano())
	bob := fmt.Sprintf("dba-b-%d", time.Now().UnixNano())
	secret, token := enrollTOTPThroughGateway(t, authn.baseURL, gateway.baseURL, alice, "dba")
	bobSecret, bobToken := enrollTOTPThroughGateway(t, authn.baseURL, gateway.baseURL, bob, "dba")

	login := func(user, password, cookie string) (int, map[string]any) {
		t.Helper()
		resp, raw := gatewayDo(t, http.MethodPost, gateway.baseURL+"/auth/login", "", cookie, "", fmt.Sprintf(`{"username":%q,"password":%q}`, user, password))
		var out map[string]any
		_ = json.Unmarshal([]byte(raw), &out)
		if resp.Header.Get("Set-Cookie") != "" {
			t.Fatalf("a login set a cookie: %s", resp.Header.Get("Set-Cookie"))
		}
		return resp.StatusCode, out
	}

	s, out := login(alice, "pw-"+alice, "")
	if s != http.StatusUnauthorized || out["challenge"] == nil || out["trustDeviceDays"] != float64(7) {
		t.Fatalf("the challenge does not offer the trust: %d %v", s, out)
	}
	// The enrollment spent this step's code: the next one proves.
	resp, raw := gatewayDo(t, http.MethodPost, gateway.baseURL+"/auth/mfa/verify", "", "", "",
		fmt.Sprintf(`{"challenge":%q,"code":%q,"trustDevice":true,"deviceName":"Bureau"}`, out["challenge"], totpCode(t, secret, time.Now().Add(30*time.Second))))
	setCookie := resp.Header.Get("Set-Cookie")
	m := regexp.MustCompile(`^ob_trusted_device=([A-Za-z0-9_-]{43});`).FindStringSubmatch(setCookie)
	if resp.StatusCode != http.StatusOK || m == nil || !strings.Contains(raw, "accessToken") {
		t.Fatalf("verify with trust: %d %q %s", resp.StatusCode, setCookie, raw)
	}
	value := m[1]
	for _, want := range []string{"Path=/auth", "Max-Age=604800", "HttpOnly", "SameSite=Strict"} {
		if !strings.Contains(setCookie, want) {
			t.Fatalf("the cookie lacks %s: %s", want, setCookie)
		}
	}
	if strings.Contains(raw, value) {
		t.Fatalf("the cookie is in the JSON: %s", raw)
	}
	cookie := "ob_trusted_device=" + value

	t.Run("the right password alone signs in on this browser, for this account only", func(t *testing.T) {
		s, out := login(alice, "pw-"+alice, cookie)
		if s != http.StatusOK || out["accessToken"] == nil {
			t.Fatalf("a trusted browser: %d %v", s, out)
		}
		if username, _ := whoIs(t, authn.baseURL, out["accessToken"].(string)); username != alice {
			t.Fatalf("the token is %s's", username)
		}
		if s, out := login(alice, "wrong", cookie); s != http.StatusUnauthorized || out != nil && out["accessToken"] != nil {
			t.Fatalf("the trust replaced the password: %d %v", s, out)
		}
		if s, out := login(bob, "pw-"+bob, cookie); s != http.StatusUnauthorized || out["challenge"] == nil {
			t.Fatalf("alice's cookie spared bob's second factor: %d %v", s, out)
		}
		altered := []byte(value)
		altered[10] ^= 0x01
		if s, out := login(alice, "pw-"+alice, "ob_trusted_device="+string(altered)); s != http.StatusUnauthorized || out["challenge"] == nil {
			t.Fatalf("an altered cookie: %d %v", s, out)
		}
	})

	t.Run("a locked identifier is passed by the right password with the account's own device only (ADR-0181 §5)", func(t *testing.T) {
		s, out := login(bob, "pw-"+bob, "")
		resp, raw := gatewayDo(t, http.MethodPost, gateway.baseURL+"/auth/mfa/verify", "", "", "",
			fmt.Sprintf(`{"challenge":%q,"code":%q,"trustDevice":true}`, out["challenge"], totpCode(t, bobSecret, time.Now().Add(30*time.Second))))
		m := regexp.MustCompile(`^ob_trusted_device=([A-Za-z0-9_-]{43});`).FindStringSubmatch(resp.Header.Get("Set-Cookie"))
		if s != http.StatusUnauthorized || resp.StatusCode != http.StatusOK || m == nil {
			t.Fatalf("bob's trusted device: %d, %d %s", s, resp.StatusCode, raw)
		}
		bobCookie := "ob_trusted_device=" + m[1]
		for i := 0; i < 3; i++ {
			login(bob, "wrong", "")
		}
		locked := func(what, password, cookie string) {
			t.Helper()
			resp, raw := gatewayDo(t, http.MethodPost, gateway.baseURL+"/auth/login", "", cookie, "", fmt.Sprintf(`{"username":%q,"password":%q}`, bob, password))
			if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") == "" || !strings.Contains(raw, `"locked"`) {
				t.Fatalf("%s: %d %q %s, want the lock's answer", what, resp.StatusCode, resp.Header.Get("Retry-After"), raw)
			}
		}
		locked("the right password alone", "pw-"+bob, "")
		locked("a wrong password with bob's device", "wrong", bobCookie)
		locked("the right password with alice's device", "pw-"+bob, cookie)
		s, out = login(bob, "pw-"+bob, bobCookie)
		if s != http.StatusOK || out["accessToken"] == nil {
			t.Fatalf("bob with his own device: %d %v", s, out)
		}
		if username, _ := whoIs(t, authn.baseURL, out["accessToken"].(string)); username != bob {
			t.Fatalf("the token is %s's", username)
		}
		locked("after bob's own login, the right password alone", "pw-"+bob, "")
	})

	t.Run("the holder sees and revokes the device; the revoked cookie spares nothing", func(t *testing.T) {
		resp, raw := gatewayDo(t, http.MethodGet, gateway.baseURL+"/auth/me/devices", token, "", "", "")
		var devices struct {
			Devices []struct{ ID, Kind, Name string }
		}
		if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(raw), &devices) != nil {
			t.Fatalf("GET /auth/me/devices: %d %s", resp.StatusCode, raw)
		}
		var id string
		for _, d := range devices.Devices {
			if d.Kind == "trusted-device" && d.Name == "Bureau" {
				id = d.ID
			}
		}
		if id == "" || strings.Contains(raw, value) {
			t.Fatalf("the trusted device is not listed, or its cookie is: %s", raw)
		}
		if resp, _ := gatewayDo(t, http.MethodDelete, gateway.baseURL+"/auth/me/devices/"+id, bobToken, "", "", ""); resp.StatusCode != http.StatusNotFound {
			t.Fatalf("bob revokes alice's device: %d, want 404", resp.StatusCode)
		}
		if s, out := login(alice, "pw-"+alice, cookie); s != http.StatusOK || out["accessToken"] == nil {
			t.Fatalf("bob's refused revocation touched alice's device: %d %v", s, out)
		}
		if resp, _ := gatewayDo(t, http.MethodDelete, gateway.baseURL+"/auth/me/devices/"+id, "", "", "", ""); resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("a revocation without a token: %d", resp.StatusCode)
		}
		if resp, raw := gatewayDo(t, http.MethodDelete, gateway.baseURL+"/auth/me/devices/"+id, token, "", "", ""); resp.StatusCode != http.StatusNoContent {
			t.Fatalf("the holder revokes: %d %s", resp.StatusCode, raw)
		}
		if s, out := login(alice, "pw-"+alice, cookie); s != http.StatusUnauthorized || out["challenge"] == nil {
			t.Fatalf("a revoked cookie still spares the second factor: %d %v", s, out)
		}
		var trusted, revoked bool
		for _, e := range sunk(id) {
			trusted = trusted || e.Action == "auth.device_trusted" && e.Success
			revoked = revoked || e.Action == "auth.device_revoked" && e.Success
		}
		if !trusted || !revoked {
			t.Fatalf("the audit lacks the trust (%v) or the revocation (%v) of %s", trusted, revoked, id)
		}
	})

	for name, svc := range map[string]*runningService{"authentication": authn, "gateway": gateway} {
		if strings.Contains(svc.out.String(), value) {
			t.Fatalf("the trusted-device cookie is in the %s log", name)
		}
	}
}
