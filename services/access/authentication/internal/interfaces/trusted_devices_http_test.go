package interfaces

// ADR-0178 at the HTTP boundary of the authentication service: the trust is asked for at the
// second factor and given back only in the internal headers, never in the JSON the Gateway relays;
// it spares the second factor only after the right password and only for its own account; and its
// holder alone revokes it, a foreign identifier looking exactly like an unknown one.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

func (w *approvalWorld) login(t *testing.T, name, password, cookie string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, w.ts.URL+"/auth/v1/login", strings.NewReader(fmt.Sprintf(`{"username":%q,"password":%q}`, name, password)))
	if cookie != "" {
		req.Header.Set(trustedDeviceHeader, cookie)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res, string(raw)
}

// trust verifies the account's second factor through the HTTP route, asking for this browser's trust.
func (w *approvalWorld) trust(t *testing.T, name, deviceName string) (*http.Response, string) {
	t.Helper()
	ch := w.challenge(t, name, domain.MFAVerify)
	*w.now = w.now.Add(30 * time.Second) // a TOTP step is spent once: the enrollment spent this one
	return w.do(t, http.MethodPost, "/auth/v1/mfa/verify", fmt.Sprintf(`{"challenge":%q,"code":%q,"trustDevice":true,"deviceName":%q}`, ch, totpFor(t, w.secret[name], *w.now), deviceName))
}

func (w *approvalWorld) trustedDevices(t *testing.T, name string) []string {
	t.Helper()
	res, body := w.do(t, http.MethodGet, "/auth/v1/internal/users/"+w.ids[name]+"/devices", "")
	var out struct {
		Devices []struct{ ID, Kind, Name string }
	}
	if res.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &out) != nil {
		t.Fatalf("devices of %s: %d %s", name, res.StatusCode, body)
	}
	var ids []string
	for _, d := range out.Devices {
		if d.Kind == "trusted-device" {
			ids = append(ids, d.ID)
		}
	}
	return ids
}

func TestTrustedDeviceHTTP_TheCookieIsInTheInternalHeadersOnly_AndSparesOnlyItsAccountsSecondFactor(t *testing.T) {
	w := newApprovalWorld(t, false, 7)
	res, body := w.trust(t, "alice", "Laptop")
	cookie := res.Header.Get(trustedDeviceHeader)
	if res.StatusCode != http.StatusOK || len(cookie) != 43 || res.Header.Get(trustedDeviceMaxAgeHeader) != "604800" {
		t.Fatalf("verify with trust: %d cookie=%q max-age=%q %s", res.StatusCode, cookie, res.Header.Get(trustedDeviceMaxAgeHeader), body)
	}
	if strings.Contains(body, cookie) || !strings.Contains(body, "accessToken") {
		t.Fatalf("the cookie is in the JSON the Gateway relays: %s", body)
	}

	if res, body := w.login(t, "alice", "alice-pass", cookie); res.StatusCode != http.StatusOK || !strings.Contains(body, "accessToken") {
		t.Fatalf("a trusted browser: %d %s, want a token without a second factor", res.StatusCode, body)
	}
	if res, body := w.login(t, "alice", "wrong", cookie); res.StatusCode != http.StatusUnauthorized || strings.Contains(body, "accessToken") {
		t.Fatalf("the trust does not replace the password: %d %s", res.StatusCode, body)
	}
	if res, body := w.login(t, "bob", "bob-pass", cookie); res.StatusCode != http.StatusUnauthorized || !strings.Contains(body, "challenge") {
		t.Fatalf("alice's cookie spares bob's second factor: %d %s", res.StatusCode, body)
	}
	tampered := []byte(cookie)
	if tampered[0] == 'A' {
		tampered[0] = 'B'
	} else {
		tampered[0] = 'A'
	}
	if res, body := w.login(t, "alice", "alice-pass", string(tampered)); res.StatusCode != http.StatusUnauthorized || !strings.Contains(body, "challenge") {
		t.Fatalf("an altered cookie: %d %s", res.StatusCode, body)
	}

	// Without the ask, no trust is given.
	ch := w.challenge(t, "bob", domain.MFAVerify)
	*w.now = w.now.Add(30 * time.Second)
	res, _ = w.do(t, http.MethodPost, "/auth/v1/mfa/verify", fmt.Sprintf(`{"challenge":%q,"code":%q}`, ch, totpFor(t, w.secret["bob"], *w.now)))
	if res.StatusCode != http.StatusOK || res.Header.Get(trustedDeviceHeader) != "" || res.Header.Get(trustedDeviceMaxAgeHeader) != "" {
		t.Fatalf("a trust nobody asked for: %d %q", res.StatusCode, res.Header.Get(trustedDeviceHeader))
	}
}

func TestTrustedDeviceHTTP_OnlyItsHolderRevokesIt_AndThenItSparesNothing(t *testing.T) {
	w := newApprovalWorld(t, false, 7)
	res, _ := w.trust(t, "alice", "Laptop")
	cookie := res.Header.Get(trustedDeviceHeader)
	ids := w.trustedDevices(t, "alice")
	if cookie == "" || len(ids) != 1 || len(ids[0]) != 24 {
		t.Fatalf("alice's trusted device: cookie=%q ids=%v", cookie, ids)
	}
	id := ids[0]
	revoke := func(user, deviceID, query string) int {
		t.Helper()
		res, _ := w.do(t, http.MethodDelete, "/auth/v1/internal/users/"+w.ids[user]+"/devices/"+deviceID+query, "")
		if res.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("a revocation without no-store")
		}
		return res.StatusCode
	}
	for _, c := range []struct {
		user, id, query string
		want            int
	}{
		{"bob", id, "", http.StatusNotFound}, // bob cannot revoke alice's device, nor learn it exists
		{"alice", "t_AAAAAAAAAAAAAAAAAAAAAA", "", http.StatusNotFound},
		{"alice", "not-a-device", "", http.StatusNotFound},
		{"alice", id, "?all=1", http.StatusBadRequest},
	} {
		if got := revoke(c.user, c.id, c.query); got != c.want {
			t.Fatalf("%s revokes %s%s: %d, want %d", c.user, c.id, c.query, got, c.want)
		}
	}
	if res, _ := w.login(t, "alice", "alice-pass", cookie); res.StatusCode != http.StatusOK {
		t.Fatalf("the refused revocations touched alice's device: %d", res.StatusCode)
	}
	if got := revoke("alice", id, ""); got != http.StatusNoContent {
		t.Fatalf("alice revokes: %d", got)
	}
	if got := revoke("alice", id, ""); got != http.StatusNotFound {
		t.Fatalf("a second revocation: %d", got)
	}
	if res, body := w.login(t, "alice", "alice-pass", cookie); res.StatusCode != http.StatusUnauthorized || !strings.Contains(body, "challenge") {
		t.Fatalf("a revoked device still spares the second factor: %d %s", res.StatusCode, body)
	}
}

func TestTrustedDeviceHTTP_OffTheAskIs404WithoutAToken_AndTheRevocationIs404(t *testing.T) {
	w := newApprovalWorld(t, false, 0)
	res, body := w.trust(t, "alice", "Laptop")
	if res.StatusCode != http.StatusNotFound || res.Header.Get(trustedDeviceHeader) != "" || strings.Contains(body, "accessToken") {
		t.Fatalf("off, a trust was given: %d %q %s", res.StatusCode, res.Header.Get(trustedDeviceHeader), body)
	}
	if res, _ := w.do(t, http.MethodDelete, "/auth/v1/internal/users/"+w.ids["alice"]+"/devices/t_AAAAAAAAAAAAAAAAAAAAAA", ""); res.StatusCode != http.StatusNotFound {
		t.Fatalf("off, revocation: %d", res.StatusCode)
	}
}
