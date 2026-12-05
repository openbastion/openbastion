package interfaces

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

// ADR-0163 §4: GET /auth/v1/internal/users/{user_id}/profile, a user's own profile, for the Gateway.

func profileServer(t *testing.T, users domain.UserRepository, mfa domain.MFARepository) *httptest.Server {
	t.Helper()
	store := infrastructure.NewInMemoryStore()
	if users == nil {
		users = store
	}
	svc := application.NewAuthenticationService(users, infrastructure.Argon2Hasher{}, infrastructure.NewTokenIssuer(make([]byte, 32)), time.Hour)
	if mfa != nil {
		svc.WithMFA(nil, mfa, nil)
	}
	ts := httptest.NewServer(NewHTTPServer(svc).Routes())
	t.Cleanup(ts.Close)
	return ts
}

func getProfile(t *testing.T, ts *httptest.Server, path string) (int, http.Header, map[string]any, string) {
	t.Helper()
	res, err := http.Get(ts.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	var got map[string]any
	_ = json.Unmarshal(raw, &got)
	return res.StatusCode, res.Header, got, string(raw)
}

func TestUserProfile_IdentityAndSecondFactorState_WithoutAnySecret(t *testing.T) {
	store := infrastructure.NewInMemoryStore()
	ctx := context.Background()
	u := &domain.User{ID: "user_alice", Username: "alice", DisplayName: "Alice A.", PasswordHash: "$argon2id$secret-hash", Roles: []string{"dba", "auditor"},
		IdentitySource: domain.SourceOIDC, IdentityProvider: "corp", ExternalSubject: "ext-sub-123"}
	if err := store.Create(ctx, u); err != nil {
		t.Fatal(err)
	}
	if err := store.SetTOTP(ctx, u.ID, []byte("sealed-totp-secret"), 1); err != nil {
		t.Fatal(err)
	}
	newer := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	older := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	used := time.Date(2026, 12, 4, 8, 30, 0, 0, time.UTC)
	for _, c := range []domain.WebAuthnCredential{
		{ID: []byte("key-id-newer"), Data: []byte("public-key-newer"), CreatedAt: newer},
		{ID: []byte("key-id-older"), Data: []byte("public-key-older"), CreatedAt: older, LastUsedAt: used},
	} {
		if ok, err := store.AddWebAuthnCredential(ctx, u.ID, c, 10); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
	ts := profileServer(t, store, store)
	code, h, got, raw := getProfile(t, ts, "/auth/v1/internal/users/user_alice/profile")
	if code != http.StatusOK || h.Get("Cache-Control") != "no-store" || h.Get("Content-Type") != "application/json" {
		t.Fatalf("%d %v %s", code, h, raw)
	}
	if got["exists"] != true || got["active"] != true || got["username"] != "alice" || got["display_name"] != "Alice A." || got["identity_source"] != "oidc" {
		t.Fatalf("identity %s", raw)
	}
	if roles, _ := got["roles"].([]any); len(roles) != 2 || roles[0] != "dba" {
		t.Fatalf("roles %s", raw)
	}
	mfa, _ := got["mfa"].(map[string]any)
	keys, _ := mfa["security_keys"].([]any)
	if mfa["totp"] != true || len(keys) != 2 {
		t.Fatalf("mfa %s", raw)
	}
	first, _ := keys[0].(map[string]any)
	second, _ := keys[1].(map[string]any)
	if len(first) != 2 || first["created_at"] != "2026-10-01T09:00:00Z" || first["last_used_at"] != "2026-12-04T08:30:00Z" {
		t.Fatalf("the older key first, with its last use: %s", raw)
	}
	if len(second) != 1 || second["created_at"] != "2026-11-20T10:00:00Z" {
		t.Fatalf("a key never used has no last use: %s", raw)
	}
	for _, leak := range []string{"secret", "argon2", "ext-sub-123", "corp", "key-id", "public-key", "a2V5", "provider", "password"} {
		if strings.Contains(raw, leak) {
			t.Fatalf("the profile holds %q: %s", leak, raw)
		}
	}
}

func TestUserProfile_WithoutSecondFactor_AndLocalByDefault(t *testing.T) {
	store := infrastructure.NewInMemoryStore()
	if err := store.Create(context.Background(), &domain.User{ID: "user_bob", Username: "bob", DisplayName: "Bob"}); err != nil {
		t.Fatal(err)
	}
	for name, mfa := range map[string]domain.MFARepository{"mfa off": nil, "nothing enrolled": store} {
		_, _, got, raw := getProfile(t, profileServer(t, store, mfa), "/auth/v1/internal/users/user_bob/profile")
		m, _ := got["mfa"].(map[string]any)
		keys, ok := m["security_keys"].([]any)
		if got["identity_source"] != "local" || m["totp"] != false || !ok || len(keys) != 0 {
			t.Fatalf("%s: %s", name, raw)
		}
		if roles, ok := got["roles"].([]any); !ok || len(roles) != 0 {
			t.Fatalf("%s: roles must be an empty list: %s", name, raw)
		}
	}
}

func TestUserProfile_UnknownOrDisabledCarriesNothingElse(t *testing.T) {
	store := infrastructure.NewInMemoryStore()
	disabledAt := time.Now()
	if err := store.Create(context.Background(), &domain.User{ID: "user_gone", Username: "gone-login", DisplayName: "Gone Name", Roles: []string{"dba"}, DisabledAt: &disabledAt}); err != nil {
		t.Fatal(err)
	}
	ts := profileServer(t, store, store)
	for path, want := range map[string]map[string]any{
		"/auth/v1/internal/users/user_gone/profile":    {"user_id": "user_gone", "exists": true, "active": false},
		"/auth/v1/internal/users/user_unknown/profile": {"user_id": "user_unknown", "exists": false, "active": false},
	} {
		code, _, got, raw := getProfile(t, ts, path)
		if code != http.StatusOK || len(got) != 3 {
			t.Fatalf("%s: %d %s", path, code, raw)
		}
		for k, v := range want {
			if got[k] != v {
				t.Fatalf("%s: %s", path, raw)
			}
		}
	}
}

func TestUserProfile_RefusesWhatIsOutOfShape(t *testing.T) {
	ts := profileServer(t, nil, nil)
	for _, path := range []string{
		"/auth/v1/internal/users/user%20x/profile",
		"/auth/v1/internal/users/" + strings.Repeat("a", 129) + "/profile",
		"/auth/v1/internal/users/user_alice/profile?username=bob",
	} {
		if code, _, _, raw := getProfile(t, ts, path); code != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", path, code, raw)
		}
	}
	res, err := http.Post(ts.URL+"/auth/v1/internal/users/user_alice/profile", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST: %d", res.StatusCode)
	}
}

// failingUsers and failingMFA stand for a database that does not answer: the profile is
// unavailable, never an inactive account nor a profile without its second factor.
type failingUsers struct{ domain.UserRepository }

func (failingUsers) GetByID(context.Context, string) (*domain.User, error) {
	return nil, errors.New("database down")
}

type failingMFA struct {
	domain.MFARepository
	totp, keys bool
}

func (f failingMFA) TOTP(ctx context.Context, id string) ([]byte, int64, error) {
	if f.totp {
		return nil, 0, errors.New("database down")
	}
	return f.MFARepository.TOTP(ctx, id)
}

func (f failingMFA) WebAuthnCredentials(ctx context.Context, id string) ([]domain.WebAuthnCredential, error) {
	if f.keys {
		return nil, errors.New("database down")
	}
	return f.MFARepository.WebAuthnCredentials(ctx, id)
}

func TestUserProfile_AStoreThatFailsIs503_NotAPartialProfile(t *testing.T) {
	store := infrastructure.NewInMemoryStore()
	if err := store.Create(context.Background(), &domain.User{ID: "user_alice", Username: "alice"}); err != nil {
		t.Fatal(err)
	}
	for name, ts := range map[string]*httptest.Server{
		"users":    profileServer(t, failingUsers{store}, store),
		"totp":     profileServer(t, store, failingMFA{MFARepository: store, totp: true}),
		"webauthn": profileServer(t, store, failingMFA{MFARepository: store, keys: true}),
	} {
		code, h, _, raw := getProfile(t, ts, "/auth/v1/internal/users/user_alice/profile")
		if code != http.StatusServiceUnavailable || h.Get("Cache-Control") != "no-store" || strings.Contains(raw, "alice") || strings.Contains(raw, "database") {
			t.Fatalf("%s: %d %s", name, code, raw)
		}
	}
}
