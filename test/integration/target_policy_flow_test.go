package integration_test

import (
	"encoding/pem"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// ADR-0222 across eight real processes: with no exception declared, an account whose target is on
// the loopback is neither connected to by the SSH proxy nor rotated by the Vault; both refusals are
// audited, the operator is told no address, and the policy in force is on the trail.
func TestTargetPolicyFlow_ALoopbackTargetIsNeverContacted_AcrossRealProcesses(t *testing.T) {
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("ssh not installed")
	}
	root := repoRoot(t)
	bins := map[string]string{}
	for name, pkg := range map[string]string{
		"vault": "./services/vault/password-vault/cmd/password-vault", "audit": "./services/recording-audit/audit-service/cmd/audit-service",
		"authz": "./services/access/authorization/cmd/authorization", "authn": "./services/access/authentication/cmd/authentication",
		"broker": "./services/access/session-broker/cmd/session-broker", "proxy": "./services/proxy/ssh-proxy/cmd/ssh-proxy",
		"recorder": "./services/recording-audit/command-recorder/cmd/command-recorder", "gateway": "./services/access/api-gateway/cmd/api-gateway",
	} {
		bins[name] = buildBinary(t, root, pkg, name+"-222")
	}
	const strict, denied = "TARGET_ALLOWED_CIDRS=", "TARGET_DENIED_CIDRS=10.222.0.0/16"
	audit := startService(t, root, bins["audit"], "20202")
	spy := startAuditSpy(t, audit.baseURL)
	vault := startService(t, root, bins["vault"], "20201", "SKIP_DEMO_SEED=1", "AUTHORIZATION_URL=http://127.0.0.1:20203", "AUDIT_URL="+spy.baseURL, strict, denied)
	authz := startService(t, root, bins["authz"], "20203")
	authn := startService(t, root, bins["authn"], "20207", "SKIP_DEMO_SEED=1")
	startService(t, root, bins["recorder"], "20209", "AUTHORIZATION_URL="+authz.baseURL, "AUDIT_URL="+audit.baseURL)
	startServiceWithExtraPort(t, root, bins["proxy"], "20205", "20206", "VAULT_URL="+vault.baseURL, "AUDIT_URL="+spy.baseURL,
		"PROXY_SERVICE_ID=ssh-proxy", "RECORDER_URL=http://127.0.0.1:20209", "RECORDING_POLICY=required", strict, denied)
	broker := startService(t, root, bins["broker"], "20204", "AUTHENTICATION_URL="+authn.baseURL, "AUTHORIZATION_URL="+authz.baseURL, "VAULT_URL="+vault.baseURL,
		"AUDIT_URL="+audit.baseURL, "SSH_PROXY_URL=http://127.0.0.1:20205")
	gateway := startService(t, root, bins["gateway"], "20208", "AUTHENTICATION_URL="+authn.baseURL, "SESSION_BROKER_URL="+broker.baseURL,
		"COMMAND_RECORDER_URL=http://127.0.0.1:20209", "VAULT_URL="+vault.baseURL, "AUTHORIZATION_URL="+authz.baseURL)

	var reached atomic.Int32
	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = target.Close() })
	go func() {
		for {
			c, err := target.Accept()
			if err != nil {
				return
			}
			reached.Add(1)
			_ = c.Close()
		}
	}()
	_, port, _ := net.SplitHostPort(target.Addr().String())

	const accountID = "acc_loopback"
	authzCreatePolicy(t, authz.baseURL, []string{"platform-admin"}, "vault-admin", "vault:account-admin:*", "allow")
	authzCreatePolicy(t, authz.baseURL, []string{"platform-admin"}, "dba", "vault:account:"+accountID, "allow")
	authCreateUser(t, authn.baseURL, "admin", "Admin", "admin-password-123", []string{"vault-admin"})
	authCreateUser(t, authn.baseURL, "operator", "Operator", "op-password-123", []string{"dba"})
	adminToken, _ := gatewayLogin(t, gateway.baseURL, "admin", "admin-password-123")
	operatorToken, _ := gatewayLogin(t, gateway.baseURL, "operator", "op-password-123")
	host := net.JoinHostPort("localhost", port) // a name: the address is known once it is resolved
	for _, a := range []map[string]any{
		{"id": "acc_loopback_admin", "name": "reconciliation", "username": "root"},
		{"id": accountID, "name": accountID, "username": "app", "reconciliationAccountId": "acc_loopback_admin"},
	} {
		a["targetHost"], a["protocol"], a["rotationPolicy"], a["initialSecret"], a["hostKey"] = host, "ssh", "manual", []byte("a-password"), targetHostKey
		if s := gatewayOnboardAccountWith(t, gateway.baseURL, adminToken, a); s != http.StatusCreated {
			t.Fatalf("onboarding %s: %d", a["id"], s)
		}
	}
	refusal := func(action, resource string) spiedEvent {
		t.Helper()
		spy.waitFor(t, action, resource, false)
		spy.mu.Lock()
		defer spy.mu.Unlock()
		for _, e := range spy.events {
			if e.Action == action && e.ResourceID == resource {
				return e
			}
		}
		return spiedEvent{}
	}

	t.Run("the policy in force is on the trail", func(t *testing.T) {
		for action, service := range map[string]string{"proxy.target_policy_loaded": "ssh-proxy", "vault.target_policy_loaded": "password-vault"} {
			spy.waitFor(t, action, service, true)
			spy.mu.Lock()
			for _, e := range spy.events {
				if e.Action == action && (e.Details["allowed"] != "none" || e.Details["denied"] != "10.222.0.0/16") {
					t.Errorf("%s: %v", action, e.Details)
				}
			}
			spy.mu.Unlock()
		}
	})
	t.Run("a session", func(t *testing.T) {
		sess, status := gatewayCreateSession(t, gateway.baseURL, operatorToken, "", nil, accountID)
		if status != http.StatusCreated {
			t.Fatalf("create session: %d", status)
		}
		_, ticket, status := gatewayConnect(t, gateway.baseURL, operatorToken, sess.ID)
		if status != http.StatusOK {
			t.Fatalf("connect: %d", status)
		}
		out, _ := openssh(t, ticket, "ssh", "-p", "20206", "operator@127.0.0.1")
		if !strings.Contains(out, "target_unreachable") || strings.Contains(out, port) || strings.Contains(out, "loopback") {
			t.Errorf("the operator is told:\n%s", out)
		}
		e := refusal("session.target_refused", sess.ID)
		if e.Details["category"] != "loopback" || e.Details["account_id"] != accountID || e.Details["address"] == "" || e.ActorID == "" {
			t.Errorf("audited %+v", e)
		}
	})
	t.Run("a rotation", func(t *testing.T) {
		if s := gatewayRotate(t, gateway.baseURL, adminToken, accountID); s < 400 {
			t.Errorf("rotation answered %d", s)
		}
		if e := refusal("vault.target_refused", accountID); e.Details["category"] != "loopback" || e.ActorID == "" {
			t.Errorf("audited %+v", e)
		}
	})
	time.Sleep(100 * time.Millisecond)
	if n := reached.Load(); n != 0 {
		t.Fatalf("the refused target received %d connection(s)", n)
	}
}

// A value that is not read exactly stops the three services, which name the variable.
func TestTargetPolicy_AnUnreadableValueStopsTheServices(t *testing.T) {
	root := repoRoot(t)
	roots := filepath.Join(t.TempDir(), "roots.pem")
	server := httptest.NewTLSServer(http.NotFoundHandler())
	server.Close()
	certificate := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	if err := os.WriteFile(roots, certificate, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, s := range []struct {
		pkg string
		env []string
	}{
		{"./services/proxy/ssh-proxy/cmd/ssh-proxy", []string{"PORT=20215", "SSH_PORT=20216", "RECORDING_POLICY=best-effort"}},
		{"./services/proxy/rdp-vnc-proxy/cmd/rdp-vnc-proxy", []string{"PORT=20217", "TARGET_TLS_ROOTS_FILE=" + roots}},
		{"./services/vault/password-vault/cmd/password-vault", []string{"PORT=20218", "SKIP_DEMO_SEED=1"}},
	} {
		name := s.pkg[strings.LastIndex(s.pkg, "/")+1:]
		bin := buildBinary(t, root, s.pkg, name+"-222-config")
		for _, bad := range []string{"TARGET_ALLOWED_CIDRS=127.0.0.1", "TARGET_ALLOWED_CIDRS=0.0.0.0/0", "TARGET_DENIED_CIDRS=10.0.0.1/8"} {
			t.Run(name+" "+bad, func(t *testing.T) {
				if out := runUntilExit(t, root, bin, append(s.env, bad)...); !strings.Contains(out, strings.SplitN(bad, "=", 2)[0]) {
					t.Fatalf("the output does not name the variable:\n%s", out)
				}
			})
		}
	}
}
