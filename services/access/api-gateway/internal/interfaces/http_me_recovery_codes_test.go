package interfaces_test

// ADR-0177 at the Gateway: the holder's proof and generation for the verified token's account
// only, bodies rebuilt, answers read strictly (anything else is a 503), the generation in the login
// budget too; the login's code in the login budget; the list of means gives the codes left.

import (
	"net/http"
	"strings"
	"testing"
)

const tenCodes = `{"codes":["0123-4567-89AB-CDEF","GHJK-MNPQ-RSTV-WXYZ","0000-0000-0000-0001","0000-0000-0000-0002","0000-0000-0000-0003",` +
	`"0000-0000-0000-0004","0000-0000-0000-0005","0000-0000-0000-0006","0000-0000-0000-0007","0000-0000-0000-0008"]}`

func TestMeRecovery_TheProofIsTheTokensAccount_ReadStrictly(t *testing.T) {
	good := `{"challenge":"ch","expires_in":300,"factors":["totp","webauthn"],"webauthn":{"publicKey":{}}}`
	f := &devicesFixture{status: http.StatusOK, cacheControl: "no-store", answer: good}
	gw := f.gateway(t)
	rec := devicesCall(gw, http.MethodPost, "/auth/me/recovery-codes/start", "good-token", `{"userId":"someone-else"}`)
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" ||
		strings.TrimSpace(rec.Body.String()) != `{"challenge":"ch","expiresIn":300,"factors":["totp","webauthn"],"webauthn":{"publicKey":{}}}` {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if f.path != "/auth/v1/internal/users/user-verified/recovery-codes/start" || f.body != "" {
		t.Fatalf("upstream %s %q", f.path, f.body)
	}
	for _, answer := range []string{
		`{"challenge":"ch","expires_in":300,"factors":["recovery"]}`,
		`{"challenge":"ch","expires_in":300,"factors":[]}`,
		`{"challenge":"ch","expires_in":300,"factors":["totp","totp"]}`,
		`{"challenge":"","expires_in":300,"factors":["totp"]}`,
		`{"challenge":"ch","expires_in":3600,"factors":["totp"]}`,
		`{"challenge":"ch","expires_in":300,"factors":["totp"],"webauthn":"x"}`,
		`{"challenge":"ch","expires_in":300,"factors":["totp"],"user_id":"x"}`,
	} {
		f.answer = answer
		if rec := devicesCall(gw, http.MethodPost, "/auth/me/recovery-codes/start", "good-token", ""); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: %d, want 503", answer, rec.Code)
		}
	}
	f.answer, f.cacheControl = good, ""
	if rec := devicesCall(gw, http.MethodPost, "/auth/me/recovery-codes/start", "good-token", ""); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("an answer not marked no-store: %d", rec.Code)
	}
	f.status, f.answer, f.cacheControl = http.StatusConflict, "not offered", "no-store"
	if rec := devicesCall(gw, http.MethodPost, "/auth/me/recovery-codes/start", "good-token", ""); rec.Code != http.StatusConflict {
		t.Errorf("409 relayed as %d", rec.Code)
	}
	if rec := devicesCall(gw, http.MethodPost, "/auth/me/recovery-codes/start", "", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("no token: %d", rec.Code)
	}
}

func TestMeRecovery_TheGenerationRebuildsItsBody_AndReadsTenCodes(t *testing.T) {
	f := &devicesFixture{status: http.StatusOK, cacheControl: "no-store", answer: tenCodes}
	gw := f.gateway(t)
	rec := devicesCall(gw, http.MethodPost, "/auth/me/recovery-codes", "good-token", `{"challenge":"ch","code":"123456"}`)
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || strings.TrimSpace(rec.Body.String()) != tenCodes {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if f.path != "/auth/v1/internal/users/user-verified/recovery-codes" || f.body != `{"challenge":"ch","code":"123456"}` {
		t.Fatalf("upstream %s %s", f.path, f.body)
	}
	if rec := devicesCall(gw, http.MethodPost, "/auth/me/recovery-codes", "good-token", `{"challenge":"ch","credential":{"id":"x"},"code":"1"}`); rec.Code != http.StatusOK || f.body != `{"challenge":"ch","credential":{"id":"x"}}` {
		t.Fatalf("an assertion: %d, upstream %s", rec.Code, f.body)
	}
	calls := f.calls
	for _, body := range []string{`{"challenge":"ch"}`, `{"code":"123456"}`, `{"challenge":"ch","code":"1","user_id":"x"}`, `{"challenge":"ch","credential":"x"}`, `not json`} {
		if rec := devicesCall(gw, http.MethodPost, "/auth/me/recovery-codes", "good-token", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", body, rec.Code)
		}
	}
	if f.calls != calls {
		t.Fatal("a refused body reached the service")
	}
	for _, answer := range []string{
		`{"codes":[]}`,
		strings.Replace(tenCodes, "0123-4567-89AB-CDEF", "0123-4567-89AB-CDEI", 1), // I is not in the alphabet
		strings.Replace(tenCodes, "GHJK-MNPQ-RSTV-WXYZ", "0123-4567-89AB-CDEF", 1), // twice
		strings.Replace(tenCodes, `]}`, `],"user_id":"x"}`, 1),
		`{"codes":["0123-4567-89AB-CDEF"]}`,
	} {
		f.answer = answer
		if rec := devicesCall(gw, http.MethodPost, "/auth/me/recovery-codes", "good-token", `{"challenge":"ch","code":"123456"}`); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%.60s: %d, want 503", answer, rec.Code)
		}
	}
}

// A proof refused by the Authentication Service (401 there) is a 403 here: the token was good, and
// the page must not take the refusal for a sign-in to redo.
func TestMeRecovery_AProofRefused_IsNotAnExpiredToken(t *testing.T) {
	f := &devicesFixture{status: http.StatusUnauthorized, cacheControl: "no-store", answer: "the second factor was refused"}
	gw := f.gateway(t)
	if rec := devicesCall(gw, http.MethodPost, "/auth/me/recovery-codes", "good-token", `{"challenge":"ch","code":"123456"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("a refused proof: %d, want 403", rec.Code)
	}
	if rec := devicesCall(gw, http.MethodPost, "/auth/me/recovery-codes/start", "good-token", ""); rec.Code != http.StatusForbidden {
		t.Fatalf("a refused start: %d, want 403", rec.Code)
	}
	f.status = http.StatusTooManyRequests
	if rec := devicesCall(gw, http.MethodPost, "/auth/me/recovery-codes", "good-token", `{"challenge":"ch","code":"123456"}`); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("a lockout is relayed: %d", rec.Code)
	}
}

// The generation takes from the login budget of the address: a proof is a factor tried.
func TestMeRecovery_TheGenerationIsInTheLoginBudget(t *testing.T) {
	f := &devicesFixture{status: http.StatusOK, cacheControl: "no-store", answer: tenCodes}
	gw := f.gatewayWith(t, 2)
	for i := 0; i < 2; i++ {
		if rec := devicesCall(gw, http.MethodPost, "/auth/me/recovery-codes", "good-token", `{"challenge":"ch","code":"123456"}`); rec.Code != http.StatusOK {
			t.Fatalf("generation %d: %d", i+1, rec.Code)
		}
	}
	if rec := devicesCall(gw, http.MethodPost, "/auth/me/recovery-codes", "good-token", `{"challenge":"ch","code":"123456"}`); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("the third of a login budget of 2: %d", rec.Code)
	}
	if rec := devicesCall(gw, http.MethodPost, "/auth/mfa/recovery/verify", "", `{"challenge":"ch","code":"x"}`); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("the login's code is in the login budget too: %d", rec.Code)
	}
}

func TestMeDevices_TheCodesLeftAreRelayed_Bounded(t *testing.T) {
	withCodes := strings.Replace(devicesBody, `]}`, `],"recovery_codes":{"remaining":7,"created_at":"2026-12-01T10:00:00Z"}}`, 1)
	f := &devicesFixture{status: http.StatusOK, cacheControl: "no-store", answer: withCodes}
	gw := f.gateway(t)
	rec := devicesCall(gw, http.MethodGet, "/auth/me/devices", "good-token", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"recoveryCodes":{"remaining":7,"createdAt":"2026-12-01T10:00:00Z"}`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	for _, rc := range []string{`{"remaining":11,"created_at":"2026-12-01T10:00:00Z"}`, `{"remaining":-1,"created_at":"2026-12-01T10:00:00Z"}`,
		`{"created_at":"2026-12-01T10:00:00Z"}`, `{"remaining":3}`, `{"remaining":3,"created_at":"2026-12-01T10:00:00Z","codes":["x"]}`} {
		f.answer = strings.Replace(devicesBody, `]}`, `],"recovery_codes":`+rc+`}`, 1)
		if rec := devicesCall(gw, http.MethodGet, "/auth/me/devices", "good-token", ""); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: %d, want 503", rc, rec.Code)
		}
	}
}
