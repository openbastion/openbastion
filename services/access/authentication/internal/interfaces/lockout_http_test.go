package interfaces

// ADR-0181: a locked identifier is 429 with Retry-After and {"error":"locked","retryAfter":N}, the
// same for an identifier without an account; a count that cannot be read is 503; the
// administrator's unlock.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
)

func lockoutServer(t *testing.T, repo domain.LoginFailureRepository) *httptest.Server {
	t.Helper()
	store := infrastructure.NewInMemoryStore()
	key, _ := infrastructure.GenerateSigningKey()
	svc := application.NewAuthenticationService(store, infrastructure.Argon2Hasher{}, infrastructure.NewTokenIssuer(key), time.Hour)
	if repo == nil {
		repo = store
	}
	svc.WithLockout(repo, application.LockoutKey(key), domain.LockoutPolicy{Threshold: 3, Window: 15 * time.Minute, Duration: 15 * time.Minute})
	if _, err := svc.CreateUser(context.Background(), "admin-cli", "dba", "DBA", "dba-pass", []string{"dba"}); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(NewHTTPServer(svc).Routes())
	t.Cleanup(ts.Close)
	return ts
}

func post(t *testing.T, ts *httptest.Server, path, body string) (*http.Response, string) {
	t.Helper()
	res, err := http.Post(ts.URL+path, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res, string(raw)
}

func TestLockoutHTTP_ALockedIdentifierIs429_TheSameWithOrWithoutAnAccount(t *testing.T) {
	ts := lockoutServer(t, nil)
	for _, user := range []string{"dba", "ghost"} {
		for i := 0; i < 3; i++ {
			if res, _ := post(t, ts, "/auth/v1/login", `{"username":"`+user+`","password":"wrong"}`); res.StatusCode != http.StatusUnauthorized {
				t.Fatalf("%s failure %d: %d", user, i, res.StatusCode)
			}
		}
	}
	var bodies []string
	for _, login := range []string{`{"username":"dba","password":"dba-pass"}`, `{"username":"ghost","password":"x"}`} {
		res, body := post(t, ts, "/auth/v1/login", login)
		if res.StatusCode != http.StatusTooManyRequests || res.Header.Get("Retry-After") != "900" || res.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: %d %v %s", login, res.StatusCode, res.Header, body)
		}
		var got lockedResponse
		if err := json.Unmarshal([]byte(body), &got); err != nil || got != (lockedResponse{Error: "locked", RetryAfter: 900}) {
			t.Fatalf("%s: body %s", login, body)
		}
		bodies = append(bodies, body)
	}
	if bodies[0] != bodies[1] {
		t.Fatalf("the lock says who exists: %q / %q", bodies[0], bodies[1])
	}
}

type unreadableFailures struct{ domain.LoginFailureRepository }

func (unreadableFailures) LockedUntil(context.Context, []byte, time.Time) (time.Time, error) {
	return time.Time{}, errors.New("pq: connection refused")
}

func TestLockoutHTTP_ACountThatCannotBeReadIs503_NeverAToken(t *testing.T) {
	ts := lockoutServer(t, unreadableFailures{})
	res, body := post(t, ts, "/auth/v1/login", `{"username":"dba","password":"dba-pass"}`)
	if res.StatusCode != http.StatusServiceUnavailable || strings.Contains(body, "accessToken") || strings.Contains(body, "pq:") {
		t.Fatalf("%d %s", res.StatusCode, body)
	}
}

func TestLockoutHTTP_TheUnlockRoute(t *testing.T) {
	ts := lockoutServer(t, nil)
	for i := 0; i < 3; i++ {
		post(t, ts, "/auth/v1/login", `{"username":"dba","password":"wrong"}`)
	}
	for body, want := range map[string]int{
		`{"source":"oidc","loginName":"dba"}`: http.StatusBadRequest,
		`{"source":"local","loginName":""}`:   http.StatusBadRequest,
	} {
		if res, got := post(t, ts, "/auth/v1/lockout/clear", body); res.StatusCode != want {
			t.Fatalf("%s: %d %s", body, res.StatusCode, got)
		}
	}
	res, body := post(t, ts, "/auth/v1/lockout/clear", `{"source":"local","loginName":"dba"}`)
	if res.StatusCode != http.StatusOK || strings.TrimSpace(body) != `{"cleared":true}` {
		t.Fatalf("%d %s", res.StatusCode, body)
	}
	if res, body := post(t, ts, "/auth/v1/login", `{"username":"dba","password":"dba-pass"}`); res.StatusCode != http.StatusOK {
		t.Fatalf("after the unlock: %d %s", res.StatusCode, body)
	}
}
