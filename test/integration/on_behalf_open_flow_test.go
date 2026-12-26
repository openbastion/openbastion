package integration_test

// POST /sessions/on-behalf (ADR-0207, increment b) across real processes: who may ask, for whom, what
// is written before anything exists, and who decides.

import (
	"bufio"
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPostgresFlow_AnAdministratorOpensASessionForSomebodyElse_AcrossRealProcesses(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	root := repoRoot(t)
	bin := func(path, name string) string { return buildBinary(t, root, path, name+"-0207b") }
	audit := startService(t, root, bin("./services/recording-audit/audit-service/cmd/audit-service", "audit"), "20431")
	spy := startAuditSpy(t, audit.baseURL)
	authz := startService(t, root, bin("./services/access/authorization/cmd/authorization", "authorization"), "20432")
	authn := startService(t, root, bin("./services/access/authentication/cmd/authentication", "authentication"), "20433", "SKIP_DEMO_SEED=1")
	vault := startService(t, root, bin("./services/vault/password-vault/cmd/password-vault", "password-vault"), "20434",
		"SKIP_DEMO_SEED=1", "AUTHORIZATION_URL="+authz.baseURL, "AUDIT_URL="+spy.baseURL)
	workflow := startService(t, root, bin("./services/access/workflow-service/cmd/workflow-service", "workflow-service"), "20435",
		"DATABASE_URL="+dsn, "AUTHENTICATION_URL="+authn.baseURL, "AUTHORIZATION_URL="+authz.baseURL, "AUDIT_URL="+spy.baseURL)
	recorder := startService(t, root, bin("./services/recording-audit/command-recorder/cmd/command-recorder", "command-recorder"), "20436",
		"AUTHORIZATION_URL="+authz.baseURL, "AUDIT_URL="+audit.baseURL)
	const sshAddr = "localhost:20438"
	startServiceWithExtraPort(t, root, bin("./services/proxy/ssh-proxy/cmd/ssh-proxy", "ssh-proxy"), "20437", "20438",
		"VAULT_URL="+vault.baseURL, "AUDIT_URL="+spy.baseURL, "PROXY_SERVICE_ID=ssh-proxy", "RECORDER_URL="+recorder.baseURL,
		"RECORDING_POLICY=required", "SSH_PUBLIC_ENDPOINT="+sshAddr)
	hook := newHookSpy(t)
	broker := startService(t, root, bin("./services/access/session-broker/cmd/session-broker", "session-broker"), "20439",
		"DATABASE_URL="+dsn, "AUTHORIZATION_URL="+authz.baseURL, "AUTHENTICATION_URL="+authn.baseURL, "VAULT_URL="+vault.baseURL,
		"AUDIT_URL="+spy.baseURL, "SSH_PROXY_URL=http://127.0.0.1:20437", "WORKFLOW_SERVICE_URL="+workflow.baseURL,
		"SESSION_REEVALUATION_SECONDS=10", "APPROVAL_TICKET_PATTERN=(INC|CHG)[0-9]{7}", "BREAKGLASS_NOTIFY_URL="+hook.srv.URL+"/hook")
	gw := startService(t, root, bin("./services/access/api-gateway/cmd/api-gateway", "api-gateway"), "20440",
		"AUTHENTICATION_URL="+authn.baseURL, "SESSION_BROKER_URL="+broker.baseURL, "COMMAND_RECORDER_URL="+recorder.baseURL,
		"VAULT_URL="+vault.baseURL, "AUTHORIZATION_URL="+authz.baseURL, "WORKFLOW_SERVICE_URL="+workflow.baseURL,
		"CLIENT_LOGIN_BURST=100", "SESSION_REQUEST_BURST=200", "SESSION_REQUEST_RATE_PER_MINUTE=600",
		"SESSION_ACTION_BURST=200", "SESSION_ACTION_RATE_PER_MINUTE=600", "CLIENT_REQUEST_BURST=2000", "CLIENT_REQUEST_RATE_PER_MINUTE=6000")

	const secret = "opened-for-target-secret"
	target := startObservedInteractiveTargetSSHServer(t, secret, func(string) {})
	platform := []string{"platform-admin"}
	open := fmt.Sprintf("acc_open_%d", time.Now().UnixNano())
	gated := open + "_gated"
	authzCreatePolicy(t, authz.baseURL, platform, "vault-admin", "vault:account-admin:*", "allow")
	authzCreatePolicy(t, authz.baseURL, platform, "vault-admin", "approval-hierarchy:all", "allow")
	tokens, ids := map[string]string{}, map[string]string{}
	for user, roles := range map[string][]string{
		"root":     {"vault-admin"},
		"admin":    {"launchers", "approvers", "tunnelers"}, // may open for others and approve: the worst case
		"second":   {"launchers"},
		"dylan":    {"vendors", "approvers", "tunnelers"}, // so may the person it is for
		"casey":    {"vendors"},
		"outsider": {"nothing"},
		"left":     {"vendors"},
		"boss":     {"approvers"},
	} {
		authCreateUser(t, authn.baseURL, user, user, user+"-password-123", roles)
		tok, status := gatewayLogin(t, gw.baseURL, user, user+"-password-123")
		if status != http.StatusOK {
			t.Fatalf("login %s: %d", user, status)
		}
		tokens[user], ids[user] = tok, userIDOf(t, tok)
	}
	for _, account := range []string{open, gated} {
		onboardAccountFull(t, vault.baseURL, account, account, "root", target, secret, []string{"vault-admin"})
		authzCreatePolicy(t, authz.baseURL, platform, "vendors", "vault:account:"+account, "allow")
		authzCreatePolicy(t, authz.baseURL, platform, "launchers", "session-on-behalf:account:"+account, "allow")
		authzCreatePolicy(t, authz.baseURL, platform, "approvers", "session-approve:account:"+account, "allow")
	}
	if st, body := gatewaySetApproval(t, gw.baseURL, tokens["root"], gated, `{"approvalRequired":true}`); st != http.StatusOK {
		t.Fatalf("require an approval: %d %s", st, body)
	}
	setManager := func(user, manager string) {
		t.Helper()
		url := gw.baseURL + "/approval-hierarchy/users/" + ids[user] + "/manager"
		etag, status, body := gatewayManagerETag(t, url, tokens["root"])
		if status != http.StatusOK {
			t.Fatalf("read the manager of %s: %d %s", user, status, body)
		}
		if _, status, body = gatewaySetManager(t, url, tokens["root"], ids[manager], etag); status != http.StatusOK {
			t.Fatalf("%s manager of %s: %d %s", manager, user, status, body)
		}
	}
	setManager("dylan", "boss")
	disable := func(user string) {
		t.Helper()
		if code, _, body := rawRequest(t, http.MethodPost, authn.baseURL+"/auth/v1/users/disable", "", `{"username":"`+user+`","reason":"left the company"}`); code != http.StatusNoContent {
			t.Fatalf("disable %s: %d %s", user, code, body)
		}
	}
	disable("left")
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM workflow_approvals WHERE workflow_request_id IN (SELECT id FROM workflow_requests WHERE account_id IN ($1, $2))`, open, gated)
		_, _ = db.Exec(`DELETE FROM workflow_requests WHERE account_id IN ($1, $2)`, open, gated)
		_, _ = db.Exec(`DELETE FROM sessions WHERE privileged_account_id IN ($1, $2)`, open, gated)
	})
	rows := func() (n int) {
		t.Helper()
		if err := db.QueryRow(`SELECT count(*) FROM sessions WHERE privileged_account_id IN ($1, $2)`, open, gated).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	body := func(account, who string, more ...string) string {
		return `{"targetAccountId":"` + account + `","protocol":"ssh","onBehalfOf":"` + who + `","justification":"vendor visit on site","ticket":"CHG0001234","durationMinutes":30` + strings.Join(more, "") + `}`
	}
	launch := func(user, request string) (int, string) {
		t.Helper()
		code, _, answer := rawRequest(t, http.MethodPost, gw.baseURL+"/sessions/on-behalf", tokens[user], request)
		return code, answer
	}
	opened := func(user, account string) string {
		t.Helper()
		code, answer := launch(user, body(account, ids["dylan"]))
		if code != http.StatusCreated {
			t.Fatalf("open for dylan: %d %s", code, answer)
		}
		if jsonField(t, answer, "requestedBy") != ids[user] || jsonField(t, answer, "onBehalfOf") != ids["dylan"] || strings.Contains(answer, `"password"`) || strings.Contains(answer, "proxy") {
			t.Fatalf("the answer: %s", answer)
		}
		return decodeSessionID(t, answer)
	}

	t.Run("nothing is opened without the right, for whoever could not open it, or for a body that says who asks", func(t *testing.T) {
		before := rows()
		var refused []string
		for _, who := range []string{ids["outsider"], ids["left"], "user_that_never_was"} {
			code, answer := launch("admin", body(open, who))
			if code != http.StatusForbidden {
				t.Errorf("for %s: %d %s", who, code, answer)
			}
			refused = append(refused, answer)
		}
		if refused[0] != refused[1] || refused[1] != refused[2] || !strings.Contains(refused[0], `"code":"beneficiary_not_eligible"`) {
			t.Errorf("the three refusals tell one from another: %q", refused)
		}
		// The holder's own right on the account does not open it for somebody else, nor a break-glass.
		if code, answer := launch("dylan", body(open, ids["boss"])); code != http.StatusForbidden || !strings.Contains(answer, `"code":"on_behalf_forbidden"`) {
			t.Errorf("without the right: %d %s", code, answer)
		}
		for _, extra := range []string{`,"requestedBy":"` + ids["boss"] + `"`, `,"actorRoles":["platform-admin"]`, `,"actorroles":["platform-admin"]`, `,"holder":"` + ids["boss"] + `"`, `,"breakGlass":true`} {
			if code, answer := launch("admin", body(open, ids["dylan"], extra)); code != http.StatusBadRequest {
				t.Errorf("%s: %d %s", extra, code, answer)
			}
		}
		if code, answer := launch("admin", strings.Replace(body(open, ids["dylan"]), "CHG0001234", "", 1)); code != http.StatusBadRequest {
			t.Errorf("without a ticket: %d %s", code, answer)
		}
		if code, _, answer := rawRequest(t, http.MethodPost, gw.baseURL+"/sessions", tokens["admin"], body(open, ids["dylan"])); code != http.StatusBadRequest {
			t.Errorf("POST /sessions: %d %s", code, answer)
		}
		if n := rows(); n != before {
			t.Errorf("%d rows were written by refusals", n-before)
		}
		if spy.anyEvent("session.admin_launch_started", false) < 4 {
			t.Error("the refusals are not in the audit")
		}
	})

	t.Run("without the audit, nothing exists", func(t *testing.T) {
		before := rows()
		spy.setDown(true)
		code, answer := launch("admin", body(open, ids["dylan"]))
		spy.setDown(false)
		if code != http.StatusServiceUnavailable || rows() != before {
			t.Fatalf("%d %s, %d rows more", code, answer, rows()-before)
		}
	})

	t.Run("the person it is for alone connects, and every event names both", func(t *testing.T) {
		id := opened("admin", open)
		for _, user := range []string{"admin", "second"} {
			if status, answer, ticket := gatewayConnectRaw(t, gw.baseURL, tokens[user], id); status != http.StatusForbidden || ticket != "" {
				t.Fatalf("%s connects: %d %s", user, status, answer)
			}
		}
		if _, _, listed := rawRequest(t, http.MethodGet, gw.baseURL+"/me/sessions", tokens["dylan"], ""); !strings.Contains(listed, id) {
			t.Fatalf("it is not among theirs: %s", listed)
		}
		endpoint, ticket, status := gatewayConnect(t, gw.baseURL, tokens["dylan"], id)
		if status != http.StatusOK {
			t.Fatalf("the holder connects: %d", status)
		}
		sh := openShell(t, endpoint, ticket)
		_, _ = sh.stdin.Write([]byte("hello\r"))
		sh.waitFor("out:hello")

		// Whoever opened it leaves: the shell of the person it is for stays.
		second := opened("second", open)
		endpoint, ticket, status = gatewayConnect(t, gw.baseURL, tokens["dylan"], second)
		if status != http.StatusOK {
			t.Fatalf("the holder connects to the second: %d", status)
		}
		kept := openShell(t, endpoint, ticket)
		dueAt := func() (at time.Time) {
			_ = db.QueryRow(`SELECT due_at FROM session_reevaluations WHERE session_id = $1`, second).Scan(&at)
			return at
		}
		waitUntil(t, 20*time.Second, "the session among those reevaluated", func() bool { return !dueAt().IsZero() })
		disable("second")
		before := dueAt()
		waitUntil(t, 25*time.Second, "its reevaluation", func() bool { return dueAt().After(before) })
		_, _ = kept.stdin.Write([]byte("still-here\r"))
		kept.waitFor("out:still-here")

		if code, _, answer := rawRequest(t, http.MethodDelete, gw.baseURL+"/sessions/"+id, tokens["admin"], ""); code != http.StatusOK {
			t.Fatalf("whoever opened it ends it: %d %s", code, answer)
		}
		if !sh.closedWithin(10 * time.Second) {
			t.Fatal("the shell outlived the session")
		}
		for _, action := range []string{"session.admin_launch_started", "session.create", "session.connect", "session.terminate"} {
			spy.waitFor(t, action, id, true)
			if d := spy.detailsOf(action, id); d["requested_by"] != ids["admin"] || d["on_behalf_of"] != ids["dylan"] {
				t.Errorf("%s names %v", action, d)
			}
		}
	})

	t.Run("the tunnel is the beneficiary's: their right opens it, their name is on it, the end of the session or of their account cuts it", func(t *testing.T) {
		host, port, hostKey := tunnelDestination(t)
		if code, _, answer := rawRequest(t, http.MethodPut, gw.baseURL+"/vault/accounts/"+open+"/ssh-tunnel-policy", tokens["root"],
			fmt.Sprintf(`{"sshTunnelPolicy":{"destinations":[{"host":%q,"port":%d}]}}`, host, port)); code != http.StatusOK {
			t.Fatalf("the tunnel policy: %d %s", code, answer)
		}
		// The administrator holds the right too: it must give nothing to somebody without it.
		authzCreatePolicy(t, authz.baseURL, platform, "tunnelers", "ssh-tunnel:account:"+open, "allow")
		tunnelFor := func(who string) (string, *sshForward) {
			t.Helper()
			code, answer := launch("admin", body(open, ids[who]))
			if code != http.StatusCreated {
				t.Fatalf("open for %s: %d %s", who, code, answer)
			}
			id := decodeSessionID(t, answer)
			endpoint, ticket, status := gatewayConnect(t, gw.baseURL, tokens[who], id)
			if status != http.StatusOK {
				t.Fatalf("%s connects: %d", who, status)
			}
			return id, openSSHForward(t, endpoint, ticket, host, port)
		}
		named := func(action, id, who string) {
			t.Helper()
			actors := spy.actorsOf(action, id)
			if len(actors) == 0 {
				t.Errorf("%s was not audited", action)
			}
			for _, actor := range actors {
				if actor != ids[who] {
					t.Errorf("%s names %s, want %s (%s)", action, actor, who, ids[who])
				}
			}
		}

		id, tunnel := tunnelFor("dylan")
		key, err := tunnel.serverKey()
		if err != nil || !bytes.Equal(key.Marshal(), hostKey.Marshal()) {
			t.Fatalf("the destination's key through the tunnel: %v %v\n%s", key, err, tunnel.out.String())
		}
		conn, err := net.Dial("tcp", tunnel.local)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
		banner, err := bufio.NewReader(conn).ReadString('\n')
		if err != nil || !strings.HasPrefix(banner, "SSH-2.0-OpenSSH") {
			t.Fatalf("the destination's banner: %q %v", banner, err)
		}
		if code, _, answer := rawRequest(t, http.MethodDelete, gw.baseURL+"/sessions/"+id, tokens["admin"], ""); code != http.StatusOK {
			t.Fatalf("whoever opened it ends it: %d %s", code, answer)
		}
		if _, err := conn.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("the tunnel outlived the session: %v", err)
		}
		waitUntil(t, 10*time.Second, "both ends of tunnels in the audit", func() bool { return spy.count("session.tunnel_closed", id) == 2 })
		if n := spy.count("session.tunnel_opened", id); n != 2 {
			t.Errorf("%d tunnels opened in the audit, want 2", n)
		}
		named("session.tunnel_opened", id, "dylan")
		named("session.tunnel_closed", id, "dylan")

		refused, tunnel := tunnelFor("casey")
		if key, err := tunnel.serverKey(); err == nil {
			t.Fatalf("a tunnel for somebody without the right: %v", key)
		}
		waitUntil(t, 5*time.Second, "the refusal in the audit", func() bool { return spy.count("session.tunnel_refused", refused) == 1 })
		named("session.tunnel_refused", refused, "casey")
		if got := spy.detailsOf("session.tunnel_refused", refused)["reason"]; got != "tunnel_capability_denied" {
			t.Errorf("refused for %q", got)
		}

		// Without the person it was opened for, the session has nobody.
		endpoint, ticket, status := gatewayConnect(t, gw.baseURL, tokens["casey"], refused)
		if status != http.StatusOK {
			t.Fatalf("casey connects again: %d", status)
		}
		sh := openShell(t, endpoint, ticket)
		_, _ = sh.stdin.Write([]byte("hello\r"))
		sh.waitFor("out:hello")
		disable("casey")
		if !sh.closedWithin(25 * time.Second) {
			t.Fatal("the shell outlived the account of the person it was opened for")
		}
	})

	t.Run("an approval is given by neither of them, at the Gateway or at the Workflow Service", func(t *testing.T) {
		id := opened("admin", gated)
		waitUntil(t, 10*time.Second, "the request at the Workflow Service", func() bool {
			var n int
			if err := db.QueryRow(`SELECT count(*) FROM workflow_requests WHERE id = $1 AND initiator_user_id = $2`, id, ids["admin"]).Scan(&n); err != nil {
				t.Fatal(err)
			}
			return n == 1
		})
		d := hook.waitFor(t, "approval.requested", id)
		if d.Body["requestedBy"] != ids["admin"] || d.Body["onBehalfOf"] != ids["dylan"] {
			t.Errorf("the notification: %s", d.Raw)
		}
		for _, user := range []string{"admin", "dylan"} {
			if code, answer := gatewayDecide(t, gw.baseURL, tokens[user], id, "approve", "{}"); code/100 == 2 {
				t.Errorf("%s approves at the Gateway: %d %s", user, code, answer)
			}
			raw, _ := json.Marshal(map[string]any{"context": map[string]any{"actor_user_id": ids[user], "actor_roles": []string{"approvers"}}, "expected_revision": 1, "reason": ""})
			if code, _, answer := rawRequest(t, http.MethodPost, workflow.baseURL+"/internal/v1/approval-requests/"+id+"/approve", "", string(raw)); code != http.StatusForbidden {
				t.Errorf("%s approves at the Workflow Service: %d %s", user, code, answer)
			}
		}
		if got := gatewayGetSession(t, gw.baseURL, tokens["dylan"], id)["status"]; got != "pending_approval" {
			t.Fatalf("the session is %v", got)
		}
		if code, answer := gatewayDecide(t, gw.baseURL, tokens["boss"], id, "approve", "{}"); code != http.StatusOK {
			t.Fatalf("the manager approves: %d %s", code, answer)
		}
		waitUntil(t, 10*time.Second, "the approved session", func() bool {
			return gatewayGetSession(t, gw.baseURL, tokens["dylan"], id)["status"] == "active"
		})
		if status, answer, ticket := gatewayConnectRaw(t, gw.baseURL, tokens["admin"], id); status != http.StatusForbidden || ticket != "" {
			t.Errorf("the administrator connects once approved: %d %s", status, answer)
		}
		spy.waitFor(t, "workflow.approval_requested", id, true)
		if d := spy.detailsOf("workflow.approval_requested", id); d["requested_by"] != ids["admin"] || d["on_behalf_of"] != ids["dylan"] {
			t.Errorf("the Workflow Service's event names %v", d)
		}
	})

	t.Run("a request whose decider would be the one who asks, or nobody, is refused at once", func(t *testing.T) {
		before := rows()
		setManager("dylan", "admin")
		if code, answer := launch("admin", body(gated, ids["dylan"])); code != http.StatusConflict || !strings.Contains(answer, `"code":"approver_is_initiator"`) {
			t.Errorf("the administrator is their manager: %d %s", code, answer)
		}
		setManager("dylan", "boss")
		authCreateUser(t, authn.baseURL, "orphan", "orphan", "orphan-password-123", []string{"vendors"})
		tok, _ := gatewayLogin(t, gw.baseURL, "orphan", "orphan-password-123")
		if code, answer := launch("admin", body(gated, userIDOf(t, tok))); code != http.StatusConflict || !strings.Contains(answer, `"code":"no_approver"`) {
			t.Errorf("without a manager: %d %s", code, answer)
		}
		if n := rows(); n != before {
			t.Errorf("%d rows were written by refusals", n-before)
		}
	})

	// Last: it disables the administrator.
	t.Run("once whoever asked is disabled, the waiting request is approved by nobody", func(t *testing.T) {
		id := opened("admin", gated)
		hook.waitFor(t, "approval.requested", id)
		disable("admin")
		if code, answer := gatewayDecide(t, gw.baseURL, tokens["boss"], id, "approve", "{}"); code/100 == 2 {
			t.Fatalf("approved: %d %s", code, answer)
		}
		if got := gatewayGetSession(t, gw.baseURL, tokens["dylan"], id)["status"]; got == "active" {
			t.Fatal("the session is active")
		}
	})
}
