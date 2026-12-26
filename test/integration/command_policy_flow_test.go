package integration_test

// The command policy of an SSH account (ADR-0228, increment a) across real processes, up to a real
// bash behind the proxy: what is refused does not run, what is signalled is audited before it runs.

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/crypto/ssh"
)

func TestCommandPolicyFlow_ARealBashRunsWhatThePolicyLets_AcrossRealProcesses(t *testing.T) {
	root := repoRoot(t)
	bin := func(path, name string) string { return buildBinary(t, root, path, name+"-0228") }
	audit := startService(t, root, bin("./services/recording-audit/audit-service/cmd/audit-service", "audit"), "20471")
	spy := startAuditSpy(t, audit.baseURL)
	authz := startService(t, root, bin("./services/access/authorization/cmd/authorization", "authorization"), "20472")
	authn := startService(t, root, bin("./services/access/authentication/cmd/authentication", "authentication"), "20473", "SKIP_DEMO_SEED=1")
	vault := startService(t, root, bin("./services/vault/password-vault/cmd/password-vault", "password-vault"), "20474",
		"SKIP_DEMO_SEED=1", "AUTHORIZATION_URL="+authz.baseURL, "AUDIT_URL="+spy.baseURL)
	recorder := startService(t, root, bin("./services/recording-audit/command-recorder/cmd/command-recorder", "command-recorder"), "20475",
		"AUTHORIZATION_URL="+authz.baseURL, "AUDIT_URL="+audit.baseURL)
	startServiceWithExtraPort(t, root, bin("./services/proxy/ssh-proxy/cmd/ssh-proxy", "ssh-proxy"), "20476", "20477",
		"VAULT_URL="+vault.baseURL, "AUDIT_URL="+spy.baseURL, "PROXY_SERVICE_ID=ssh-proxy", "RECORDER_URL="+recorder.baseURL,
		"RECORDING_POLICY=required", "SSH_PUBLIC_ENDPOINT=localhost:20477")
	broker := startService(t, root, bin("./services/access/session-broker/cmd/session-broker", "session-broker"), "20478",
		"AUTHORIZATION_URL="+authz.baseURL, "AUTHENTICATION_URL="+authn.baseURL, "VAULT_URL="+vault.baseURL,
		"AUDIT_URL="+spy.baseURL, "SSH_PROXY_URL=http://127.0.0.1:20476")
	gw := startService(t, root, bin("./services/access/api-gateway/cmd/api-gateway", "api-gateway"), "20479",
		"AUTHENTICATION_URL="+authn.baseURL, "SESSION_BROKER_URL="+broker.baseURL, "COMMAND_RECORDER_URL="+recorder.baseURL,
		"VAULT_URL="+vault.baseURL, "AUTHORIZATION_URL="+authz.baseURL)

	const secret, account = "bash-target-secret", "acc_command_policy"
	target, home := startBashTargetSSHServer(t, secret)
	platform := []string{"platform-admin"}
	authzCreatePolicy(t, authz.baseURL, platform, "vault-admin", "vault:account-admin:*", "allow")
	authzCreatePolicy(t, authz.baseURL, platform, "dba", "vault:account:"+account, "allow")
	authzCreatePolicy(t, authz.baseURL, platform, "session-auditor", "recording:session:*", "allow")
	onboardAccountFull(t, vault.baseURL, account, account, "root", target, secret, []string{"vault-admin"})
	tokens := map[string]string{}
	for user, role := range map[string]string{"admin": "vault-admin", "operator": "dba", "auditor": "session-auditor"} {
		authCreateUser(t, authn.baseURL, user, user, user+"-password-123", []string{role})
		tok, status := gatewayLogin(t, gw.baseURL, user, user+"-password-123")
		if status != http.StatusOK {
			t.Fatalf("login %s: %d", user, status)
		}
		tokens[user] = tok
	}
	operator := userIDOf(t, tokens["operator"])
	setPolicy := func(user, policy string) (int, string) {
		t.Helper()
		code, _, answer := rawRequest(t, http.MethodPut, gw.baseURL+"/vault/accounts/"+account+"/command-policy", tokens[user], `{"commandPolicy":`+policy+`}`)
		return code, answer
	}
	connect := func() (string, *shell) {
		t.Helper()
		sess, status := gatewayCreateSession(t, gw.baseURL, tokens["operator"], "", nil, account)
		if status != http.StatusCreated {
			t.Fatalf("create: %d", status)
		}
		endpoint, ticket, status := gatewayConnect(t, gw.baseURL, tokens["operator"], sess.ID)
		if status != http.StatusOK {
			t.Fatalf("connect: %d", status)
		}
		sh := openShell(t, endpoint, ticket)
		sh.waitFor("ready> ")
		return sess.ID, sh
	}
	typeKeys := func(sh *shell, keys ...string) {
		t.Helper()
		for _, k := range keys {
			if _, err := io.WriteString(sh.stdin, k); err != nil {
				t.Fatal(err)
			}
			time.Sleep(350 * time.Millisecond) // a person: what follows a refusal at once is dropped
		}
	}
	made := func(name string) bool {
		_, err := os.Stat(filepath.Join(home, name))
		return err == nil
	}
	appears := func(name string) {
		t.Helper()
		waitUntil(t, 5*time.Second, name+" to be made", func() bool { return made(name) })
	}

	const policy = `{"rules":[{"command":"touch","outcome":"deny"},{"command":"mkdir","outcome":"alert"}],"otherwise":"allow"}`
	if code, answer := setPolicy("operator", policy); code != http.StatusForbidden {
		t.Fatalf("without the right: %d %s", code, answer)
	}
	if code, answer := setPolicy("admin", strings.Replace(policy, "alert", "later", 1)); code != http.StatusBadRequest || !strings.Contains(answer, "outcome is") {
		t.Fatalf("an outcome that nothing applies: %d %s", code, answer)
	}
	before, open := connect() // before the policy
	typeKeys(open, "touch one\r")
	appears("one")
	if code, answer := setPolicy("admin", policy); code != http.StatusOK {
		t.Fatalf("set the policy: %d %s", code, answer)
	}
	spy.waitFor(t, "vault.command_policy_set", account, true)
	if d := spy.detailsOf("vault.command_policy_set", account); d["rule_count"] != "2" || len(d["policy_sha256"]) != 64 {
		t.Errorf("vault.command_policy_set says %v", d)
	}
	// A trial changes nothing, and answers as the proxy is about to.
	try := func(user string) (int, string) {
		t.Helper()
		code, _, answer := rawRequest(t, http.MethodPost, gw.baseURL+"/vault/accounts/"+account+"/command-policy/trial", tokens[user],
			`{"commandPolicy":`+policy+`,"lines":["touch bad","t\\ouch bad","bash -c 'touch bad'","mkdir three","ls"]}`)
		return code, answer
	}
	if code, answer := try("operator"); code != http.StatusForbidden {
		t.Errorf("a trial without the right: %d %s", code, answer)
	}
	if code, answer := try("admin"); code != http.StatusOK || strings.Count(answer, `"effect":"refused","rule":1`) != 3 ||
		strings.Count(answer, `"effect":"alerted","rule":2`) != 1 || strings.Count(answer, `"effect":"sent","rule":0`) != 1 {
		t.Errorf("a trial: %d %s", code, answer)
	}
	typeKeys(open, "touch two\r") // a session keeps the policy it was connected with
	appears("two")

	id, sh := connect()
	if !strings.Contains(sh.output(), "a command policy applies to this account") {
		t.Errorf("the operator is not told: %q", sh.output())
	}
	if a, b := spy.detailsOf("session.connect", id)["command_policy_sha256"], spy.detailsOf("session.connect", before)["command_policy_sha256"]; len(a) != 64 || a == b {
		t.Errorf("session.connect says %q, and %q before the policy", a, b)
	}
	typeKeys(sh, "touch bad\r", "\r", `t\ouch bad`+"\r", "\r", "true;/usr/bin/'touch' bad\r", "\r", "tou\tch bad\r", "\r", "bash -c 'touch bad'\r", "\r", "xtouch bad\x01\x04\r", "touch bad", "\x03", "\r")
	typeKeys(sh, "mkdir three\r")
	appears("three")
	if made("bad") {
		t.Fatalf("a refused command ran: %q", sh.output())
	}
	if n := spy.count("session.command_refused", id); n != 5 {
		t.Errorf("%d refusals in the audit, want 5", n)
	}
	d := spy.detailsOf("session.command_alerted", id)
	if d["rule"] != "2" || d["program"] != "mkdir" || d["account_id"] != account || strings.Contains(fmt.Sprint(d), "three") {
		t.Errorf("session.command_alerted says %v", d)
	}
	for _, action := range []string{"session.command_alerted", "session.command_refused"} {
		for _, actor := range spy.actorsOf(action, id) {
			if actor != operator {
				t.Errorf("%s names %s, want %s", action, actor, operator)
			}
		}
	}

	spy.setDown(true)
	typeKeys(sh, "mkdir four\r")
	spy.setDown(false)
	typeKeys(sh, "\r", "mkdir five\r")
	appears("five")
	if made("four") {
		t.Error("a command to signal ran although the audit did not answer")
	}

	status, raw, page := gatewayGetRecording(t, gw.baseURL, tokens["auditor"], id, "?pageSize=100")
	if status != http.StatusOK {
		t.Fatalf("the recording: %d %s", status, raw)
	}
	recorded := strings.Join(page.commands(), "\n")
	for _, line := range []string{"touch bad", `t\ouch bad`, "mkdir three", "mkdir four"} {
		if !strings.Contains(recorded, line) {
			t.Errorf("%q is not in the recording:\n%s", line, recorded)
		}
	}
	// Whoever reads the recording must know what did not run: five lines, and one not signalled.
	if n := strings.Count(recorded, "[the line above was refused and not run: "); n != 6 {
		t.Errorf("%d refusals in the recording, want 6:\n%s", n, recorded)
	}
}

// startBashTargetSSHServer is a target that opens a real interactive bash in a pseudo-terminal,
// in the directory it returns.
func startBashTargetSSHServer(t *testing.T, password string) (addr, home string) {
	t.Helper()
	home = t.TempDir()
	config := &ssh.ServerConfig{PasswordCallback: func(_ ssh.ConnMetadata, got []byte) (*ssh.Permissions, error) {
		if string(got) != password {
			return nil, fmt.Errorf("wrong password")
		}
		return nil, nil
	}}
	config.AddHostKey(targetHostSigner)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	serve := func(ch ssh.Channel) {
		defer ch.Close()
		master, slave, err := openTestPTY()
		if err != nil {
			fmt.Fprintf(ch, "no pseudo-terminal: %v", err)
			return
		}
		defer master.Close()
		cmd := exec.Command("bash", "--norc", "--noprofile", "-i")
		cmd.Dir = home
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "TERM=xterm", "PS1=ready> ", "HISTFILE=", "LC_ALL=C.UTF-8"}
		cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
		err = cmd.Start()
		slave.Close()
		if err != nil {
			fmt.Fprintf(ch, "no bash: %v", err)
			return
		}
		go func() {
			_, _ = io.Copy(master, ch)
			_ = cmd.Process.Kill()
		}()
		_, _ = io.Copy(ch, master)
		_ = cmd.Wait()
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				sshConn, chans, reqs, err := ssh.NewServerConn(conn, config)
				if err != nil {
					return
				}
				defer sshConn.Close()
				go ssh.DiscardRequests(reqs)
				for incoming := range chans {
					if incoming.ChannelType() != "session" {
						_ = incoming.Reject(ssh.UnknownChannelType, "unsupported")
						continue
					}
					ch, requests, err := incoming.Accept()
					if err != nil {
						return
					}
					go func() {
						for req := range requests {
							if req.WantReply {
								_ = req.Reply(req.Type == "shell" || req.Type == "pty-req", nil)
							}
							if req.Type == "shell" {
								go serve(ch)
							}
						}
					}()
				}
			}()
		}
	}()
	return ln.Addr().String(), home
}

func openTestPTY() (master, slave *os.File, err error) {
	if master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0); err != nil {
		return nil, nil, err
	}
	var unlock int32
	var number uint32
	for request, arg := range map[uintptr]unsafe.Pointer{syscall.TIOCSPTLCK: unsafe.Pointer(&unlock), syscall.TIOCGPTN: unsafe.Pointer(&number)} {
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), request, uintptr(arg)); errno != 0 {
			master.Close()
			return nil, nil, errno
		}
	}
	if slave, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|syscall.O_NOCTTY, 0); err != nil {
		master.Close()
		return nil, nil, err
	}
	return master, slave, nil
}
