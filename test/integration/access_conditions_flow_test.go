package integration_test

// ADR-0236 on real processes over mutual TLS and PostgreSQL: an access that a policy gives at some hours,
// from some networks, after a second factor. The test plays the reverse proxy: it writes X-Forwarded-For.

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/accesscontext"
	"github.com/openbastion/openbastion/pkg/mtls"
)

func TestAccessConditions_AcrossRealProcesses_OverMutualTLS(t *testing.T) {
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
	bin := func(path, name string) string { return buildBinary(t, root, path, name+"-236") }
	at := func(port string) string { return "https://127.0.0.1:" + port }
	const office, elsewhere = "203.0.113.9", "198.51.100.4"
	run := fmt.Sprint(time.Now().UnixNano())
	adm, ops := "adm"+run, "ops"+run
	placed, plain, timed, closed, none := "acc_placed_"+run, "acc_plain_"+run, "acc_timed_"+run, "acc_closed_"+run, "acc_none_"+run

	truncateAuditEvents(t, db)
	t.Cleanup(func() { truncateAuditEvents(t, db) })
	startMTLSService(t, root, bin("./services/recording-audit/audit-service/cmd/audit-service", "audit"), "20641", p, mtls.AuditService,
		"DATABASE_URL="+dsn, "AUDIT_CHAIN_KEY_HEX="+testKMSKeyHex(t), "AUDIT_ANCHOR_FILE="+t.TempDir()+"/anchors.jsonl")
	startMTLSService(t, root, bin("./services/access/authorization/cmd/authorization", "authorization"), "20642", p, mtls.Authorization,
		"DATABASE_URL="+dsn, "AUDIT_URL="+at("20641"), "AUTHENTICATION_URL="+at("20643"))
	startMTLSService(t, root, bin("./services/access/authentication/cmd/authentication", "authentication"), "20643", p, mtls.Authentication,
		"DATABASE_URL="+dsn, "AUDIT_URL="+at("20641"), "TOKEN_SIGNING_KEY_HEX="+testKMSKeyHex(t), "SKIP_DEMO_SEED=1",
		"MFA_REQUIRED_ROLES="+adm, "MFA_SECRET_KEY_HEX="+testKMSKeyHex(t))
	startMTLSService(t, root, bin("./services/vault/password-vault/cmd/password-vault", "password-vault"), "20644", p, mtls.PasswordVault,
		"SKIP_DEMO_SEED=1", "AUTHORIZATION_URL="+at("20642"), "AUDIT_URL="+at("20641"))
	startMTLSService(t, root, bin("./services/recording-audit/command-recorder/cmd/command-recorder", "command-recorder"), "20645", p, mtls.CommandRecorder,
		"AUTHORIZATION_URL="+at("20642"), "AUDIT_URL="+at("20641"))
	startMTLSService(t, root, bin("./services/proxy/ssh-proxy/cmd/ssh-proxy", "ssh-proxy"), "20646", p, mtls.SSHProxy, "SSH_PORT=20647",
		"VAULT_URL="+at("20644"), "AUDIT_URL="+at("20641"), "RECORDER_URL="+at("20645"), "RECORDING_POLICY=required", "SSH_PUBLIC_ENDPOINT=localhost:20647")
	startMTLSService(t, root, bin("./services/access/session-broker/cmd/session-broker", "session-broker"), "20648", p, mtls.SessionBroker,
		"DATABASE_URL="+dsn, "AUTHORIZATION_URL="+at("20642"), "AUTHENTICATION_URL="+at("20643"), "VAULT_URL="+at("20644"), "AUDIT_URL="+at("20641"),
		"SSH_PROXY_URL="+at("20646"), "SESSION_REEVALUATION_SECONDS=10", "BREAKGLASS_MAX_MINUTES=30", "BREAKGLASS_APPROVAL=disabled")
	gateway := func(port string, more ...string) string {
		return startService(t, root, bin("./services/access/api-gateway/cmd/api-gateway", "api-gateway"), port, p.env(mtls.APIGateway, append([]string{
			"AUTHENTICATION_URL=" + at("20643"), "AUTHORIZATION_URL=" + at("20642"), "SESSION_BROKER_URL=" + at("20648"), "VAULT_URL=" + at("20644"),
			"COMMAND_RECORDER_URL=" + at("20645"), "AUDIT_URL=" + at("20641"), "CLIENT_LOGIN_BURST=100", "SESSION_ACTION_BURST=100", "SESSION_REQUEST_BURST=100"}, more...)...)...).baseURL
	}
	behindEdge := gateway("20649", "TRUSTED_PROXY_CIDRS=127.0.0.1")
	undeclared := gateway("20650")

	// call is a request a reverse proxy relays: the chain is what it writes, the last address the one it saw.
	call := func(base, method, path, token, chain, body string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, base+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if chain != "" {
			req.Header.Set("X-Forwarded-For", chain)
		}
		req.Header.Set(accesscontext.Header, `{"source_address":"`+office+`","second_factor":true}`) // a client's own
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, strings.TrimSpace(string(data))
	}
	must := func(status int, answer string, want int) string {
		t.Helper()
		if status != want {
			t.Fatalf("%d %s, want %d", status, answer, want)
		}
		return answer
	}
	refused := func(status int, answer string, kinds string) {
		t.Helper()
		if status != http.StatusForbidden || answer != `{"code":"access_conditions_not_met","message":"the conditions of this access are not met","unmet":`+kinds+`}` {
			t.Fatalf("%d %s, want a refusal by %s", status, answer, kinds)
		}
	}

	// Two operators of the same role: one signs in with a second factor, the other does not have any.
	asCLI := p.clientAs(t, mtls.AdminCLI)
	user := func(name string, roles ...string) {
		t.Helper()
		if status, raw := mustCall(t, asCLI, http.MethodPost, at("20643")+"/auth/v1/users", map[string]any{"username": name, "displayName": name, "password": "a-long-password", "roles": roles}); status != http.StatusCreated {
			t.Fatalf("user: %d %s", status, raw)
		}
	}
	user("strong"+run, adm, ops)
	user("weak"+run, ops)
	login := func(name string) (int, string) {
		return call(behindEdge, "POST", "/auth/login", "", office, `{"username":"`+name+run+`","password":"a-long-password"}`)
	}
	status, asked := login("strong")
	challenge := jsonField(t, must(status, asked, http.StatusUnauthorized), "challenge")
	_, raw := mustCall(t, asCLI, http.MethodPost, at("20643")+"/auth/v1/mfa/enrollment-codes", map[string]string{"source": "local", "loginName": "strong" + run})
	status, answer := call(behindEdge, "POST", "/auth/mfa/enroll", "", office, `{"challenge":"`+challenge+`","enrollmentCode":"`+jsonField(t, string(raw), "enrollmentCode")+`"}`)
	secret := jsonField(t, must(status, answer, http.StatusOK), "secret")
	step := time.Now().Unix() / 30
	status, answer = call(behindEdge, "POST", "/auth/mfa/enroll/confirm", "", office, `{"challenge":"`+challenge+`","code":"`+totpCode(t, secret, time.Unix(step*30+1, 0))+`"}`)
	strong := jsonField(t, must(status, answer, http.StatusOK), "accessToken")
	status, answer = login("weak")
	weak := jsonField(t, must(status, answer, http.StatusOK), "accessToken")

	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	allow := func(role, resource, action string) {
		exec(`INSERT INTO policies (id, name, role, resource_pattern, action_pattern, effect) VALUES ($1, 'it', $2, $3, $4, 'allow')`, "it"+resource+action+run, role, resource, action)
	}
	allow(adm, "authz:policy-admin", "*")
	allow(adm, "vault:account-admin:*", "*")
	target := startObservedInteractiveTargetSSHServer(t, "conditions-target-secret", func(string) {})
	for _, id := range []string{placed, plain, timed, closed, none} {
		if status := gatewayOnboardAccount(t, behindEdge, strong, id, id, "root", target, "conditions-target-secret"); status != http.StatusCreated {
			t.Fatalf("onboard: %d", status)
		}
	}
	session := func(base, token, chain, account, more string) (int, string) {
		t.Helper()
		return call(base, "POST", "/sessions", token, chain, `{"targetAccountId":"`+account+`","protocol":"ssh","justification":"patch the production database","durationMinutes":30`+more+`}`)
	}

	// The administrator writes the rule behind a second factor, and it says its conditions.
	rule := `"name":"office","role":"` + ops + `","resourcePattern":"vault:account:` + placed + `","actionPattern":"session:create","effect":"allow","conditions":{"networks":["203.0.113.0/24"],"secondFactor":"required"}`
	status, answer = call(behindEdge, "POST", "/policies", strong, office, `{`+rule+`}`)
	proof := jsonField(t, must(status, answer, 428), "challenge")
	waitForTOTPStep(t, step)
	status, answer = call(behindEdge, "POST", "/policies", strong, office, `{`+rule+`,"proof":{"challenge":"`+proof+`","factor":"totp","code":"`+totpCode(t, secret, time.Unix((step+1)*30+1, 0))+`"}}`)
	policy := jsonField(t, must(status, answer, http.StatusCreated), "id")
	var traced int
	if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE action = 'authz.policy_created' AND resource_id = $1 AND details->>'condition_networks' = '203.0.113.0/24' AND details->>'condition_second_factor' = 'required'`, policy).Scan(&traced); err != nil || traced != 1 {
		t.Fatalf("%d event(s) with the conditions, %v", traced, err)
	}

	// From the office, with the second factor; and from nowhere else, whatever is written.
	status, answer = session(behindEdge, strong, elsewhere, placed, "")
	refused(status, answer, `["network"]`)
	status, answer = session(behindEdge, strong, office+", "+elsewhere, placed, "")
	refused(status, answer, `["network"]`)
	status, answer = session(behindEdge, strong, "", placed, "") // the edge says nothing of its client
	refused(status, answer, `["network"]`)
	status, answer = session(undeclared, strong, office, placed, "")
	refused(status, answer, `["network"]`)
	status, answer = session(behindEdge, strong, elsewhere, placed, `,"context":{"source_address":"`+office+`","second_factor":true},"sourceAddress":"`+office+`"`)
	refused(status, answer, `["network"]`)
	status, answer = session(behindEdge, weak, office, placed, "")
	refused(status, answer, `["second_factor"]`)
	status, answer = session(behindEdge, weak, elsewhere, placed, "")
	refused(status, answer, `["network","second_factor"]`)
	status, answer = session(behindEdge, strong, office, placed, "")
	id := jsonField(t, must(status, answer, http.StatusCreated), "id")
	if strings.Contains(answer, office) {
		t.Fatalf("the answer tells the address: %s", answer)
	}

	// The catalogue shows the account, and says what closes it.
	for chain, want := range map[string]bool{office: false, elsewhere: true} {
		status, answer = call(behindEdge, "GET", "/me/accounts", strong, chain, "")
		must(status, answer, http.StatusOK)
		if !strings.Contains(answer, `"id":"`+placed+`"`) || strings.Contains(answer, `"unmet":["network"]`) != want || strings.Contains(answer, none) {
			t.Fatalf("from %s: %s", chain, answer)
		}
	}

	// Each connect is judged where it comes from; the session it opens is kept by the sweep.
	status, answer = call(behindEdge, "POST", "/sessions/"+id+"/connect", strong, elsewhere, "")
	refused(status, answer, `["network"]`)
	status, answer = call(behindEdge, "POST", "/sessions/"+id+"/connect", strong, office, "")
	must(status, answer, http.StatusOK)
	kept := openShell(t, jsonField(t, answer, "proxyEndpoint"), jsonField(t, answer, "ticket"))
	_, _ = kept.stdin.Write([]byte("hello\r"))
	kept.waitFor("out:hello")

	// A schedule that ends within the minutes: the end is told, and the shell is closed then.
	hhmm := func(at time.Time) string { return at.UTC().Format("15:04") }
	end := time.Now().Add(25 * time.Second).Truncate(time.Minute).Add(time.Minute)
	schedule := func(days string, from, to time.Time) string {
		return `{"time":{"days":[` + days + `],"from":"` + hhmm(from) + `","to":"` + hhmm(to) + `","timeZone":"UTC"}}`
	}
	const everyDay = `"mon","tue","wed","thu","fri","sat","sun"`
	conditional := func(resource, action, conditions string) {
		exec(`INSERT INTO policies_conditional (id, name, role, resource_pattern, action_pattern, effect, conditions) VALUES ($1, 'it', $2, $3, $4, 'allow', $5)`, "itc"+resource+run, ops, resource, action, conditions)
	}
	conditional("vault:account:"+timed, "session:create", schedule(everyDay, end.Add(-10*time.Minute), end))
	status, answer = session(behindEdge, weak, elsewhere, timed, "")
	timedID := jsonField(t, must(status, answer, http.StatusCreated), "id")
	if told, err := time.Parse(time.RFC3339, jsonField(t, answer, "expiresAt")); err != nil || !told.Equal(end) {
		t.Fatalf("the session is said to end at %s, want %s", jsonField(t, answer, "expiresAt"), end)
	}
	status, answer = call(behindEdge, "POST", "/sessions/"+timedID+"/connect", weak, elsewhere, "")
	must(status, answer, http.StatusOK)
	sh := openShell(t, jsonField(t, answer, "proxyEndpoint"), jsonField(t, answer, "ticket"))
	_, _ = sh.stdin.Write([]byte("hello\r"))
	sh.waitFor("out:hello")

	// Outside the hours: an emergency opens, and says what it did without; without any policy, nothing does.
	conditional("vault:account:"+closed, "session:create", schedule(everyDay, end.Add(2*time.Hour), end.Add(3*time.Hour)))
	allow(ops, "breakglass:account:"+closed, "session:breakglass")
	allow(ops, "breakglass:account:"+none, "session:breakglass")
	status, answer = session(behindEdge, weak, elsewhere, closed, "")
	refused(status, answer, `["time"]`)
	status, answer = session(behindEdge, weak, elsewhere, closed, `,"breakGlass":true`)
	emergency := jsonField(t, must(status, answer, http.StatusCreated), "id")
	status, answer = call(behindEdge, "POST", "/sessions/"+emergency+"/connect", weak, elsewhere, "")
	must(status, answer, http.StatusOK)
	if status, answer = session(behindEdge, weak, elsewhere, none, `,"breakGlass":true`); status != http.StatusForbidden || strings.Contains(answer, "access_conditions_not_met") {
		t.Fatalf("an emergency on an account no policy gives: %d %s", status, answer)
	}
	var waived int
	if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE resource_id = $1 AND action IN ('session.breakglass_requested', 'session.connect') AND success AND details->>'conditions_waived' = 'time'`, emergency).Scan(&waived); err != nil || waived != 2 {
		t.Fatalf("%d event(s) say the hours were waived, %v", waived, err)
	}

	// The address is in the audit of an access that has conditions, and of no other.
	allow(ops, "vault:account:"+plain, "session:create")
	status, answer = session(behindEdge, weak, elsewhere, plain, "")
	plainID := jsonField(t, must(status, answer, http.StatusCreated), "id")
	for about, want := range map[string]string{id: office, timedID: elsewhere, plainID: ""} {
		var told string
		if err := db.QueryRow(`SELECT coalesce(max(details->>'source_address'), '') FROM audit_events WHERE resource_id = $1 AND success`, about).Scan(&told); err != nil || told != want {
			t.Fatalf("the audit of %s says %q, want %q (%v)", about, told, want, err)
		}
	}

	// The end of the schedule.
	if sh.closedWithin(time.Until(end) - 2*time.Second) {
		t.Fatal("the shell was closed before the end of the schedule")
	}
	if !sh.closedWithin(time.Until(end) + 5*time.Second) {
		t.Fatal("the shell outlives the schedule")
	}
	time.Sleep(time.Until(end)) // the proxy counts whole seconds: it may close within the last one
	status, answer = session(behindEdge, weak, elsewhere, timed, "")
	refused(status, answer, `["time"]`)
	if kept.closedWithin(time.Second) {
		t.Fatal("the session whose conditions are met was cut by the sweep")
	}

	// An allow replaced by a tighter one: what is open and does not meet it is cut at the next sweep.
	encoded, _ := json.Marshal(map[string]any{"networks": []string{"192.0.2.0/24"}})
	exec(`UPDATE policies_conditional SET conditions = $2 WHERE id = $1`, policy, string(encoded))
	if !kept.closedWithin(15 * time.Second) {
		t.Fatal("the shell outlives the conditions it was opened under")
	}
	waitUntil(t, 5*time.Second, "the audit of the cut", func() bool {
		var n int
		_ = db.QueryRow(`SELECT count(*) FROM audit_events WHERE resource_id = $1 AND action = 'session.terminate' AND details->>'cause' = 'conditions_not_met'`, id).Scan(&n)
		return n == 1
	})
}
