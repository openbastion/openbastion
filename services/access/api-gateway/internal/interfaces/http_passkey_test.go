package interfaces_test

// ADR-0176: the passkey login through the Gateway — public, in the login budget per address, each
// body rebuilt from the named fields only; and the kind of key an enrollment asks for.

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func forwarded(t *testing.T, f *devicesFixture) map[string]json.RawMessage {
	t.Helper()
	var got map[string]json.RawMessage
	if err := json.Unmarshal([]byte(f.body), &got); err != nil {
		t.Fatalf("forwarded %q: %v", f.body, err)
	}
	return got
}

func TestPasskey_TheStartForwardsNothing_TheAnswerOnlyItsChallengeAndAssertion(t *testing.T) {
	f := &devicesFixture{status: http.StatusOK, answer: `{"challenge":"c","expiresIn":300,"webauthn":{}}`}
	gw := f.gateway(t)
	// Whatever the browser adds — an account, roles — the start names no account.
	rec := devicesCall(gw, http.MethodPost, "/auth/passkey/start", "", `{"username":"root","roles":["platform-admin"]}`)
	if rec.Code != http.StatusOK || f.path != "/auth/v1/passkey/start" || len(forwarded(t, f)) != 0 {
		t.Fatalf("start: %d %s %s", rec.Code, f.path, f.body)
	}
	rec = devicesCall(gw, http.MethodPost, "/auth/passkey/verify", "",
		`{"challenge":"c","credential":{"id":"x","response":{}},"userId":"user-root","username":"root"}`)
	got := forwarded(t, f)
	if rec.Code != http.StatusOK || f.path != "/auth/v1/passkey/verify" || len(got) != 2 ||
		string(got["challenge"]) != `"c"` || string(got["credential"]) != `{"id":"x","response":{}}` {
		t.Fatalf("verify: %d %s %s", rec.Code, f.path, f.body)
	}
	// The assertion is an object, never a string to be read as one.
	before := f.calls
	if rec := devicesCall(gw, http.MethodPost, "/auth/passkey/verify", "", `{"challenge":"c","credential":"{}"}`); rec.Code != http.StatusBadRequest || f.calls != before {
		t.Fatalf("an assertion not an object: %d, %d calls", rec.Code, f.calls-before)
	}
	if rec := devicesCall(gw, http.MethodGet, "/auth/passkey/start", "", ""); rec.Code != http.StatusMethodNotAllowed || f.calls != before {
		t.Fatalf("GET: %d", rec.Code)
	}
}

func TestPasskey_BothStepsTakeFromTheLoginBudgetPerAddress(t *testing.T) {
	f := &devicesFixture{status: http.StatusOK, answer: `{}`}
	gw := f.gatewayWith(t, 2)
	for i, path := range []string{"/auth/passkey/start", "/auth/passkey/verify"} {
		if rec := devicesCall(gw, http.MethodPost, path, "", `{"challenge":"c","credential":{}}`); rec.Code != http.StatusOK {
			t.Fatalf("call %d: %d", i, rec.Code)
		}
	}
	for _, path := range []string{"/auth/passkey/start", "/auth/passkey/verify"} {
		rec := devicesCall(gw, http.MethodPost, path, "", `{"challenge":"c","credential":{}}`)
		if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
			t.Fatalf("%s past the budget: %d", path, rec.Code)
		}
	}
	if f.calls != 2 {
		t.Fatalf("the service was asked %d times", f.calls)
	}
}

// What the service says passes as it is: a refusal stays a refusal, its body its own.
func TestPasskey_TheServicesRefusalIsRelayed(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusNotFound} {
		f := &devicesFixture{status: status, answer: "the passkey was refused\n"}
		rec := devicesCall(f.gateway(t), http.MethodPost, "/auth/passkey/verify", "", `{"challenge":"c","credential":{}}`)
		if rec.Code != status {
			t.Fatalf("upstream %d: %d", status, rec.Code)
		}
	}
}

func TestEnrollment_TheKindOfKeyIsForwarded(t *testing.T) {
	f := &devicesFixture{status: http.StatusOK, answer: `{}`}
	gw := f.gateway(t)
	rec := devicesCall(gw, http.MethodPost, "/auth/mfa/enroll", "", `{"challenge":"c","enrollmentCode":"e","factor":"webauthn","kind":"passkey","extra":1}`)
	got := forwarded(t, f)
	if rec.Code != http.StatusOK || len(got) != 4 || string(got["kind"]) != `"passkey"` || got["extra"] != nil {
		t.Fatalf("enroll: %d %s", rec.Code, f.body)
	}
	rec = devicesCall(gw, http.MethodPost, "/auth/mfa/webauthn/keys/add", "", `{"challenge":"c","credential":{},"enrollmentCode":"e","kind":"passkey"}`)
	if got := forwarded(t, f); rec.Code != http.StatusOK || string(got["kind"]) != `"passkey"` {
		t.Fatalf("keys/add: %d %s", rec.Code, f.body)
	}
	before := f.calls
	if rec := devicesCall(gw, http.MethodPost, "/auth/mfa/enroll", "", `{"challenge":"c","kind":["passkey"]}`); rec.Code != http.StatusBadRequest || f.calls != before {
		t.Fatalf("a kind not a string: %d", rec.Code)
	}
}

// GET /auth/passkey: what the service says, read strictly and rebuilt; asked once per cache period.
func TestPasskeyInfo_ReadStrictly_AndCached(t *testing.T) {
	for _, on := range []string{"true", "false"} {
		f := &devicesFixture{status: http.StatusOK, answer: `{"enabled":` + on + `}`}
		gw := f.gateway(t)
		for i := 0; i < 3; i++ {
			rec := devicesCall(gw, http.MethodGet, "/auth/passkey", "", "")
			if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"enabled":`+on+`}` {
				t.Fatalf("%s: %d %s", on, rec.Code, rec.Body.String())
			}
		}
		if f.calls != 1 || f.method != http.MethodGet || f.path != "/auth/v1/passkey" {
			t.Fatalf("%s: %d calls, %s %s", on, f.calls, f.method, f.path)
		}
	}
	for name, c := range map[string]struct {
		status int
		answer string
	}{
		"no flag":             {http.StatusOK, `{}`},
		"not a boolean":       {http.StatusOK, `{"enabled":"yes"}`},
		"a field of more":     {http.StatusOK, `{"enabled":true,"rpId":"x"}`},
		"the service refuses": {http.StatusInternalServerError, `{"enabled":true}`},
	} {
		f := &devicesFixture{status: c.status, answer: c.answer}
		if rec := devicesCall(f.gateway(t), http.MethodGet, "/auth/passkey", "", ""); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	f := &devicesFixture{status: http.StatusOK, answer: `{"enabled":true}`}
	if rec := devicesCall(f.gateway(t), http.MethodPost, "/auth/passkey", "", `{}`); rec.Code != http.StatusMethodNotAllowed || f.calls != 0 {
		t.Fatalf("POST: %d", rec.Code)
	}
}
