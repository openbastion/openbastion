package interfaces_test

// GET /auth/me/devices and PATCH /auth/me/devices/{deviceId} (ADR-0175): the verified token's
// account only, the Authentication Service's answer read strictly, the rename's body rebuilt.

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

const (
	deviceA     = "k_AAAAAAAAAAAAAAAAAAAAAA"
	deviceB     = "k_BBBBBBBBBBBBBBBBBBBBBB"
	devicesBody = `{"user_id":"user-verified","exists":true,"active":true,"devices":[` +
		`{"id":"` + deviceA + `","kind":"security-key","name":"YubiKey 5","created_at":"2026-10-01T09:00:00Z","last_used_at":"2026-12-04T08:30:00Z","backup_eligible":false,"backed_up":false},` +
		`{"id":"` + deviceB + `","kind":"passkey","name":"","created_at":"2026-11-20T10:00:00Z","backup_eligible":true,"backed_up":true}]}`
)

type devicesFixture struct {
	calls        int
	method, path string
	body         string
	status       int
	cacheControl string
	answer       string
}

func (f *devicesFixture) gateway(t *testing.T) http.Handler {
	t.Helper()
	return f.gatewayWith(t, 100)
}

// gatewayWith is gateway with a login budget of logins per address.
func (f *devicesFixture) gatewayWith(t *testing.T, logins int) http.Handler {
	t.Helper()
	auth := newFakeTokenVerifierServer(t, "good-token", "user-verified", "alice", []string{"dba"})
	t.Cleanup(auth.Close)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls++
		f.method, f.path = r.Method, r.URL.RequestURI()
		b, _ := io.ReadAll(r.Body)
		f.body = string(b)
		if f.cacheControl != "" {
			w.Header().Set("Cache-Control", f.cacheControl)
		}
		w.WriteHeader(f.status)
		_, _ = w.Write([]byte(f.answer))
	}))
	t.Cleanup(upstream.Close)
	return interfaces.NewGatewayServer(&infrastructure.AuthenticationHTTPClient{BaseURL: auth.URL}, application.NewRateLimiter(100, time.Minute), application.NewRateLimiter(logins, time.Minute), upstream.URL, "", "", "", "").Routes()
}

func devicesCall(gw http.Handler, method, target, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	gw.ServeHTTP(rec, req)
	return rec
}

func TestMeDevices_TheTokensAccount_InThePublicSpelling(t *testing.T) {
	f := &devicesFixture{status: http.StatusOK, cacheControl: "no-store", answer: devicesBody}
	rec := devicesCall(f.gateway(t), http.MethodGet, "/auth/me/devices", "good-token", "")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("%d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	if f.method != http.MethodGet || f.path != "/auth/v1/internal/users/user-verified/devices" {
		t.Fatalf("upstream %s %s", f.method, f.path)
	}
	var got struct {
		Devices []map[string]any `json:"devices"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Devices) != 2 || got.Devices[0]["id"] != deviceA || got.Devices[0]["name"] != "YubiKey 5" ||
		got.Devices[0]["kind"] != "security-key" || got.Devices[0]["lastUsedAt"] != "2026-12-04T08:30:00Z" {
		t.Fatalf("devices %s", rec.Body)
	}
	if _, used := got.Devices[1]["lastUsedAt"]; used || got.Devices[1]["name"] != "" || got.Devices[1]["createdAt"] != "2026-11-20T10:00:00Z" {
		t.Fatalf("the second device %s", rec.Body)
	}
	// ADR-0176: a synced passkey says so; a security key says it is not.
	if got.Devices[1]["kind"] != "passkey" || got.Devices[1]["backupEligible"] != true || got.Devices[1]["backedUp"] != true ||
		got.Devices[0]["backupEligible"] != false || got.Devices[0]["backedUp"] != false {
		t.Fatalf("the backup flags %s", rec.Body)
	}
	if strings.Contains(rec.Body.String(), "_at") || strings.Contains(rec.Body.String(), "user_id") {
		t.Fatalf("the internal spelling leaked: %s", rec.Body)
	}
}

func TestMeDevices_WithoutAToken_TheServiceIsNotAsked(t *testing.T) {
	f := &devicesFixture{status: http.StatusOK, cacheControl: "no-store", answer: devicesBody}
	gw := f.gateway(t)
	for _, c := range []struct{ method, target, body string }{
		{http.MethodGet, "/auth/me/devices", ""},
		{http.MethodPatch, "/auth/me/devices/" + deviceA, `{"name":"x"}`},
	} {
		if rec := devicesCall(gw, c.method, c.target, "", c.body); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s: %d", c.method, c.target, rec.Code)
		}
		if rec := devicesCall(gw, c.method, c.target, "forged", c.body); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s with a forged token: %d", c.method, c.target, rec.Code)
		}
	}
	if f.calls != 0 {
		t.Fatalf("the Authentication Service was asked %d times", f.calls)
	}
}

func TestMeDevices_AnAccountNoLongerActive_Is401(t *testing.T) {
	for _, answer := range []string{
		`{"user_id":"user-verified","exists":false,"active":false}`,
		`{"user_id":"user-verified","exists":true,"active":false}`,
	} {
		f := &devicesFixture{status: http.StatusOK, cacheControl: "no-store", answer: answer}
		if rec := devicesCall(f.gateway(t), http.MethodGet, "/auth/me/devices", "good-token", ""); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s: %d %s", answer, rec.Code, rec.Body)
		}
	}
}

// Anything out of the internal contract is a 503, never a partial list: another account's list
// above all.
func TestMeDevices_AnAnswerOutOfContract_Is503(t *testing.T) {
	good := func(s string) string { return strings.Replace(devicesBody, `"name":"YubiKey 5"`, s, 1) }
	for name, c := range map[string]struct {
		status       int
		cacheControl string
		answer       string
	}{
		"another account":     {200, "no-store", strings.Replace(devicesBody, "user-verified", "user-other", 1)},
		"no Cache-Control":    {200, "", devicesBody},
		"an upstream 500":     {500, "no-store", "boom"},
		"an upstream 404":     {404, "no-store", ""},
		"an unknown field":    {200, "no-store", strings.Replace(devicesBody, `"active":true`, `"active":true,"secret":"x"`, 1)},
		"an unknown kind":     {200, "no-store", strings.Replace(devicesBody, `"kind":"security-key"`, `"kind":"password"`, 1)},
		"a device field more": {200, "no-store", good(`"name":"YubiKey 5","public_key":"AAAA"`)},
		"no name":             {200, "no-store", good(`"x":0`)},
		"a name too long":     {200, "no-store", good(`"name":"` + strings.Repeat("é", 65) + `"`)},
		"an id out of form":   {200, "no-store", strings.Replace(devicesBody, deviceA, "credential-root-1", 1)},
		"an id twice":         {200, "no-store", strings.Replace(devicesBody, deviceB, deviceA, 1)},
		"no list":             {200, "no-store", `{"user_id":"user-verified","exists":true,"active":true}`},
		"no active":           {200, "no-store", `{"user_id":"user-verified","exists":true,"devices":[]}`},
		"two documents":       {200, "no-store", devicesBody + devicesBody},
		"no creation date":    {200, "no-store", strings.Replace(devicesBody, `,"created_at":"2026-11-20T10:00:00Z"`, "", 1)},
		// ADR-0176: both flags always said, and BS without BE is not a state an authenticator has.
		"no backup flags":           {200, "no-store", strings.Replace(devicesBody, `,"backup_eligible":false,"backed_up":false`, "", 1)},
		"backed up, never eligible": {200, "no-store", strings.Replace(devicesBody, `"backup_eligible":false,"backed_up":false`, `"backup_eligible":false,"backed_up":true`, 1)},
	} {
		t.Run(name, func(t *testing.T) {
			f := &devicesFixture{status: c.status, cacheControl: c.cacheControl, answer: c.answer}
			rec := devicesCall(f.gateway(t), http.MethodGet, "/auth/me/devices", "good-token", "")
			if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "YubiKey") {
				t.Fatalf("%d %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestMeDevices_TheListTakesNoParameterNorOtherMethod(t *testing.T) {
	f := &devicesFixture{status: http.StatusOK, cacheControl: "no-store", answer: devicesBody}
	gw := f.gateway(t)
	if rec := devicesCall(gw, http.MethodGet, "/auth/me/devices?user=user-other", "good-token", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("a parameter: %d", rec.Code)
	}
	if rec := devicesCall(gw, http.MethodPost, "/auth/me/devices", "good-token", "{}"); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST: %d", rec.Code)
	}
	if f.calls != 0 {
		t.Fatalf("the Authentication Service was asked %d times", f.calls)
	}
}

func TestMeDevice_ARenameIsTheTokensAccount_AndOnlyTheName(t *testing.T) {
	f := &devicesFixture{status: http.StatusNoContent}
	gw := f.gateway(t)
	rec := devicesCall(gw, http.MethodPatch, "/auth/me/devices/"+deviceA, "good-token", `{"name":" Bureau "}`)
	if rec.Code != http.StatusNoContent || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if f.method != http.MethodPatch || f.path != "/auth/v1/internal/users/user-verified/devices/"+deviceA || f.body != `{"name":" Bureau "}` {
		t.Fatalf("upstream %s %s %s", f.method, f.path, f.body)
	}
	calls := f.calls
	for name, c := range map[string]struct {
		target, body string
		want         int
	}{
		"another account in the body": {"/auth/me/devices/" + deviceA, `{"name":"x","userId":"user-other"}`, http.StatusBadRequest},
		"no name":                     {"/auth/me/devices/" + deviceA, `{}`, http.StatusBadRequest},
		"a name not a string":         {"/auth/me/devices/" + deviceA, `{"name":42}`, http.StatusBadRequest},
		"two documents":               {"/auth/me/devices/" + deviceA, `{"name":"a"}{"name":"b"}`, http.StatusBadRequest},
		"a parameter":                 {"/auth/me/devices/" + deviceA + "?user=user-other", `{"name":"x"}`, http.StatusBadRequest},
		"an id out of form":           {"/auth/me/devices/credential-root-1", `{"name":"x"}`, http.StatusNotFound},
		"a deeper path":               {"/auth/me/devices/" + deviceA + "/x", `{"name":"x"}`, http.StatusNotFound},
		// The router cleans the path with a redirect, which reaches nothing (0: anything but 204).
		"another account's path": {"/auth/me/devices/../../v1/internal/users/user-other/devices/" + deviceA, `{"name":"x"}`, 0},
	} {
		rec := devicesCall(gw, http.MethodPatch, c.target, "good-token", c.body)
		if (c.want == 0 && rec.Code == http.StatusNoContent) || (c.want != 0 && rec.Code != c.want) {
			t.Fatalf("%s: %d, want %d", name, rec.Code, c.want)
		}
	}
	if rec := devicesCall(gw, http.MethodGet, "/auth/me/devices/"+deviceA, "good-token", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET of one device: %d", rec.Code)
	}
	if f.calls != calls {
		t.Fatalf("a refused rename reached the Authentication Service: %d", f.calls-calls)
	}
}

func TestMeDevice_TheServicesAnswerIsMapped(t *testing.T) {
	for upstream, want := range map[int]int{
		http.StatusNoContent:           http.StatusNoContent,
		http.StatusBadRequest:          http.StatusBadRequest,
		http.StatusNotFound:            http.StatusNotFound,
		http.StatusForbidden:           http.StatusServiceUnavailable,
		http.StatusOK:                  http.StatusServiceUnavailable,
		http.StatusInternalServerError: http.StatusServiceUnavailable,
		http.StatusServiceUnavailable:  http.StatusServiceUnavailable,
	} {
		f := &devicesFixture{status: upstream, answer: "internal detail"}
		rec := devicesCall(f.gateway(t), http.MethodPatch, "/auth/me/devices/"+deviceB, "good-token", `{"name":"x"}`)
		if rec.Code != want || strings.Contains(rec.Body.String(), "internal detail") {
			t.Fatalf("upstream %d: %d %s", upstream, rec.Code, rec.Body)
		}
	}
}

// The key's name travels with the enrollment's end (ADR-0175 §1); nothing else is added.
func TestWebAuthnEnrollConfirm_ForwardsTheDeviceName(t *testing.T) {
	f := &devicesFixture{status: http.StatusOK, answer: `{}`}
	gw := f.gateway(t)
	rec := devicesCall(gw, http.MethodPost, "/auth/mfa/webauthn/enroll/confirm", "",
		`{"challenge":"c","credential":{"id":"x"},"deviceName":"YubiKey 5","userId":"user-other"}`)
	if rec.Code != http.StatusOK || f.path != "/auth/v1/mfa/webauthn/enroll/confirm" {
		t.Fatalf("%d %s", rec.Code, f.path)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal([]byte(f.body), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || string(got["deviceName"]) != `"YubiKey 5"` || string(got["challenge"]) != `"c"` {
		t.Fatalf("forwarded %s", f.body)
	}
	if rec := devicesCall(gw, http.MethodPost, "/auth/mfa/webauthn/enroll/confirm", "", `{"challenge":"c","credential":{"id":"x"},"deviceName":7}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("a name not a string: %d", rec.Code)
	}
}
