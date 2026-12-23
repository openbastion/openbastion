package integration_test

// rsync through the proxy against a real OpenSSH server (ADR-0082 § 9): the real rsync client on
// this machine, the eight services on real processes, and, in Docker, a real sshd that runs the
// real rsync server, on two distributions whose rsync versions differ. Each must take a push, a
// delta, a pull, and give the real exit status of a failed transfer; each refusal of ADR-0082
// must leave the target untouched; the auditor reads every transfer in the recording.
//
// It needs Docker and the network (the images install openssh-server and rsync): RSYNC_INTEROP=1,
// `make test-rsync-interop`. In CI it runs in the integration workflow.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// rsyncTargets are the images of the real target: an sshd and an rsync from each distribution.
var rsyncTargets = []struct{ name, dockerfile string }{
	{"debian-bookworm", `FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends openssh-server rsync && rm -rf /var/lib/apt/lists/* \
 && useradd -m app && echo 'app:app-pw' | chpasswd && mkdir -p /run/sshd && rm -f /etc/ssh/ssh_host_*
`},
	{"alpine-3.21", `FROM alpine:3.21
RUN apk add --no-cache openssh-server rsync && adduser -D app && echo 'app:app-pw' | chpasswd && rm -f /etc/ssh/ssh_host_*
`},
}

// The host key every test account is pinned to (ADR-0039), for sshd; and how sshd is run.
const rsyncTargetTail = `COPY ssh_host_ed25519_key /etc/ssh/ssh_host_ed25519_key
RUN chmod 600 /etc/ssh/ssh_host_ed25519_key
EXPOSE 22
CMD ["/usr/sbin/sshd", "-D", "-e", "-o", "HostKey=/etc/ssh/ssh_host_ed25519_key", "-o", "PasswordAuthentication=yes", "-o", "KbdInteractiveAuthentication=no", "-o", "UsePAM=no"]
`

func docker(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// startRsyncTarget builds and runs one target; it returns its address, its container and its
// rsync version.
func startRsyncTarget(t *testing.T, name, dockerfile string) (addr, id, version string) {
	t.Helper()
	dir := t.TempDir()
	key, err := ssh.MarshalPrivateKey(ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ssh_host_ed25519_key"), pem.EncodeToMemory(key), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(dockerfile+rsyncTargetTail), 0o600); err != nil {
		t.Fatal(err)
	}
	image := "openbastion-rsync-interop:" + name
	docker(t, "build", "-q", "-t", image, dir)
	id = docker(t, "run", "-d", "--rm", "-p", "127.0.0.1::22", image)
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", id).Run() })
	port := docker(t, "port", id, "22/tcp")
	addr = port[strings.LastIndex(port, "\n")+1:]
	waitUntil(t, 30*time.Second, name+"'s sshd", func() bool {
		c, err := net.DialTimeout("tcp", addr, time.Second)
		if err != nil {
			return false
		}
		defer c.Close()
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
		b := make([]byte, 4)
		n, _ := c.Read(b)
		return n == 4 && string(b) == "SSH-"
	})
	version = strings.SplitN(docker(t, "exec", id, "rsync", "--version"), "\n", 2)[0]
	t.Cleanup(func() {
		if t.Failed() {
			out, _ := exec.Command("docker", "logs", id).CombinedOutput()
			t.Logf("%s's sshd:\n%s", name, out)
		}
	})
	return addr, id, version
}

func TestRsyncInterop_RealOpenSSHTargets_TwoRsyncVersions(t *testing.T) {
	if os.Getenv("RSYNC_INTEROP") != "1" {
		t.Skip("RSYNC_INTEROP=1 runs rsync against real OpenSSH targets in Docker (make test-rsync-interop)")
	}
	for _, bin := range []string{"docker", "rsync", "ssh"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Fatalf("%s is required: %v", bin, err)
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
		bins[name] = buildBinary(t, root, pkg, name+"-82")
	}
	audit := startService(t, root, bins["audit"], "19692")
	vault := startService(t, root, bins["vault"], "19691", "SKIP_DEMO_SEED=1", "AUTHORIZATION_URL=http://127.0.0.1:19693", "AUDIT_URL="+audit.baseURL)
	authz := startService(t, root, bins["authz"], "19693")
	authn := startService(t, root, bins["authn"], "19697", "SKIP_DEMO_SEED=1")
	startService(t, root, bins["recorder"], "19699", "AUTHORIZATION_URL="+authz.baseURL, "AUDIT_URL="+audit.baseURL)
	proxy := startServiceWithExtraPort(t, root, bins["proxy"], "19695", "19696", "VAULT_URL="+vault.baseURL, "AUDIT_URL="+audit.baseURL,
		"PROXY_SERVICE_ID=ssh-proxy", "RECORDER_URL=http://127.0.0.1:19699", "RECORDING_POLICY=required")
	broker := startService(t, root, bins["broker"], "19694", "AUTHENTICATION_URL="+authn.baseURL, "AUTHORIZATION_URL="+authz.baseURL, "VAULT_URL="+vault.baseURL,
		"AUDIT_URL="+audit.baseURL, "SSH_PROXY_URL=http://127.0.0.1:19695")
	gateway := startService(t, root, bins["gateway"], "19698", "AUTHENTICATION_URL="+authn.baseURL, "SESSION_BROKER_URL="+broker.baseURL,
		"COMMAND_RECORDER_URL=http://127.0.0.1:19699", "VAULT_URL="+vault.baseURL, "AUTHORIZATION_URL="+authz.baseURL,
		"SESSION_ACTION_BURST=50", "SESSION_ACTION_RATE_PER_MINUTE=120")

	authzCreatePolicy(t, authz.baseURL, []string{"platform-admin"}, "vault-admin", "vault:account-admin:*", "allow")
	authzCreatePolicy(t, authz.baseURL, []string{"platform-admin"}, "dba", "vault:account:*", "allow")
	authzCreatePolicy(t, authz.baseURL, []string{"platform-admin"}, "session-auditor", "recording:session:*", "allow")
	authCreateUser(t, authn.baseURL, "operator", "Operator", "op-password-123", []string{"dba"})
	authCreateUser(t, authn.baseURL, "auditor", "Auditor", "aud-password-123", []string{"session-auditor"})
	operatorToken, _ := gatewayLogin(t, gateway.baseURL, "operator", "op-password-123")
	auditorToken, _ := gatewayLogin(t, gateway.baseURL, "auditor", "aud-password-123")

	work := t.TempDir()
	src := filepath.Join(work, "tree")
	if err := os.MkdirAll(filepath.Join(src, "sub dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	big := bytes.Repeat([]byte("the quarterly figures, line after line\n"), 50000) // ~1.9 MB
	files := map[string][]byte{"big.txt": big, "sub dir/small.txt": []byte("second file\n")}
	for name, b := range files {
		if err := os.WriteFile(filepath.Join(src, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sshOpts := "ssh -p 19696 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o PreferredAuthentications=password -o PubkeyAuthentication=no -o LogLevel=ERROR"

	versions := map[string]string{}
	for i, target := range rsyncTargets {
		t.Run(target.name, func(t *testing.T) {
			addr, id, version := startRsyncTarget(t, target.name, target.dockerfile)
			versions[target.name] = version
			t.Logf("%s: %s", target.name, version)
			accountID := fmt.Sprintf("acc_rsync_%d", i)
			onboardAccountFull(t, vault.baseURL, accountID, "rsync "+target.name, "app", addr, "app-pw", []string{"vault-admin"})
			sess, status := gatewayCreateSession(t, gateway.baseURL, operatorToken, "", nil, accountID)
			if status != http.StatusCreated {
				t.Fatalf("create session: %d", status)
			}
			rsync := func(t *testing.T, args ...string) (string, error) {
				t.Helper()
				_, tk, status := gatewayConnect(t, gateway.baseURL, operatorToken, sess.ID)
				if status != http.StatusOK {
					t.Fatalf("connect: %d", status)
				}
				return withTicket(t, tk, "", "rsync", append([]string{"-e", sshOpts}, args...)...)
			}
			const dst = "/home/app/rsync dst"
			remote := "operator@127.0.0.1:" + dst + "/"

			if out, err := rsync(t, "-a", "--delete", src+"/", remote); err != nil {
				t.Fatalf("push: %v\n%s", err, out)
			}
			// A delta: one line changed, a later time; the stream up is a fraction of the file.
			changed := append([]byte("THE"), big[3:]...)
			if err := os.WriteFile(filepath.Join(src, "big.txt"), changed, 0o600); err != nil {
				t.Fatal(err)
			}
			later := time.Now().Add(time.Hour)
			if err := os.Chtimes(filepath.Join(src, "big.txt"), later, later); err != nil {
				t.Fatal(err)
			}
			if out, err := rsync(t, "-a", "--no-whole-file", "--partial", src+"/", remote); err != nil {
				t.Fatalf("delta: %v\n%s", err, out)
			}
			back := filepath.Join(work, "back-"+target.name)
			if out, err := rsync(t, "-az", remote, back+"/"); err != nil {
				t.Fatalf("pull: %v\n%s", err, out)
			}
			if got, _ := os.ReadFile(filepath.Join(back, "big.txt")); !bytes.Equal(got, changed) {
				t.Fatalf("pull: big.txt has %d bytes, want the changed file (%d)", len(got), len(changed))
			}
			if got, _ := os.ReadFile(filepath.Join(back, "sub dir", "small.txt")); string(got) != "second file\n" {
				t.Fatalf("pull: small.txt is %q", got)
			}
			// A transfer that fails on the target: its real exit status is the client's, and recorded.
			out, err := rsync(t, "-a", "operator@127.0.0.1:/home/app/does-not-exist/", filepath.Join(work, "none")+"/")
			if err == nil {
				t.Fatalf("a pull of a missing path succeeded:\n%s", out)
			}
			exitCode := -1
			if ee, ok := err.(*exec.ExitError); ok {
				exitCode = ee.ExitCode()
			}
			if exitCode != 23 {
				t.Fatalf("a pull of a missing path: exit %d, want rsync's 23 (partial transfer)\n%s", exitCode, out)
			}
			// Refused by the proxy before the target runs anything.
			for _, refused := range [][]string{
				{"-a", "--rsync-path=touch /home/app/r1; rsync", src + "/", "operator@127.0.0.1:/home/app/r1d/"},
				{"-a", "-s", src + "/", "operator@127.0.0.1:/home/app/r2/"},
				{"-a", "--remote-option=--log-file=/home/app/r3.log", src + "/", "operator@127.0.0.1:/home/app/r3/"},
				{"-a", src + "/", "operator@127.0.0.1:/home/app/../app/r4/"},
			} {
				if out, err := rsync(t, refused...); err == nil {
					t.Fatalf("rsync %q went through:\n%s", refused, out)
				}
			}
			listing := docker(t, "exec", id, "ls", "-A", "/home/app")
			for _, never := range []string{"r1", "r1d", "r2", "r3", "r3.log", "r4"} {
				for _, f := range strings.Fields(listing) {
					if f == never {
						t.Fatalf("/home/app/%s exists: a refused rsync ran (%s)", never, listing)
					}
				}
			}

			var all string
			waitUntil(t, 10*time.Second, "the transfers in the recording", func() bool {
				status, _, page := gatewayGetRecording(t, gateway.baseURL, auditorToken, sess.ID, "?pageSize=200")
				all = strings.Join(page.commands(), "\n")
				return status == http.StatusOK && strings.Count(all, " ended: exit ") >= 4
			})
			for _, want := range []string{
				fmt.Sprintf(`rsync upload to %q (options "-logDtpre.iLsfxCIvu" "--delete")`, dst+"/"),
				fmt.Sprintf("rsync upload to %q ended: exit 0, ", dst+"/"),
				fmt.Sprintf(`rsync upload to %q (options "-logDtpre.iLsfxCIvu" "--partial")`, dst+"/"),
				fmt.Sprintf("rsync download from %q (options ", dst+"/"),
				fmt.Sprintf("rsync download from %q ended: exit 0, ", dst+"/"),
				`rsync download from "/home/app/does-not-exist/" ended: exit 23, `,
			} {
				if !strings.Contains(all, want) {
					t.Fatalf("the recording lacks %q:\n%s", want, all)
				}
			}
			for _, refusedPath := range []string{"r1d", "/r2/", "/r3/", "r4"} {
				if strings.Contains(all, refusedPath) {
					t.Fatalf("a refused rsync is in the recording as a transfer (%s):\n%s", refusedPath, all)
				}
			}
			t.Run("revoked in the middle of a transfer, then resumed in a new session", func(t *testing.T) {
				revokedThenResumed(t, gateway.baseURL, operatorToken, auditorToken, accountID, id, sshOpts)
			})
			if i == 0 { // one target is enough for the size; both run the protocol above
				t.Run("a very large file, both ways, the proxy's memory flat", func(t *testing.T) {
					largeFileBothWays(t, gateway.baseURL, operatorToken, auditorToken, accountID, id, sshOpts, proxy.cmd.Process.Pid)
				})
			}
			// Put the file back for the next target's delta.
			if err := os.WriteFile(filepath.Join(src, "big.txt"), big, 0o600); err != nil {
				t.Fatal(err)
			}
		})
	}
	if !t.Failed() && versions[rsyncTargets[0].name] == versions[rsyncTargets[1].name] {
		t.Fatalf("both targets run %s: ADR-0082 asks for two versions", versions[rsyncTargets[0].name])
	}
}

// revokedThenResumed: an rsync push, slowed down, is cut by the session's termination; the client
// fails at once, the target keeps what --partial kept, and a new session's rsync finishes the file
// from it — sending less than the file — intact (ADR-0082, § « Plan de validation » 3 and 5).
func revokedThenResumed(t *testing.T, gatewayURL, operatorToken, auditorToken, accountID, containerID, sshOpts string) {
	t.Helper()
	const size = 24 << 20 // random, so neither compression nor a lucky delta shortens it
	blob := make([]byte, size)
	if _, err := rand.Read(blob); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "revoke")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "blob.bin"), blob, 0o600); err != nil {
		t.Fatal(err)
	}
	const dst = "/home/app/revoke/"
	newSession := func() string {
		sess, status := gatewayCreateSession(t, gatewayURL, operatorToken, "", nil, accountID)
		if status != http.StatusCreated {
			t.Fatalf("create session: %d", status)
		}
		return sess.ID
	}
	push := func(sessionID string, args ...string) (string, error) {
		_, tk, status := gatewayConnect(t, gatewayURL, operatorToken, sessionID)
		if status != http.StatusOK {
			t.Fatalf("connect: %d", status)
		}
		return withTicket(t, tk, "", "rsync", append(append([]string{"-e", sshOpts}, args...), dir+"/", "operator@127.0.0.1:"+dst)...)
	}
	recording := func(sessionID string) string {
		status, _, page := gatewayGetRecording(t, gatewayURL, auditorToken, sessionID, "?pageSize=200")
		if status != http.StatusOK {
			return ""
		}
		return strings.Join(page.commands(), "\n")
	}

	// 1. A push at 1 MB/s: 24 s if nothing cuts it.
	first := newSession()
	type result struct {
		out string
		err error
		at  time.Time
	}
	done := make(chan result, 1)
	go func() {
		out, err := push(first, "-a", "--partial", "--bwlimit=1000")
		done <- result{out, err, time.Now()}
	}()
	waitUntil(t, 15*time.Second, "the push recorded as started", func() bool {
		return strings.Contains(recording(first), fmt.Sprintf("rsync upload to %q (options ", dst))
	})
	time.Sleep(3 * time.Second) // some of the file is on its way
	terminate, _ := http.NewRequest(http.MethodDelete, gatewayURL+"/sessions/"+first, nil)
	terminate.Header.Set("Authorization", "Bearer "+operatorToken)
	cutAt := time.Now()
	resp, err := http.DefaultClient.Do(terminate)
	if err != nil || resp.StatusCode/100 != 2 {
		t.Fatalf("terminate: %v %v", err, resp)
	}
	resp.Body.Close()
	var r result
	select {
	case r = <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("the push went on for 15 s after the session was terminated")
	}
	if r.err == nil {
		t.Fatalf("the push succeeded although its session was terminated:\n%s", r.out)
	}
	t.Logf("the push stopped %s after the termination: %v", r.at.Sub(cutAt).Round(time.Millisecond), r.err)
	if took := r.at.Sub(cutAt); took > 5*time.Second {
		t.Fatalf("the push stopped %s after the termination, want at once", took)
	}
	kept := 0
	if out, err := exec.Command("docker", "exec", containerID, "stat", "-c", "%s", dst+"blob.bin").CombinedOutput(); err == nil {
		kept, _ = strconv.Atoi(strings.TrimSpace(string(out)))
	}
	t.Logf("the target kept %d of %d bytes (--partial)", kept, size)
	if kept >= size {
		t.Fatalf("the whole file arrived (%d bytes) although the session was cut: the cut did not cut", kept)
	}
	// The revoked session gives no new ticket.
	if _, _, status := gatewayConnect(t, gatewayURL, operatorToken, first); status == http.StatusOK {
		t.Fatal("a terminated session gave a ticket")
	}
	// The auditor reads how much left before the cut, not only that the transfer began.
	var cutLine string
	waitUntil(t, 10*time.Second, "the cut push's end in the recording", func() bool {
		for _, l := range strings.Split(recording(first), "\n") {
			if strings.HasPrefix(l, fmt.Sprintf("rsync upload to %q cut by the end of the session, ", dst)) {
				cutLine = l
				return true
			}
		}
		return false
	})
	t.Logf("the revoked session's recording says: %s", cutLine)
	if m := regexp.MustCompile(`stream (\d+) bytes client to target`).FindStringSubmatch(cutLine); m == nil || m[1] == "0" {
		t.Fatalf("the cut line does not say what went up: %q", cutLine)
	}

	// 2. A new session resumes from what the target kept.
	second := newSession()
	if out, err := push(second, "-a", "--partial"); err != nil {
		t.Fatalf("the resumed push: %v\n%s", err, out)
	}
	sum, err := exec.Command("docker", "exec", containerID, "sha256sum", dst+"blob.bin").CombinedOutput()
	if err != nil || !strings.HasPrefix(string(sum), shaHex(blob)) {
		t.Fatalf("the resumed file on the target: %s (%v), want sha256 %s", sum, err, shaHex(blob))
	}
	var end string
	waitUntil(t, 10*time.Second, "the resumed push's end in the recording", func() bool {
		end = recording(second)
		return strings.Contains(end, fmt.Sprintf("rsync upload to %q ended: exit 0, ", dst))
	})
	m := regexp.MustCompile(`ended: exit 0, [^,]+, stream (\d+) bytes client to target`).FindStringSubmatch(end)
	if m == nil {
		t.Fatalf("no stream count in %q", end)
	}
	up, _ := strconv.Atoi(m[1])
	t.Logf("the resumed push sent %d bytes for a %d-byte file, %d of which the target kept", up, size, kept)
	if kept > 0 && up >= size {
		t.Fatalf("the resumed push sent %d bytes, the whole file: what the target kept was not used", up)
	}
}

// peakRSS is a process's high-water mark of resident memory (VmHWM), in bytes.
func peakRSS(t *testing.T, pid int) int64 {
	t.Helper()
	f, err := os.Open(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		t.Fatalf("reading the proxy's memory: %v", err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if v, ok := strings.CutPrefix(sc.Text(), "VmHWM:"); ok {
			kb, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 10, 64)
			if err != nil {
				t.Fatalf("VmHWM %q: %v", v, err)
			}
			return kb << 10
		}
	}
	t.Fatal("no VmHWM in /proc/<pid>/status")
	return 0
}

// largeFileBothWays: a file of several GiB (RSYNC_LARGE_BYTES, 2 GiB by default), incompressible,
// pushed then pulled back through the proxy, intact both ways; the proxy relays it as a stream,
// its peak memory hardly moving (ADR-0082 § 6 and § « Plan de validation » 3 and 5).
func largeFileBothWays(t *testing.T, gatewayURL, operatorToken, auditorToken, accountID, containerID, sshOpts string, proxyPID int) {
	t.Helper()
	size := int64(2 << 30)
	if v := os.Getenv("RSYNC_LARGE_BYTES"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			t.Fatalf("RSYNC_LARGE_BYTES=%q", v)
		}
		size = n
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "up")
	if err := os.MkdirAll(src, 0o700); err != nil {
		t.Fatal(err)
	}
	// AES-CTR under a zero key: incompressible, written at disk speed, hashed as it is written.
	block, _ := aes.NewCipher(make([]byte, 16))
	stream := cipher.NewCTR(block, make([]byte, 16))
	f, err := os.Create(filepath.Join(src, "large.bin"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.New()
	buf, zero := make([]byte, 1<<20), make([]byte, 1<<20)
	for left := size; left > 0; {
		n := int64(len(buf))
		if left < n {
			n = left
		}
		stream.XORKeyStream(buf[:n], zero[:n])
		if _, err := io.MultiWriter(f, sum).Write(buf[:n]); err != nil {
			t.Fatal(err)
		}
		left -= n
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	want := hex.EncodeToString(sum.Sum(nil))
	const dst = "/home/app/large/"
	t.Cleanup(func() { _ = exec.Command("docker", "exec", containerID, "rm", "-rf", dst).Run() })

	sess, status := gatewayCreateSession(t, gatewayURL, operatorToken, "", nil, accountID)
	if status != http.StatusCreated {
		t.Fatalf("create session: %d", status)
	}
	rsync := func(args ...string) (time.Duration, error, string) {
		_, tk, status := gatewayConnect(t, gatewayURL, operatorToken, sess.ID)
		if status != http.StatusOK {
			t.Fatalf("connect: %d", status)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		started := time.Now()
		out, err := withTicketContext(ctx, t, tk, "", "rsync", append([]string{"-e", sshOpts}, args...)...)
		return time.Since(started), err, out
	}
	before := peakRSS(t, proxyPID)

	took, err, out := rsync("-a", src+"/", "operator@127.0.0.1:"+dst)
	if err != nil {
		t.Fatalf("push: %v\n%s", err, out)
	}
	t.Logf("push: %d bytes in %s (%.0f MB/s)", size, took.Round(time.Millisecond), float64(size)/took.Seconds()/1e6)
	got, err := exec.Command("docker", "exec", containerID, "sha256sum", dst+"large.bin").CombinedOutput()
	if err != nil || !strings.HasPrefix(string(got), want) {
		t.Fatalf("on the target: %s (%v), want sha256 %s", got, err, want)
	}

	back := filepath.Join(dir, "down")
	took, err, out = rsync("-a", "operator@127.0.0.1:"+dst, back+"/")
	if err != nil {
		t.Fatalf("pull: %v\n%s", err, out)
	}
	t.Logf("pull: %d bytes in %s (%.0f MB/s)", size, took.Round(time.Millisecond), float64(size)/took.Seconds()/1e6)
	pulled, err := os.Open(filepath.Join(back, "large.bin"))
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	_, err = io.Copy(h, pulled)
	pulled.Close()
	if err != nil || hex.EncodeToString(h.Sum(nil)) != want {
		t.Fatalf("pulled back: sha256 %x (%v), want %s", h.Sum(nil), err, want)
	}

	after := peakRSS(t, proxyPID)
	t.Logf("the proxy's peak resident memory: %d MiB before, %d MiB after %d MiB each way", before>>20, after>>20, size>>20)
	const allowed = 64 << 20
	if after-before > allowed {
		t.Fatalf("the proxy's peak memory grew by %d MiB for a %d MiB file: it buffers instead of streaming", (after-before)>>20, size>>20)
	}

	var all string
	waitUntil(t, 10*time.Second, "both transfers' ends", func() bool {
		status, _, page := gatewayGetRecording(t, gatewayURL, auditorToken, sess.ID, "?pageSize=200")
		all = strings.Join(page.commands(), "\n")
		return status == http.StatusOK && strings.Count(all, " ended: exit 0, ") == 2
	})
	for _, re := range []string{
		`rsync upload to "/home/app/large/" ended: exit 0, [^,]+, stream (\d+) bytes client to target`,
		`rsync download from "/home/app/large/" ended: exit 0, [^,]+, stream \d+ bytes client to target, (\d+) bytes target to client`,
	} {
		m := regexp.MustCompile(re).FindStringSubmatch(all)
		if m == nil {
			t.Fatalf("the recording lacks %s:\n%s", re, all)
		}
		if n, _ := strconv.ParseInt(m[1], 10, 64); n < size {
			t.Fatalf("the recording says %d bytes of stream for a %d-byte file:\n%s", n, size, all)
		}
	}
}
