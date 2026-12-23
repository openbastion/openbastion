package integration_test

// ADR-0229, on real processes over mutual TLS and PostgreSQL, by openbastion-cli itself: an account
// disabled while the Audit Service is stopped is out at its next request, its session is cut, and the
// audit gets the event once it is back, once.

import (
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/mtls/pki"
)

func TestUserDisable_CutsEverything_WithTheAuditStopped_OverMutualTLS(t *testing.T) {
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
	auditBin := buildBinary(t, root, "./services/recording-audit/audit-service/cmd/audit-service", "audit-229")
	authzBin := buildBinary(t, root, "./services/access/authorization/cmd/authorization", "authorization-229")
	authnBin := buildBinary(t, root, "./services/access/authentication/cmd/authentication", "authentication-229")
	vaultBin := buildBinary(t, root, "./services/vault/password-vault/cmd/password-vault", "password-vault-229")
	brokerBin := buildBinary(t, root, "./services/access/session-broker/cmd/session-broker", "session-broker-229")
	gatewayBin := buildBinary(t, root, "./services/access/api-gateway/cmd/api-gateway", "api-gateway-229")
	cliBin := buildBinary(t, root, "./cli/openbastion-cli", "openbastion-cli-229")

	const (
		auditURL  = "https://127.0.0.1:20341"
		authzURL  = "https://127.0.0.1:20342"
		authnURL  = "https://127.0.0.1:20343"
		vaultURL  = "https://127.0.0.1:20344"
		brokerURL = "https://127.0.0.1:20345"
	)
	run := fmt.Sprint(time.Now().UnixNano())
	adminRole, vaultRole, dba := "adm"+run, "vlt"+run, "dba"+run
	alice, accountID := "alice"+run, "acc_229"+run

	cert, err := tls.LoadX509KeyPair(pki.CertFile(p.dir, mtls.SSHProxy), pki.KeyFile(p.dir, mtls.SSHProxy))
	if err != nil {
		t.Fatal(err)
	}
	proxy := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"tickets_revoked":0,"connections_cut":1}`))
	}))
	proxy.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	proxy.StartTLS()
	t.Cleanup(proxy.Close)

	truncateAuditEvents(t, db)
	t.Cleanup(func() { truncateAuditEvents(t, db) })
	auditEnv := []string{"DATABASE_URL=" + dsn, "AUDIT_CHAIN_KEY_HEX=" + testKMSKeyHex(t), "AUDIT_ANCHOR_FILE=" + t.TempDir() + "/anchors.jsonl"}
	audit := startMTLSService(t, root, auditBin, "20341", p, mtls.AuditService, auditEnv...)
	startMTLSService(t, root, authzBin, "20342", p, mtls.Authorization, "DATABASE_URL="+dsn, "SESSION_BROKER_URL="+brokerURL)
	startMTLSService(t, root, authnBin, "20343", p, mtls.Authentication, "DATABASE_URL="+dsn, "SESSION_BROKER_URL="+brokerURL, "AUDIT_URL="+auditURL,
		"TOKEN_SIGNING_KEY_HEX="+testKMSKeyHex(t), "SKIP_DEMO_SEED=1")
	startMTLSService(t, root, vaultBin, "20344", p, mtls.PasswordVault, "DATABASE_URL="+dsn, "SESSION_BROKER_URL="+brokerURL,
		"KMS_KEY_HEX="+testKMSKeyHex(t), "SKIP_DEMO_SEED=1", "AUTHORIZATION_URL="+authzURL, "AUDIT_URL="+auditURL)
	startMTLSService(t, root, brokerBin, "20345", p, mtls.SessionBroker, "DATABASE_URL="+dsn, "AUTHORIZATION_URL="+authzURL, "AUTHENTICATION_URL="+authnURL,
		"VAULT_URL="+vaultURL, "AUDIT_URL="+auditURL, "SSH_PROXY_URL="+proxy.URL)
	const empty = `TRUNCATE session_reevaluations, session_reevaluation_requests, session_shadow_requests, session_shadow_budgets, session_workflow_outbox, sessions`
	if _, err := db.Exec(empty); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec(empty) })
	gateway := startService(t, root, gatewayBin, "20346", p.env(mtls.APIGateway, "AUTHENTICATION_URL="+authnURL, "SESSION_BROKER_URL="+brokerURL,
		"VAULT_URL="+vaultURL, "AUTHORIZATION_URL="+authzURL, "CLIENT_LOGIN_BURST=100")...)

	cli := func(stdin string, args ...string) string {
		t.Helper()
		cmd := exec.Command(cliBin, args...)
		cmd.Env = append(buildEnv(root), p.env(mtls.AdminCLI)...)
		cmd.Stdin = strings.NewReader(stdin)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("openbastion-cli %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}
	count := func(query string, args ...any) (n int) {
		t.Helper()
		if err := db.QueryRow(query, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	details := func(action string) (actor string, d map[string]string) {
		t.Helper()
		var raw []byte
		if err := db.QueryRow(`SELECT COALESCE(actor_id, ''), details FROM audit_events WHERE action = $1 AND resource_type = 'account' AND resource_id = $2`, action, alice).Scan(&actor, &raw); err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		if err := json.Unmarshal(raw, &d); err != nil {
			t.Fatal(err)
		}
		return actor, d
	}

	cli("alice-pass\n", "user", "create", "-authn", authnURL, "-username", alice, "-roles", dba+",extra")
	if actor, d := details("auth.user_created"); actor != mtls.AdminCLI || d["roles"] != dba+",extra" {
		t.Fatalf("the creation in the audit: %q %v", actor, d)
	}
	asGateway := p.clientAs(t, mtls.APIGateway)
	if _, err := db.Exec(`INSERT INTO policies (id, name, role, resource_pattern, action_pattern, effect) VALUES ($1, 'it', $1, 'authz:policy-admin', '*', 'allow')`, adminRole); err != nil {
		t.Fatal(err)
	}
	for role, resource := range map[string]string{vaultRole: "vault:account-admin:*", dba: "vault:account:" + accountID} {
		if status, raw := mustCall(t, asGateway, http.MethodPost, authzURL+"/authz/v1/policies", map[string]any{"name": "it", "role": role,
			"resourcePattern": resource, "actionPattern": "*", "effect": "allow", "createdBy": "it", "actorRoles": []string{adminRole}}); status != http.StatusCreated {
			t.Fatalf("policy: %d %s", status, raw)
		}
	}
	if status, raw := mustCall(t, asGateway, http.MethodPost, vaultURL+"/vault/v1/onboard-account", map[string]any{"id": accountID, "name": accountID, "username": "root",
		"targetHost": "10.0.0.9:22", "protocol": "ssh", "rotationPolicy": "manual", "initialSecret": []byte("s"), "actorRoles": []string{vaultRole},
		"hostKey": targetHostKey}); status != http.StatusCreated {
		t.Fatalf("onboard: %d %s", status, raw)
	}

	public := func(method, path, token string, body any) (int, string) {
		t.Helper()
		raw, _ := json.Marshal(body)
		req, _ := http.NewRequest(method, gateway.baseURL+path, strings.NewReader(string(raw)))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out := new(strings.Builder)
		buf := make([]byte, 4096)
		for {
			n, err := res.Body.Read(buf)
			out.Write(buf[:n])
			if err != nil {
				return res.StatusCode, out.String()
			}
		}
	}
	login := func() (int, string) {
		t.Helper()
		status, raw := public(http.MethodPost, "/auth/login", "", map[string]string{"username": alice, "password": "alice-pass"})
		if status != http.StatusOK {
			return status, raw
		}
		return status, jsonField(t, raw, "accessToken")
	}
	status, token := login()
	if status != http.StatusOK {
		t.Fatalf("login: %d %s", status, token)
	}
	status, raw := public(http.MethodPost, "/sessions", token, map[string]any{"targetAccountId": accountID, "protocol": "ssh", "justification": "j", "durationMinutes": 30})
	if status != http.StatusCreated {
		t.Fatalf("session: %d %s", status, raw)
	}
	session := jsonField(t, raw, "id")
	waitUntil(t, 20*time.Second, "the session asked about, and not due", func() bool {
		return count(`SELECT count(*) FROM session_reevaluations WHERE session_id = $1 AND due_at > now() + interval '20 seconds'`, session) == 1
	})

	// A role taken away: in the audit, and nothing of the session, which another role permits.
	if out := cli("", "user", "set-roles", "-authn", authnURL, "-username", alice, "-roles", dba, "-reason", "extra is no longer needed"); !strings.Contains(out, "removed [extra]") {
		t.Fatalf("%s", out)
	}
	waitUntil(t, 10*time.Second, "the roles' change in the audit", func() bool {
		return count(`SELECT count(*) FROM audit_events WHERE action = 'auth.user_roles_changed' AND resource_id = $1`, alice) == 1
	})
	if actor, d := details("auth.user_roles_changed"); actor != mtls.AdminCLI || d["roles_removed"] != "extra" || d["roles_added"] != "" || d["reason"] != "extra is no longer needed" {
		t.Fatalf("%q %v", actor, d)
	}
	if status, raw := public(http.MethodGet, "/sessions/"+session, token, nil); status != http.StatusOK {
		t.Fatalf("the token before: %d %s", status, raw)
	}

	_ = audit.cmd.Process.Kill()
	_ = audit.cmd.Wait()
	since := time.Now()
	cli("", "user", "disable", "-authn", authnURL, "-username", alice, "-reason", "left the company")
	if status, raw := public(http.MethodGet, "/sessions/"+session, token, nil); status != http.StatusUnauthorized {
		t.Fatalf("the token of a disabled account, the audit stopped: %d %s", status, raw)
	}
	if status, raw := login(); status != http.StatusUnauthorized {
		t.Fatalf("its login: %d %s", status, raw)
	}
	waitUntil(t, 10*time.Second, "the cut of its session", func() bool {
		return count(`SELECT count(*) FROM sessions WHERE id = $1 AND status = 'terminated'`, session) == 1
	})
	t.Logf("cut %s after the command", time.Since(since).Round(100*time.Millisecond))
	if n := count(`SELECT count(*) FROM authentication_audit_owed WHERE resource_id = $1`, alice); n != 1 {
		t.Fatalf("%d events owed, want one", n)
	}

	startMTLSService(t, root, auditBin, "20341", p, mtls.AuditService, auditEnv...)
	waitUntil(t, 40*time.Second, "the owed event in the audit", func() bool {
		return count(`SELECT count(*) FROM audit_events WHERE action = 'auth.user_disabled' AND resource_id = $1`, alice) > 0 &&
			count(`SELECT count(*) FROM authentication_audit_owed WHERE resource_id = $1`, alice) == 0
	})
	if actor, d := details("auth.user_disabled"); actor != mtls.AdminCLI || d["reason"] != "left the company" || d["changed_at"] == "" || d["user_id"] == "" {
		t.Fatalf("%q %v", actor, d)
	}
	waitUntil(t, 40*time.Second, "the end of the session in the audit", func() bool {
		return count(`SELECT count(*) FROM audit_events WHERE action = 'session.terminate' AND resource_id = $1 AND details->>'cause' = 'user_inactive'`, session) == 1
	})

	if out := cli("", "user", "enable", "-authn", authnURL, "-username", alice, "-reason", "came back to the team"); !strings.Contains(out, "can sign in again") {
		t.Fatalf("%s", out)
	}
	if status, _ := public(http.MethodGet, "/sessions/"+session, token, nil); status != http.StatusUnauthorized {
		t.Fatalf("the token of before, once enabled: %d", status)
	}
	if status, raw := login(); status != http.StatusOK {
		t.Fatalf("a new login: %d %s", status, raw)
	}
	time.Sleep(2 * time.Second)
	for _, action := range []string{"auth.user_created", "auth.user_roles_changed", "auth.user_disabled", "auth.user_enabled"} {
		if n := count(`SELECT count(*) FROM audit_events WHERE action = $1 AND resource_id = $2`, action, alice); n != 1 {
			t.Errorf("%s: %d events, want one", action, n)
		}
	}
}
