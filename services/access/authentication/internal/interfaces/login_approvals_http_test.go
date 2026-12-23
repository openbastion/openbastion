package interfaces

// ADR-0179 at the HTTP boundary of the authentication service: off, every route is a 404; the
// number goes to the screen that asked for it and never to the session that approves; the poll
// is 202 while pending, 429 with Retry-After faster than once a second, a token once approved and
// never twice; the decision is the account's own, and a body out of shape is refused before the
// service reads it.

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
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

func totpFor(t *testing.T, b32 string, at time.Time) string {
	t.Helper()
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(b32)
	if err != nil {
		t.Fatal(err)
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(at.Unix()/30))
	m := hmac.New(sha1.New, secret)
	m.Write(msg[:])
	s := m.Sum(nil)
	o := s[19] & 0xf
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(s[o:o+4])&0x7fffffff)%1000000)
}

type approvalWorld struct {
	ts     *httptest.Server
	svc    *application.AuthenticationService
	now    *time.Time
	ids    map[string]string // username → user id
	secret map[string]string // username → TOTP secret
}

// approvalWorld holds two accounts of a declared role, each with TOTP enrolled.
func newApprovalWorld(t *testing.T, push bool, trustDays int) *approvalWorld {
	t.Helper()
	store := infrastructure.NewInMemoryStore()
	key, _ := infrastructure.GenerateSigningKey()
	sealer, err := infrastructure.NewMFASealer(testMFAKey)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	w := &approvalWorld{now: &now, ids: map[string]string{}, secret: map[string]string{}}
	w.svc = application.NewAuthenticationService(store, infrastructure.Argon2Hasher{}, infrastructure.NewTokenIssuer(key), time.Hour).
		WithClock(func() time.Time { return *w.now }).
		WithMFA([]string{"dba"}, store, sealer).WithMFAAction(store).
		WithLoginApprovals(store, push)
	if err := w.svc.WithTrustedDevices(store, trustDays); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, name := range []string{"alice", "bob"} {
		u, err := w.svc.CreateUser(ctx, "admin-cli", name, name, name+"-pass", []string{"dba"})
		if err != nil {
			t.Fatal(err)
		}
		w.ids[name] = u.ID
		ch := w.challenge(t, name, domain.MFAEnroll)
		ec, _, err := w.svc.IssueEnrollmentCode(ctx, "admin-cli", domain.SourceLocal, name)
		if err != nil {
			t.Fatal(err)
		}
		e, err := w.svc.StartEnrollment(ctx, ch, ec, "", "")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := w.svc.ConfirmEnrollment(ctx, ch, totpFor(t, e.Secret, now)); err != nil {
			t.Fatal(err)
		}
		w.secret[name] = e.Secret
	}
	w.ts = httptest.NewServer(NewHTTPServer(w.svc).Routes())
	t.Cleanup(w.ts.Close)
	return w
}

func (w *approvalWorld) challenge(t *testing.T, name, kind string) string {
	t.Helper()
	token, _, err := w.svc.Login(context.Background(), name, name+"-pass")
	var required *application.MFAChallengeRequired
	if token != "" || !errors.As(err, &required) || required.Kind != kind {
		t.Fatalf("%s: token=%q err=%v, want a %s challenge", name, token, err, kind)
	}
	return required.Challenge
}

func (w *approvalWorld) do(t *testing.T, method, path, body string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest(method, w.ts.URL+path, strings.NewReader(body))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res, string(raw)
}

func (w *approvalWorld) pending(t *testing.T, name string) []map[string]any {
	t.Helper()
	res, body := w.do(t, http.MethodGet, "/auth/v1/internal/users/"+w.ids[name]+"/login-approvals", "")
	var out struct{ Items []map[string]any }
	if res.StatusCode != http.StatusOK || res.Header.Get("Cache-Control") != "no-store" || json.Unmarshal([]byte(body), &out) != nil || out.Items == nil {
		t.Fatalf("list %s: %d %q %s", name, res.StatusCode, res.Header.Get("Cache-Control"), body)
	}
	return out.Items
}

func TestLoginApprovalHTTP_OffEveryRouteIs404(t *testing.T) {
	w := newApprovalWorld(t, false, 0)
	ch := w.challenge(t, "alice", domain.MFAVerify)
	for _, c := range []struct{ method, path, body string }{
		{http.MethodPost, "/auth/v1/mfa/push/start", fmt.Sprintf(`{"challenge":%q,"application":"admin"}`, ch)},
		{http.MethodPost, "/auth/v1/mfa/push/poll", fmt.Sprintf(`{"challenge":%q}`, ch)},
		{http.MethodGet, "/auth/v1/internal/users/" + w.ids["alice"] + "/login-approvals", ""},
		{http.MethodPost, "/auth/v1/internal/users/" + w.ids["alice"] + "/login-approvals/la_0123456789abcdef", `{"decision":"deny"}`},
	} {
		if res, body := w.do(t, c.method, c.path, c.body); res.StatusCode != http.StatusNotFound {
			t.Errorf("off, %s %s: %d %s", c.method, c.path, res.StatusCode, body)
		}
	}
}

func TestLoginApprovalHTTP_TheNumberIsTheScreensOnly_TheApprovalIsTheAccountsOwn_AndGivesOneToken(t *testing.T) {
	w := newApprovalWorld(t, true, 0)
	ch := w.challenge(t, "alice", domain.MFAVerify)

	res, body := w.do(t, http.MethodPost, "/auth/v1/mfa/push/start", fmt.Sprintf(`{"challenge":%q,"application":"user","sourceAddress":"192.0.2.7"}`, ch))
	var started struct {
		Number    string
		ExpiresIn int
	}
	if res.StatusCode != http.StatusOK || res.Header.Get("Cache-Control") != "no-store" || json.Unmarshal([]byte(body), &started) != nil || len(started.Number) != 2 || started.ExpiresIn != 120 {
		t.Fatalf("start: %d %s", res.StatusCode, body)
	}

	res, body = w.do(t, http.MethodPost, "/auth/v1/mfa/push/poll", fmt.Sprintf(`{"challenge":%q}`, ch))
	if res.StatusCode != http.StatusAccepted || !strings.Contains(body, `"pending"`) || strings.Contains(body, "accessToken") {
		t.Fatalf("pending poll: %d %s", res.StatusCode, body)
	}
	res, body = w.do(t, http.MethodPost, "/auth/v1/mfa/push/poll", fmt.Sprintf(`{"challenge":%q}`, ch))
	if res.StatusCode != http.StatusTooManyRequests || res.Header.Get("Retry-After") != "1" {
		t.Fatalf("a second poll in the same second: %d %q %s", res.StatusCode, res.Header.Get("Retry-After"), body)
	}

	items := w.pending(t, "alice")
	if len(items) != 1 || items[0]["application"] != "user" || items[0]["sourceAddress"] != "192.0.2.7" {
		t.Fatalf("alice's pending approval: %v", items)
	}
	_, raw := w.do(t, http.MethodGet, "/auth/v1/internal/users/"+w.ids["alice"]+"/login-approvals", "")
	for _, leak := range []string{"number", "Number", "challenge"} {
		if strings.Contains(raw, leak) {
			t.Fatalf("the approving session is told %q: %s", leak, raw)
		}
	}
	if other := w.pending(t, "bob"); len(other) != 0 {
		t.Fatalf("bob sees alice's approval: %v", other)
	}
	id := items[0]["id"].(string)

	decide := func(user, body string) int {
		t.Helper()
		res, _ := w.do(t, http.MethodPost, "/auth/v1/internal/users/"+w.ids[user]+"/login-approvals/"+id, body)
		if res.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("a decision without no-store")
		}
		return res.StatusCode
	}
	approve := fmt.Sprintf(`{"decision":"approve","number":%q}`, started.Number)
	for _, c := range []struct {
		user, body string
		want       int
	}{
		{"bob", approve, http.StatusNotFound},                                         // another account cannot approve it
		{"alice", `{"decision":"approve","number":"123"}`, http.StatusBadRequest},     // a number is two digits
		{"alice", approve[:len(approve)-1] + `,"userId":"x"}`, http.StatusBadRequest}, // no field beyond the decision
		{"alice", `not json`, http.StatusBadRequest},
	} {
		if got := decide(c.user, c.body); got != c.want {
			t.Fatalf("%s %s: %d, want %d", c.user, c.body, got, c.want)
		}
	}
	if res, body := w.do(t, http.MethodPost, "/auth/v1/internal/users/bad%2Fid/login-approvals/"+id, approve); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("a user id out of shape: %d %s", res.StatusCode, body)
	}
	if res, body := w.do(t, http.MethodGet, "/auth/v1/internal/users/"+w.ids["alice"]+"/login-approvals?all=1", ""); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("a query on the list: %d %s", res.StatusCode, body)
	}

	if got := decide("alice", approve); got != http.StatusNoContent {
		t.Fatalf("alice approves: %d", got)
	}
	if got := decide("alice", approve); got != http.StatusNotFound {
		t.Fatalf("a second decision: %d, want 404", got)
	}
	*w.now = w.now.Add(time.Second)
	res, body = w.do(t, http.MethodPost, "/auth/v1/mfa/push/poll", fmt.Sprintf(`{"challenge":%q}`, ch))
	var token struct{ AccessToken string }
	if res.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &token) != nil || token.AccessToken == "" {
		t.Fatalf("approved poll: %d %s", res.StatusCode, body)
	}
	*w.now = w.now.Add(time.Second)
	if res, body := w.do(t, http.MethodPost, "/auth/v1/mfa/push/poll", fmt.Sprintf(`{"challenge":%q}`, ch)); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a second token from one approval: %d %s", res.StatusCode, body)
	}
}

func TestLoginApprovalHTTP_AWrongNumberRefusesTheLogin(t *testing.T) {
	w := newApprovalWorld(t, true, 0)
	ch := w.challenge(t, "alice", domain.MFAVerify)
	_, body := w.do(t, http.MethodPost, "/auth/v1/mfa/push/start", fmt.Sprintf(`{"challenge":%q,"application":"admin"}`, ch))
	var started struct{ Number string }
	_ = json.Unmarshal([]byte(body), &started)
	wrong := "00"
	if started.Number == wrong {
		wrong = "99"
	}
	id := w.pending(t, "alice")[0]["id"].(string)
	if res, body := w.do(t, http.MethodPost, "/auth/v1/internal/users/"+w.ids["alice"]+"/login-approvals/"+id, fmt.Sprintf(`{"decision":"approve","number":%q}`, wrong)); res.StatusCode != http.StatusNoContent {
		t.Fatalf("decision: %d %s", res.StatusCode, body)
	}
	if res, body := w.do(t, http.MethodPost, "/auth/v1/mfa/push/poll", fmt.Sprintf(`{"challenge":%q}`, ch)); res.StatusCode != http.StatusUnauthorized || strings.Contains(body, "accessToken") {
		t.Fatalf("a wrong number: %d %s", res.StatusCode, body)
	}
}

func TestLoginApprovalHTTP_WhatIsOutOfShapeIsRefused(t *testing.T) {
	w := newApprovalWorld(t, true, 0)
	ch := w.challenge(t, "alice", domain.MFAVerify)
	for _, c := range []struct {
		method, path, body string
		want               int
	}{
		{http.MethodGet, "/auth/v1/mfa/push/start", "", http.StatusMethodNotAllowed},
		{http.MethodGet, "/auth/v1/mfa/push/poll", "", http.StatusMethodNotAllowed},
		{http.MethodPost, "/auth/v1/mfa/push/start", "not json", http.StatusBadRequest},
		{http.MethodPost, "/auth/v1/mfa/push/poll", "not json", http.StatusBadRequest},
		{http.MethodPost, "/auth/v1/mfa/push/start", fmt.Sprintf(`{"challenge":%q,"application":"root"}`, ch), http.StatusUnauthorized},
		{http.MethodPost, "/auth/v1/mfa/push/start", fmt.Sprintf(`{"challenge":%q,"application":"admin","sourceAddress":"a\nb"}`, ch), http.StatusUnauthorized},
		{http.MethodPost, "/auth/v1/mfa/push/start", `{"challenge":"unknown","application":"admin"}`, http.StatusUnauthorized},
		{http.MethodPost, "/auth/v1/mfa/push/poll", `{"challenge":""}`, http.StatusUnauthorized},
		{http.MethodPost, "/auth/v1/mfa/push/poll", `{"challenge":"never-started"}`, http.StatusUnauthorized},
		{http.MethodPost, "/auth/v1/internal/users/" + w.ids["alice"] + "/login-approvals/not-an-approval", `{"decision":"deny"}`, http.StatusNotFound},
	} {
		res, body := w.do(t, c.method, c.path, c.body)
		if res.StatusCode != c.want {
			t.Errorf("%s %s %s: %d %s, want %d", c.method, c.path, c.body, res.StatusCode, body, c.want)
		}
		if res.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s: Cache-Control %q", c.method, c.path, res.Header.Get("Cache-Control"))
		}
	}
	// None of these refusals opened an approval for alice.
	if items := w.pending(t, "alice"); len(items) != 0 {
		t.Fatalf("a refused start left an approval: %v", items)
	}
}
