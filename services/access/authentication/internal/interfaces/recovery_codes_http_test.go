package interfaces

// ADR-0177: the routes of the recovery codes map the service's answers — off 404, an account
// unknown 401, not offered 409, a refused proof or code 401 — and read only their bodies.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
)

const testMFAKey = "8f1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f9"

func recoveryServer(t *testing.T, on bool) (*httptest.Server, string) {
	t.Helper()
	store := infrastructure.NewInMemoryStore()
	key, _ := infrastructure.GenerateSigningKey()
	sealer, err := infrastructure.NewMFASealer(testMFAKey)
	if err != nil {
		t.Fatal(err)
	}
	svc := application.NewAuthenticationService(store, infrastructure.Argon2Hasher{}, infrastructure.NewTokenIssuer(key), time.Hour).
		WithMFA([]string{"dba"}, store, sealer)
	if on {
		rk, _ := application.RecoveryCodeKey(testMFAKey)
		svc.WithRecoveryCodes(store, rk)
	}
	u, err := svc.CreateUser(context.Background(), "admin-cli", "dba", "DBA", "dba-pass", []string{"dba"})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(NewHTTPServer(svc).Routes())
	t.Cleanup(ts.Close)
	return ts, u.ID
}

func TestRecoveryHTTP_TheAnswersOfTheThreeRoutes(t *testing.T) {
	off, id := recoveryServer(t, false)
	for _, path := range []string{"/auth/v1/internal/users/" + id + "/recovery-codes/start", "/auth/v1/mfa/recovery/verify"} {
		if res, body := post(t, off, path, `{"challenge":"c","code":"x"}`); res.StatusCode != http.StatusNotFound {
			t.Errorf("off, %s: %d %s", path, res.StatusCode, body)
		}
	}
	ts, id := recoveryServer(t, true)
	base := "/auth/v1/internal/users/" + id + "/recovery-codes"
	for _, c := range []struct {
		path, body string
		want       int
	}{
		{base + "/start", ``, http.StatusConflict}, // no factor enrolled: nothing to prove
		{"/auth/v1/internal/users/user_unknown/recovery-codes/start", ``, http.StatusUnauthorized},
		{"/auth/v1/internal/users/" + id + "%2F..%2Fx/recovery-codes/start", ``, http.StatusBadRequest},
		{base + "/start?x=1", ``, http.StatusBadRequest},
		{base, `{"challenge":"c","code":"123456"}`, http.StatusUnauthorized},
		{base, `{"challenge":"c","code":"123456","userId":"other"}`, http.StatusBadRequest},
		{base, `{"code":"123456"}`, http.StatusBadRequest},
		{"/auth/v1/mfa/recovery/verify", `{"challenge":"unknown","code":"ABCD-EFGH-JKMN-PQRS"}`, http.StatusUnauthorized},
	} {
		res, body := post(t, ts, c.path, c.body)
		if res.StatusCode != c.want {
			t.Errorf("%s %s: %d %s, want %d", c.path, c.body, res.StatusCode, body, c.want)
		}
		if c.path != "/auth/v1/mfa/recovery/verify" && res.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: Cache-Control %q", c.path, res.Header.Get("Cache-Control"))
		}
	}
}
