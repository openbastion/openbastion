package integration_test

// The command policy of an SSH account (ADR-0228) across eight real processes: set through the API
// Gateway, kept by the Vault, frozen by the Broker, enforced by the SSH proxy, in the recording and
// in the audit trail.

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCommandPolicyFlow_ARefusedCommandNeverReachesTheTarget_AcrossEightRealProcesses(t *testing.T) {
	root := repoRoot(t)
	bins := map[string]string{}
	for name, pkg := range map[string]string{
		"vault": "./services/vault/password-vault/cmd/password-vault", "audit": "./services/recording-audit/audit-service/cmd/audit-service",
		"authz": "./services/access/authorization/cmd/authorization", "authn": "./services/access/authentication/cmd/authentication",
		"broker": "./services/access/session-broker/cmd/session-broker", "proxy": "./services/proxy/ssh-proxy/cmd/ssh-proxy",
		"recorder": "./services/recording-audit/command-recorder/cmd/command-recorder", "gateway": "./services/access/api-gateway/cmd/api-gateway",
	} {
		bins[name] = buildBinary(t, root, pkg, name+"-228")
	}
	audit := startService(t, root, bins["audit"], "19982")
	spy := startAuditSpy(t, audit.baseURL)
	vault := startService(t, root, bins["vault"], "19981", "SKIP_DEMO_SEED=1", "AUTHORIZATION_URL=http://127.0.0.1:19983", "AUDIT_URL="+spy.baseURL)
	authz := startService(t, root, bins["authz"], "19983")
	authn := startService(t, root, bins["authn"], "19987", "SKIP_DEMO_SEED=1")
	recorder := startService(t, root, bins["recorder"], "19989", "AUTHORIZATION_URL="+authz.baseURL, "AUDIT_URL="+audit.baseURL)
	startServiceWithExtraPort(t, root, bins["proxy"], "19985", "19986", "VAULT_URL="+vault.baseURL, "AUDIT_URL="+spy.baseURL,
		"PROXY_SERVICE_ID=ssh-proxy", "RECORDER_URL="+recorder.baseURL, "RECORDING_POLICY=required")
	broker := startService(t, root, bins["broker"], "19984", "AUTHENTICATION_URL="+authn.baseURL, "AUTHORIZATION_URL="+authz.baseURL,
		"VAULT_URL="+vault.baseURL, "AUDIT_URL="+spy.baseURL, "SSH_PROXY_URL=http://127.0.0.1:19985")
	gateway := startService(t, root, bins["gateway"], "19988", "AUTHENTICATION_URL="+authn.baseURL, "SESSION_BROKER_URL="+broker.baseURL,
		"COMMAND_RECORDER_URL="+recorder.baseURL, "VAULT_URL="+vault.baseURL, "AUTHORIZATION_URL="+authz.baseURL)

	const accountID, secret = "acc_command_policy", "the-command-policy-password"
	var (
		mu   sync.Mutex
		seen []string
	)
	target := startObservedInteractiveTargetSSHServer(t, secret, func(line string) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, line)
	})
	targetSaw := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(seen)
	}

	for role, resource := range map[string]string{
		"vault-admin": "vault:account-admin:*", "dba": "vault:account:" + accountID, "session-auditor": "recording:session:*",
	} {
		authzCreatePolicy(t, authz.baseURL, []string{"platform-admin"}, role, resource, "allow")
	}
	token := map[string]string{}
	for name, role := range map[string]string{"admin": "vault-admin", "operator": "dba", "auditor": "session-auditor"} {
		authCreateUser(t, authn.baseURL, name, name, name+"-password-123", []string{role})
		token[name], _ = gatewayLogin(t, gateway.baseURL, name, name+"-password-123")
	}
	if status := gatewayOnboardAccountWith(t, gateway.baseURL, token["admin"], map[string]any{
		"id": accountID, "name": accountID, "username": "root", "targetHost": target,
		"protocol": "ssh", "rotationPolicy": "manual", "initialSecret": []byte(secret),
	}); status != http.StatusCreated {
		t.Fatalf("onboarding: %d", status)
	}
	setPolicy := func(t *testing.T, who, policy string, want int) {
		t.Helper()
		resp, body := gatewayDo(t, http.MethodPut, gateway.baseURL+"/vault/accounts/"+accountID+"/command-policy", token[who], "", "", `{"commandPolicy":`+policy+`}`)
		if resp.StatusCode != want {
			t.Fatalf("%s sets %s: %d %s, want %d", who, policy, resp.StatusCode, body, want)
		}
	}
	open := func(t *testing.T) (string, *shell) {
		t.Helper()
		sess, status := gatewayCreateSession(t, gateway.baseURL, token["operator"], "", nil, accountID)
		if status != http.StatusCreated {
			t.Fatalf("create session: %d", status)
		}
		_, ticket, status := gatewayConnect(t, gateway.baseURL, token["operator"], sess.ID)
		if status != http.StatusOK {
			t.Fatalf("connect: %d", status)
		}
		return sess.ID, openShell(t, "127.0.0.1:19986", ticket)
	}
	details := func(action, sessionID string) (all []map[string]string) {
		spy.mu.Lock()
		defer spy.mu.Unlock()
		for _, e := range spy.events {
			if e.Action == action && e.ResourceID == sessionID {
				all = append(all, e.Details)
			}
		}
		return all
	}

	const policy = `{"default":"allow","rules":[{"program":"rm","words":[],"outcome":"deny"},{"program":"systemctl","words":["restart"],"outcome":"alert"}]}`
	t.Run("only the account's administrator sets it, and an outcome not enforced yet is refused", func(t *testing.T) {
		setPolicy(t, "operator", `{"default":"allow","rules":[]}`, http.StatusForbidden)
		setPolicy(t, "admin", strings.Replace(policy, "deny", "review", 1), http.StatusBadRequest)
		setPolicy(t, "admin", policy, http.StatusOK)
	})

	sessionID, sh := open(t)
	t.Run("a denied command is refused before the target sees any of it, and the session goes on", func(t *testing.T) {
		fmt.Fprint(sh.stdin, "whoami\r")
		sh.waitFor("out:whoami")
		fmt.Fprint(sh.stdin, "cd /srv && sudo rm -rf s3cr3t-name\r")
		sh.waitFor("openbastion: command not run")
		time.Sleep(400 * time.Millisecond) // what follows a refusal at once is dropped
		fmt.Fprint(sh.stdin, "systemctl restart nginx\r")
		sh.waitFor("out:systemctl restart nginx")
		if lines := targetSaw(); !slices.Equal(lines, []string{"whoami", "systemctl restart nginx"}) {
			t.Fatalf("the target received %q", lines)
		}
	})
	t.Run("a policy changed since is for the next sessions", func(t *testing.T) {
		setPolicy(t, "admin", `{"default":"allow","rules":[]}`, http.StatusOK)
		before := len(targetSaw())
		refused := strings.Count(sh.output(), "command not run")
		fmt.Fprint(sh.stdin, "rm -rf again\r")
		waitUntil(t, 5*time.Second, "the refusal", func() bool { return strings.Count(sh.output(), "command not run") > refused })
		if lines := targetSaw(); len(lines) != before {
			t.Fatalf("the target received %q", lines)
		}
		setPolicy(t, "admin", policy, http.StatusOK)
	})
	t.Run("the audit trail names the rule and its program, never the line", func(t *testing.T) {
		if got := details("session.command_refused", sessionID); len(got) != 2 || got[0]["rule"] != "1" || got[0]["program"] != "rm" {
			t.Fatalf("refusals: %v", got)
		}
		if got := details("session.command_alerted", sessionID); len(got) != 1 || got[0]["rule"] != "2" || got[0]["program"] != "systemctl" {
			t.Fatalf("alerts: %v", got)
		}
		spy.mu.Lock()
		defer spy.mu.Unlock()
		if all := fmt.Sprintf("%+v", spy.events); strings.Contains(all, "s3cr3t-name") || strings.Contains(all, "nginx") {
			t.Fatalf("an event holds a line: %s", all)
		}
	})
	t.Run("the recording holds the refused line and says that it was not run", func(t *testing.T) {
		status, raw, page := gatewayGetRecording(t, gateway.baseURL, token["auditor"], sessionID, "")
		commands := page.commands()
		i := slices.Index(commands, "cd /srv && sudo rm -rf s3cr3t-name")
		if status != http.StatusOK || i < 0 || i+1 >= len(commands) || !strings.HasPrefix(commands[i+1], "[the line above was refused and not run") {
			t.Fatalf("recording: %d %s", status, raw)
		}
	})
	t.Run("while Audit is down an alerting command is not run", func(t *testing.T) {
		time.Sleep(400 * time.Millisecond) // after the refusal above
		before := targetSaw()
		spy.setDown(true)
		defer spy.setDown(false)
		fmt.Fprint(sh.stdin, "systemctl restart sshd\r")
		sh.waitFor("command not run: its alert could not be recorded")
		if lines := targetSaw(); !slices.Equal(lines, before) {
			t.Fatalf("the target received %q", lines)
		}
	})
	t.Run("an account whose policy was emptied is an ordinary one", func(t *testing.T) {
		setPolicy(t, "admin", `{"default":"allow","rules":[]}`, http.StatusOK)
		_, sh := open(t)
		fmt.Fprint(sh.stdin, "rm -rf now-allowed\r")
		sh.waitFor("out:rm -rf now-allowed")
	})
}
