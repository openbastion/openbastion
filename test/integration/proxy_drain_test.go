package integration_test

// ADR-0241 §17 on real processes: a proxy that is told to stop takes no new session, lets the open ones
// finish for PROXY_DRAIN_SECONDS, still ends them at once when the Broker asks, then cuts what is left and
// says why. The screens and the shells of a cluster are tried in TestScreenFlow and TestKubernetesShell.

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

// exited waits for a service that was told to stop, and says how long it took.
func exited(t *testing.T, s *runningService, within time.Duration) time.Duration {
	t.Helper()
	start := time.Now()
	done := make(chan error, 1)
	go func() { done <- s.cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the proxy did not leave cleanly: %v\n%s", err, s.out.String())
		}
	case <-time.After(within):
		t.Fatalf("the proxy is still there after %s\n%s", within, s.out.String())
	}
	return time.Since(start)
}

func TestProxyDrain_SSH_AcrossRealProcesses(t *testing.T) {
	root := repoRoot(t)
	bin := func(path, name string) string { return buildBinary(t, root, path, name+"-241") }
	audit := startService(t, root, bin("./services/recording-audit/audit-service/cmd/audit-service", "audit"), "20861")
	authz := startService(t, root, bin("./services/access/authorization/cmd/authorization", "authorization"), "20862")
	authn := startService(t, root, bin("./services/access/authentication/cmd/authentication", "authentication"), "20863", "SKIP_DEMO_SEED=1")
	vault := startService(t, root, bin("./services/vault/password-vault/cmd/password-vault", "password-vault"), "20864", "SKIP_DEMO_SEED=1", "AUTHORIZATION_URL="+authz.baseURL)
	recorder := startService(t, root, bin("./services/recording-audit/command-recorder/cmd/command-recorder", "command-recorder"), "20865", "AUTHORIZATION_URL="+authz.baseURL, "AUDIT_URL="+audit.baseURL)
	spy := startAuditSpy(t, audit.baseURL)
	proxyBin := bin("./services/proxy/ssh-proxy/cmd/ssh-proxy", "ssh-proxy")
	startProxy := func(drain string) *runningService {
		return startServiceWithExtraPort(t, root, proxyBin, "20866", "20867", "VAULT_URL="+vault.baseURL, "AUDIT_URL="+spy.baseURL, "PROXY_SERVICE_ID=ssh-proxy",
			"RECORDER_URL="+recorder.baseURL, "RECORDING_POLICY=required", "PROXY_DRAIN_SECONDS="+drain)
	}
	broker := startService(t, root, bin("./services/access/session-broker/cmd/session-broker", "session-broker"), "20868", "AUTHENTICATION_URL="+authn.baseURL,
		"AUTHORIZATION_URL="+authz.baseURL, "VAULT_URL="+vault.baseURL, "AUDIT_URL="+spy.baseURL, "SSH_PROXY_URL=http://127.0.0.1:20866")
	gw := startService(t, root, bin("./services/access/api-gateway/cmd/api-gateway", "api-gateway"), "20869", "AUTHENTICATION_URL="+authn.baseURL, "SESSION_BROKER_URL="+broker.baseURL,
		"COMMAND_RECORDER_URL="+recorder.baseURL, "SESSION_ACTION_BURST=100", "SESSION_ACTION_RATE_PER_MINUTE=600")
	const proxySSH, accountID, secret = "127.0.0.1:20867", "acc_drain", "drain-target-secret"
	target := startObservedInteractiveTargetSSHServer(t, secret, func(string) {})
	authzCreatePolicy(t, authz.baseURL, []string{"platform-admin"}, "vault-admin", "vault:account-admin:*", "allow")
	onboardAccountFull(t, vault.baseURL, accountID, "drain-account", "root", target, secret, []string{"vault-admin"})
	authzCreatePolicy(t, authz.baseURL, []string{"platform-admin"}, "dba", "vault:account:"+accountID, "allow")
	authCreateUser(t, authn.baseURL, "operator", "Operator", "op-password-123", []string{"dba"})
	operator, status := gatewayLogin(t, gw.baseURL, "operator", "op-password-123")
	if status != http.StatusOK {
		t.Fatal(status)
	}
	session := func(t *testing.T) string {
		t.Helper()
		sess, status := gatewayCreateSession(t, gw.baseURL, operator, "", nil, accountID)
		if status != http.StatusCreated || sess == nil {
			t.Fatal(status)
		}
		return sess.ID
	}
	shellOf := func(t *testing.T, id string) *shell {
		t.Helper()
		_, ticket, status := gatewayConnect(t, gw.baseURL, operator, id)
		if status != http.StatusOK {
			t.Fatalf("connect: %d", status)
		}
		return openShell(t, proxySSH, ticket)
	}
	alive := func(sh *shell, word string) {
		sh.t.Helper()
		fmt.Fprint(sh.stdin, word+"\r")
		sh.waitFor("out:" + word)
	}
	const told = "openbastion: the proxy is restarting; open the session again in a moment.\r\n"

	t.Run("a delay out of bounds stops the proxy", func(t *testing.T) {
		for _, bad := range []string{"-1", "3601", "5m"} {
			if out := runUntilExit(t, root, proxyBin, "PORT=20866", "SSH_PORT=20867", "RECORDER_URL="+recorder.baseURL, "PROXY_DRAIN_SECONDS="+bad); !strings.Contains(out, "PROXY_DRAIN_SECONDS must be between 0 and 3600") {
				t.Errorf("%q: %s", bad, out)
			}
		}
	})

	t.Run("while it waits: no new session, the open ones go on, a termination is immediate", func(t *testing.T) {
		proxy := startProxy("600")
		kept, ended, late := session(t), session(t), session(t)
		keptShell, endedShell := shellOf(t, kept), shellOf(t, ended)
		_, unused, _ := gatewayConnect(t, gw.baseURL, operator, late)
		_ = proxy.cmd.Process.Signal(syscall.SIGTERM)
		waitUntil(t, 5*time.Second, "the proxy to say it stops", func() bool { return strings.Contains(proxy.out.String(), "no new session; 2 open") })

		if code, _, text := rawRequest(t, http.MethodPost, gw.baseURL+"/sessions/"+late+"/connect", operator, ""); code != http.StatusServiceUnavailable || strings.Contains(text, "ticket\"") {
			t.Fatalf("a new session: %d %s", code, text)
		}
		refused := openShell(t, proxySSH, unused) // its ticket was given before: it opens nothing now
		refused.waitClosed()
		if out := refused.output(); !strings.Contains(out, told) {
			t.Fatalf("the operator is told %q", out)
		}
		alive(keptShell, "still-here")
		alive(shellOf(t, kept), "another-window")

		start := time.Now()
		if code, _, text := rawRequest(t, http.MethodDelete, gw.baseURL+"/sessions/"+ended, operator, ""); code != http.StatusOK {
			t.Fatalf("the termination: %d %s", code, text)
		}
		endedShell.waitClosed()
		if took := time.Since(start); took > 5*time.Second {
			t.Fatalf("the termination took %s", took)
		}
		spy.waitFor(t, "session.revoked", ended, true)
		alive(keptShell, "still-here-after")

		_ = proxy.cmd.Process.Signal(syscall.SIGTERM) // told again: it does not wait any more
		keptShell.waitClosed()
		if out := keptShell.output(); !strings.Contains(out, told) {
			t.Fatalf("the operator is told %q", out)
		}
		exited(t, proxy, 10*time.Second)
		spy.waitFor(t, "session.terminate", kept, false)
		if spy.has("session.revoked", kept, true) {
			t.Fatal("a session nobody ended was reported as revoked")
		}
	})

	t.Run("it leaves with the last session, and at the end of the delay otherwise", func(t *testing.T) {
		proxy := startProxy("600")
		id := session(t)
		sh := shellOf(t, id)
		alive(sh, "working")
		_ = proxy.cmd.Process.Signal(syscall.SIGTERM)
		waitUntil(t, 5*time.Second, "the proxy to say it stops", func() bool { return strings.Contains(proxy.out.String(), "no new session; 1 open") })
		if code, _, text := rawRequest(t, http.MethodDelete, gw.baseURL+"/sessions/"+id, operator, ""); code != http.StatusOK {
			t.Fatalf("%d %s", code, text)
		}
		exited(t, proxy, 10*time.Second)

		proxy = startProxy("2")
		sh = shellOf(t, session(t))
		alive(sh, "working")
		start := time.Now()
		_ = proxy.cmd.Process.Signal(syscall.SIGTERM)
		sh.waitClosed()
		if took := time.Since(start); took < 2*time.Second {
			t.Fatalf("cut after %s, before the delay", took)
		}
		exited(t, proxy, 10*time.Second)
	})

	t.Run("without a delay it cuts at once, as before", func(t *testing.T) {
		proxy := startProxy("")
		sh := shellOf(t, session(t))
		alive(sh, "working")
		_ = proxy.cmd.Process.Signal(syscall.SIGTERM)
		if took := exited(t, proxy, 10*time.Second); took > 5*time.Second {
			t.Fatalf("it took %s", took)
		}
		sh.waitClosed()
		if out := sh.output(); !strings.Contains(out, told) {
			t.Fatalf("the operator is told %q", out)
		}
	})
}

func TestProxyDrain_Database_AcrossRealProcesses(t *testing.T) {
	if os.Getenv("TEST_DATABASE_URL") == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	rig := startWorkbenchRig(t, 20870, "", "")
	kept, late := rig.session(rig.good), rig.session(rig.good)
	tab := rig.gateway.open(rig.alice, kept)
	if got := tab.run("SELECT name FROM customers"); got["state"] != "ok" {
		t.Fatalf("%v", got)
	}
	unused := rig.nativeTicket(t, late)
	_ = rig.proxy.cmd.Process.Signal(syscall.SIGTERM)
	waitUntil(t, 5*time.Second, "the proxy to say it stops", func() bool { return strings.Contains(rig.proxy.out.String(), "no new session; 1 open") })

	if status, out, _ := rig.gateway.call(rig.alice, http.MethodPost, "/sessions/"+late+"/connect", map[string]any{"transport": "workbench"}); status != http.StatusServiceUnavailable {
		t.Fatalf("a new session: %d %s", status, out)
	}
	if out, err := rig.psql(unused, unused.Ticket, "SELECT 1;"); err == nil || !strings.Contains(out, "proxy_stopping") {
		t.Fatalf("a new native client: %v %s", err, out)
	}
	// The open session goes on, in its tab as with the client of the person.
	if got := tab.run("SELECT name FROM customers"); got["state"] != "ok" {
		t.Fatalf("%v", got)
	}
	native := rig.nativeTicket(t, kept)
	if out, err := rig.psql(native, native.Ticket, "SELECT 'still-here';"); err != nil || out != "still-here" {
		t.Fatalf("%v %s", err, out)
	}
	_ = rig.proxy.cmd.Process.Signal(syscall.SIGTERM)
	if got := tab.read(); got["type"] != "end" || got["code"] != "proxy_stopping" {
		t.Fatalf("%v", got)
	}
	exited(t, rig.proxy.runningService, 20*time.Second)
}
