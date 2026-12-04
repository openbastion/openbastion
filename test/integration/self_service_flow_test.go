package integration_test

// ADR-0161, increment 4: an operator's self-service reads end to end, on real processes, the
// Session Broker on a real PostgreSQL.
//
//   - GET /me/accounts is, account by account, what session:create decides: a deny policy takes
//     an account out, a policy on the resource with another action gives nothing, and every
//     account in the catalogue is one a session can be created on.
//   - GET /me/sessions lists the caller's sessions and nobody else's; a row changed in the
//     database outside the Broker makes the page unavailable rather than missing.
//   - Nothing about a target travels, and the client never names who it is.

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestSelfService_EndToEnd_TheCatalogueIsTheDecision_AndOnesSessionsAreOnesOwn(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set — skipping PostgreSQL-backed integration test (see /NOTES_SANDBOX.md)")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	root := repoRoot(t)
	audit := startService(t, root, buildBinary(t, root, "./services/recording-audit/audit-service/cmd/audit-service", "audit-ss"), "19580")
	authzBin := buildBinary(t, root, "./services/access/authorization/cmd/authorization", "authz-ss")
	authz := startService(t, root, authzBin, "19581")
	authn := startService(t, root, buildBinary(t, root, "./services/access/authentication/cmd/authentication", "authn-ss"), "19582", "SKIP_DEMO_SEED=1")
	vault := startService(t, root, buildBinary(t, root, "./services/vault/password-vault/cmd/password-vault", "vault-ss"), "19583",
		"SKIP_DEMO_SEED=1", "AUTHORIZATION_URL="+authz.baseURL, "AUDIT_URL="+audit.baseURL)
	broker := startService(t, root, buildBinary(t, root, "./services/access/session-broker/cmd/session-broker", "broker-ss"), "19584",
		"DATABASE_URL="+dsn, "AUTHORIZATION_URL="+authz.baseURL, "VAULT_URL="+vault.baseURL, "AUDIT_URL="+audit.baseURL,
		"SSH_PROXY_URL=http://127.0.0.1:1")
	gateway := startService(t, root, buildBinary(t, root, "./services/access/api-gateway/cmd/api-gateway", "gateway-ss"), "19585",
		"AUTHENTICATION_URL="+authn.baseURL, "SESSION_BROKER_URL="+broker.baseURL, "VAULT_URL="+vault.baseURL,
		"AUTHORIZATION_URL="+authz.baseURL, "AUDIT_URL="+audit.baseURL,
		"CLIENT_LOGIN_BURST=20", "CLIENT_REQUEST_BURST=1000", "SESSION_REQUEST_BURST=50")

	// Unique per run: the Broker's database outlives the test.
	run := fmt.Sprintf("ss%d", time.Now().UnixNano())
	acc := func(s string) string { return run + "_" + s }
	policy := func(role, resource, action, effect string) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"name": role + "-" + effect + "-" + action + "-" + resource, "role": role, "resourcePattern": resource,
			"actionPattern": action, "effect": effect, "createdBy": "it-admin", "actorRoles": []string{"platform-admin"}})
		resp, err := http.Post(authz.baseURL+"/authz/v1/policies", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("policy %s %s %s on %s: %d", effect, role, action, resource, resp.StatusCode)
		}
	}
	opsRole, halfRole := run+"-ops", run+"-half"
	policy("vault-admin", "vault:account-admin:*", "*", "allow")
	// ops may create a session on every account of this run, but b is denied, and nobody has a
	// word to say about d's neighbour outside the run.
	policy(opsRole, "vault:account:"+run+"_*", "session:create", "allow")
	policy(opsRole, "vault:account:"+acc("b"), "session:create", "deny")
	// half holds the right resource with another action, and the right action elsewhere.
	policy(halfRole, "vault:account:"+acc("a"), "session:read", "allow")
	policy(halfRole, "vault:account:elsewhere", "session:create", "allow")

	authCreateUser(t, authn.baseURL, "ss-admin", "Admin", "admin-password-123", []string{"platform-admin", "vault-admin"})
	authCreateUser(t, authn.baseURL, "ss-alice", "Alice", "alice-password-123", []string{opsRole})
	authCreateUser(t, authn.baseURL, "ss-bob", "Bob", "bob-password-1234", []string{opsRole})
	authCreateUser(t, authn.baseURL, "ss-carol", "Carol", "carol-password-12", []string{halfRole})
	login := func(user, password string) string {
		t.Helper()
		token, status := gatewayLogin(t, gateway.baseURL, user, password)
		if status != http.StatusOK {
			t.Fatalf("login %s: %d", user, status)
		}
		return token
	}
	admin, alice, bob, carol := login("ss-admin", "admin-password-123"), login("ss-alice", "alice-password-123"), login("ss-bob", "bob-password-1234"), login("ss-carol", "carol-password-12")
	aliceID, bobID := userIDOf(t, alice), userIDOf(t, bob)

	const targetHost, loginName = "10.77.0.9:22", "svc-login-ss"
	for _, s := range []string{"a", "b", "c", "d"} {
		if status := gatewayOnboardAccount(t, gateway.baseURL, admin, acc(s), "name-"+acc(s), loginName, targetHost+s, "secret-"+s); status != http.StatusCreated {
			t.Fatalf("onboard %s: %d", acc(s), status)
		}
	}

	get := func(token, path string) (int, []byte) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, gateway.baseURL+path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, raw
	}
	catalogue := func(token string) []string {
		t.Helper()
		status, raw := get(token, "/me/accounts")
		if status != http.StatusOK {
			t.Fatalf("catalogue: %d %s", status, raw)
		}
		for _, leak := range []string{targetHost, loginName, "targetHost", "username", "hostKey", "secret-"} {
			if strings.Contains(string(raw), leak) {
				t.Fatalf("the catalogue carries %q: %s", leak, raw)
			}
		}
		var body struct {
			Accounts []struct{ ID string }
		}
		_ = json.Unmarshal(raw, &body)
		var ids []string
		for _, a := range body.Accounts {
			if strings.HasPrefix(a.ID, run) {
				ids = append(ids, strings.TrimPrefix(a.ID, run+"_"))
			}
		}
		sort.Strings(ids)
		return ids
	}

	var aliceSessions []string
	t.Run("the catalogue is, account by account, the decision a session request gets", func(t *testing.T) {
		if got := fmt.Sprint(catalogue(alice)); got != "[a c d]" {
			t.Fatalf("alice's catalogue %s, want [a c d]: b is denied", got)
		}
		if got := fmt.Sprint(catalogue(carol)); got != "[]" {
			t.Fatalf("carol's catalogue %s: the resource with another action, or the action elsewhere, gives nothing", got)
		}
		for _, s := range []string{"a", "b", "c", "d"} {
			sess, status := gatewayCreateSession(t, gateway.baseURL, alice, "forged", []string{"platform-admin"}, acc(s))
			want := http.StatusCreated
			if s == "b" {
				want = http.StatusForbidden
			}
			if status != want {
				t.Fatalf("alice's session on %s: %d, want %d — the catalogue and the request disagree", s, status, want)
			}
			if sess != nil {
				aliceSessions = append(aliceSessions, sess.ID)
			}
		}
		for _, s := range []string{"a", "c"} {
			if _, status := gatewayCreateSession(t, gateway.baseURL, carol, "forged", nil, acc(s)); status != http.StatusForbidden {
				t.Fatalf("carol's session on %s: %d, want 403 like her empty catalogue", s, status)
			}
		}
		if _, status := gatewayCreateSession(t, gateway.baseURL, bob, "forged", nil, acc("a")); status != http.StatusCreated {
			t.Fatalf("bob's session: %d", status)
		}
	})

	mine := func(token, query string) (int, []string, []byte) {
		t.Helper()
		status, raw := get(token, "/me/sessions"+query)
		var page struct {
			Sessions []struct{ ID, Status, RequestedBy string }
		}
		_ = json.Unmarshal(raw, &page)
		var out []string
		for _, s := range page.Sessions {
			out = append(out, s.RequestedBy+":"+s.Status)
		}
		return status, out, raw
	}

	t.Run("one's sessions are one's own, the refused request included", func(t *testing.T) {
		status, got, raw := mine(alice, "")
		if status != http.StatusOK {
			t.Fatalf("alice: %d %s", status, raw)
		}
		// Three granted, and the request on b, refused and recorded as denied.
		want := []string{aliceID + ":active", aliceID + ":active", aliceID + ":denied", aliceID + ":active"}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("alice's sessions %v, want %v (newest first)", got, want)
		}
		for _, id := range aliceSessions {
			if !strings.Contains(string(raw), id) {
				t.Fatalf("alice's session %s is missing from %s", id, raw)
			}
		}
		if _, got, _ := mine(alice, "?status=denied"); len(got) != 1 {
			t.Fatalf("alice's denied sessions: %v", got)
		}
		if status, got, _ := mine(bob, ""); status != http.StatusOK || fmt.Sprint(got) != "["+bobID+":active]" {
			t.Fatalf("bob: %d %v, want his one session", status, got)
		}
		if status, got, _ := mine(carol, ""); status != http.StatusOK || len(got) != 2 {
			t.Fatalf("carol: %d %v, want her two refused requests", status, got)
		}
	})

	t.Run("the client never names who it is", func(t *testing.T) {
		for _, path := range []string{"/me/sessions?callerId=" + url.QueryEscape(bobID), "/me/sessions?requestedBy=" + url.QueryEscape(bobID),
			"/me/accounts?actorRoles=platform-admin", "/me/accounts?callerId=" + url.QueryEscape(bobID)} {
			if status, _ := get(alice, path); status != http.StatusBadRequest {
				t.Errorf("%s: %d, want 400", path, status)
			}
		}
	})

	t.Run("a session row changed outside the Broker makes its requester's page unavailable, not shorter", func(t *testing.T) {
		var justification string
		if err := db.QueryRow(`SELECT justification FROM sessions WHERE id = $1`, aliceSessions[0]).Scan(&justification); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`UPDATE sessions SET justification = 'rewritten in the database' WHERE id = $1`, aliceSessions[0]); err != nil {
			t.Fatal(err)
		}
		status, got, raw := mine(alice, "")
		if _, err := db.Exec(`UPDATE sessions SET justification = $1 WHERE id = $2`, justification, aliceSessions[0]); err != nil {
			t.Fatal(err)
		}
		if status != http.StatusServiceUnavailable || len(got) != 0 || strings.Contains(string(raw), aliceSessions[0]) {
			t.Fatalf("a tampered row: %d %v %s, want 503 and nothing", status, got, raw)
		}
		if status, got, _ := mine(bob, ""); status != http.StatusOK || len(got) != 1 {
			t.Fatalf("bob's page does not hold the row: %d %v", status, got)
		}
		if status, got, _ := mine(alice, ""); status != http.StatusOK || len(got) != 4 {
			t.Fatalf("the row restored: %d %v", status, got)
		}
	})

	t.Run("no catalogue without the Authorization Service, not a partial one", func(t *testing.T) {
		stopService(t, authz)
		status, raw := get(alice, "/me/accounts")
		if status != http.StatusServiceUnavailable || strings.Contains(string(raw), run) {
			t.Fatalf("Authorization down: %d %s, want 503 and no account", status, raw)
		}
	})
}
