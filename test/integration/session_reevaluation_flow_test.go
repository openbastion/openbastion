package integration_test

// A right taken away closes what it had opened (ADR-0223), on real processes: Audit, Authorization,
// Authentication, the Vault, the Command Recorder, two SSH proxies, the Session Broker and the API
// Gateway, with real SSH clients and a real target.
//
// Before ADR-0223 the Authorization Service was asked once, when the session was created: a policy
// that denied the account afterwards left the open shell open, and the session could be connected to
// as many times as wanted until its end.

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// closedWithin waits for the shell to be closed by the platform.
func (s *shell) closedWithin(d time.Duration) bool {
	select {
	case <-s.closed:
		return true
	case <-time.After(d):
		return false
	}
}

func TestSessionReevaluation_ARightTakenAwayClosesTheOpenSession_AcrossRealProcesses(t *testing.T) {
	root := repoRoot(t)
	auditBin := buildBinary(t, root, "./services/recording-audit/audit-service/cmd/audit-service", "audit-service-223")
	authzBin := buildBinary(t, root, "./services/access/authorization/cmd/authorization", "authorization-223")
	authnBin := buildBinary(t, root, "./services/access/authentication/cmd/authentication", "authentication-223")
	vaultBin := buildBinary(t, root, "./services/vault/password-vault/cmd/password-vault", "password-vault-223")
	recorderBin := buildBinary(t, root, "./services/recording-audit/command-recorder/cmd/command-recorder", "command-recorder-223")
	proxyBin := buildBinary(t, root, "./services/proxy/ssh-proxy/cmd/ssh-proxy", "ssh-proxy-223")
	brokerBin := buildBinary(t, root, "./services/access/session-broker/cmd/session-broker", "session-broker-223")
	gatewayBin := buildBinary(t, root, "./services/access/api-gateway/cmd/api-gateway", "api-gateway-223")

	const interval = 10 * time.Second // the shortest the Broker takes

	audit := startService(t, root, auditBin, "20301")
	authz := startService(t, root, authzBin, "20302")
	authn := startService(t, root, authnBin, "20303", "SKIP_DEMO_SEED=1")
	vault := startService(t, root, vaultBin, "20304", "SKIP_DEMO_SEED=1", "AUTHORIZATION_URL="+authz.baseURL)
	recorder := startService(t, root, recorderBin, "20305", "AUTHORIZATION_URL="+authz.baseURL, "AUDIT_URL="+audit.baseURL)
	spy := startAuditSpy(t, audit.baseURL)
	proxyEnv := func(sshAddr string) []string {
		return []string{"VAULT_URL=" + vault.baseURL, "AUDIT_URL=" + spy.baseURL, "PROXY_SERVICE_ID=ssh-proxy",
			"RECORDER_URL=" + recorder.baseURL, "RECORDING_POLICY=required", "SSH_PUBLIC_ENDPOINT=" + sshAddr}
	}
	const ssh1, ssh2 = "localhost:20307", "localhost:20309"
	startServiceWithExtraPort(t, root, proxyBin, "20306", "20307", proxyEnv(ssh1)...)
	startServiceWithExtraPort(t, root, proxyBin, "20308", "20309", proxyEnv(ssh2)...)
	broker := startService(t, root, brokerBin, "20310",
		"AUTHORIZATION_URL="+authz.baseURL, "AUTHENTICATION_URL="+authn.baseURL, "VAULT_URL="+vault.baseURL, "AUDIT_URL="+spy.baseURL,
		"SSH_PROXY_URLS=http://127.0.0.1:20306,http://127.0.0.1:20308",
		"BREAKGLASS_MAX_MINUTES=30", "SESSION_REEVALUATION_SECONDS=10")
	gw := startService(t, root, gatewayBin, "20311",
		"AUTHENTICATION_URL="+authn.baseURL, "SESSION_BROKER_URL="+broker.baseURL,
		"COMMAND_RECORDER_URL="+recorder.baseURL, "SESSION_ACTION_BURST=100", "SESSION_ACTION_RATE_PER_MINUTE=600",
		"SESSION_REQUEST_BURST=50")

	const targetSecret = "reevaluation-target-secret"
	targetAddr := startObservedInteractiveTargetSSHServer(t, targetSecret, func(string) {})
	admin := []string{"platform-admin"}
	authzCreatePolicy(t, authz.baseURL, admin, "vault-admin", "vault:account-admin:*", "allow")
	const lost, kept = "acc_reeval_lost", "acc_reeval_kept"
	for _, id := range []string{lost, kept} {
		onboardAccountFull(t, vault.baseURL, id, id, "root", targetAddr, targetSecret, []string{"vault-admin"})
		authzCreatePolicy(t, authz.baseURL, admin, "dba", "vault:account:"+id, "allow")
	}
	authzCreatePolicy(t, authz.baseURL, admin, "dba", "breakglass:account:"+lost, "allow")
	authzCreatePolicy(t, authz.baseURL, admin, "lead", "breakglass-approve:account:"+lost, "allow")
	authCreateUser(t, authn.baseURL, "operator", "Operator", "op-password-123", []string{"dba"})
	authCreateUser(t, authn.baseURL, "lead", "Lead", "lead-password-123", []string{"lead"})
	login := func(user, pw string) string {
		tok, status := gatewayLogin(t, gw.baseURL, user, pw)
		if status != http.StatusOK {
			t.Fatalf("login %s: %d", user, status)
		}
		return tok
	}
	operator, lead := login("operator", "op-password-123"), login("lead", "lead-password-123")

	open := func(account string) (id string, sh *shell, endpoint string) {
		t.Helper()
		sess, status := gatewayCreateSession(t, gw.baseURL, operator, "", nil, account)
		if status != http.StatusCreated || sess == nil || sess.Status != "active" {
			t.Fatalf("session on %s: %d %+v", account, status, sess)
		}
		endpoint, ticket, status := gatewayConnect(t, gw.baseURL, operator, sess.ID)
		if status != http.StatusOK {
			t.Fatalf("connect: %d", status)
		}
		return sess.ID, openShell(t, endpoint, ticket), endpoint
	}

	// One open shell on each proxy instance for the account about to be denied, and one on the other.
	type opened struct {
		id string
		sh *shell
	}
	onProxy := map[string]opened{}
	for i := 0; i < 12 && len(onProxy) < 2; i++ {
		id, sh, endpoint := open(lost)
		if _, have := onProxy[endpoint]; !have {
			onProxy[endpoint] = opened{id, sh}
		}
	}
	if len(onProxy) != 2 {
		t.Fatalf("the sessions reached %d proxy instance(s), want both", len(onProxy))
	}
	keptID, keptShell, _ := open(kept)

	code, _, text := rawRequest(t, http.MethodPost, gw.baseURL+"/sessions", operator,
		`{"targetAccountId":"`+lost+`","protocol":"ssh","breakGlass":true,"justification":"the database is down","durationMinutes":10}`)
	if code != http.StatusCreated && code != http.StatusAccepted {
		t.Fatalf("break-glass request: %d %s", code, text)
	}
	pending := decodeSessionID(t, text)

	authzCreatePolicy(t, authz.baseURL, admin, "dba", "vault:account:"+lost, "deny")
	denied := time.Now()

	t.Run("a connection to a session whose right is gone is refused at once", func(t *testing.T) {
		for _, o := range onProxy {
			status, body, ticket := gatewayConnectRaw(t, gw.baseURL, operator, o.id)
			if status == http.StatusOK || ticket != "" {
				t.Fatalf("connect after the denial: %d with a ticket", status)
			}
			if status != http.StatusForbidden && status != http.StatusConflict { // 409: the sweep was first
				t.Fatalf("connect after the denial: %d %s, want 403", status, body)
			}
			if strings.Contains(body, "it-test-policy") || strings.Contains(body, lost) {
				t.Fatalf("the refusal names the policy or the account: %q", body)
			}
		}
	})

	t.Run("the request of somebody whose right is gone is not approved", func(t *testing.T) {
		status, body := gatewayDecide(t, gw.baseURL, lead, pending, "approve", "")
		if status != http.StatusForbidden {
			t.Fatalf("approval after the denial: %d %s, want 403", status, body)
		}
		spy.waitFor(t, "session.breakglass_approved", pending, false)
	})

	t.Run("the open shells are closed on both proxies in an interval at most", func(t *testing.T) {
		for endpoint, o := range onProxy {
			if !o.sh.closedWithin(time.Until(denied.Add(interval + 2*time.Second))) {
				t.Fatalf("the shell on %s was still open %s after the denial", endpoint, time.Since(denied).Round(time.Second))
			}
		}
		t.Logf("both closed %s after the denial", time.Since(denied).Round(100*time.Millisecond))
		for _, o := range onProxy {
			waitUntil(t, 5*time.Second, "the event of the cut", func() bool { return len(spy.cuts(o.id)) > 0 })
			cuts := spy.cuts(o.id)
			if len(cuts) != 1 {
				t.Fatalf("%d cuts of %s in the audit, want one: %+v", len(cuts), o.id, cuts)
			}
			e := cuts[0]
			if e.ActorID != "" || e.Details["reason"] != "access_revoked" || e.Details["cause"] != "policy" || e.Details["protocol"] != "ssh" {
				t.Fatalf("the event of the cut: %+v", e)
			}
			if s := gatewayGetSession(t, gw.baseURL, operator, o.id)["status"]; s != "terminated" {
				t.Fatalf("the session is %v, want terminated", s)
			}
		}
	})

	t.Run("the session on the other account stays open", func(t *testing.T) {
		_, _ = keptShell.stdin.Write([]byte("still-here\r"))
		keptShell.waitFor("out:still-here")
		if len(spy.cuts(keptID)) != 0 {
			t.Fatal("a session still permitted was cut")
		}
	})

	t.Run("an account disabled closes its session", func(t *testing.T) {
		code, _, text := rawRequest(t, http.MethodDelete, vault.baseURL+"/vault/v1/accounts/"+kept+"?actorRoles=vault-admin", "", "")
		if code/100 != 2 {
			t.Fatalf("disabling the account: %d %s", code, text)
		}
		if !keptShell.closedWithin(interval + 2*time.Second) {
			t.Fatal("the shell on a disabled account was still open after an interval")
		}
		waitUntil(t, 5*time.Second, "the event of the cut", func() bool { return len(spy.cuts(keptID)) > 0 })
		if e := spy.cuts(keptID)[0]; e.Details["cause"] != "account_disabled" {
			t.Fatalf("the event of the cut: %+v", e)
		}
	})
}

// cuts are the ends of a session written by its reevaluation: they carry a reason, which the proxy's
// own event of the end of a connection does not.
func (s *auditSpy) cuts(sessionID string) (found []spiedEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.events {
		if e.Action == "session.terminate" && e.ResourceID == sessionID && e.Details["reason"] != "" {
			found = append(found, e)
		}
	}
	return found
}

func decodeSessionID(t *testing.T, body string) string {
	t.Helper()
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil || out.ID == "" {
		t.Fatalf("no session in %q (%v)", body, err)
	}
	return out.ID
}
