package integration_test

// ADR-0225 (b), on real processes over mutual TLS and PostgreSQL: the policies are listed, a decision
// is explained for an account with its roles of now, a policy is tried and nothing is written; each
// reading is in the audit under who asked, needs its right, and is refused once the audit stops.

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
)

func TestPolicyReadings_ExplainWhatAccessDecides(t *testing.T) {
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
		auditURL = "https://127.0.0.1:20415"
		authzURL = "https://127.0.0.1:20416"
		authnURL = "https://127.0.0.1:20417"
	)
	run := fmt.Sprint(time.Now().UnixNano())
	adm, ops, boss, dave := "adm"+run, "ops"+run, "boss"+run, "dave"+run

	truncateAuditEvents(t, db)
	t.Cleanup(func() { truncateAuditEvents(t, db) })
	audit := startMTLSService(t, root, buildBinary(t, root, "./services/recording-audit/audit-service/cmd/audit-service", "audit-225b"), "20415", p, mtls.AuditService,
		"DATABASE_URL="+dsn, "AUDIT_CHAIN_KEY_HEX="+testKMSKeyHex(t), "AUDIT_ANCHOR_FILE="+t.TempDir()+"/anchors.jsonl")
	startMTLSService(t, root, buildBinary(t, root, "./services/access/authorization/cmd/authorization", "authorization-225b"), "20416", p, mtls.Authorization,
		"DATABASE_URL="+dsn, "AUDIT_URL="+auditURL, "AUTHENTICATION_URL="+authnURL)
	startMTLSService(t, root, buildBinary(t, root, "./services/access/authentication/cmd/authentication", "authentication-225b"), "20417", p, mtls.Authentication,
		"DATABASE_URL="+dsn, "AUDIT_URL="+auditURL, "TOKEN_SIGNING_KEY_HEX="+testKMSKeyHex(t), "SKIP_DEMO_SEED=1")
	gateway := startService(t, root, buildBinary(t, root, "./services/access/api-gateway/cmd/api-gateway", "api-gateway-225b"), "20418",
		p.env(mtls.APIGateway, "AUTHENTICATION_URL="+authnURL, "AUTHORIZATION_URL="+authzURL, "AUDIT_URL="+auditURL, "CLIENT_LOGIN_BURST=100", "CLIENT_BURST=1000")...)

	// The administrator may create policies: the right to read them is one they give themselves.
	if _, err := db.Exec(`INSERT INTO policies (id, name, role, resource_pattern, action_pattern, effect) VALUES ($1, 'it', $1, 'authz:policy-admin', 'authz:policy:create', 'allow')`, adm); err != nil {
		t.Fatal(err)
	}
	account := func(name, role string) (id, token string) {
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
	bossID, bossToken := account(boss, adm)
	daveID, daveToken := account(dave, ops)

	call := func(token, method, path string, body any, status int, into any) string {
		t.Helper()
		raw := ""
		if body != nil {
			b, _ := json.Marshal(body)
			raw = string(b)
		}
		res, answer := gatewayDo(t, method, gateway.baseURL+path, token, "", "", raw)
		if res.StatusCode != status {
			t.Fatalf("%s %s: %d %s, want %d", method, path, res.StatusCode, answer, status)
		}
		if into != nil && json.Unmarshal([]byte(answer), into) != nil {
			t.Fatalf("%s %s: %s", method, path, answer)
		}
		return answer
	}
	policy := func(name, role, resource, action, effect string) map[string]any {
		return map[string]any{"name": name, "role": role, "resourcePattern": resource, "actionPattern": action, "effect": effect}
	}
	create := func(p map[string]any) string {
		t.Helper()
		var got struct {
			ID string `json:"id"`
		}
		call(bossToken, http.MethodPost, "/policies", p, http.StatusCreated, &got)
		return got.ID
	}
	readings := func(action, actor string) (n int) {
		t.Helper()
		if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE action = $1 AND actor_id = $2 AND success`, action, actor).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	account1 := "vault:account:one" + run
	list := "/policies?role=" + url.QueryEscape(ops)
	why := map[string]any{"userId": daveID, "resource": account1, "action": "session:create"}
	try := map[string]any{"policy": policy("cut", ops, account1, "*", "deny"),
		"questions": []any{map[string]any{"roles": []string{ops}, "resource": account1, "action": "session:create"}}}

	// Creating is not reading, and nobody reads without the right.
	for _, token := range []string{bossToken, daveToken} {
		call(token, http.MethodGet, list, nil, http.StatusForbidden, nil)
		call(token, http.MethodPost, "/policies/simulate", try, http.StatusForbidden, nil)
	}
	create(policy("read", adm, "authz:policy-admin", "authz:policy:read", "allow"))
	call(bossToken, http.MethodPost, "/policies/explain", why, http.StatusForbidden, nil) // the roles of an account have their own right
	create(policy("people", adm, "directory:user-admin", "directory:user:read", "allow"))

	allow := create(policy("open", ops, "vault:account:*", "session:create", "allow"))
	type answer struct {
		Allowed  bool     `json:"allowed"`
		Outcome  string   `json:"outcome"`
		Roles    []string `json:"roles"`
		Active   *bool    `json:"userActive"`
		Policies []struct {
			Policy struct{ ID, Name, Role string } `json:"policy"`
			Part   string                          `json:"part"`
		} `json:"policies"`
	}
	explain := func(body map[string]any) string {
		t.Helper()
		var got answer
		call(bossToken, http.MethodPost, "/policies/explain", body, http.StatusOK, &got)
		out := got.Outcome
		for _, a := range got.Policies {
			out += " " + a.Policy.ID + ":" + a.Part
		}
		if got.Active != nil {
			out += fmt.Sprint(" ", got.Roles, *got.Active)
		}
		// The explanation is the decision: the same question to check-access.
		status, raw := mustCall(t, p.clientAs(t, mtls.SessionBroker), http.MethodPost, authzURL+"/authz/v1/check-access",
			map[string]any{"actor_roles": got.Roles, "resource": body["resource"], "action": body["action"]})
		if status != http.StatusOK || strings.Contains(string(raw), `"allowed":true`) != got.Allowed {
			t.Fatalf("explained %+v, decided %s", got, raw)
		}
		return out
	}
	if got, want := explain(why), fmt.Sprintf("allowed %s:decides [%s] true", allow, ops); got != want {
		t.Fatalf("explained %q, want %q", got, want)
	}

	// Tried, a deny says what it would cut; nothing is written.
	var sim struct {
		Refusal  string
		Overlaps struct{ SameRole struct{ Total int } }
		Question []struct {
			Before, After struct{ Outcome string }
		} `json:"questions"`
	}
	call(bossToken, http.MethodPost, "/policies/simulate", try, http.StatusOK, &sim)
	if sim.Refusal != "" || sim.Overlaps.SameRole.Total != 1 || len(sim.Question) != 1 || sim.Question[0].Before.Outcome != "allowed" || sim.Question[0].After.Outcome != "denied_by_policy" {
		t.Fatalf("tried: %+v", sim)
	}
	var page struct {
		TotalItems int
		Items      []struct{ ID string }
	}
	call(bossToken, http.MethodGet, list, nil, http.StatusOK, &page)
	if page.TotalItems != 1 || page.Items[0].ID != allow {
		t.Fatalf("the policies of the role after a trial: %+v", page)
	}

	// Created, it does what the trial said; the account's roles are those of now, not of its token.
	deny := create(policy("cut", ops, account1, "*", "deny"))
	if got, want := explain(why), fmt.Sprintf("denied_by_policy %s:decides %s:overridden [%s] true", deny, allow, ops); got != want {
		t.Fatalf("explained %q, want %q", got, want)
	}
	if _, err := db.Exec(`UPDATE users SET roles = '{}' WHERE id = $1`, daveID); err != nil {
		t.Fatal(err)
	}
	if got := explain(why); got != "no_policy [] true" {
		t.Fatalf("an account without a role: %q", got)
	}
	if got := explain(map[string]any{"roles": []string{ops}, "resource": "vault:account:two" + run, "action": "session:create"}); got != "allowed "+allow+":decides" {
		t.Fatalf("a question on roles: %q", got)
	}

	if got := [3]int{readings("authz.policies_read", bossID), readings("authz.decision_explained", bossID), readings("authz.policy_simulated", bossID)}; !reflect.DeepEqual(got, [3]int{1, 4, 1}) {
		t.Fatalf("lists, explanations and trials in the audit: %v", got)
	}
	var user, resource string
	if err := db.QueryRow(`SELECT details->>'user_id', details->>'resource' FROM audit_events WHERE action = 'authz.decision_explained' ORDER BY seq LIMIT 1`).Scan(&user, &resource); err != nil || user != daveID || resource != account1 {
		t.Fatalf("the first explanation in the audit: about %q on %q, %v", user, resource, err)
	}

	// The map of the rights is for the Gateway alone, and never without its trace.
	if status, _ := mustCall(t, p.clientAs(t, mtls.SessionBroker), http.MethodPost, authzURL+"/authz/v1/policies/list", map[string]any{"actorId": "x", "actorRoles": []string{adm}, "page": 1, "pageSize": 50}); status != http.StatusForbidden {
		t.Fatalf("the Session Broker read the policies: %d", status)
	}
	_ = audit.cmd.Process.Kill()
	_ = audit.cmd.Wait()
	for path, body := range map[string]any{list: nil, "/policies/explain": map[string]any{"roles": []string{ops}, "resource": account1, "action": "a"}, "/policies/simulate": try} {
		method := http.MethodPost
		if body == nil {
			method = http.MethodGet
		}
		if raw := call(bossToken, method, path, body, http.StatusServiceUnavailable, nil); strings.Contains(raw, "policy_") {
			t.Fatalf("%s without the audit: %s", path, raw)
		}
	}
}
