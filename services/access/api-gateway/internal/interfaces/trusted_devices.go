package interfaces

import (
	"encoding/base64"
	"net/http"
	"strconv"
	"time"
)

const (
	trustedDeviceCookieName = "ob_trusted_device"
	trustedDeviceHeader     = "X-OpenBastion-Trusted-Device"
	trustedDeviceMaxAge     = "X-OpenBastion-Trusted-Device-Max-Age"
)

// forwardTrustedDeviceCookie sends the HttpOnly browser cookie only over the Gateway's mTLS hop.
func forwardTrustedDeviceCookie(r *http.Request, upstream *http.Request) {
	cookie, err := r.Cookie(trustedDeviceCookieName)
	if err == nil && cookie.Value != "" {
		upstream.Header.Set(trustedDeviceHeader, cookie.Value)
	}
}

// setTrustedDeviceCookie accepts only a bounded internal response and never exposes the bearer
// token in the public response body or headers.
func (g *GatewayServer) setTrustedDeviceCookie(w http.ResponseWriter, upstream http.Header) bool {
	value := upstream.Get(trustedDeviceHeader)
	if value == "" {
		return true
	}
	age, err := strconv.Atoi(upstream.Get(trustedDeviceMaxAge))
	raw, decodeErr := base64.RawURLEncoding.DecodeString(value)
	if err != nil || age < 1 || age > 30*24*60*60 || decodeErr != nil || len(raw) != 32 || base64.RawURLEncoding.EncodeToString(raw) != value {
		return false
	}
	http.SetCookie(w, &http.Cookie{
		Name: trustedDeviceCookieName, Value: value, Path: "/auth",
		MaxAge: age, Expires: time.Now().Add(time.Duration(age) * time.Second),
		HttpOnly: true, Secure: g.screenCookieSecure, SameSite: http.SameSiteStrictMode,
	})
	return true
}
