package integration_test

// ADR-0177 on real processes: the holder generates ten recovery codes through the Gateway, behind
// a proof of the factor they hold — the token alone gives none; a login's challenge offers a code
// only once the account has some; a code ends one login, once, typed as a person types it; the
// administrator's reset erases them; a configuration out of its bounds stops the service. No code
// is ever in a log.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRecoveryCodes_GeneratedBehindTheFactor_EachEndsOneLogin_AndAResetErasesThem(t *testing.T) {
	root := repoRoot(t)
	authnBin := buildBinary(t, root, "./services/access/authentication/cmd/authentication", "authentication-177")
	gatewayBin := buildBinary(t, root, "./services/access/api-gateway/cmd/api-gateway", "api-gateway-177")
	mfaKey := testKMSKeyHex(t)
	base := []string{"SKIP_DEMO_SEED=1", "AUDIT_URL=" + auditSinkURL()}
	withMFA := append(append([]string{}, base...), "MFA_REQUIRED_ROLES=dba", "MFA_SECRET_KEY_HEX="+mfaKey)

	t.Run("a value out of its bounds, or codes without a second factor, stops the service", func(t *testing.T) {
		for name, env := range map[string][]string{
			"an unknown value":         append(append([]string{}, withMFA...), "MFA_RECOVERY_CODES=yes"),
			"codes without any factor": append(append([]string{}, base...), "MFA_RECOVERY_CODES=on"),
		} {
			out := runUntilExit(t, root, authnBin, append([]string{"PORT=19690"}, env...)...)
			if !strings.Contains(out, "MFA_RECOVERY_CODES") || !strings.Contains(out, "refusing to start") {
				t.Fatalf("%s: the refusal does not name the variable:\n%s", name, out)
			}
		}
	})

	authn := startService(t, root, authnBin, "19688", append(append([]string{}, withMFA...), "MFA_RECOVERY_CODES=on")...)
	gateway := startService(t, root, gatewayBin, "19689", "AUTHENTICATION_URL="+authn.baseURL, "CLIENT_LOGIN_BURST=100")
	user := fmt.Sprintf("dba-%d", time.Now().UnixNano())
	if s, out := postJSONTo(t, authn.baseURL+"/auth/v1/users", map[string]any{"username": user, "displayName": user, "password": "pw-" + user, "roles": []string{"dba"}}); s != http.StatusCreated {
		t.Fatalf("create: %d %v", s, out)
	}
	login := func() map[string]any {
		t.Helper()
		s, out := postJSONTo(t, gateway.baseURL+"/auth/login", map[string]string{"username": user, "password": "pw-" + user})
		if s != http.StatusUnauthorized || out["challenge"] == nil {
			t.Fatalf("login: %d %v, want a challenge", s, out)
		}
		return out
	}
	factors := func(out map[string]any) []string {
		var f []string
		for _, x := range out["factors"].([]any) {
			f = append(f, x.(string))
		}
		return f
	}

	// Enrollment with an administrator's code: the account now holds TOTP.
	out := login()
	if out["mfa"] != "enrollment_required" || slices.Contains(factors(out), "recovery") {
		t.Fatalf("an enrollment never offers a recovery code: %v", out)
	}
	_, issued := postJSONTo(t, authn.baseURL+"/auth/v1/mfa/enrollment-codes", map[string]string{"source": "local", "loginName": user})
	_, e := postJSONTo(t, gateway.baseURL+"/auth/mfa/enroll", map[string]string{"challenge": out["challenge"].(string), "enrollmentCode": fmt.Sprint(issued["enrollmentCode"])})
	secret, _ := e["secret"].(string)
	s, done := postJSONTo(t, gateway.baseURL+"/auth/mfa/enroll/confirm", map[string]string{"challenge": out["challenge"].(string), "code": totpCode(t, secret, time.Now())})
	token, _ := done["accessToken"].(string)
	if s != http.StatusOK || token == "" {
		t.Fatalf("enroll: %d %v", s, done)
	}
	call := func(method, path, body string) (int, []byte) {
		t.Helper()
		req, _ := http.NewRequest(method, gateway.baseURL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, raw
	}
	remaining := func() any {
		t.Helper()
		s, raw := call(http.MethodGet, "/auth/me/devices", "")
		var got map[string]any
		if s != http.StatusOK || json.Unmarshal(raw, &got) != nil {
			t.Fatalf("GET /auth/me/devices: %d %s", s, raw)
		}
		if rc, ok := got["recoveryCodes"].(map[string]any); ok {
			return rc["remaining"]
		}
		return nil
	}

	if f := factors(login()); slices.Contains(f, "recovery") {
		t.Fatalf("an account without codes is offered one: %v", f)
	}
	if remaining() != nil {
		t.Fatal("codes counted before any was generated")
	}

	var codes []string
	t.Run("the token alone generates nothing: the factor proves it first, and a wrong proof is a 403", func(t *testing.T) {
		if s, raw := call(http.MethodPost, "/auth/me/recovery-codes", `{"challenge":"not-a-proof","code":"123456"}`); s != http.StatusForbidden {
			t.Fatalf("a proof never started: %d %s", s, raw)
		}
		s, raw := call(http.MethodPost, "/auth/me/recovery-codes/start", "")
		var proof map[string]any
		if s != http.StatusOK || json.Unmarshal(raw, &proof) != nil || fmt.Sprint(proof["factors"]) != "[totp]" {
			t.Fatalf("start: %d %s", s, raw)
		}
		ch := proof["challenge"].(string)
		wrong := "000000"
		if totpCode(t, secret, time.Now()) == wrong || totpCode(t, secret, time.Now().Add(30*time.Second)) == wrong {
			wrong = "999999"
		}
		if s, raw := call(http.MethodPost, "/auth/me/recovery-codes", fmt.Sprintf(`{"challenge":%q,"code":%q}`, ch, wrong)); s != http.StatusForbidden {
			t.Fatalf("a wrong code: %d %s", s, raw)
		}
		// The confirmation spent this step's code: the next one proves.
		s, raw = call(http.MethodPost, "/auth/me/recovery-codes", fmt.Sprintf(`{"challenge":%q,"code":%q}`, ch, totpCode(t, secret, time.Now().Add(30*time.Second))))
		var got struct{ Codes []string }
		if s != http.StatusOK || json.Unmarshal(raw, &got) != nil || len(got.Codes) != 10 {
			t.Fatalf("generate: %d %s", s, raw)
		}
		codes = got.Codes
		if remaining() != float64(10) {
			t.Fatalf("after the generation: %v left", remaining())
		}
	})
	if len(codes) != 10 {
		t.FailNow()
	}

	t.Run("a code ends one login, typed as a person types it, and only once", func(t *testing.T) {
		out := login()
		if f := factors(out); fmt.Sprint(f) != "[totp recovery]" {
			t.Fatalf("the challenge offers %v", f)
		}
		typed := strings.ToLower(strings.ReplaceAll(codes[0], "-", " "))
		s, done := postJSONTo(t, gateway.baseURL+"/auth/mfa/recovery/verify", map[string]string{"challenge": out["challenge"].(string), "code": typed})
		if s != http.StatusOK || done["accessToken"] == nil {
			t.Fatalf("a recovery code: %d %v", s, done)
		}
		if username, _ := whoIs(t, authn.baseURL, done["accessToken"].(string)); username != user {
			t.Fatalf("the token is %s's", username)
		}
		out = login()
		if s, _ := postJSONTo(t, gateway.baseURL+"/auth/mfa/recovery/verify", map[string]string{"challenge": out["challenge"].(string), "code": codes[0]}); s != http.StatusUnauthorized {
			t.Fatalf("a code used twice: %d, want 401", s)
		}
		if remaining() != float64(9) {
			t.Fatalf("after one login: %v left", remaining())
		}
		var logins int
		auditSink.mu.Lock()
		for _, ev := range auditSink.events {
			if ev.Action == "auth.login_recovery_code" && ev.Success {
				logins++
			}
		}
		auditSink.mu.Unlock()
		if logins == 0 {
			t.Fatal("the login by a recovery code is not in the audit")
		}
	})

	t.Run("the administrator's reset erases the codes", func(t *testing.T) {
		if s, out := postJSONTo(t, authn.baseURL+"/auth/v1/mfa/reset", map[string]string{"username": user}); s != http.StatusNoContent {
			t.Fatalf("reset: %d %v", s, out)
		}
		out := login()
		if out["mfa"] != "enrollment_required" || slices.Contains(factors(out), "recovery") {
			t.Fatalf("after a reset: %v", out)
		}
		if s, _ := postJSONTo(t, gateway.baseURL+"/auth/mfa/recovery/verify", map[string]string{"challenge": out["challenge"].(string), "code": codes[1]}); s == http.StatusOK {
			t.Fatal("a code survived the reset")
		}
	})

	for _, c := range codes {
		for name, svc := range map[string]*runningService{"authentication": authn, "gateway": gateway} {
			if strings.Contains(svc.out.String(), c) || strings.Contains(svc.out.String(), strings.ReplaceAll(c, "-", "")) {
				t.Fatalf("a recovery code is in the %s log", name)
			}
		}
	}
}
