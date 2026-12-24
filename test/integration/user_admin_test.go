package integration_test

// ADR-0229, increment (c), on real processes over mutual TLS and PostgreSQL: an administrator creates,
// changes and cuts accounts through the public API, within the roles they may give, each access given
// behind their second factor; the holder chooses a password with a code that serves once.

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
)

func TestUserAdministration_ThroughThePublicAPI_OverMutualTLS(t *testing.T) {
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
	auditBin := buildBinary(t, root, "./services/recording-audit/audit-service/cmd/audit-service", "audit-229c")
	authzBin := buildBinary(t, root, "./services/access/authorization/cmd/authorization", "authorization-229c")
	authnBin := buildBinary(t, root, "./services/access/authentication/cmd/authentication", "authentication-229c")
	gatewayBin := buildBinary(t, root, "./services/access/api-gateway/cmd/api-gateway", "api-gateway-229c")
	cliBin := buildBinary(t, root, "./cli/openbastion-cli", "openbastion-cli-229c")
	const (
		auditURL = "https://127.0.0.1:20361"
		authzURL = "https://127.0.0.1:20362"
		authnURL = "https://127.0.0.1:20363"
	)
	run := fmt.Sprint(time.Now().UnixNano())
	adm, dba, ops, policies := "adm"+run, "dba"+run, "ops"+run, "pol"+run
	boss, peer, carol := "boss"+run, "peer"+run, "carol"+run

	truncateAuditEvents(t, db)
	t.Cleanup(func() { truncateAuditEvents(t, db) })
	audit := startMTLSService(t, root, auditBin, "20361", p, mtls.AuditService, "DATABASE_URL="+dsn, "AUDIT_CHAIN_KEY_HEX="+testKMSKeyHex(t), "AUDIT_ANCHOR_FILE="+t.TempDir()+"/anchors.jsonl")
	startMTLSService(t, root, authzBin, "20362", p, mtls.Authorization, "DATABASE_URL="+dsn, "AUDIT_URL="+auditURL)
	startMTLSService(t, root, authnBin, "20363", p, mtls.Authentication, "DATABASE_URL="+dsn, "AUDIT_URL="+auditURL,
		"TOKEN_SIGNING_KEY_HEX="+testKMSKeyHex(t), "SKIP_DEMO_SEED=1", "MFA_REQUIRED_ROLES="+adm, "MFA_SECRET_KEY_HEX="+testKMSKeyHex(t))
	gateway := startService(t, root, gatewayBin, "20364", p.env(mtls.APIGateway, "AUTHENTICATION_URL="+authnURL, "AUTHORIZATION_URL="+authzURL,
		"AUDIT_URL="+auditURL, "CLIENT_LOGIN_BURST=100", "SESSION_ACTION_BURST=100")...)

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
	call := func(method, path, token string, body any, status int) map[string]any {
		t.Helper()
		raw := ""
		if body != nil {
			b, _ := json.Marshal(body)
			raw = string(b)
		}
		res, got := gatewayDo(t, method, gateway.baseURL+path, token, "", "", raw)
		if res.StatusCode != status {
			t.Fatalf("%s %s: %d %s, want %d", method, path, res.StatusCode, got, status)
		}
		out := map[string]any{"text": strings.TrimSpace(got)}
		_ = json.Unmarshal([]byte(got), &out)
		return out
	}
	refused := func(method, path, token string, body any, status int, word string) {
		t.Helper()
		if got := call(method, path, token, body, status)["text"]; got != word {
			t.Fatalf("%s %s: %q, want %q", method, path, got, word)
		}
	}

	if _, err := db.Exec(`INSERT INTO policies (id, name, role, resource_pattern, action_pattern, effect) VALUES ($1, 'it', $1, 'authz:policy-admin', '*', 'allow')`, policies); err != nil {
		t.Fatal(err)
	}
	asGateway := p.clientAs(t, mtls.APIGateway)
	for _, rule := range [][2]string{{"directory:user-admin", "directory:user:*"}, {"directory:role:" + dba, "directory:role:assign"}, {"directory:role:" + ops, "directory:role:assign"}} {
		if status, raw := mustCall(t, asGateway, http.MethodPost, authzURL+"/authz/v1/policies", map[string]any{"name": "it", "role": adm,
			"resourcePattern": rule[0], "actionPattern": rule[1], "effect": "allow", "createdBy": "it", "actorRoles": []string{policies}}); status != http.StatusCreated {
			t.Fatalf("policy %v: %d %s", rule, status, raw)
		}
	}

	// The CLI makes the first administrators (§11); boss enrolls, and proves with codes of steps not used.
	cli("boss-pass-long\n", "user", "create", "-authn", authnURL, "-username", boss, "-roles", adm)
	cli("peer-pass-long\n", "user", "create", "-authn", authnURL, "-username", peer, "-roles", adm)
	step := int64(0)
	secret := ""
	nextCode := func() string {
		t.Helper()
		step = max(step, time.Now().Unix()/30) // never a step that may end before it is used
		waitForTOTPStep(t, step-1)             // a code is accepted one step early
		c := totpCode(t, secret, time.Unix(step*30+1, 0))
		step++
		return c
	}
	asked := call("POST", "/auth/login", "", map[string]string{"username": boss, "password": "boss-pass-long"}, 401)
	enrollment := regexp.MustCompile(`[A-Z0-9]{4,}(-[A-Z0-9]{4,})+|[A-Z2-7]{16,}`)
	_, raw := mustCall(t, p.clientAs(t, mtls.AdminCLI), http.MethodPost, authnURL+"/auth/v1/mfa/enrollment-codes", map[string]string{"source": "local", "loginName": boss})
	var issued struct{ EnrollmentCode string }
	if err := json.Unmarshal([]byte(raw), &issued); err != nil || issued.EnrollmentCode == "" {
		t.Fatalf("%s", enrollment.ReplaceAllString(string(raw), "…"))
	}
	secret, _ = call("POST", "/auth/mfa/enroll", "", map[string]any{"challenge": asked["challenge"], "enrollmentCode": issued.EnrollmentCode}, 200)["secret"].(string)
	token, _ := call("POST", "/auth/mfa/enroll/confirm", "", map[string]any{"challenge": asked["challenge"], "code": nextCode()}, 200)["accessToken"].(string)

	find := func(name string) (id, revision string) {
		t.Helper()
		page := call("GET", "/directory/users/search?q="+name, token, nil, 200)
		items, _ := page["items"].([]any)
		if len(items) != 1 {
			t.Fatalf("%s: %v", name, page)
		}
		a := items[0].(map[string]any)
		return a["id"].(string), a["revision"].(string)
	}
	// proven sends body, answers the 428, and sends it again with the proof, which it returns.
	proven := func(method, path string, body map[string]any, status int) (out map[string]any, proof map[string]any) {
		t.Helper()
		c := call(method, path, token, body, 428)
		proof = map[string]any{"challenge": c["challenge"], "factor": "totp", "code": nextCode()}
		body["proof"] = proof
		return call(method, path, token, body, status), proof
	}
	const why = "joined the database team"
	newcomer := func(name string, roles ...string) map[string]any {
		return map[string]any{"username": name, "displayName": "Newcomer", "roles": roles, "reason": why}
	}

	// Created, within the roles boss may give; the proof serves once, for this account.
	refused("POST", "/directory/users", token, newcomer("mallory"+run, dba, adm), 403, "role_not_assignable")
	made, proof := proven("POST", "/directory/users", newcomer(carol, dba), 201)
	first, _ := made["activationCode"].(string)
	stolen := newcomer("mallory"+run, dba)
	stolen["proof"] = proof
	refused("POST", "/directory/users", token, stolen, 403, "second_factor_refused")
	id, revision := find(carol)
	activation := func(code, password string) map[string]string {
		return map[string]string{"username": carol, "code": code, "password": password}
	}
	call("POST", "/auth/login", "", map[string]string{"username": carol, "password": first}, 401)
	refused("POST", "/auth/activate", "", activation("not-the-code", "correct horse battery"), 401, "activation_refused")
	call("POST", "/auth/activate", "", activation(first, "correct horse battery"), 204)
	refused("POST", "/auth/activate", "", activation(first, "another horse battery"), 401, "activation_refused")
	carolToken, _ := call("POST", "/auth/login", "", map[string]string{"username": carol, "password": "correct horse battery"}, 200)["accessToken"].(string)

	// carol administers nobody; boss neither themselves, nor a peer into an access.
	refused("GET", "/directory/users/"+id, carolToken, nil, 403, "forbidden")
	bossID, bossRevision := find(boss)
	peerID, peerRevision := find(peer)
	on := func(revision string) map[string]any { return map[string]any{"revision": revision, "reason": why} }
	withRoles := func(revision string, roles ...string) map[string]any {
		b := on(revision)
		b["roles"] = roles
		return b
	}
	refused("PUT", "/directory/users/"+bossID+"/roles", token, withRoles(bossRevision, adm, dba), 403, "own_account")
	refused("POST", "/directory/users/"+peerID+"/activation-code", token, on(peerRevision), 403, "role_not_assignable")
	refused("PUT", "/directory/users/"+id+"/roles", token, withRoles(revision, dba, ops), 409, "account_changed") // carol chose a password since
	_, revision = find(carol)
	changed, _ := proven("PUT", "/directory/users/"+id+"/roles", withRoles(revision, ops), 200)
	if roles := fmt.Sprint(changed["roles"]); roles != "["+ops+"]" {
		t.Fatalf("%v", changed)
	}

	// The CLI gives a code: used, it ends the token of before.
	out := cli("", "user", "activation-code", "-authn", authnURL, "-username", carol, "-reason", "lost the password")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	second := lines[len(lines)-1]
	refused("GET", "/directory/users/"+id, carolToken, nil, 403, "forbidden") // still a token
	call("POST", "/auth/activate", "", activation(second, "another horse battery"), 204)
	call("GET", "/directory/users/"+id, carolToken, nil, 401)

	// The audit has who, whom and why; no code and no password.
	for action, want := range map[string]int{"auth.user_created": 1, "auth.user_roles_changed": 1, "auth.user_activation_code_issued": 1, "auth.user_activated": 2} {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE action = $1 AND resource_id = $2`, action, carol).Scan(&n); err != nil || n != want {
			t.Errorf("%s: %d events %v, want %d", action, n, err, want)
		}
	}
	var actor, details string
	if err := db.QueryRow(`SELECT actor_id, details::text FROM audit_events WHERE action = 'auth.user_created' AND resource_id = $1`, carol).Scan(&actor, &details); err != nil || actor != bossID || !strings.Contains(details, why) || !strings.Contains(details, dba) {
		t.Fatalf("%q %s %v", actor, details, err)
	}
	var refusals, leaks int
	if err := db.QueryRow(`SELECT count(*) FILTER (WHERE action = 'directory.user_change_refused' AND NOT success AND actor_id = $1),
		count(*) FILTER (WHERE strpos(audit_events::text, $2) > 0 OR strpos(audit_events::text, $3) > 0 OR strpos(audit_events::text, 'horse battery') > 0) FROM audit_events`,
		bossID, first, second).Scan(&refusals, &leaks); err != nil || refusals != 3 || leaks != 0 {
		t.Fatalf("%d refusals, %d secrets, %v", refusals, leaks, err)
	}

	// The audit stopped: an access is not given, and the peer is cut all the same, without a code.
	_ = audit.cmd.Process.Kill()
	_ = audit.cmd.Wait()
	call("POST", "/directory/users", token, newcomer("late"+run, dba), 503)
	if got := call("POST", "/directory/users/"+peerID+"/disable", token, on(peerRevision), 200); got["state"] != "disabled" {
		t.Fatalf("%v", got)
	}
	call("POST", "/auth/login", "", map[string]string{"username": peer, "password": "peer-pass-long"}, 401)
	var owed, late int
	if err := db.QueryRow(`SELECT (SELECT count(*) FROM authentication_audit_owed WHERE resource_id = $1), (SELECT count(*) FROM users WHERE username = $2)`, peer, "late"+run).Scan(&owed, &late); err != nil || owed != 1 || late != 0 {
		t.Fatalf("%d owed, %d created, %v", owed, late, err)
	}
}
