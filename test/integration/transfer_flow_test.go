package integration_test

// SFTP and SCP through the proxy (ADR-0038), across eight real processes, with the real
// OpenSSH clients (sftp, scp, scp -O) and a target that serves SFTP (github.com/pkg/sftp) and
// runs the real `scp` for the legacy protocol. Before ADR-0038 the proxy refused both: this is
// written first and seen to fail. rsync too (ADR-0082): the real rsync client, the real rsync
// server on the target, refused before ADR-0082.

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// startTransferTarget serves, for user/password, the sftp subsystem and execs, both on the local
// filesystem. An exec is run as an sshd runs it, by `sh -c`, and its real exit status is sent.
func startTransferTarget(t *testing.T, user, password string) string {
	t.Helper()
	signer := targetHostSigner // the key every account is pinned to (ADR-0039)
	cfg := &ssh.ServerConfig{PasswordCallback: func(m ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
		if m.User() == user && string(p) == password {
			return nil, nil
		}
		return nil, fmt.Errorf("denied")
	}}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				conn, chans, reqs, err := ssh.NewServerConn(c, cfg)
				if err != nil {
					return
				}
				defer conn.Close()
				go ssh.DiscardRequests(reqs)
				for nc := range chans {
					ch, requests, err := nc.Accept()
					if err != nil {
						return
					}
					go func() {
						defer ch.Close()
						for r := range requests {
							switch r.Type {
							case "subsystem":
								_ = r.Reply(true, nil)
								srv, err := sftp.NewServer(ch)
								if err == nil {
									_ = srv.Serve()
								}
								_, _ = ch.SendRequest("exit-status", false, binary.BigEndian.AppendUint32(nil, 0))
								return
							case "exec":
								_ = r.Reply(true, nil)
								var p struct{ Command string }
								_ = ssh.Unmarshal(r.Payload, &p)
								// A pipe for stdin: Wait then returns when the command exits, not when
								// the channel ends (an sshd sends the exit status as soon as it exits).
								cmd := exec.Command("sh", "-c", p.Command)
								cmd.Stdout, cmd.Stderr = ch, ch.Stderr()
								stdin, _ := cmd.StdinPipe()
								status := uint32(0)
								if err := cmd.Start(); err != nil {
									status = 1
								} else {
									go func() { _, _ = io.Copy(stdin, ch); _ = stdin.Close() }()
									if err := cmd.Wait(); err != nil {
										status = 1
										var ee *exec.ExitError
										if errors.As(err, &ee) && ee.ExitCode() > 0 {
											status = uint32(ee.ExitCode())
										}
									}
								}
								_, _ = ch.SendRequest("exit-status", false, binary.BigEndian.AppendUint32(nil, status))
								return
							default:
								_ = r.Reply(r.Type == "env" || r.Type == "pty-req", nil)
							}
						}
					}()
				}
			}()
		}
	}()
	return ln.Addr().String()
}

// openssh runs an OpenSSH client against the proxy, with the connection ticket as password.
func openssh(t *testing.T, ticket string, name string, args ...string) (string, error) {
	t.Helper()
	return opensshIn(t, ticket, "", name, args...)
}

func opensshIn(t *testing.T, ticket, stdin string, name string, args ...string) (string, error) {
	t.Helper()
	common := []string{"-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null", "-o", "PreferredAuthentications=password",
		"-o", "PubkeyAuthentication=no", "-o", "LogLevel=ERROR"}
	return withTicket(t, ticket, stdin, name, append(common, args...)...)
}

// withTicket runs a program whose ssh asks for the connection ticket as its password: rsync,
// which takes the ssh options in its -e, not as its own.
func withTicket(t *testing.T, ticket, stdin string, name string, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return withTicketContext(ctx, t, ticket, stdin, name, args...)
}

// withTicketContext is withTicket bounded by ctx: a transfer of several GiB needs more than 30 s.
func withTicketContext(ctx context.Context, t *testing.T, ticket, stdin string, name string, args ...string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	askpass := filepath.Join(dir, "askpass.sh")
	if err := os.WriteFile(askpass, []byte("#!/bin/sh\necho '"+ticket+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "SSH_ASKPASS="+askpass, "SSH_ASKPASS_REQUIRE=force", "DISPLAY=none")
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	// scp starts an ssh that may hold the output open after the context kills scp: bound the wait.
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func shaHex(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func TestTransferFlow_SFTPAndSCPThroughTheProxy_EachTransferRecordedWithItsHash(t *testing.T) {
	for _, bin := range []string{"sftp", "scp"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s not installed", bin)
		}
	}
	root := repoRoot(t)
	bins := map[string]string{}
	for name, pkg := range map[string]string{
		"vault": "./services/vault/password-vault/cmd/password-vault", "audit": "./services/recording-audit/audit-service/cmd/audit-service",
		"authz": "./services/access/authorization/cmd/authorization", "authn": "./services/access/authentication/cmd/authentication",
		"broker": "./services/access/session-broker/cmd/session-broker", "proxy": "./services/proxy/ssh-proxy/cmd/ssh-proxy",
		"recorder": "./services/recording-audit/command-recorder/cmd/command-recorder", "gateway": "./services/access/api-gateway/cmd/api-gateway",
	} {
		bins[name] = buildBinary(t, root, pkg, name+"-38")
	}
	audit := startService(t, root, bins["audit"], "19602")
	vault := startService(t, root, bins["vault"], "19601", "SKIP_DEMO_SEED=1", "AUTHORIZATION_URL=http://127.0.0.1:19603", "AUDIT_URL="+audit.baseURL)
	authz := startService(t, root, bins["authz"], "19603")
	authn := startService(t, root, bins["authn"], "19607", "SKIP_DEMO_SEED=1")
	startService(t, root, bins["recorder"], "19609", "AUTHORIZATION_URL="+authz.baseURL, "AUDIT_URL="+audit.baseURL)
	startServiceWithExtraPort(t, root, bins["proxy"], "19605", "19606", "VAULT_URL="+vault.baseURL, "AUDIT_URL="+audit.baseURL,
		"PROXY_SERVICE_ID=ssh-proxy", "RECORDER_URL=http://127.0.0.1:19609", "RECORDING_POLICY=required")
	broker := startService(t, root, bins["broker"], "19604", "AUTHORIZATION_URL="+authz.baseURL, "VAULT_URL="+vault.baseURL,
		"AUDIT_URL="+audit.baseURL, "SSH_PROXY_URL=http://127.0.0.1:19605")
	gateway := startService(t, root, bins["gateway"], "19608", "AUTHENTICATION_URL="+authn.baseURL, "SESSION_BROKER_URL="+broker.baseURL,
		"COMMAND_RECORDER_URL=http://127.0.0.1:19609", "VAULT_URL="+vault.baseURL, "AUTHORIZATION_URL="+authz.baseURL,
		// One ticket per connection, and this scenario opens eleven: more than the default burst
		// (10), which the refill does not make up for on a fast machine.
		"SESSION_ACTION_BURST=50", "SESSION_ACTION_RATE_PER_MINUTE=60")

	const accountID = "acc_transfer"
	targetAddr := startTransferTarget(t, "app", "app-pw")
	authzCreatePolicy(t, authz.baseURL, []string{"platform-admin"}, "vault-admin", "vault:account-admin:*", "allow")
	authzCreatePolicy(t, authz.baseURL, []string{"platform-admin"}, "dba", "vault:account:"+accountID, "allow")
	authzCreatePolicy(t, authz.baseURL, []string{"platform-admin"}, "session-auditor", "recording:session:*", "allow")
	onboardAccountFull(t, vault.baseURL, accountID, "transfer", "app", targetAddr, "app-pw", []string{"vault-admin"})
	authCreateUser(t, authn.baseURL, "operator", "Operator", "op-password-123", []string{"dba"})
	authCreateUser(t, authn.baseURL, "auditor", "Auditor", "aud-password-123", []string{"session-auditor"})
	operatorToken, _ := gatewayLogin(t, gateway.baseURL, "operator", "op-password-123")
	auditorToken, _ := gatewayLogin(t, gateway.baseURL, "auditor", "aud-password-123")
	sess, status := gatewayCreateSession(t, gateway.baseURL, operatorToken, "", nil, accountID)
	if status != http.StatusCreated {
		t.Fatalf("create session: %d", status)
	}
	ticket := func(t *testing.T) string {
		t.Helper()
		_, tk, status := gatewayConnect(t, gateway.baseURL, operatorToken, sess.ID)
		if status != http.StatusOK {
			t.Fatalf("connect: %d", status)
		}
		return tk
	}

	work := t.TempDir()
	remote := t.TempDir() // the target's filesystem is this machine's: the target serves it
	upload := filepath.Join(work, "report.txt")
	content := []byte("the quarterly figures\n" + strings.Repeat("x", 100000))
	if err := os.WriteFile(upload, content, 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("sftp: a put and a get go through, and the target has the file", func(t *testing.T) {
		// Commands on standard input, not -b: batch mode turns password authentication off.
		stdin := fmt.Sprintf("put %s %s/report.txt\nget %s/report.txt %s/back.txt\nmkdir %s/d\nrename %s/report.txt %s/d/r.txt\nbye\n",
			upload, remote, remote, work, remote, remote, remote)
		out, err := opensshIn(t, ticket(t), stdin, "sftp", "-P", "19606", "operator@127.0.0.1")
		if err != nil {
			t.Fatalf("sftp: %v\n%s", err, out)
		}
		got, _ := os.ReadFile(filepath.Join(remote, "d", "r.txt"))
		back, _ := os.ReadFile(filepath.Join(work, "back.txt"))
		if string(got) != string(content) || string(back) != string(content) {
			t.Fatalf("the file did not go through intact (%d and %d bytes)", len(got), len(back))
		}
	})

	t.Run("scp (over sftp, the default) and scp -O (the legacy protocol) go through", func(t *testing.T) {
		if out, err := openssh(t, ticket(t), "scp", "-P", "19606", upload, "operator@127.0.0.1:"+remote+"/via-scp.txt"); err != nil {
			t.Fatalf("scp: %v\n%s", err, out)
		}
		if out, err := openssh(t, ticket(t), "scp", "-O", "-P", "19606", upload, "operator@127.0.0.1:"+remote+"/via-legacy.txt"); err != nil {
			t.Fatalf("scp -O upload: %v\n%s", err, out)
		}
		if out, err := openssh(t, ticket(t), "scp", "-O", "-P", "19606", "operator@127.0.0.1:"+remote+"/via-legacy.txt", filepath.Join(work, "legacy-back.txt")); err != nil {
			t.Fatalf("scp -O download: %v\n%s", err, out)
		}
		for _, f := range []string{filepath.Join(remote, "via-scp.txt"), filepath.Join(remote, "via-legacy.txt"), filepath.Join(work, "legacy-back.txt")} {
			if got, _ := os.ReadFile(f); string(got) != string(content) {
				t.Fatalf("%s: %d bytes, want the file intact", f, len(got))
			}
		}
	})

	t.Run("rsync: a push, a delta, a pull, a path with a space; what ADR-0082 refuses is refused", func(t *testing.T) {
		if _, err := exec.LookPath("rsync"); err != nil {
			t.Skip("rsync not installed")
		}
		src := filepath.Join(work, "tree")
		if err := os.MkdirAll(filepath.Join(src, "sub dir"), 0o700); err != nil {
			t.Fatal(err)
		}
		files := map[string][]byte{"a.txt": content, "sub dir/b.txt": []byte("second file\n")}
		for name, b := range files {
			if err := os.WriteFile(filepath.Join(src, name), b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		rsync := func(t *testing.T, args ...string) (string, error) {
			t.Helper()
			return withTicket(t, ticket(t), "", "rsync", append([]string{"-e", "ssh -p 19606 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o PreferredAuthentications=password -o PubkeyAuthentication=no -o LogLevel=ERROR"}, args...)...)
		}
		dst := filepath.Join(remote, "rsync dst")
		if out, err := rsync(t, "-a", "--delete", src+"/", "operator@127.0.0.1:"+dst+"/"); err != nil {
			t.Fatalf("rsync push: %v\n%s", err, out)
		}
		for name, b := range files {
			if got, _ := os.ReadFile(filepath.Join(dst, name)); string(got) != string(b) {
				t.Fatalf("push: %s has %d bytes, want the file intact", name, len(got))
			}
		}
		// A delta: one byte changed, the rest of the file is not sent again.
		changed := append([]byte("T"), content[1:]...)
		if err := os.WriteFile(filepath.Join(src, "a.txt"), changed, 0o600); err != nil {
			t.Fatal(err)
		}
		// A later time: with the same size and time, rsync would rightly think it unchanged.
		later := time.Now().Add(time.Hour)
		if err := os.Chtimes(filepath.Join(src, "a.txt"), later, later); err != nil {
			t.Fatal(err)
		}
		if out, err := rsync(t, "-a", "--no-whole-file", src+"/", "operator@127.0.0.1:"+dst+"/"); err != nil {
			t.Fatalf("rsync delta: %v\n%s", err, out)
		}
		if got, _ := os.ReadFile(filepath.Join(dst, "a.txt")); string(got) != string(changed) {
			t.Fatalf("delta: %d bytes, want the changed file", len(got))
		}
		back := filepath.Join(work, "rsync back")
		if out, err := rsync(t, "-az", "operator@127.0.0.1:"+dst+"/", back+"/"); err != nil {
			t.Fatalf("rsync pull: %v\n%s", err, out)
		}
		if got, _ := os.ReadFile(filepath.Join(back, "sub dir", "b.txt")); string(got) != "second file\n" {
			t.Fatalf("pull: %q", got)
		}
		// Refused by the proxy, before the target runs anything: another program as the server,
		// the arguments hidden in the stream (-s), a log file written on the target.
		for _, refused := range [][]string{
			{"-a", "--rsync-path=sh -c id; rsync", src + "/", "operator@127.0.0.1:" + remote + "/r1/"},
			{"-a", "-s", src + "/", "operator@127.0.0.1:" + remote + "/r2/"},
			{"-a", "--remote-option=--log-file=" + remote + "/log", src + "/", "operator@127.0.0.1:" + remote + "/r3/"},
		} {
			if out, err := rsync(t, refused...); err == nil {
				t.Fatalf("rsync %q went through:\n%s", refused, out)
			}
		}
		for _, never := range []string{"r1", "r2", "r3", "log"} {
			if _, err := os.Stat(filepath.Join(remote, never)); err == nil {
				t.Fatalf("%s exists on the target: a refused rsync ran", never)
			}
		}
	})

	t.Run("another command over exec is refused", func(t *testing.T) {
		out, err := openssh(t, ticket(t), "ssh", "-p", "19606", "operator@127.0.0.1", "id")
		if err == nil {
			t.Fatalf("ssh … id went through:\n%s", out)
		}
	})

	t.Run("an auditor reads each transfer, with its size and SHA-256, in the recording", func(t *testing.T) {
		var commands []string
		waitUntil(t, 10*time.Second, "the transfers in the recording", func() bool {
			status, _, page := gatewayGetRecording(t, gateway.baseURL, auditorToken, sess.ID, "?pageSize=200")
			commands = page.commands()
			return status == http.StatusOK && len(commands) >= 8
		})
		all := strings.Join(commands, "\n")
		sum := shaHex(content)
		for _, want := range []string{
			fmt.Sprintf("sftp open %q for writing", remote+"/report.txt"),
			fmt.Sprintf("sftp upload %q (%d bytes, sha256 %s)", remote+"/report.txt", len(content), sum),
			fmt.Sprintf("sftp download %q (%d bytes, sha256 %s)", remote+"/report.txt", len(content), sum),
			fmt.Sprintf("sftp mkdir %q", remote+"/d"),
			fmt.Sprintf("sftp upload %q (%d bytes, sha256 %s)", remote+"/via-scp.txt", len(content), sum),
			fmt.Sprintf("scp upload to %q", remote+"/via-legacy.txt"),
			fmt.Sprintf("scp upload \"report.txt\" into %q (%d bytes, sha256 %s)", remote+"/via-legacy.txt", len(content), sum),
			fmt.Sprintf("scp download from %q", remote+"/via-legacy.txt"),
			fmt.Sprintf("scp download \"via-legacy.txt\" from %q (%d bytes, sha256 %s)", remote+"/via-legacy.txt", len(content), sum),
		} {
			if !strings.Contains(all, want) {
				t.Fatalf("the recording lacks %q:\n%s", want, all)
			}
		}
		if !strings.Contains(all, "sftp rename") {
			t.Fatalf("the rename is not in the recording:\n%s", all)
		}
		if _, err := exec.LookPath("rsync"); err == nil {
			// rsync: the transfer before it ran, its end with the exit status and the stream
			// counts (ADR-0082); no file name or hash, which the proxy does not read.
			for _, want := range []string{
				fmt.Sprintf("rsync upload to %q (options ", remote+"/rsync dst/"),
				`(options "-logDtpre.iLsfxCIvu" "--delete")`,
				fmt.Sprintf("rsync upload to %q ended: exit 0, ", remote+"/rsync dst/"),
				fmt.Sprintf("rsync download from %q (options ", remote+"/rsync dst/"),
				fmt.Sprintf("rsync download from %q ended: exit 0, ", remote+"/rsync dst/"),
			} {
				if !strings.Contains(all, want) {
					t.Fatalf("the recording lacks %q:\n%s", want, all)
				}
			}
			if strings.Contains(all, "r1/") || strings.Contains(all, "r2/") || strings.Contains(all, "r3/") {
				t.Fatalf("a refused rsync is in the recording as a transfer:\n%s", all)
			}
		}
	})
}
