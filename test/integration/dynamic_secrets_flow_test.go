package integration_test

// ADR-0127 across eight real processes, a real database and a real SSH target. Canary secrets — typed by
// an administrator, drawn by the Vault, refused, in doubt — are looked for in everything that leaves the
// Vault and the proxy: every answer of the public API, every line every process writes, every event of
// the audit, every table of the Vault. And a rotation whose answer is lost locks nobody out.

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

// canaryForms are the ways a secret may be written down.
func canaryForms(secret string) []string {
	return []string{secret, hex.EncodeToString([]byte(secret)), base64.StdEncoding.EncodeToString([]byte(secret)),
		base64.RawURLEncoding.EncodeToString([]byte(secret)), url.QueryEscape(secret)}
}

func leaks(text string, secrets ...string) bool {
	text = strings.ToLower(text)
	for _, s := range secrets {
		for _, form := range canaryForms(s) {
			if strings.Contains(text, strings.ToLower(form)) {
				return true
			}
		}
	}
	return false
}

func TestPostgresFlow_ASecretNeverLeavesTheVaultAndTheProxy_AndALostRotationLocksNobodyOut(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set — skipping PostgreSQL-backed integration test (see /NOTES_SANDBOX.md)")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	root := repoRoot(t)
	bin := func(pkg, name string) string { return buildBinary(t, root, pkg, name+"-127") }
	vaultBin := bin("./services/vault/password-vault/cmd/password-vault", "password-vault")
	auditBin := bin("./services/recording-audit/audit-service/cmd/audit-service", "audit-service")
	authzBin := bin("./services/access/authorization/cmd/authorization", "authorization")
	authnBin := bin("./services/access/authentication/cmd/authentication", "authentication")
	brokerBin := bin("./services/access/session-broker/cmd/session-broker", "session-broker")
	proxyBin := bin("./services/proxy/ssh-proxy/cmd/ssh-proxy", "ssh-proxy")
	recorderBin := bin("./services/recording-audit/command-recorder/cmd/command-recorder", "command-recorder")
	gatewayBin := bin("./services/access/api-gateway/cmd/api-gateway", "api-gateway")

	audit := startService(t, root, auditBin, "19532")
	spy := startAuditSpy(t, audit.baseURL)
	authz := startService(t, root, authzBin, "19533")
	vault := startService(t, root, vaultBin, "19531", "SKIP_DEMO_SEED=1", "AUTHORIZATION_URL="+authz.baseURL, "AUDIT_URL="+spy.baseURL,
		"DATABASE_URL="+dsn, "KMS_KEY_HEX="+testKMSKeyHex(t), "ROTATION_SWEEP_SECONDS=1")
	authn := startService(t, root, authnBin, "19537", "SKIP_DEMO_SEED=1")
	recorder := startService(t, root, recorderBin, "19539", "AUTHORIZATION_URL="+authz.baseURL, "AUDIT_URL="+spy.baseURL)
	proxy := startServiceWithExtraPort(t, root, proxyBin, "19535", "19536", "VAULT_URL="+vault.baseURL, "AUDIT_URL="+spy.baseURL,
		"PROXY_SERVICE_ID=ssh-proxy", "RECORDER_URL="+recorder.baseURL, "RECORDING_POLICY=required")
	broker := startService(t, root, brokerBin, "19534", "AUTHENTICATION_URL="+authn.baseURL, "AUTHORIZATION_URL="+authz.baseURL,
		"VAULT_URL="+vault.baseURL, "AUDIT_URL="+spy.baseURL, "SSH_PROXY_URL="+proxy.baseURL)
	gateway := startService(t, root, gatewayBin, "19538", "AUTHENTICATION_URL="+authn.baseURL, "SESSION_BROKER_URL="+broker.baseURL,
		"COMMAND_RECORDER_URL="+recorder.baseURL, "VAULT_URL="+vault.baseURL, "AUTHORIZATION_URL="+authz.baseURL, "AUDIT_URL="+audit.baseURL)
	processes := map[string]*runningService{"audit": audit, "authorization": authz, "vault": vault, "authentication": authn,
		"recorder": recorder, "proxy": proxy, "broker": broker, "gateway": gateway}

	run := fmt.Sprintf("%d", time.Now().UnixNano())
	rec, acc := "acc_dyn_root_"+run, "acc_dyn_"+run
	secrets := []string{"canary-root-" + run, "canary-app-" + run}
	tgt := startRotatableTarget(t, map[string]string{"root": secrets[0], "app": secrets[1]})
	for _, p := range []struct{ role, resource string }{{"vault-admin", "vault:account-admin:*"}, {"dba", "vault:account:" + acc}} {
		authzCreatePolicy(t, authz.baseURL, []string{"platform-admin"}, p.role, p.resource, "allow")
	}
	authCreateUser(t, authn.baseURL, "admin", "Admin", "admin-pw-123", []string{"platform-admin", "vault-admin"})
	authCreateUser(t, authn.baseURL, "operator", "Operator", "op-password-123", []string{"dba"})
	adminToken, _ := gatewayLogin(t, gateway.baseURL, "admin", "admin-pw-123")
	operatorToken, _ := gatewayLogin(t, gateway.baseURL, "operator", "op-password-123")

	// Every answer the public API gives in this test goes through here.
	answers := map[string]string{}
	call := func(method, path, token string, body any, want int) string {
		t.Helper()
		raw := ""
		if body != nil {
			b, _ := json.Marshal(body)
			raw = string(b)
		}
		status, header, answer := rawRequest(t, method, gateway.baseURL+path, token, raw)
		if status != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, status, answer, want)
		}
		answers[fmt.Sprintf("%d %s %s", len(answers), method, path)] = fmt.Sprint(header) + answer
		return answer
	}
	onboard := func(id, username, secret, reconciliation string) {
		t.Helper()
		call(http.MethodPost, "/vault/accounts", adminToken, withHostKey(map[string]any{"id": id, "name": id, "username": username, "targetHost": tgt.addr,
			"protocol": "ssh", "rotationPolicy": "manual", "initialSecret": []byte(secret), "reconciliationAccountId": reconciliation, "owner": "Équipe bases"}), http.StatusCreated)
	}
	onboard(rec, "root", secrets[0], "")
	onboard(acc, "app", secrets[1], rec)
	// The Vault repeats nothing of what it refuses.
	call(http.MethodPost, "/vault/accounts", adminToken, withHostKey(map[string]any{"id": acc, "name": acc, "username": "app", "targetHost": tgt.addr,
		"protocol": "ssh", "rotationPolicy": "manual", "initialSecret": []byte(secrets[1])}), http.StatusConflict)

	account := func() map[string]any {
		t.Helper()
		var a map[string]any
		if err := json.Unmarshal([]byte(call(http.MethodGet, "/vault/accounts/"+acc, adminToken, nil, http.StatusOK)), &a); err != nil {
			t.Fatal(err)
		}
		return a
	}
	session := func() {
		t.Helper()
		created := call(http.MethodPost, "/sessions", operatorToken, map[string]any{"targetAccountId": acc, "protocol": "ssh", "justification": "canary session"}, http.StatusCreated)
		var s struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(created), &s); err != nil || s.ID == "" {
			t.Fatalf("session: %v %s", err, created)
		}
		var c struct {
			Ticket string `json:"ticket"`
		}
		connected := call(http.MethodPost, "/sessions/"+s.ID+"/connect", operatorToken, nil, http.StatusOK)
		if err := json.Unmarshal([]byte(connected), &c); err != nil || c.Ticket == "" {
			t.Fatalf("connect: %v", err)
		}
		sh := openShell(t, "127.0.0.1:19536", c.Ticket)
		fmt.Fprint(sh.stdin, "whoami\r")
		sh.waitFor("out:whoami")
		call(http.MethodDelete, "/sessions/"+s.ID, operatorToken, nil, http.StatusOK)
	}
	if got := account()["owner"]; got != "Équipe bases" {
		t.Fatalf("owner %v", got)
	}
	session()

	// A rotation that is done: the Vault drew this one.
	call(http.MethodPost, "/vault/accounts/"+acc+"/rotate", adminToken, nil, http.StatusAccepted)
	secrets = append(secrets, tgt.password("app"))
	if secrets[2] == secrets[1] {
		t.Fatal("nothing was rotated")
	}

	// One whose answer is lost, and that the target took: it is verified there and then.
	tgt.mu.Lock()
	tgt.cut = true
	tgt.mu.Unlock()
	call(http.MethodPost, "/vault/accounts/"+acc+"/rotate", adminToken, nil, http.StatusAccepted)
	secrets = append(secrets, tgt.password("app"))
	if secrets[3] == secrets[2] {
		t.Fatal("the target of this test took nothing")
	}
	session()

	// A Vault that died in the middle of one: a pending secret nobody holds, which the target did not take.
	// The account is manual: only the sweep comes back to it, and it changes nothing on the target.
	if _, err := db.ExecContext(context.Background(), `INSERT INTO vault_secrets (id, privileged_account_id, encrypted_material, encryption_key_id, version, pending, rotation_held_until)
		SELECT 'dead_'||$1, privileged_account_id, encrypted_material, encryption_key_id, 100, TRUE, now() + interval '3 seconds'
		FROM vault_secrets WHERE privileged_account_id = $1 AND version = 1`, acc); err != nil {
		t.Fatal(err)
	}
	call(http.MethodPost, "/vault/accounts/"+acc+"/rotate", adminToken, nil, http.StatusConflict) // held: in progress
	pending := func() (n int) {
		t.Helper()
		if err := db.QueryRowContext(context.Background(), `SELECT count(*) FROM vault_secrets WHERE privileged_account_id = $1 AND pending`, acc).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if pending() != 1 {
		t.Fatal("settled while it was held")
	}
	waitUntil(t, 20*time.Second, "the sweep to settle the rotation in doubt", func() bool { return pending() == 0 })
	if tgt.password("app") != secrets[3] {
		t.Fatal("settling changed the password of a manual account")
	}
	if a := account(); a["rotationUnconfirmedSince"] != nil {
		t.Fatalf("still said unconfirmed: %v", a["rotationUnconfirmedSince"])
	}
	session()

	call(http.MethodGet, "/vault/accounts?pageSize=100", adminToken, nil, http.StatusOK)
	call(http.MethodGet, "/me/accounts", operatorToken, nil, http.StatusOK)
	call(http.MethodGet, "/me/sessions", operatorToken, nil, http.StatusOK)

	// Nothing of it anywhere. Each place is first shown to hold what this test put in it: an empty place
	// proves nothing.
	for name, text := range answers {
		if leaks(text, secrets...) {
			t.Errorf("a secret in the answer of %s", name)
		}
	}
	for name, p := range processes {
		out := p.out.String()
		if out == "" {
			t.Errorf("%s wrote nothing: its output was not captured", name)
		}
		if leaks(out, secrets...) {
			t.Errorf("a secret in the output of %s", name)
		}
	}
	spy.mu.Lock()
	events, _ := json.Marshal(spy.events)
	spy.mu.Unlock()
	if !strings.Contains(string(events), acc) || leaks(string(events), secrets...) {
		t.Errorf("the audit: names the account %v, holds a secret %v", strings.Contains(string(events), acc), leaks(string(events), secrets...))
	}
	seen := false
	for _, table := range []string{"privileged_accounts", "vault_secrets", "vault_scope_grants", "password_vault_access_changes"} {
		rows, err := db.QueryContext(context.Background(), `SELECT row_to_json(r)::text FROM `+table+` r`)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var row string
			if err := rows.Scan(&row); err != nil {
				t.Fatal(err)
			}
			seen = seen || strings.Contains(row, acc)
			if leaks(row, secrets...) {
				t.Errorf("a secret in clear in %s", table)
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		rows.Close()
	}
	if !seen {
		t.Error("no table names the account: the wrong database was read")
	}

	// Those that hold a secret leave no image of their memory behind.
	for _, name := range []string{"vault", "proxy"} {
		limits, err := os.ReadFile(fmt.Sprintf("/proc/%d/limits", processes[name].cmd.Process.Pid))
		if err != nil {
			t.Fatalf("the limits of %s: %v", name, err)
		}
		if fields := strings.Fields(lineWith(string(limits), "Max core file size")); len(fields) < 6 || fields[4] != "0" || fields[5] != "0" {
			t.Errorf("%s may dump its memory: %v", name, fields)
		}
	}
}

func lineWith(text, prefix string) string {
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, prefix) {
			return line
		}
	}
	return ""
}
