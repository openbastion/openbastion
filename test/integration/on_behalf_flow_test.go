package integration_test

// A session opened by an administrator for somebody else (ADR-0207, increment a), across real
// processes. No route opens one yet: the row is written signed, as the Broker would write it.

import (
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// insertOnBehalf writes an active session of requester for holder, and removes it with the test.
func insertOnBehalf(t *testing.T, dsn, requester, holder, account, protocol string) (id string, db *sql.DB) {
	t.Helper()
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	id = fmt.Sprintf("session_onbehalf_%d", time.Now().UnixNano())
	insertSignedSession(t, db, signedSessionRow{ID: id, Status: "active", Protocol: protocol, RequestedBy: requester, OnBehalfOf: holder,
		Account: account, Justification: "vendor visit", CreatedAt: time.Now().Add(-time.Minute), ExpiresAt: time.Now().Add(time.Hour)})
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM sessions WHERE id = $1`, id)
		db.Close()
	})
	return id, db
}

func TestPostgresFlow_ASessionOpenedForSomebodyElseIsTheirsAlone_AcrossRealProcesses(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	root := repoRoot(t)
	bin := func(path, name string) string { return buildBinary(t, root, path, name+"-0207") }
	audit := startService(t, root, bin("./services/recording-audit/audit-service/cmd/audit-service", "audit"), "20421")
	authz := startService(t, root, bin("./services/access/authorization/cmd/authorization", "authorization"), "20422")
	authn := startService(t, root, bin("./services/access/authentication/cmd/authentication", "authentication"), "20423", "SKIP_DEMO_SEED=1")
	vault := startService(t, root, bin("./services/vault/password-vault/cmd/password-vault", "password-vault"), "20424",
		"SKIP_DEMO_SEED=1", "AUTHORIZATION_URL="+authz.baseURL)
	recorder := startService(t, root, bin("./services/recording-audit/command-recorder/cmd/command-recorder", "command-recorder"), "20425",
		"AUTHORIZATION_URL="+authz.baseURL, "AUDIT_URL="+audit.baseURL)
	spy := startAuditSpy(t, audit.baseURL)
	const sshAddr = "localhost:20427"
	startServiceWithExtraPort(t, root, bin("./services/proxy/ssh-proxy/cmd/ssh-proxy", "ssh-proxy"), "20426", "20427",
		"VAULT_URL="+vault.baseURL, "AUDIT_URL="+spy.baseURL, "PROXY_SERVICE_ID=ssh-proxy", "RECORDER_URL="+recorder.baseURL,
		"RECORDING_POLICY=required", "SSH_PUBLIC_ENDPOINT="+sshAddr)
	broker := startService(t, root, bin("./services/access/session-broker/cmd/session-broker", "session-broker"), "20428",
		"DATABASE_URL="+dsn, "AUTHORIZATION_URL="+authz.baseURL, "AUTHENTICATION_URL="+authn.baseURL, "VAULT_URL="+vault.baseURL,
		"AUDIT_URL="+spy.baseURL, "SSH_PROXY_URL=http://127.0.0.1:20426", "SESSION_REEVALUATION_SECONDS=10")
	gw := startService(t, root, bin("./services/access/api-gateway/cmd/api-gateway", "api-gateway"), "20429",
		"AUTHENTICATION_URL="+authn.baseURL, "SESSION_BROKER_URL="+broker.baseURL, "COMMAND_RECORDER_URL="+recorder.baseURL,
		"SESSION_ACTION_BURST=100", "SESSION_ACTION_RATE_PER_MINUTE=600",
		"WEB_SSH_TERMINAL_ENABLED=true", "WEB_SSH_TERMINAL_STORE=memory", "WEB_SSH_SFTP_ENABLED=true", "OPENBASTION_ENV=test")

	const secret = "on-behalf-target-secret"
	target := startObservedInteractiveTargetSSHServer(t, secret, func(string) {})
	platform := []string{"platform-admin"}
	account := fmt.Sprintf("acc_onbehalf_%d", time.Now().UnixNano())
	authzCreatePolicy(t, authz.baseURL, platform, "vault-admin", "vault:account-admin:*", "allow")
	onboardAccountFull(t, vault.baseURL, account, account, "root", target, secret, []string{"vault-admin"})
	// The administrator holds the same right on the account as the holder: what is refused to them is
	// refused because the session is not theirs.
	tokens := map[string]string{}
	for _, user := range []string{"admin", "holder", "stranger"} {
		authzCreatePolicy(t, authz.baseURL, platform, user+"s", "vault:account:"+account, "allow")
		authCreateUser(t, authn.baseURL, user, user, user+"-password-123", []string{user + "s"})
		tok, status := gatewayLogin(t, gw.baseURL, user, user+"-password-123")
		if status != http.StatusOK {
			t.Fatalf("login %s: %d", user, status)
		}
		tokens[user] = tok
	}
	// A second account, for the session whose holder loses their right.
	revoked := account + "_revoked"
	onboardAccountFull(t, vault.baseURL, revoked, revoked, "root", target, secret, []string{"vault-admin"})
	authzCreatePolicy(t, authz.baseURL, platform, "holders", "vault:account:"+revoked, "allow")
	adminID, holderID := userIDOf(t, tokens["admin"]), userIDOf(t, tokens["holder"])
	id, db := insertOnBehalf(t, dsn, adminID, holderID, account, "ssh")

	t.Run("neither the administrator nor a stranger connects, whatever the transport", func(t *testing.T) {
		for _, user := range []string{"admin", "stranger"} {
			for _, request := range []string{"", `{"transport":"web_terminal"}`, `{"transport":"web_sftp"}`} {
				code, headers, body := rawRequest(t, http.MethodPost, gw.baseURL+"/sessions/"+id+"/connect", tokens[user], request)
				if code != http.StatusForbidden || headers.Get("Set-Cookie") != "" || strings.Contains(body, "ticket\"") {
					t.Errorf("connect %s by %s: %d %s, want 403", request, user, code, body)
				}
			}
			for _, action := range []string{"secret-injection-step-up", "secret-paste-step-up"} {
				if code, _, body := rawRequest(t, http.MethodPost, gw.baseURL+"/sessions/"+id+"/"+action, tokens[user], "{}"); code/100 == 2 {
					t.Errorf("%s by %s: %d %s", action, user, code, body)
				}
			}
		}
		if _, connected := spy.actorOf("session.connect", id, true); connected {
			t.Error("a refused connection is in the audit as made")
		}
	})

	t.Run("it is among the holder's sessions, not the administrator's", func(t *testing.T) {
		for user, want := range map[string]bool{"holder": true, "admin": false, "stranger": false} {
			code, _, body := rawRequest(t, http.MethodGet, gw.baseURL+"/me/sessions", tokens[user], "")
			if code != http.StatusOK || strings.Contains(body, id) != want {
				t.Errorf("%s: %d %s, want it listed: %v", user, code, body, want)
			}
		}
	})

	t.Run("both of them read it with its two names, a stranger does not", func(t *testing.T) {
		for _, user := range []string{"admin", "holder"} {
			if s := gatewayGetSession(t, gw.baseURL, tokens[user], id); s["requestedBy"] != adminID || s["onBehalfOf"] != holderID {
				t.Errorf("%s reads %v", user, s)
			}
		}
		if code, _, body := rawRequest(t, http.MethodGet, gw.baseURL+"/sessions/"+id, tokens["stranger"], ""); code != http.StatusForbidden {
			t.Errorf("a stranger: %d %s", code, body)
		}
	})

	// The browser's terminal: the holder's cookie, in the hands of the administrator, gives no ticket.
	t.Run("the holder's terminal is not the administrator's, even with its cookie", func(t *testing.T) {
		code, headers, body := rawRequest(t, http.MethodPost, gw.baseURL+"/sessions/"+id+"/connect", tokens["holder"], `{"transport":"web_terminal"}`)
		if code != http.StatusOK {
			t.Fatalf("the holder opens the terminal: %d %s", code, body)
		}
		cookies := (&http.Response{Header: headers}).Cookies()
		if len(cookies) != 1 {
			t.Fatalf("cookies %v", cookies)
		}
		ask := func(user string) int {
			req, _ := http.NewRequest(http.MethodPost, gw.baseURL+"/sessions/"+id+"/attach-ticket", strings.NewReader(`{"attachId":"`+jsonField(t, body, "attachId")+`"}`))
			req.Header.Set("Authorization", "Bearer "+tokens[user])
			req.Header.Set("Content-Type", "application/json")
			req.AddCookie(cookies[0])
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			return resp.StatusCode
		}
		if got := ask("admin"); got != http.StatusConflict {
			t.Errorf("the administrator with the holder's cookie: %d, want 409", got)
		}
		if got := ask("holder"); got != http.StatusOK {
			t.Errorf("the holder: %d", got)
		}
	})

	endpoint, ticket, status := gatewayConnect(t, gw.baseURL, tokens["holder"], id)
	if status != http.StatusOK {
		t.Fatalf("the holder connects: %d", status)
	}
	sh := openShell(t, endpoint, ticket)
	_, _ = sh.stdin.Write([]byte("hello\r"))
	sh.waitFor("out:hello")
	waitUntil(t, 5*time.Second, "the audit of the connection", func() bool { _, ok := spy.actorOf("session.connect", id, true); return ok })
	if actor, _ := spy.actorOf("session.connect", id, true); actor != holderID {
		t.Fatalf("the connection is %q's in the audit, want the holder's %q", actor, holderID)
	}

	t.Run("the administrator's right gone, the shell stays open; the holder's gone, it is closed", func(t *testing.T) {
		revokedID, _ := insertOnBehalf(t, dsn, adminID, holderID, revoked, "ssh")
		endpoint, ticket, status := gatewayConnect(t, gw.baseURL, tokens["holder"], revokedID)
		if status != http.StatusOK {
			t.Fatalf("the holder connects to the second account: %d", status)
		}
		cut := openShell(t, endpoint, ticket)
		waitUntil(t, 20*time.Second, "both sessions among those reevaluated", func() bool {
			var n int
			_ = db.QueryRow(`SELECT count(*) FROM session_reevaluations WHERE session_id IN ($1, $2)`, id, revokedID).Scan(&n)
			return n == 2
		})
		authzCreatePolicy(t, authz.baseURL, platform, "admins", "vault:account:"+account, "deny")
		authzCreatePolicy(t, authz.baseURL, platform, "holders", "vault:account:"+revoked, "deny")
		due := func() (at time.Time) {
			if err := db.QueryRow(`SELECT due_at FROM session_reevaluations WHERE session_id = $1`, id).Scan(&at); err != nil {
				t.Fatalf("the next reevaluation of the open session: %v", err)
			}
			return at
		}
		before := due()
		if !cut.closedWithin(13 * time.Second) {
			t.Fatal("the shell outlived the holder's right")
		}
		// The other one was asked about too since then, and kept.
		waitUntil(t, 13*time.Second, "the reevaluation of the open session", func() bool { return due().After(before) })
		_, _ = sh.stdin.Write([]byte("still-here\r"))
		sh.waitFor("out:still-here")
	})

	t.Run("the administrator ends one", func(t *testing.T) {
		other, _ := insertOnBehalf(t, dsn, adminID, holderID, account, "ssh")
		if code, _, body := rawRequest(t, http.MethodDelete, gw.baseURL+"/sessions/"+other, tokens["stranger"], ""); code != http.StatusForbidden {
			t.Fatalf("a stranger: %d %s", code, body)
		}
		if code, _, body := rawRequest(t, http.MethodDelete, gw.baseURL+"/sessions/"+other, tokens["admin"], ""); code != http.StatusOK || !strings.Contains(body, "terminated") {
			t.Fatalf("the administrator: %d %s", code, body)
		}
	})

	t.Run("a row whose beneficiary was changed in the database is used by nobody", func(t *testing.T) {
		for name, set := range map[string]string{"given to a stranger": "on_behalf_of = '" + userIDOf(t, tokens["stranger"]) + "'", "taken back by the administrator": "on_behalf_of = ''"} {
			forged, _ := insertOnBehalf(t, dsn, adminID, holderID, account, "ssh")
			if _, err := db.Exec(`UPDATE sessions SET `+set+` WHERE id = $1`, forged); err != nil {
				t.Fatal(err)
			}
			for user, token := range tokens {
				if status, body, ticket := gatewayConnectRaw(t, gw.baseURL, token, forged); status/100 == 2 || ticket != "" {
					t.Errorf("%s: %s connects: %d %s", name, user, status, body)
				}
			}
			_, _ = db.Exec(`DELETE FROM sessions WHERE id = $1`, forged)
		}
	})
}

// The same on a screen: the attach path, its cookie and the ticket behind them go to the holder only.
func TestScreenFlow_ASessionOpenedForSomebodyElseIsAttachedByThemAlone_AcrossRealProcesses(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	// Nothing connects to the target here: a certificate to pin is all it gives.
	target := newFakeRFBTarget(t, "rdp.onbehalf.test", "unused")
	stack := startRDPScreenStack(t, repoRoot(t), dsn, rdpStackTarget{address: target.address, pin: target.pin().fingerprint, certPEM: target.certPEM,
		user: "vendor", password: "unused", serverName: target.domain}, nil, nil, "DATABASE_URL="+dsn)
	id, _ := insertOnBehalf(t, dsn, userIDOf(t, stack.adminToken), userIDOf(t, stack.operatorToken), "acc_rdp", "rdp")
	for name, token := range map[string]string{"the administrator": stack.adminToken, "a stranger with the right on the account": stack.stepUpToken} {
		resp, raw := stack.api.do(token, http.MethodPost, "/sessions/"+id+"/connect", nil)
		if resp.StatusCode != http.StatusForbidden || resp.Header.Get("Set-Cookie") != "" {
			t.Errorf("%s: %d %s", name, resp.StatusCode, raw)
		}
	}
	if attach := stack.api.connect(stack.operatorToken, id); attach.path != "/sessions/"+id+"/screen" || attach.cookie == "" {
		t.Fatalf("the holder: %+v", attach)
	}
}
