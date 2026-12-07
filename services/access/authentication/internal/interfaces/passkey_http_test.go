package interfaces

// ADR-0176: the two routes of the passkey login — off 404; a start that names no account and asks
// for the user's verification, never cached; every refusal the same 401.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
)

func passkeyServer(t *testing.T, on bool) *httptest.Server {
	t.Helper()
	store := infrastructure.NewInMemoryStore()
	key, _ := infrastructure.GenerateSigningKey()
	sealer, err := infrastructure.NewMFASealer(testMFAKey)
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := infrastructure.NewWebAuthnVerifier("bastion.example.test", []string{"https://bastion.example.test"})
	if err != nil {
		t.Fatal(err)
	}
	svc := application.NewAuthenticationService(store, infrastructure.Argon2Hasher{}, infrastructure.NewTokenIssuer(key), time.Hour).
		WithMFA([]string{"dba"}, store, sealer).WithWebAuthn(verifier, nil)
	if on {
		svc.WithPasskeyLogin(store)
	}
	ts := httptest.NewServer(NewHTTPServer(svc).Routes())
	t.Cleanup(ts.Close)
	return ts
}

// GET /auth/v1/passkey says whether the login page offers a passkey, and nothing else.
func TestPasskeyHTTP_TheInfoSaysOnOrOff_AndNothingElse(t *testing.T) {
	for _, on := range []bool{false, true} {
		ts := passkeyServer(t, on)
		res, err := http.Get(ts.URL + "/auth/v1/passkey")
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		_ = json.NewDecoder(res.Body).Decode(&got)
		res.Body.Close()
		if res.StatusCode != http.StatusOK || len(got) != 1 || got["enabled"] != on {
			t.Fatalf("on=%v: %d %v", on, res.StatusCode, got)
		}
	}
	if res, _ := post(t, passkeyServer(t, true), "/auth/v1/passkey", `{}`); res.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST: %d", res.StatusCode)
	}
}

func TestPasskeyHTTP_OffIs404(t *testing.T) {
	ts := passkeyServer(t, false)
	for _, path := range []string{"/auth/v1/passkey/start", "/auth/v1/passkey/verify"} {
		if res, body := post(t, ts, path, `{}`); res.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d %s", path, res.StatusCode, body)
		}
	}
}

func TestPasskeyHTTP_TheStartNamesNoAccount_AsksForTheUser_AndEveryRefusalIsAlike(t *testing.T) {
	ts := passkeyServer(t, true)
	res, body := post(t, ts, "/auth/v1/passkey/start", `{}`)
	if res.StatusCode != http.StatusOK || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("start: %d %q %s", res.StatusCode, res.Header.Get("Cache-Control"), body)
	}
	var start struct {
		Challenge string `json:"challenge"`
		ExpiresIn int    `json:"expiresIn"`
		WebAuthn  struct {
			PublicKey map[string]json.RawMessage `json:"publicKey"`
		} `json:"webauthn"`
	}
	if err := json.Unmarshal([]byte(body), &start); err != nil || start.Challenge == "" || start.ExpiresIn != 300 {
		t.Fatalf("start: %s %v", body, err)
	}
	pk := start.WebAuthn.PublicKey
	if _, named := pk["allowCredentials"]; named || string(pk["userVerification"]) != `"required"` || string(pk["rpId"]) != `"bastion.example.test"` {
		t.Fatalf("the options: %s", body)
	}
	// What is not an answer is refused alike: no challenge, an unknown one, an assertion that
	// does not parse — and the challenge, answered once, is spent.
	assertion := `{"id":"AAAA","rawId":"AAAA","type":"public-key","response":{"clientDataJSON":"e30","authenticatorData":"AAAA","signature":"AAAA","userHandle":"dXNlcg"}}`
	for _, c := range []string{
		`{"challenge":"` + start.Challenge + `","credential":` + assertion + `}`,
		`{"challenge":"` + start.Challenge + `","credential":` + assertion + `}`,
		`{"challenge":"unknown","credential":` + assertion + `}`,
		`{"challenge":"","credential":{}}`,
		`{"challenge":"` + strings.Repeat("a", 200) + `","credential":{}}`,
	} {
		res, body := post(t, ts, "/auth/v1/passkey/verify", c)
		if res.StatusCode != http.StatusUnauthorized || body != "the passkey was refused\n" {
			t.Errorf("%.60s: %d %q", c, res.StatusCode, body)
		}
	}
	for _, c := range []struct{ path, body string }{
		{"/auth/v1/passkey/start", `{"username":"root"}`},
		{"/auth/v1/passkey/verify", `{"challenge":"c","credential":{},"userId":"user_1"}`},
	} {
		if res, body := post(t, ts, c.path, c.body); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s %s: %d %s", c.path, c.body, res.StatusCode, body)
		}
	}
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/auth/v1/passkey/start", nil)
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET: %v %v", res.StatusCode, err)
	}
}
