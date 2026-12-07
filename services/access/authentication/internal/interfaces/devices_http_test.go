package interfaces

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
)

// ADR-0175: GET and PATCH /auth/v1/internal/users/{user_id}/devices, a holder's means of signing
// in, for the Gateway.

func devicesWorld(t *testing.T) (*httptest.Server, *infrastructure.InMemoryStore) {
	t.Helper()
	store := infrastructure.NewInMemoryStore()
	ctx := context.Background()
	for _, u := range []*domain.User{
		{ID: "user_alice", Username: "alice", Roles: []string{"dba"}},
		{ID: "user_bob", Username: "bob", Roles: []string{"dba"}},
	} {
		if err := store.Create(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	used := time.Date(2026, 12, 4, 8, 30, 0, 0, time.UTC)
	for _, k := range []struct {
		user string
		c    domain.WebAuthnCredential
	}{
		{"user_alice", domain.WebAuthnCredential{ID: []byte("alice-key-1"), Data: []byte("pk"), Name: "Bureau", CreatedAt: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), LastUsedAt: used}},
		{"user_bob", domain.WebAuthnCredential{ID: []byte("bob-key-1"), Data: []byte("pk"), CreatedAt: time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)}},
	} {
		if ok, err := store.AddWebAuthnCredential(ctx, k.user, k.c, 5); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
	return profileServer(t, store, store), store
}

func listDevices(t *testing.T, ts *httptest.Server, user string) (int, string, []map[string]any) {
	t.Helper()
	res, err := http.Get(ts.URL + "/auth/v1/internal/users/" + user + "/devices")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control %q", res.Header.Get("Cache-Control"))
	}
	var body struct {
		Devices []map[string]any `json:"devices"`
	}
	_ = json.Unmarshal(raw, &body)
	return res.StatusCode, string(raw), body.Devices
}

func rename(t *testing.T, ts *httptest.Server, user, id, body string) int {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPatch, ts.URL+"/auth/v1/internal/users/"+user+"/devices/"+id, strings.NewReader(body))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

func TestUserDevices_TheHolderListsThem_WithoutTheCredentialOrItsKey(t *testing.T) {
	ts, _ := devicesWorld(t)
	code, raw, devices := listDevices(t, ts, "user_alice")
	if code != http.StatusOK || len(devices) != 1 {
		t.Fatalf("%d %s", code, raw)
	}
	d := devices[0]
	if d["kind"] != "security-key" || d["name"] != "Bureau" || d["created_at"] != "2026-11-01T00:00:00Z" || d["last_used_at"] != "2026-12-04T08:30:00Z" {
		t.Fatalf("%s", raw)
	}
	for _, leak := range []string{"alice-key-1", "YWxpY2Uta2V5LTE", `"pk"`, "bob"} {
		if strings.Contains(raw, leak) {
			t.Fatalf("the list carries %q: %s", leak, raw)
		}
	}
	if code, raw, _ := listDevices(t, ts, "user_nobody"); code != http.StatusOK || !strings.Contains(raw, `"exists":false`) || strings.Contains(raw, "devices") {
		t.Fatalf("an unknown account: %d %s", code, raw)
	}
	if code, _, _ := listDevices(t, ts, "user%2Falice"); code != http.StatusBadRequest {
		t.Fatalf("a bad identifier: %d", code)
	}
}

func TestUserDevices_ARenameNamesTheHoldersOwnKeyOnly(t *testing.T) {
	ts, _ := devicesWorld(t)
	_, _, alice := listDevices(t, ts, "user_alice")
	_, _, bob := listDevices(t, ts, "user_bob")
	aliceKey, bobKey := alice[0]["id"].(string), bob[0]["id"].(string)

	for _, c := range []struct {
		user, id, body string
		want           int
	}{
		{"user_alice", bobKey, `{"name":"pris"}`, http.StatusNotFound}, // another holder's key
		{"user_alice", "k_AAAAAAAAAAAAAAAAAAAAAA", `{"name":"x"}`, http.StatusNotFound},
		{"user_alice", "not-a-device-id", `{"name":"x"}`, http.StatusBadRequest},
		{"user_alice", aliceKey, `{"name":"a\nb"}`, http.StatusBadRequest}, // out of bounds
		{"user_alice", aliceKey, `{"name":""}`, http.StatusBadRequest},
		{"user_alice", aliceKey, `{}`, http.StatusBadRequest},                            // no name
		{"user_alice", aliceKey, `{"name":"x","kind":"passkey"}`, http.StatusBadRequest}, // unknown field
		{"user_alice", aliceKey, `{"name":"Maison"}`, http.StatusNoContent},
	} {
		if got := rename(t, ts, c.user, c.id, c.body); got != c.want {
			t.Fatalf("%s %s %s: %d, want %d", c.user, c.id, c.body, got, c.want)
		}
	}
	if _, _, alice := listDevices(t, ts, "user_alice"); alice[0]["name"] != "Maison" {
		t.Fatalf("alice's key: %v", alice[0]["name"])
	}
	if _, _, bob := listDevices(t, ts, "user_bob"); bob[0]["name"] != "" {
		t.Fatalf("bob's key renamed: %v", bob[0]["name"])
	}
}
