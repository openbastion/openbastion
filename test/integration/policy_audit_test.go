package integration_test

// ADR-0225 (a), on real processes over mutual TLS and PostgreSQL: the creation of a policy is in the
// audit, under its author; the audit stopped, an allow is not created and a deny is, its event sent
// once the audit is back; and a policy no longer locks its own author out, nor names itself.

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
)

func TestPolicyCreation_IsAudited_AndDoesNotLockItsAuthorOut(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set — skipping PostgreSQL-backed integration test (see /NOTES_SANDBOX.md)")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	root, p := repoRoot(t), newTestPKI(t)
	const (
		auditURL = "https://127.0.0.1:20411"
		authzURL = "https://127.0.0.1:20412"
		authnURL = "https://127.0.0.1:20413"
	)
	run := fmt.Sprint(time.Now().UnixNano())
	adm, ops, boss := "adm"+run, "ops"+run, "boss"+run

	truncateAuditEvents(t, db)
	t.Cleanup(func() { truncateAuditEvents(t, db) })
	auditBin := buildBinary(t, root, "./services/recording-audit/audit-service/cmd/audit-service", "audit-225")
	auditEnv := []string{"DATABASE_URL=" + dsn, "AUDIT_CHAIN_KEY_HEX=" + testKMSKeyHex(t), "AUDIT_ANCHOR_FILE=" + t.TempDir() + "/anchors.jsonl"}
	audit := startMTLSService(t, root, auditBin, "20411", p, mtls.AuditService, auditEnv...)
	startMTLSService(t, root, buildBinary(t, root, "./services/access/authorization/cmd/authorization", "authorization-225"), "20412", p, mtls.Authorization,
		"DATABASE_URL="+dsn, "AUDIT_URL="+auditURL, "AUTHENTICATION_URL="+authnURL)
	startMTLSService(t, root, buildBinary(t, root, "./services/access/authentication/cmd/authentication", "authentication-225"), "20413", p, mtls.Authentication,
		"DATABASE_URL="+dsn, "AUDIT_URL="+auditURL, "TOKEN_SIGNING_KEY_HEX="+testKMSKeyHex(t), "SKIP_DEMO_SEED=1")
	gateway := startService(t, root, buildBinary(t, root, "./services/access/api-gateway/cmd/api-gateway", "api-gateway-225"), "20414",
		p.env(mtls.APIGateway, "AUTHENTICATION_URL="+authnURL, "AUTHORIZATION_URL="+authzURL, "AUDIT_URL="+auditURL, "CLIENT_LOGIN_BURST=100")...)

	if _, err := db.Exec(`INSERT INTO policies (id, name, role, resource_pattern, action_pattern, effect) VALUES ($1, 'it', $1, 'authz:policy-admin', '*', 'allow')`, adm); err != nil {
		t.Fatal(err)
	}
	tokenOf := func(name, role string) (id, token string) {
		t.Helper()
		if status, raw := mustCall(t, p.clientAs(t, mtls.AdminCLI), http.MethodPost, authnURL+"/auth/v1/users", map[string]any{"username": name, "displayName": name, "password": "a-long-password", "roles": []string{role}}); status != http.StatusCreated {
			t.Fatalf("user: %d %s", status, raw)
		}
		res, raw := gatewayDo(t, http.MethodPost, gateway.baseURL+"/auth/login", "", "", "", fmt.Sprintf(`{"username":%q,"password":"a-long-password"}`, name))
		var got struct {
			AccessToken string `json:"accessToken"`
		}
		if json.Unmarshal([]byte(raw), &got) != nil || got.AccessToken == "" {
			t.Fatalf("login: %d %s", res.StatusCode, raw)
		}
		if err := db.QueryRow(`SELECT id FROM users WHERE username = $1`, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id, got.AccessToken
	}
	bossID, bossToken := tokenOf(boss, adm)
	opsID, opsToken := tokenOf("dave"+run, ops)

	create := func(token, name, role, resource, action, effect string, status int, says string) (id string) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"name": name, "role": role, "resourcePattern": resource, "actionPattern": action, "effect": effect, "actorId": "usr_forged"})
		res, raw := gatewayDo(t, http.MethodPost, gateway.baseURL+"/policies", token, "", "", string(body))
		if res.StatusCode != status || !strings.Contains(raw, says) {
			t.Fatalf("%s: %d %s, want %d %q", name, res.StatusCode, raw, status, says)
		}
		var got struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal([]byte(raw), &got)
		return got.ID
	}
	events := func(where string, args ...any) (n int) {
		t.Helper()
		if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE action = 'authz.policy_created' AND `+where, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// An allow, a duplicate, a refusal: one event each that is true.
	allow := create(bossToken, "dba", ops, "vault:account:a"+run, "session:create", "allow", 201, "")
	if events(`resource_id = $1 AND actor_id = $2 AND success AND details->>'role' = $3 AND details->>'effect' = 'allow' AND details->>'resource_pattern' = $4`, allow, bossID, ops, "vault:account:a"+run) != 1 {
		t.Fatal("the allow is not in the audit under its author")
	}
	create(bossToken, "again", ops, "vault:account:a"+run, "session:create", "allow", 409, "already exists")
	if n := events(`actor_id = $1 AND success`, bossID); n != 1 {
		t.Fatalf("%d creations in the audit after a duplicate, want 1", n)
	}
	create(opsToken, "mine", ops, "vault:*", "*", "allow", 403, "access denied")
	if events(`actor_id = $1 AND NOT success AND resource_id = 'authz:policy-admin'`, opsID) != 1 {
		t.Fatal("the refusal is not in the audit")
	}

	// The author does not lock the door behind them, and can still create.
	create(bossToken, "oops", adm, "*", "*", "deny", 409, "your own right")
	create(bossToken, "typo", ops, "r", "a", "Allow", 400, "allow or deny")

	// The audit stopped: no allow, and a deny all the same.
	_ = audit.cmd.Process.Kill()
	_ = audit.cmd.Wait()
	create(bossToken, "late", ops, "vault:account:late"+run, "session:create", "allow", 503, "unavailable") // the cause stays inside (ADR-0043)
	deny := create(bossToken, "secret incident", ops, "vault:account:a"+run, "*", "deny", 201, "")
	status, raw := mustCall(t, p.clientAs(t, mtls.SessionBroker), http.MethodPost, authzURL+"/authz/v1/check-access",
		map[string]any{"actor_roles": []string{ops}, "resource": "vault:account:a" + run, "action": "session:create"})
	if status != http.StatusOK || !strings.Contains(string(raw), `"allowed":false`) || !strings.Contains(string(raw), "an explicit policy denies this access") || strings.Contains(string(raw), "incident") {
		t.Fatalf("the deny: %d %s", status, raw)
	}
	var late, owed int
	if err := db.QueryRow(`SELECT (SELECT count(*) FROM policies WHERE resource_pattern = $1), (SELECT count(*) FROM authorization_audit_owed WHERE resource_id = $2)`, "vault:account:late"+run, deny).Scan(&late, &owed); err != nil || late != 0 || owed != 1 {
		t.Fatalf("%d allow(s) without audit, %d event(s) owed, %v", late, owed, err)
	}

	// Back: the event arrives, once.
	startMTLSService(t, root, auditBin, "20411", p, mtls.AuditService, auditEnv...)
	deadline := time.Now().Add(40 * time.Second)
	for events(`resource_id = $1 AND actor_id = $2 AND success`, deny, bossID) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the owed event never arrived")
		}
		time.Sleep(200 * time.Millisecond)
	}
	time.Sleep(1500 * time.Millisecond)
	if n := events(`resource_id = $1`, deny); n != 1 {
		t.Fatalf("the event arrived %d times", n)
	}
}
