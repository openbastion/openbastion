package integration_test

// ADR-0231 on real processes over mutual TLS and PostgreSQL: an allow is withdrawn at once, the audit
// stopped or not; a deny only behind the administrator's second factor and once the audit has it.

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
)

func TestPolicyWithdrawal_ThroughThePublicAPI_OverMutualTLS(t *testing.T) {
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
		auditURL = "https://127.0.0.1:20431"
		authzURL = "https://127.0.0.1:20432"
		authnURL = "https://127.0.0.1:20433"
	)
	run := fmt.Sprint(time.Now().UnixNano())
	adm, light, ops := "adm"+run, "light"+run, "ops"+run
	account := "vault:account:a" + run

	truncateAuditEvents(t, db)
	t.Cleanup(func() { truncateAuditEvents(t, db) })
	auditBin := buildBinary(t, root, "./services/recording-audit/audit-service/cmd/audit-service", "audit-231")
	auditEnv := []string{"DATABASE_URL=" + dsn, "AUDIT_CHAIN_KEY_HEX=" + testKMSKeyHex(t), "AUDIT_ANCHOR_FILE=" + t.TempDir() + "/anchors.jsonl"}
	audit := startMTLSService(t, root, auditBin, "20431", p, mtls.AuditService, auditEnv...)
	startMTLSService(t, root, buildBinary(t, root, "./services/access/authorization/cmd/authorization", "authorization-231"), "20432", p, mtls.Authorization,
		"DATABASE_URL="+dsn, "AUDIT_URL="+auditURL, "AUTHENTICATION_URL="+authnURL)
	authn := startMTLSService(t, root, buildBinary(t, root, "./services/access/authentication/cmd/authentication", "authentication-231"), "20433", p, mtls.Authentication,
		"DATABASE_URL="+dsn, "AUDIT_URL="+auditURL, "TOKEN_SIGNING_KEY_HEX="+testKMSKeyHex(t), "SKIP_DEMO_SEED=1", "MFA_REQUIRED_ROLES="+adm, "MFA_SECRET_KEY_HEX="+testKMSKeyHex(t))
	gateway := startService(t, root, buildBinary(t, root, "./services/access/api-gateway/cmd/api-gateway", "api-gateway-231"), "20434",
		p.env(mtls.APIGateway, "AUTHENTICATION_URL="+authnURL, "AUTHORIZATION_URL="+authzURL, "AUDIT_URL="+auditURL, "CLIENT_LOGIN_BURST=100", "SESSION_ACTION_BURST=100")...)

	for _, role := range []string{adm, light} {
		if _, err := db.Exec(`INSERT INTO policies (id, name, role, resource_pattern, action_pattern, effect) VALUES ($1, 'it', $1, 'authz:policy-admin', '*', 'allow')`, role); err != nil {
			t.Fatal(err)
		}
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
	asCLI := p.clientAs(t, mtls.AdminCLI)
	user := func(name, role string) (id string, login map[string]string) {
		t.Helper()
		if status, raw := mustCall(t, asCLI, http.MethodPost, authnURL+"/auth/v1/users", map[string]any{"username": name, "displayName": name, "password": "a-long-password", "roles": []string{role}}); status != http.StatusCreated {
			t.Fatalf("user: %d %s", status, raw)
		}
		if err := db.QueryRow(`SELECT id FROM users WHERE username = $1`, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id, map[string]string{"username": name, "password": "a-long-password"}
	}

	// boss enrols a second factor; the other administrator, whose role asks for none, has none.
	bossID, bossLogin := user("boss"+run, adm)
	_, lightLogin := user("light"+run, light)
	_, opsLogin := user("dave"+run, ops)
	step, secret := int64(0), ""
	nextCode := func() string {
		t.Helper()
		step = max(step, time.Now().Unix()/30) // never a step that may end before it is used
		waitForTOTPStep(t, step-1)             // a code is accepted one step early
		c := totpCode(t, secret, time.Unix(step*30+1, 0))
		step++
		return c
	}
	asked := call("POST", "/auth/login", "", bossLogin, 401)
	status, raw := mustCall(t, asCLI, http.MethodPost, authnURL+"/auth/v1/mfa/enrollment-codes", map[string]string{"source": "local", "loginName": bossLogin["username"]})
	var issued struct{ EnrollmentCode string }
	if json.Unmarshal([]byte(raw), &issued) != nil || issued.EnrollmentCode == "" {
		t.Fatalf("no enrollment code: %d", status)
	}
	secret, _ = call("POST", "/auth/mfa/enroll", "", map[string]any{"challenge": asked["challenge"], "enrollmentCode": issued.EnrollmentCode}, 200)["secret"].(string)
	boss, _ := call("POST", "/auth/mfa/enroll/confirm", "", map[string]any{"challenge": asked["challenge"], "code": nextCode()}, 200)["accessToken"].(string)
	other, _ := call("POST", "/auth/login", "", lightLogin, 200)["accessToken"].(string)
	dave, _ := call("POST", "/auth/login", "", opsLogin, 200)["accessToken"].(string)

	rule := func(resource, effect string) map[string]any {
		return map[string]any{"name": effect, "role": ops, "resourcePattern": resource, "actionPattern": "session:create", "effect": effect}
	}
	with := func(body, proof map[string]any) map[string]any {
		out := maps.Clone(body)
		out["proof"] = proof
		return out
	}
	// prove is the answer of boss to the 428 of a request.
	prove := func(path string, body map[string]any) map[string]any {
		t.Helper()
		c := call("POST", path, boss, body, 428)
		return map[string]any{"challenge": c["challenge"], "factor": "totp", "code": nextCode()}
	}
	policy := func(resource, effect string) (path string) {
		t.Helper()
		body := rule(resource, effect)
		if effect == "allow" { // ADR-0232
			body = with(body, prove("/policies", body))
		}
		id, _ := call("POST", "/policies", boss, body, 201)["id"].(string)
		return "/policies/" + id + "/withdraw"
	}
	idOf := func(path string) string { return strings.Split(path, "/")[2] }
	may := func(resource string) bool {
		t.Helper()
		status, raw := mustCall(t, p.clientAs(t, mtls.SessionBroker), http.MethodPost, authzURL+"/authz/v1/check-access",
			map[string]any{"actor_roles": []string{ops}, "resource": resource, "action": "session:create"})
		if status != http.StatusOK {
			t.Fatalf("check: %d %s", status, raw)
		}
		return strings.Contains(string(raw), `"allowed":true`)
	}
	events := func(id string) (n int) {
		t.Helper()
		if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE action = 'authz.policy_withdrawn' AND resource_id = $1 AND actor_id = $2 AND success AND details->>'reason' = 'the incident is over'`, id, bossID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	because := func(more map[string]any) map[string]any {
		b := map[string]any{"reason": "the incident is over"}
		for k, v := range more {
			b[k] = v
		}
		return b
	}
	refused := func(path, token string, body any, status int, word string) {
		t.Helper()
		if got := call("POST", path, token, body, status)["text"]; got != word {
			t.Fatalf("%s: %q, want %q", path, got, word)
		}
	}

	// ADR-0232: an allow takes a proof, of its author, for exactly it, once; the audit says it was given.
	refused("/policies", other, rule(account, "allow"), 403, "second_factor_not_enrolled")
	call("POST", "/policies", dave, rule(account, "allow"), 403)
	stolen := prove("/policies", rule(account, "allow"))
	wider := rule("*", "allow")
	refused("/policies", boss, with(wider, stolen), 400, "an allow policy grants break-glass only by naming it: its resource pattern must start with breakglass: or breakglass-approve:")
	refused("/policies", boss, with(rule("vault:account:*", "allow"), stolen), 403, "second_factor_refused")
	if may(account) || may("vault:account:x") {
		t.Fatal("an access was given without its proof")
	}
	first := call("POST", "/policies", boss, with(rule(account, "allow"), stolen), 201)["id"].(string)
	var proven int
	if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE action = 'authz.policy_created' AND resource_id = $1 AND actor_id = $2 AND details->>'second_factor' = 'verified'`, first, bossID).Scan(&proven); err != nil || proven != 1 || !may(account) {
		t.Fatalf("%d event(s), %v", proven, err)
	}
	refused("/policies", boss, rule(account, "allow"), 409, "a policy for this role, resource pattern, action pattern and effect already exists")
	refused("/policies", boss, with(rule("vault:account:other", "allow"), stolen), 403, "second_factor_refused")
	allow, deny, deny2 := "/policies/"+first+"/withdraw", policy(account, "deny"), policy(account+"-2", "deny")
	refused(deny, dave, because(nil), 403, "forbidden")
	refused("/policies/none/withdraw", boss, because(nil), 404, "no_such_policy")
	refused("/policies/"+adm+"/withdraw", boss, because(nil), 409, "locks_author_out")
	refused(deny, other, because(nil), 403, "second_factor_not_enrolled")
	if status, _ := mustCall(t, p.clientAs(t, mtls.APIGateway), http.MethodPost, authnURL+"/auth/v1/internal/policy-proof", map[string]string{"actor_user_id": bossID, "policy_id": "x", "reason": "the incident is over"}); status != http.StatusForbidden {
		t.Fatalf("the Gateway asks for the proof itself: %d", status)
	}

	// The trial says what the withdrawal then does.
	sim := call("POST", "/policies/simulate", boss, map[string]any{"withdraw": idOf(deny), "questions": []any{map[string]any{"roles": []string{ops}, "resource": account, "action": "session:create"}}}, 200)["text"].(string)
	if !strings.Contains(sim, `"before":{"allowed":false,"outcome":"denied_by_policy"},"after":{"allowed":true,"outcome":"allowed"}`) || strings.Contains(sim, "refusal") || may(account) {
		t.Fatalf("simulated: %s", sim)
	}

	// The deny: a proof, for this policy, once.
	proof := func(path string) map[string]any {
		t.Helper()
		return map[string]any{"proof": prove(path, because(nil))}
	}
	good := proof(deny)
	refused(deny2, boss, because(good), 403, "second_factor_refused")
	if may(account) {
		t.Fatal("the deny went without its proof")
	}
	if got := call("POST", deny, boss, because(good), 200); got["id"] != idOf(deny) || got["effect"] != "deny" || !may(account) || events(idOf(deny)) != 1 {
		t.Fatalf("the deny: %v, open %v, %d event(s)", got, may(account), events(idOf(deny)))
	}
	refused(deny, boss, because(nil), 404, "no_such_policy")

	// The audit stopped: a deny stays, an allow goes and its event is owed.
	late, unwritten := proof(deny2), rule(account+"-3", "allow")
	unwritten = with(unwritten, prove("/policies", unwritten))
	_ = audit.cmd.Process.Kill()
	_ = audit.cmd.Wait()
	if got := call("POST", deny2, boss, because(late), 503)["text"].(string); strings.Contains(got, "127.0.0.1") {
		t.Fatalf("the cause got out: %s", got)
	}
	call("POST", "/policies", boss, unwritten, 503)
	if may(account + "-3") {
		t.Fatal("an allow exists without its trace")
	}
	var kept int
	if err := db.QueryRow(`SELECT count(*) FROM policies WHERE id = $1`, idOf(deny2)).Scan(&kept); err != nil || kept != 1 {
		t.Fatalf("the deny went without its trace: %d %v", kept, err)
	}
	call("POST", allow, boss, because(nil), 200)
	if may(account) {
		t.Fatal("the access is still open")
	}
	var told, withdrawn int
	if err := db.QueryRow(`SELECT (SELECT count(*) FROM authorization_access_changes WHERE subject = $1), (SELECT count(*) FROM policies_withdrawn WHERE id = $1 AND withdrawn_by = $2)`, idOf(allow), bossID).Scan(&told, &withdrawn); err != nil || told != 1 || withdrawn != 1 {
		t.Fatalf("%d change(s) for the Broker, %d kept, %v", told, withdrawn, err)
	}
	startMTLSService(t, root, auditBin, "20431", p, mtls.AuditService, auditEnv...)
	waitUntil(t, 40*time.Second, "the owed event", func() bool { return events(idOf(allow)) == 1 })
	time.Sleep(1500 * time.Millisecond)
	if n := events(idOf(allow)); n != 1 {
		t.Fatalf("the event arrived %d times", n)
	}

	// The Authentication Service stopped: nobody is let in, and a cut waits for nothing (ADR-0232 §8). As
	// the Gateway's certificate asks it: without that service it knows no token either.
	_ = authn.cmd.Process.Kill()
	_ = authn.cmd.Wait()
	for effect, want := range map[string]int{"allow": 503, "deny": 201} {
		body := rule(account+"-4", effect)
		body["actorId"], body["actorRoles"] = bossID, []string{adm}
		if status, raw := mustCall(t, p.clientAs(t, mtls.APIGateway), http.MethodPost, authzURL+"/authz/v1/policies", body); status != want || strings.Contains(string(raw), "127.0.0.1") {
			t.Fatalf("%s: %d %s, want %d", effect, status, raw, want)
		}
	}
}
