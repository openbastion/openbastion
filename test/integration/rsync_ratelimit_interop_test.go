package integration_test

// The session's throughput, bounded by the proxy, against a real OpenSSH target (ADR-0172,
// increment 3): with SSH_SESSION_MAX_BYTES_PER_SECOND=2 MiB/s, 16 MiB take at least 7 s each way
// (one second's burst, then the rate); the limit is said in the recording before the transfer; a
// revocation still cuts at once; an interactive shell still answers at once. Docker:
// RSYNC_INTEROP=1, `make test-rsync-interop`.

import (
	"crypto/rand"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRsyncInterop_TheProxyBoundsEachSessionsRate(t *testing.T) {
	if os.Getenv("RSYNC_INTEROP") != "1" {
		t.Skip("RSYNC_INTEROP=1 runs rsync against real OpenSSH targets in Docker (make test-rsync-interop)")
	}
	for _, bin := range []string{"docker", "rsync", "ssh"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Fatalf("%s is required: %v", bin, err)
		}
	}
	const rate = 2 << 20 // 2 MiB/s
	root := repoRoot(t)
	bins := map[string]string{}
	for name, pkg := range map[string]string{
		"vault": "./services/vault/password-vault/cmd/password-vault", "audit": "./services/recording-audit/audit-service/cmd/audit-service",
		"authz": "./services/access/authorization/cmd/authorization", "authn": "./services/access/authentication/cmd/authentication",
		"broker": "./services/access/session-broker/cmd/session-broker", "proxy": "./services/proxy/ssh-proxy/cmd/ssh-proxy",
		"recorder": "./services/recording-audit/command-recorder/cmd/command-recorder", "gateway": "./services/access/api-gateway/cmd/api-gateway",
	} {
		bins[name] = buildBinary(t, root, pkg, name+"-172")
	}
	audit := startService(t, root, bins["audit"], "19712")
	vault := startService(t, root, bins["vault"], "19711", "SKIP_DEMO_SEED=1", "AUTHORIZATION_URL=http://127.0.0.1:19713", "AUDIT_URL="+audit.baseURL)
	authz := startService(t, root, bins["authz"], "19713")
	authn := startService(t, root, bins["authn"], "19717", "SKIP_DEMO_SEED=1")
	startService(t, root, bins["recorder"], "19719", "AUTHORIZATION_URL="+authz.baseURL, "AUDIT_URL="+audit.baseURL)
	startServiceWithExtraPort(t, root, bins["proxy"], "19715", "19716", "VAULT_URL="+vault.baseURL, "AUDIT_URL="+audit.baseURL,
		"PROXY_SERVICE_ID=ssh-proxy", "RECORDER_URL=http://127.0.0.1:19719", "RECORDING_POLICY=required",
		fmt.Sprintf("SSH_SESSION_MAX_BYTES_PER_SECOND=%d", rate))
	broker := startService(t, root, bins["broker"], "19714", "AUTHENTICATION_URL="+authn.baseURL, "AUTHORIZATION_URL="+authz.baseURL, "VAULT_URL="+vault.baseURL,
		"AUDIT_URL="+audit.baseURL, "SSH_PROXY_URL=http://127.0.0.1:19715")
	gateway := startService(t, root, bins["gateway"], "19718", "AUTHENTICATION_URL="+authn.baseURL, "SESSION_BROKER_URL="+broker.baseURL,
		"COMMAND_RECORDER_URL=http://127.0.0.1:19719", "VAULT_URL="+vault.baseURL, "AUTHORIZATION_URL="+authz.baseURL,
		"SESSION_ACTION_BURST=50", "SESSION_ACTION_RATE_PER_MINUTE=120")

	authzCreatePolicy(t, authz.baseURL, []string{"platform-admin"}, "vault-admin", "vault:account-admin:*", "allow")
	authzCreatePolicy(t, authz.baseURL, []string{"platform-admin"}, "dba", "vault:account:*", "allow")
	authzCreatePolicy(t, authz.baseURL, []string{"platform-admin"}, "session-auditor", "recording:session:*", "allow")
	authCreateUser(t, authn.baseURL, "operator", "Operator", "op-password-123", []string{"dba"})
	authCreateUser(t, authn.baseURL, "auditor", "Auditor", "aud-password-123", []string{"session-auditor"})
	operatorToken, _ := gatewayLogin(t, gateway.baseURL, "operator", "op-password-123")
	auditorToken, _ := gatewayLogin(t, gateway.baseURL, "auditor", "aud-password-123")

	target := rsyncTargets[0]
	addr, _, _ := startRsyncTarget(t, target.name, target.dockerfile)
	const accountID = "acc_rsync_limited"
	onboardAccountFull(t, vault.baseURL, accountID, "rsync limited", "app", addr, "app-pw", []string{"vault-admin"})
	sshOpts := "ssh -p 19716 " + strings.Join(sshTestOptions, " ")
	newSession := func() string {
		sess, status := gatewayCreateSession(t, gateway.baseURL, operatorToken, "", nil, accountID)
		if status != http.StatusCreated {
			t.Fatalf("create session: %d", status)
		}
		return sess.ID
	}
	ticket := func(sessionID string) string {
		_, tk, status := gatewayConnect(t, gateway.baseURL, operatorToken, sessionID)
		if status != http.StatusOK {
			t.Fatalf("connect: %d", status)
		}
		return tk
	}
	recording := func(sessionID string) string {
		status, _, page := gatewayGetRecording(t, gateway.baseURL, auditorToken, sessionID, "?pageSize=200")
		if status != http.StatusOK {
			return ""
		}
		return strings.Join(page.commands(), "\n")
	}

	const size = 16 << 20
	blob := make([]byte, size) // random: compression does not shorten it
	if _, err := rand.Read(blob); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "up")
	if err := os.MkdirAll(src, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "blob.bin"), blob, 0o600); err != nil {
		t.Fatal(err)
	}
	// At the rate, after one second's burst: (16 - 2) / 2 = 7 s at least.
	minimum := time.Duration(float64(size-rate) / rate * float64(time.Second))

	t.Run("16 MiB each way take at least the rate's time, and the limit is said first", func(t *testing.T) {
		sess := newSession()
		start := time.Now()
		if out, err := withTicket(t, ticket(sess), "", "rsync", "-e", sshOpts, "-a", src+"/", "operator@127.0.0.1:/home/app/limited/"); err != nil {
			t.Fatalf("push: %v\n%s", err, out)
		}
		up := time.Since(start)
		back := filepath.Join(t.TempDir(), "down")
		start = time.Now()
		if out, err := withTicket(t, ticket(sess), "", "rsync", "-e", sshOpts, "-a", "operator@127.0.0.1:/home/app/limited/", back+"/"); err != nil {
			t.Fatalf("pull: %v\n%s", err, out)
		}
		down := time.Since(start)
		t.Logf("16 MiB at 2 MiB/s: pushed in %s, pulled in %s (at least %s each)", up.Round(time.Millisecond), down.Round(time.Millisecond), minimum)
		if up < minimum || down < minimum {
			t.Fatalf("pushed in %s, pulled in %s: faster than the limit allows (%s)", up, down, minimum)
		}
		if up > 3*minimum || down > 3*minimum {
			t.Fatalf("pushed in %s, pulled in %s: far slower than the limit (%s)", up, down, minimum)
		}
		got, _ := os.ReadFile(filepath.Join(back, "blob.bin"))
		if shaHex(got) != shaHex(blob) {
			t.Fatal("the file pulled back is not the file pushed")
		}
		all := recording(sess)
		limit := strings.Index(all, fmt.Sprintf("session rate limit: %d bytes/s each way", rate))
		start1 := strings.Index(all, `rsync upload to "/home/app/limited/" (options `)
		if limit < 0 || start1 < 0 || limit > start1 {
			t.Fatalf("the limit is not said before the transfer:\n%s", all)
		}
	})

	t.Run("under the limit, a revocation still cuts at once", func(t *testing.T) {
		sess := newSession()
		done := make(chan time.Time, 1)
		go func() {
			_, _ = withTicket(t, ticket(sess), "", "rsync", "-e", sshOpts, "-a", src+"/", "operator@127.0.0.1:/home/app/cut/")
			done <- time.Now()
		}()
		time.Sleep(2 * time.Second)
		req, _ := http.NewRequest(http.MethodDelete, gateway.baseURL+"/sessions/"+sess, nil)
		req.Header.Set("Authorization", "Bearer "+operatorToken)
		cutAt := time.Now()
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode/100 != 2 {
			t.Fatalf("terminate: %v %v", err, resp)
		}
		resp.Body.Close()
		select {
		case at := <-done:
			t.Logf("the limited push stopped %s after the termination", at.Sub(cutAt).Round(time.Millisecond))
			if at.Sub(cutAt) > time.Second {
				t.Fatalf("the limited push stopped %s after the termination: the limit delayed the cut", at.Sub(cutAt))
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the limited push went on after the termination")
		}
	})

	t.Run("under the limit, an interactive shell answers at once", func(t *testing.T) {
		sess := newSession()
		start := time.Now()
		out, err := withTicket(t, ticket(sess), "echo rate-limited-shell-$((6*7))\nexit\n", "ssh",
			append(append([]string{}, sshTestOptions...), "-p", "19716", "127.0.0.1")...)
		took := time.Since(start)
		t.Logf("a shell under the limit: %s", took.Round(time.Millisecond))
		if err != nil || !strings.Contains(out, "rate-limited-shell-42") {
			t.Fatalf("the shell under the limit: %v\n%q", err, out)
		}
		if took > 3*time.Second {
			t.Fatalf("a two-line shell took %s under the limit", took)
		}
	})

	// The target's exit status reaches the operator's client, as with sshd: a shell ended by
	// `exit 7` ends ssh with 7, not 255.
	t.Run("the shell's exit status reaches the client", func(t *testing.T) {
		for _, status := range []int{0, 7} {
			sess := newSession()
			_, err := withTicket(t, ticket(sess), fmt.Sprintf("exit %d\n", status), "ssh",
				append(append([]string{}, sshTestOptions...), "-p", "19716", "127.0.0.1")...)
			got := 0
			if exitErr, ok := err.(*exec.ExitError); ok {
				got = exitErr.ExitCode()
			} else if err != nil {
				t.Fatalf("ssh: %v", err)
			}
			if got != status {
				t.Fatalf("the shell ended with exit %d; ssh ended with %d", status, got)
			}
		}
	})
}
