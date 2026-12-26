package integration_test

// ADR-0226 with a real OpenBao, real sshd and the real services: an SSH session opens with a
// certificate signed for it, that opens the target of its account and no other.

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// realSSHD is OpenSSH's sshd on this machine, that takes no password and only authorizedKeys.
type realSSHD struct{ addr, hostKey, log, authorizedKeys string }

func startSSHD(t *testing.T, authorizedKeys string) *realSSHD {
	t.Helper()
	dir := t.TempDir()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "host_key", string(pem.EncodeToMemory(block)), 0o600)
	writeFile(t, dir, "authorized_keys", authorizedKeys, 0o600)
	sshPublic, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	if os.Getuid() == 0 {
		if err := os.MkdirAll("/run/sshd", 0o755); err != nil {
			t.Fatal(err)
		}
	}
	d := &realSSHD{addr: fmt.Sprintf("127.0.0.1:%d", port), hostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPublic))), log: filepath.Join(dir, "log"), authorizedKeys: filepath.Join(dir, "authorized_keys")}
	// StrictModes is off for the directory of the test alone: /tmp is writable by all.
	config := fmt.Sprintf(`Port %d
ListenAddress 127.0.0.1
HostKey %s/host_key
AuthorizedKeysFile %s/authorized_keys
PidFile none
StrictModes no
UsePAM no
PermitRootLogin yes
PasswordAuthentication no
KbdInteractiveAuthentication no
`, port, dir, dir)
	writeFile(t, dir, "config", config, 0o600)
	cmd := exec.Command(sshdPath(t), "-D", "-f", filepath.Join(dir, "config"), "-E", d.log)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if t.Failed() {
			t.Logf("sshd %s:\n%s", d.addr, d.logged(t))
		}
	})
	waitUntil(t, 10*time.Second, "sshd to listen", func() bool {
		conn, err := net.Dial("tcp", d.addr)
		if err == nil {
			conn.Close()
		}
		return err == nil
	})
	return d
}

func sshdPath(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("sshd")
	if err != nil {
		if path = "/usr/sbin/sshd"; !fileExists(path) {
			t.Skip("sshd not installed — skipping the test against a real target")
		}
	}
	return path
}

func fileExists(path string) bool { _, err := os.Stat(path); return err == nil }

func (d *realSSHD) logged(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(d.log)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

const sshRole = "openbastion"

// mountSSHAuthority is the setup of docs/security/key-management.md: an authority that never
// leaves OpenBao, a role that signs user certificates of 5 minutes at most, and a token that may sign.
func mountSSHAuthority(t *testing.T, bao *openBao, key string) (publicKeyFile, publicKey string) {
	t.Helper()
	bao.call(http.MethodPost, "/v1/sys/mounts/ssh-client", map[string]string{"type": "ssh"})
	bao.call(http.MethodPost, "/v1/ssh-client/config/ca", map[string]any{"generate_signing_key": true, "key_type": "ssh-ed25519"})
	bao.call(http.MethodPost, "/v1/ssh-client/roles/"+sshRole, map[string]any{
		"key_type": "ca", "allow_user_certificates": true, "allow_host_certificates": false, "allowed_users": "*",
		"allowed_extensions": "permit-pty", "allowed_critical_options": "source-address", "allow_user_key_ids": true, "max_ttl": "300s",
	})
	bao.call(http.MethodPut, "/v1/sys/policies/acl/openbastion-"+key, map[string]string{"policy": fmt.Sprintf(`path "transit/encrypt/%s" { capabilities = ["update"] }
path "transit/decrypt/%s" { capabilities = ["update"] }
path "ssh-client/sign/%s" { capabilities = ["update"] }
path "auth/token/lookup-self" { capabilities = ["read"] }
path "auth/token/renew-self" { capabilities = ["update"] }`, key, key, sshRole)})
	publicKey = strings.TrimSpace(bao.call(http.MethodGet, "/v1/ssh-client/config/ca", nil)["data"].(map[string]any)["public_key"].(string))
	dir := t.TempDir()
	writeFile(t, dir, "ssh-ca.pub", publicKey+"\n", 0o644)
	return filepath.Join(dir, "ssh-ca.pub"), publicKey
}

func TestSSHCertificateFlow_ASessionOpensItsAccountsTargetAndNoOther(t *testing.T) {
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("ssh not installed")
	}
	sshdPath(t)
	const transitKey = "openbastion-vault"
	bao, tokenFile := startOpenBao(t, transitKey)
	caFile, caKey := mountSSHAuthority(t, bao, transitKey)
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}

	root := repoRoot(t)
	bins := map[string]string{}
	for name, pkg := range map[string]string{
		"vault": "./services/vault/password-vault/cmd/password-vault", "audit": "./services/recording-audit/audit-service/cmd/audit-service",
		"authz": "./services/access/authorization/cmd/authorization", "authn": "./services/access/authentication/cmd/authentication",
		"broker": "./services/access/session-broker/cmd/session-broker", "proxy": "./services/proxy/ssh-proxy/cmd/ssh-proxy",
		"recorder": "./services/recording-audit/command-recorder/cmd/command-recorder", "gateway": "./services/access/api-gateway/cmd/api-gateway",
	} {
		bins[name] = buildBinary(t, root, pkg, name+"-226")
	}
	vaultEnv := func(extra ...string) []string {
		return append([]string{"SKIP_DEMO_SEED=1", "AUTHORIZATION_URL=http://127.0.0.1:19923", "TRANSIT_ADDR=" + bao.addr, "TRANSIT_KEY=" + transitKey,
			"TRANSIT_TOKEN_FILE=" + tokenFile, "SSH_CA_MOUNT=ssh-client", "SSH_CA_ROLE=" + sshRole, "SSH_CA_PUBLIC_KEY_FILE=" + caFile}, extra...)
	}
	t.Run("a configuration that cannot sign what was asked stops the Vault", func(t *testing.T) {
		stranger := t.TempDir()
		writeFile(t, stranger, "ca.pub", string(ssh.MarshalAuthorizedKey(newHostSigner(t).PublicKey())), 0o644)
		bao.call(http.MethodPost, "/v1/ssh-client/roles/short", map[string]any{"key_type": "ca", "allow_user_certificates": true, "allowed_users": "*",
			"allowed_extensions": "permit-pty", "allow_user_key_ids": true, "max_ttl": "30s"})
		for name, extra := range map[string]string{
			"a part of it":                  "SSH_CA_ROLE=",
			"a pinned key that is not it":   "SSH_CA_PUBLIC_KEY_FILE=" + filepath.Join(stranger, "ca.pub"),
			"a role the token may not use":  "SSH_CA_ROLE=short",
			"a life beyond the bounds":      "SSH_CA_TTL_SECONDS=301",
			"a source that is not a source": "SSH_CA_SOURCE_ADDRESSES=proxy.example",
			"no OpenBao":                    "TRANSIT_ADDR=",
		} {
			env := vaultEnv("PORT=19930", "AUDIT_URL=http://127.0.0.1:1", extra)
			if name == "no OpenBao" {
				env = append(env, "TRANSIT_KEY=", "TRANSIT_TOKEN_FILE=")
			}
			if out := runUntilExit(t, root, bins["vault"], env...); !strings.Contains(out, "SSH_CA_") {
				t.Errorf("%s: the refusal does not name SSH_CA_*:\n%s", name, out)
			}
		}
	})

	audit := startService(t, root, bins["audit"], "19922")
	spy := startAuditSpy(t, audit.baseURL)
	vault := startService(t, root, bins["vault"], "19921", vaultEnv("AUDIT_URL="+spy.baseURL)...)
	authz := startService(t, root, bins["authz"], "19923")
	authn := startService(t, root, bins["authn"], "19927", "SKIP_DEMO_SEED=1")
	startService(t, root, bins["recorder"], "19929", "AUTHORIZATION_URL="+authz.baseURL, "AUDIT_URL="+audit.baseURL)
	startServiceWithExtraPort(t, root, bins["proxy"], "19925", "19926", "VAULT_URL="+vault.baseURL, "AUDIT_URL="+spy.baseURL,
		"PROXY_SERVICE_ID=ssh-proxy", "RECORDER_URL=http://127.0.0.1:19929", "RECORDING_POLICY=required")
	broker := startService(t, root, bins["broker"], "19924", "AUTHENTICATION_URL="+authn.baseURL, "AUTHORIZATION_URL="+authz.baseURL, "VAULT_URL="+vault.baseURL,
		"AUDIT_URL="+audit.baseURL, "SSH_PROXY_URL=http://127.0.0.1:19925")
	gateway := startService(t, root, bins["gateway"], "19928", "AUTHENTICATION_URL="+authn.baseURL, "SESSION_BROKER_URL="+broker.baseURL,
		"COMMAND_RECORDER_URL=http://127.0.0.1:19929", "VAULT_URL="+vault.baseURL, "AUTHORIZATION_URL="+authz.baseURL)

	authzCreatePolicy(t, authz.baseURL, []string{"platform-admin"}, "vault-admin", "vault:account-admin:*", "allow")
	authCreateUser(t, authn.baseURL, "admin", "Admin", "admin-password-123", []string{"vault-admin"})
	authCreateUser(t, authn.baseURL, "operator", "Operator", "op-password-123", []string{"dba"})
	adminToken, _ := gatewayLogin(t, gateway.baseURL, "admin", "admin-password-123")
	operatorToken, _ := gatewayLogin(t, gateway.baseURL, "operator", "op-password-123")

	installed := func(id string) string {
		return fmt.Sprintf("restrict,pty,cert-authority,principals=\"openbastion-%s\" %s\n", id, caKey)
	}
	web, db := startSSHD(t, installed("acc_web")), startSSHD(t, installed("acc_db"))
	onboard := func(id string, target *realSSHD) int {
		authzCreatePolicy(t, authz.baseURL, []string{"platform-admin"}, "dba", "vault:account:"+id, "allow")
		return gatewayOnboardAccountWith(t, gateway.baseURL, adminToken, map[string]any{"id": id, "name": id, "username": me.Username, "targetHost": target.addr,
			"protocol": "ssh", "rotationPolicy": "manual", "sshAuthentication": "certificate", "hostKey": target.hostKey})
	}
	session := func(t *testing.T, id string) (sessionID, output string) {
		t.Helper()
		sess, status := gatewayCreateSession(t, gateway.baseURL, operatorToken, "", nil, id)
		if status != http.StatusCreated {
			t.Fatalf("create session on %s: %d", id, status)
		}
		_, ticket, status := gatewayConnect(t, gateway.baseURL, operatorToken, sess.ID)
		if status != http.StatusOK {
			t.Fatalf("connect on %s: %d", id, status)
		}
		out, _ := opensshIn(t, ticket, "echo opened-$((40+2))\nexit\n", "ssh", "-tt", "-p", "19926", "operator@127.0.0.1")
		return sess.ID, out
	}

	t.Run("the account shows the line to install, and its session opens the target", func(t *testing.T) {
		if s := onboard("acc_web", web); s != http.StatusCreated {
			t.Fatalf("onboarding: %d", s)
		}
		account, _ := gatewayGetAccount(t, gateway.baseURL, adminToken, "acc_web")
		if account["sshAuthentication"] != "certificate" || account["sshAuthorityLine"] != strings.TrimSpace(installed("acc_web")) {
			t.Fatalf("%v", account)
		}
		id, out := session(t, "acc_web")
		if !strings.Contains(out, "opened-42") {
			t.Fatalf("the session did not open:\n%s", out)
		}
		if log := web.logged(t); !strings.Contains(log, `ID "`+id+`"`) && !strings.Contains(log, "ID "+id) {
			t.Fatalf("the target does not name the session %s", id)
		}
		if spy.anyEvent("vault.ssh_certificate_issued", true) == 0 {
			t.Fatal("the certificate is not on the record")
		}
	})
	t.Run("attack: the certificate of one account does not open the target of another", func(t *testing.T) {
		if s := onboard("acc_astray", db); s != http.StatusCreated { // db knows acc_db alone
			t.Fatalf("onboarding: %d", s)
		}
		if _, out := session(t, "acc_astray"); strings.Contains(out, "opened-42") {
			t.Fatal("a certificate for another account opened the target")
		}
		if strings.Contains(db.logged(t), "Accepted") {
			t.Fatal("the target accepted a certificate for another account")
		}
		if s := onboard("acc_db", db); s != http.StatusCreated {
			t.Fatalf("onboarding: %d", s)
		}
		if _, out := session(t, "acc_db"); !strings.Contains(out, "opened-42") {
			t.Fatalf("its own account does not open it:\n%s", out)
		}
	})
	t.Run("attack: an identifier that would add a name to the certificate is refused", func(t *testing.T) {
		if s := onboard("acc_1,"+me.Username, web); s != http.StatusBadRequest {
			t.Fatalf("onboarding: %d, want 400", s)
		}
	})
	t.Run("an account with a password is converted: its password is erased, and its session opens with a certificate", func(t *testing.T) {
		target := startSSHD(t, "")
		authzCreatePolicy(t, authz.baseURL, []string{"platform-admin"}, "dba", "vault:account:acc_old", "allow")
		if s := gatewayOnboardAccountWith(t, gateway.baseURL, adminToken, map[string]any{"id": "acc_old", "name": "acc_old", "username": me.Username, "targetHost": target.addr,
			"protocol": "ssh", "rotationPolicy": "manual", "initialSecret": []byte("old-password"), "hostKey": target.hostKey}); s != http.StatusCreated {
			t.Fatalf("onboarding: %d", s)
		}
		read := func() map[string]any {
			account, _ := gatewayGetAccount(t, gateway.baseURL, adminToken, "acc_old")
			return account
		}
		convert := func(token string, body map[string]any) int {
			status, _ := gatewayJSONRequest(t, gateway.baseURL, http.MethodPut, "/vault/accounts/acc_old/ssh-authentication", token, body, nil)
			return status
		}
		// The line is known, and installed, before anything is erased.
		line, _ := read()["sshAuthorityLine"].(string)
		if line != strings.TrimSpace(installed("acc_old")) {
			t.Fatalf("line: %q", line)
		}
		if err := os.WriteFile(target.authorizedKeys, []byte(line+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, out := session(t, "acc_old"); strings.Contains(out, "opened-42") {
			t.Fatal("the target takes no password, and the session opened before the conversion")
		}

		yes := map[string]any{"sshAuthentication": "certificate", "eraseStoredPassword": true}
		refused := func(why string, want, got int) {
			if t.Helper(); got != want || read()["sshAuthentication"] != "password" {
				t.Fatalf("%s: %d, want %d; %v", why, got, want, read()["sshAuthentication"])
			}
		}
		refused("without the right to", http.StatusForbidden, convert(operatorToken, yes))
		refused("without the confirmation", http.StatusBadRequest, convert(adminToken, map[string]any{"sshAuthentication": "certificate"}))
		spy.setDown(true)
		status := convert(adminToken, yes)
		spy.setDown(false)
		refused("without the audit", http.StatusServiceUnavailable, status)
		bao.pause(t, true)
		status = convert(adminToken, yes)
		bao.pause(t, false)
		refused("without the authority", http.StatusServiceUnavailable, status)

		if s := convert(adminToken, yes); s != http.StatusOK {
			t.Fatalf("conversion: %d", s)
		}
		if spy.anyEvent("vault.ssh_authentication_set", true) != 1 || spy.anyEvent("vault.ssh_authentication_set", false) != 1 {
			t.Fatal("the conversion and its refusal are not on the record once each")
		}
		if a := read(); a["sshAuthentication"] != "certificate" || a["sshAuthorityLine"] != line {
			t.Fatalf("%v", a)
		}
		if _, out := session(t, "acc_old"); !strings.Contains(out, "opened-42") {
			t.Fatalf("the converted account does not open:\n%s", out)
		}
		if s := gatewayRotateAccount(t, gateway.baseURL, adminToken, "acc_old"); s != http.StatusConflict {
			t.Fatalf("rotation of an account without a secret: %d", s)
		}
	})
	t.Run("without OpenBao no session opens, and it opens again with it", func(t *testing.T) {
		bao.pause(t, true)
		_, out := session(t, "acc_web")
		bao.pause(t, false)
		if strings.Contains(out, "opened-42") {
			t.Fatal("a session opened without a certificate")
		}
		if _, out := session(t, "acc_web"); !strings.Contains(out, "opened-42") {
			t.Fatalf("OpenBao is back and the session does not open:\n%s", out)
		}
	})
}
