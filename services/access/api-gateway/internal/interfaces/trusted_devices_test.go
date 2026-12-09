package interfaces

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/api-gateway/internal/application"
)

func TestTrustedDeviceCookie_IsHttpOnlyBoundedSameSiteAndSecure(t *testing.T) {
	g := &GatewayServer{screenCookieSecure: true}
	w := httptest.NewRecorder()
	headers := make(http.Header)
	headers.Set(trustedDeviceHeader, strings.Repeat("A", 43))
	headers.Set(trustedDeviceMaxAge, "86400")
	if !g.setTrustedDeviceCookie(w, headers) {
		t.Fatal("valid internal trusted-device response rejected")
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("cookies: %+v", cookies)
	}
	c := cookies[0]
	if c.Name != trustedDeviceCookieName || c.Value != strings.Repeat("A", 43) || c.Path != "/auth" ||
		!c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.MaxAge != 86400 {
		t.Fatalf("unsafe trusted-device cookie: %+v", c)
	}
}

func TestTrustedDeviceCookie_RejectsMalformedInternalResponse(t *testing.T) {
	g := &GatewayServer{screenCookieSecure: true}
	for _, tc := range []struct {
		name, token, age string
	}{
		{"missing age", strings.Repeat("A", 43), ""},
		{"short token", "short", "86400"},
		{"too long", strings.Repeat("A", 43), "2592001"},
		{"negative", strings.Repeat("A", 43), "-1"},
		{"not an integer", strings.Repeat("A", 43), "day"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			h := make(http.Header)
			h.Set(trustedDeviceHeader, tc.token)
			h.Set(trustedDeviceMaxAge, tc.age)
			if g.setTrustedDeviceCookie(w, h) || len(w.Result().Cookies()) != 0 {
				t.Fatal("malformed internal response set a cookie")
			}
		})
	}
}

func TestForwardTrustedDeviceCookie_OnlyForInternalRequest(t *testing.T) {
	incoming := httptest.NewRequest(http.MethodPost, "/auth/login", nil)
	incoming.AddCookie(&http.Cookie{Name: trustedDeviceCookieName, Value: strings.Repeat("B", 43)})
	upstream := httptest.NewRequest(http.MethodPost, "https://authentication.internal/auth/v1/login", nil)
	forwardTrustedDeviceCookie(incoming, upstream)
	if got := upstream.Header.Get(trustedDeviceHeader); got != strings.Repeat("B", 43) {
		t.Fatalf("internal header = %q", got)
	}
}

func TestMFAHandler_ForwardsTrustOptInAndSetsOnlyHttpOnlyCookie(t *testing.T) {
	bearer := strings.Repeat("A", 43)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode upstream body: %v", err)
		}
		if body["trustDevice"] != true || body["deviceName"] != "Office browser" || body["challenge"] != "challenge" {
			t.Errorf("trust request not forwarded: %#v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set(trustedDeviceHeader, bearer)
		w.Header().Set(trustedDeviceMaxAge, "604800")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]any{"accessToken": "access", "expiresIn": 3600})
	}))
	defer upstream.Close()
	g := NewGatewayServer(nil, nil, application.NewRateLimiter(10, time.Minute), upstream.URL, "", "", "", "")
	g.httpClient = upstream.Client()
	requestBody, _ := json.Marshal(map[string]any{"challenge": "challenge", "code": "123456", "trustDevice": true, "deviceName": "Office browser"})
	request := httptest.NewRequest(http.MethodPost, "/auth/mfa/verify", bytes.NewReader(requestBody))
	response := httptest.NewRecorder()
	g.handleMFA("/auth/v1/mfa/verify", "challenge", "code", "trustDevice", "deviceName").ServeHTTP(response, request)
	var token map[string]any
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &token) != nil || token["accessToken"] != "access" {
		t.Fatalf("MFA response: %d %s", response.Code, response.Body.String())
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("MFA response cache policy: %q", response.Header().Get("Cache-Control"))
	}
	if response.Header().Get(trustedDeviceHeader) != "" || response.Header().Get(trustedDeviceMaxAge) != "" {
		t.Fatal("internal trusted-device headers leaked to the browser")
	}
	cookies := response.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != trustedDeviceCookieName || cookies[0].Value != bearer ||
		!cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteStrictMode || cookies[0].Path != "/auth" {
		t.Fatalf("MFA response cookie: %+v", cookies)
	}
}
