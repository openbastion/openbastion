package integration_test

// The MVP's third exit criterion (docs/roadmap.md §2) — a reproducible docker-compose deployment —
// as a test (ADR-0033). It builds the real image, starts the real stack (eight services
// under mutual TLS, one database per service), creates the first users with the CLI, and goes
// through the journey on the published ports only: policies, an account, a session, an SSH
// connection through the proxy, the commands read back by an auditor, the audit chain
// verified. Then the claims that make it a deployment and not a demo: the target's secret is
// in no log of the stack, and after a restart everything is still there.
//
// It needs Docker and minutes: it runs only with COMPOSE_TEST=1.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCompose_TheMVPJourneyOnARealDockerComposeStack(t *testing.T) {
	if os.Getenv("COMPOSE_TEST") == "" {
		t.Skip("COMPOSE_TEST not set — skipping the docker-compose test (it builds and starts the whole stack)")
	}
	root := repoRoot(t)
	envFile := filepath.Join(t.TempDir(), ".env")
	// The installation of one client, with its own trust domain and its name in each database (ADR-0239).
	// The other Compose tests start one without a name, as before.
	init := exec.Command("sh", filepath.Join(root, "deploy/docker-compose/init.sh"), "--name", "compose-test", "--gateway-port", "18980", "--ssh-port", "18922", envFile)
	if out, err := init.CombinedOutput(); err != nil {
		t.Fatalf("init.sh: %v\n%s", err, out)
	}
	if out, err := exec.Command("sh", filepath.Join(root, "deploy/docker-compose/init.sh"), envFile).CombinedOutput(); err == nil ||
		!strings.Contains(string(out), "refusing to overwrite") {
		t.Fatalf("init.sh over an existing file: %v\n%s", err, out)
	}
	secrets := readEnvFile(t, envFile)

	const gatewayPort, sshPort = "18980", "18922"
	compose := func(args ...string) *exec.Cmd {
		cmd := exec.Command("docker", append([]string{"compose", "-f", filepath.Join(root, "deploy/docker-compose/docker-compose.yml"),
			"--env-file", envFile, "-p", "obcompose-test", "--profile", "demo"}, args...)...)
		cmd.Env = append(os.Environ(), "OB_GATEWAY_PORT="+gatewayPort, "OB_SSH_PORT="+sshPort)
		return cmd
	}
	run := func(stdin string, args ...string) string {
		t.Helper()
		cmd := compose(args...)
		cmd.Stdin = strings.NewReader(stdin)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("docker compose %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}
	t.Cleanup(func() {
		if t.Failed() {
			out, _ := compose("logs", "--no-color", "--tail", "40").CombinedOutput()
			t.Logf("stack logs:\n%s", out)
		}
		_, _ = compose("--profile", "cli", "down", "-v", "--remove-orphans").CombinedOutput()
	})
	run("", "up", "-d", "--build", "--wait", "--wait-timeout", "180")
	gatewayURL := "http://127.0.0.1:" + gatewayPort
	waitUntil(t, 60*time.Second, "the Gateway to answer", func() bool {
		resp, err := http.Get(gatewayURL + "/healthz")
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	})

	t.Run("the Admin UI is served by the Gateway, under its strict policy", func(t *testing.T) {
		resp, err := http.Get(gatewayURL + "/ui/")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `src="/ui/assets/`) {
			t.Fatalf("/ui/: %d %.200s", resp.StatusCode, body)
		}
		if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self';") || strings.Contains(csp, "unsafe") {
			t.Fatalf("/ui/ policy: %q", csp)
		}
		if resp.Header.Get("Referrer-Policy") != "no-referrer" {
			t.Fatal("/ui/ without Referrer-Policy: no-referrer")
		}
	})

	t.Run("the User Portal is served by the Gateway, under the same strict policy", func(t *testing.T) {
		resp, err := http.Get(gatewayURL + "/portal/")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `src="/portal/assets/`) || strings.Contains(string(body), `/ui/assets/`) {
			t.Fatalf("/portal/: %d %.200s", resp.StatusCode, body)
		}
		if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self';") || strings.Contains(csp, "unsafe") {
			t.Fatalf("/portal/ policy: %q", csp)
		}
		if resp.Header.Get("Referrer-Policy") != "no-referrer" || resp.Header.Get("X-Frame-Options") != "DENY" {
			t.Fatal("/portal/ without Referrer-Policy: no-referrer or X-Frame-Options: DENY")
		}
	})

	// ADR-0206: this installation did not ask for the takeover, so no interface offers it.
	t.Run("the interfaces are built without the takeover's controls", func(t *testing.T) {
		if servesTakeoverControls(t, gatewayURL) {
			t.Fatal("the takeover's controls are in an image that did not ask for them")
		}
	})

	t.Run("only the Gateway and the SSH proxy are published", func(t *testing.T) {
		out := run("", "ps", "-a", "--format", "{{.Service}}{{range .Publishers}} {{.URL}}:{{.PublishedPort}}{{end}}")
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			fields := strings.Fields(line)
			for _, pub := range fields[1:] {
				if strings.HasSuffix(pub, ":0") {
					continue // exposed to the internal network, not published
				}
				want := map[string]string{"api-gateway": "127.0.0.1:" + gatewayPort, "ssh-proxy": "127.0.0.1:" + sshPort}[fields[0]]
				if pub != want {
					t.Fatalf("%s publishes %s; only the Gateway and the SSH proxy publish, on 127.0.0.1", fields[0], pub)
				}
			}
		}
	})

	// ADR-0235: from a container of the same network, the services answer on no port. The two public
	// ones prove that the probe sees an open port.
	t.Run("no internal service has a port open on the network", func(t *testing.T) {
		out := run("", "run", "--rm", "--no-deps", "-T", "--entrypoint", "bash", "postgres", "-c", `
for host in api-gateway ssh-proxy authentication authorization password-vault audit-service command-recorder workflow-service session-broker; do
  getent hosts "$host" >/dev/null || echo "unknown $host"
  for port in 2222 $(seq 8080 8092); do
    (exec 3<>"/dev/tcp/$host/$port") 2>/dev/null && echo "open $host:$port"
  done
done; true`)
		var got []string
		for _, line := range strings.Split(out, "\n") {
			if strings.HasPrefix(line, "open ") || strings.HasPrefix(line, "unknown ") {
				got = append(got, strings.TrimSpace(line))
			}
		}
		if want := []string{"open api-gateway:8080", "open ssh-proxy:2222"}; !slices.Equal(got, want) {
			t.Fatalf("on the internal network: %q, want %q", got, want)
		}
	})

	t.Run("each service holds its own key and the authority's certificate, never the authority's key", func(t *testing.T) {
		out := run("", "run", "--rm", "--no-deps", "-T", "--entrypoint", "sh", "-v", "obcompose-test_pki:/look:ro", "pki",
			"-c", "cd /look && find . -type f | sort")
		want := ""
		for _, svc := range []string{"admin-cli", "agent-control", "api-gateway", "audit-service", "authentication", "authorization", "command-recorder", "database-proxy", "host-telemetry", "kubernetes-proxy", "password-vault", "postgres", "rdp-vnc-proxy", "recording-provisioner", "redis", "seaweedfs", "session-broker", "ssh-proxy", "video-recorder", "workflow-service"} {
			want += "./" + svc + "/ca.pem\n./" + svc + "/cert.pem\n./" + svc + "/key.pem\n"
			if svc == "session-broker" {
				// ADR-0116: the HMAC key of the session metadata, the Broker's alone, drawn once.
				want += "./session-broker/session-metadata.key\n"
			}
		}
		if got := out[strings.Index(out, "./"):]; got != want {
			t.Fatalf("the volume mounted by the services holds:\n%s\nwant exactly each service's own three files:\n%s", got, want)
		}
	})

	t.Run("a service's role cannot open another service's database", func(t *testing.T) {
		psql := func(role, password, db string) error {
			cmd := compose("exec", "-T", "-e", "PGPASSWORD="+password, "postgres", "psql", "-h", "127.0.0.1", "-U", role, "-d", db, "-c", "SELECT 1")
			return cmd.Run()
		}
		if err := psql("session_broker", secrets["PG_PASSWORD_SESSION_BROKER"], "session_broker"); err != nil {
			t.Fatalf("the Broker's role cannot open its own database: %v", err)
		}
		// Among them the Audit Service's, which holds the heads of the session metadata (ADR-0116 §3):
		// the Broker's role can neither read nor move them.
		for _, db := range []string{"authentication", "password_vault", "audit_service", "command_recorder", "authorization"} {
			if err := psql("session_broker", secrets["PG_PASSWORD_SESSION_BROKER"], db); err == nil {
				t.Fatalf("the Broker's role opens the %s database", db)
			}
		}
	})

	// ADR-0189: every service reaches PostgreSQL over TLS, the server verified by name; the network
	// takes nothing else.
	t.Run("every service speaks to PostgreSQL over TLS, and a connection without it is refused", func(t *testing.T) {
		out := strings.TrimSpace(run("", "exec", "-T", "postgres", "psql", "-U", "openbastion", "-d", "postgres", "-Atc",
			"SELECT count(*) FILTER (WHERE s.ssl AND s.version = 'TLSv1.3') || ':' || count(*) FILTER (WHERE NOT s.ssl) "+
				"FROM pg_stat_activity a JOIN pg_stat_ssl s USING (pid) WHERE a.client_addr IS NOT NULL AND a.usename <> 'openbastion'"))
		var tls, clear int
		if _, err := fmt.Sscanf(out, "%d:%d", &tls, &clear); err != nil {
			t.Fatalf("pg_stat_ssl: %q: %v", out, err)
		}
		if clear != 0 || tls == 0 {
			t.Fatalf("service connections: %d over TLS 1.3, %d in clear — want all over TLS 1.3", tls, clear)
		}
		// From another container on the network: without TLS, refused before any password; with TLS
		// but an authority PostgreSQL's certificate does not chain to, refused by the client.
		probe := `
psql "host=postgres dbname=session_broker user=session_broker sslmode=disable" -c "SELECT 1" 2>&1; echo "clear $?"
PGPASSWORD="$PW" psql "host=postgres dbname=session_broker user=session_broker sslmode=verify-full sslrootcert=/pki/ca.pem" -Atc "SELECT ssl FROM pg_stat_ssl WHERE pid = pg_backend_pid()" 2>&1; echo "verified $?"
`
		got := run("", "run", "--rm", "--no-deps", "-T", "-e", "PW="+secrets["PG_PASSWORD_SESSION_BROKER"],
			"--entrypoint", "sh", "postgres", "-c", probe)
		if !strings.Contains(got, "no encryption") || !strings.Contains(got, "clear 2") {
			t.Errorf("a connection without TLS was not refused by pg_hba:\n%s", got)
		}
		if !strings.Contains(got, "t\nverified 0") {
			t.Errorf("a verified TLS connection failed:\n%s", got)
		}

		// The pki job renews the certificates at every `up`, but PostgreSQL reads its own only at
		// start and on SIGHUP: postgres-start.sh sends it once the files have changed and stayed the same
		// for a check (60 s). Without that, the server would keep the old certificate until it expired, and
		// every service, verifying it, would lose its database.
		served := func() (string, string) {
			out := run("", "run", "--rm", "--no-deps", "-T", "--entrypoint", "sh", "postgres", "-c",
				`openssl x509 -noout -serial -in /pki/cert.pem; openssl s_client -starttls postgres -connect postgres:5432 </dev/null 2>/dev/null | openssl x509 -noout -serial`)
			lines := strings.Split(strings.TrimSpace(out), "\n")
			if len(lines) < 2 || !strings.HasPrefix(lines[len(lines)-2], "serial=") {
				t.Fatalf("reading the certificate on disk and the one PostgreSQL serves:\n%s", out)
			}
			return lines[len(lines)-2], lines[len(lines)-1]
		}
		onDisk, before := served()
		if onDisk != before {
			t.Fatalf("PostgreSQL serves %s, the certificate on disk is %s", before, onDisk)
		}
		run("", "run", "--rm", "--no-deps", "-T", "pki")
		waitUntil(t, 200*time.Second, "PostgreSQL to serve its renewed certificate", func() bool {
			onDisk, now := served()
			return onDisk != before && now == onDisk
		})
		got = run("", "run", "--rm", "--no-deps", "-T", "-e", "PW="+secrets["PG_PASSWORD_SESSION_BROKER"],
			"--entrypoint", "sh", "postgres", "-c", probe)
		if !strings.Contains(got, "t\nverified 0") {
			t.Errorf("a verified TLS connection failed after the renewal:\n%s", got)
		}
	})

	t.Run("there is no demonstration account", func(t *testing.T) {
		if _, status := gatewayLogin(t, gatewayURL, "demo-dba", "demo-password"); status == http.StatusOK {
			t.Fatal("demo-dba / demo-password logs in")
		}
	})

	// The first users exist only through the CLI, under the admin-cli identity.
	cliUser := func(name, password, roles string) {
		t.Helper()
		out := run(password+"\n", "run", "--rm", "-T", "cli", "user", "create",
			"-authn", "unix:///run/openbastion/authentication/internal.sock", "-username", name, "-roles", roles)
		if !strings.Contains(out, "user "+name+" created") {
			t.Fatalf("cli user create %s: %s", name, out)
		}
	}
	cliUser("root-admin", "root-pw-123456", "platform-admin,vault-admin")
	cliUser("operator", "op-password-123", "dba")
	cliUser("auditor", "aud-password-123", "session-auditor")

	adminToken, status := gatewayLogin(t, gatewayURL, "root-admin", "root-pw-123456")
	if status != http.StatusOK {
		t.Fatalf("admin login: %d", status)
	}
	const accountID = "acc_compose"
	for _, pol := range []struct{ name, role, resource string }{
		{"vault-admins", "vault-admin", "vault:account-admin:*"},
		{"dba-on-target", "dba", "vault:account:" + accountID},
		{"auditors", "session-auditor", "recording:session:*"},
	} {
		if status := gatewayCreatePolicy(t, gatewayURL, adminToken, pol.name, pol.role, pol.resource, "allow", "ignored"); status != http.StatusCreated {
			t.Fatalf("policy %s: %d", pol.name, status)
		}
	}
	targetSecret := secrets["DEMO_TARGET_PASSWORD"]
	// The target's host key, read where an administrator reads it — out of band, here the
	// target's own log — and pinned at onboarding (ADR-0039).
	var demoHostKey string
	for _, line := range strings.Split(run("", "logs", "--no-color", "demo-ssh-target"), "\n") {
		if _, k, ok := strings.Cut(line, "demo-ssh-target host key: "); ok {
			demoHostKey = strings.TrimSpace(k)
		}
	}
	if demoHostKey == "" {
		t.Fatal("the demonstration target printed no host key")
	}
	if status := gatewayOnboardAccountWith(t, gatewayURL, adminToken, map[string]any{
		"id": accountID, "name": "compose-account", "username": "root", "targetHost": "demo-ssh-target:2022",
		"protocol": "ssh", "rotationPolicy": "manual", "initialSecret": []byte(targetSecret), "hostKey": demoHostKey,
	}); status != http.StatusCreated {
		t.Fatalf("onboarding: %d", status)
	}
	operatorToken, _ := gatewayLogin(t, gatewayURL, "operator", "op-password-123")
	auditorToken, _ := gatewayLogin(t, gatewayURL, "auditor", "aud-password-123")
	sess, status := gatewayCreateSession(t, gatewayURL, operatorToken, "someone-else", []string{"platform-admin"}, accountID)
	if status != http.StatusCreated {
		t.Fatalf("create session: %d", status)
	}
	_, ticket, status := gatewayConnect(t, gatewayURL, operatorToken, sess.ID)
	if status != http.StatusOK {
		t.Fatalf("connect: %d", status)
	}
	sh := openShell(t, "127.0.0.1:"+sshPort, ticket)
	fmt.Fprint(sh.stdin, "whoami\r")
	sh.waitFor("out:whoami")
	fmt.Fprint(sh.stdin, "id\r")
	sh.waitFor("out:id")

	readBack := func(t *testing.T) {
		t.Helper()
		var page recordingPage
		waitUntil(t, 10*time.Second, "the recording to be readable", func() bool {
			status, _, pg := gatewayGetRecording(t, gatewayURL, auditorToken, sess.ID, "")
			page = pg
			return status == http.StatusOK && pg.TotalEntries >= 2
		})
		if got := page.commands(); len(got) != 2 || got[0] != "whoami" || got[1] != "id" {
			t.Fatalf("recorded commands: %q", got)
		}
	}
	verifyChain := func(t *testing.T) {
		t.Helper()
		out := run("", "run", "--rm", "-T", "cli", "audit", "verify-chain", "-audit", "unix:///run/openbastion/audit-service/internal.sock")
		if !strings.Contains(out, "the audit chain verifies") {
			t.Fatalf("cli audit verify-chain: %s", out)
		}
	}

	t.Run("an auditor reads back what the operator typed, with the published ports only", readBack)
	t.Run("the audit chain verifies, by the CLI", verifyChain)

	t.Run("no secret is in any log of the stack", func(t *testing.T) {
		logs := run("", "logs", "--no-color")
		if !strings.Contains(logs, "api-gateway listening") || !strings.Contains(logs, "internal mTLS on as session-broker") {
			t.Fatalf("the logs read are not the stack's: nothing below would mean anything")
		}
		for _, name := range []string{"DEMO_TARGET_PASSWORD", "TOKEN_SIGNING_KEY_HEX", "VAULT_KMS_KEY_HEX", "RECORDER_KMS_KEY_HEX",
			"AUDIT_CHAIN_KEY_HEX", "PG_PASSWORD_SESSION_BROKER", "PG_SUPERUSER_PASSWORD"} {
			if v := secrets[name]; v == "" || strings.Contains(logs, v) {
				t.Fatalf("%s is in the logs of the stack (or was not drawn)", name)
			}
		}
		for _, pw := range []string{"root-pw-123456", "op-password-123", ticket} {
			if strings.Contains(logs, pw) {
				t.Fatalf("a password or the ticket is in the logs of the stack")
			}
		}
	})

	// The trail as the Audit Service's own database holds it.
	auditActions := func(t *testing.T) string {
		t.Helper()
		out, err := compose("exec", "-T", "-e", "PGPASSWORD="+secrets["PG_PASSWORD_AUDIT_SERVICE"], "postgres",
			"psql", "-h", "127.0.0.1", "-U", "audit_service", "-d", "audit_service", "-tAc",
			"SELECT string_agg(action, ',' ORDER BY seq) FROM audit_events").Output()
		if err != nil {
			t.Fatalf("reading the audit events: %v", err)
		}
		return strings.TrimSpace(string(out))
	}

	// The SSH proxy and the Vault each write the address policy they started with (ADR-0222), when
	// the Audit Service first answers them: their place in the trail is not fixed. Nor is that of the
	// bootstrap policy, sent once the Audit Service takes it (ADR-0225): the policies are counted.
	withoutPolicies := func(trail string) (rest string, policies map[string]int) {
		policies = map[string]int{}
		var kept []string
		for _, action := range strings.Split(trail, ",") {
			if strings.HasSuffix(action, ".target_policy_loaded") || action == "authz.policy_created" {
				policies[action]++
				continue
			}
			kept = append(kept, action)
		}
		return strings.Join(kept, ","), policies
	}

	t.Run("after a restart of the whole stack, everything is still there", func(t *testing.T) {
		before := auditActions(t)
		// Since ADR-0064 the logins are in it too: the refused one first, then the administrator's,
		// the operator's and the auditor's. ADR-0229: the three accounts the CLI created come between the
		// refusal and those logins. ADR-0242: the account the administrator creates is written before it exists.
		// ADR-0116 attests the session metadata after creation.
		// ADR-0218: the command and video recording manifests are externally
		// checkpointed before the recording can be read. Keep their position in
		// the ordered trail explicit rather than treating them as incidental events.
		wantBefore := "auth.login_refused,auth.user_created,auth.user_created,auth.user_created,auth.login,vault.account_created,auth.login,auth.login,session.create,session.metadata_attested,session.connect,recording.checkpoint,recording.checkpoint,recording.read"
		rest, policies := withoutPolicies(before)
		if rest != wantBefore {
			t.Fatalf("the trail before the restart: %q, want %q (two durable recording checkpoints before the read)", rest, wantBefore)
		}
		if len(policies) != 3 || policies["proxy.target_policy_loaded"] != 1 || policies["vault.target_policy_loaded"] != 1 || policies["authz.policy_created"] != 4 {
			t.Fatalf("the policies in the trail: %v, want the proxy's and the Vault's address policies, once each, and four access policies: the bootstrap's and the administrator's three", policies)
		}
		since := time.Now().UTC().Format(time.RFC3339)
		run("", "restart")
		// Ready means every service has listened again — not a login polled until it works:
		// logins are budgeted per address (ADR-0014), and a polling loop would spend the budget.
		waitUntil(t, 60*time.Second, "every service to listen again after the restart", func() bool {
			logs, _ := compose("logs", "--no-color", "--since", since).CombinedOutput()
			for _, svc := range []string{"authentication", "authorization", "session-broker", "password-vault", "audit-service", "command-recorder", "api-gateway"} {
				if !strings.Contains(string(logs), svc+" listening on") {
					return false
				}
			}
			return true
		})
		var status int
		auditorToken, status = gatewayLogin(t, gatewayURL, "auditor", "aud-password-123")
		if status != http.StatusOK {
			t.Fatalf("the auditor's login after the restart: %d", status)
		}
		readBack(t)
		verifyChain(t)
		// The restart cuts the operator's open connection: the proxy may write its end
		// (session.terminate) before it stops, or not — what was there before must be intact at
		// the head of the trail, and the new read at its end.
		after := auditActions(t)
		if rest, _ := withoutPolicies(after); !strings.HasPrefix(after, before+",") || !strings.HasSuffix(withoutRestartOutage(rest), ",recording.read") {
			t.Fatalf("the trail after the restart: %q, want what was there before, then the new read", after)
		}
		adminToken, _ = gatewayLogin(t, gatewayURL, "root-admin", "root-pw-123456")
		if _, status := gatewayGetAccount(t, gatewayURL, adminToken, accountID); status != http.StatusOK {
			t.Fatalf("the account after the restart: %d", status)
		}
	})
}

// withoutRestartOutage takes one alert of an outage, and the Audit Service's detection of it, off a
// trail. A Broker back before the services it asks about the open session says so (ADR-0223 §7), and
// the detection is appended on its own time, possibly after the new read. One of each at most: a
// second would not be the restart's.
func withoutRestartOutage(trail string) string {
	const alert, detected = "session.reevaluation_unavailable", "session.alert.detected"
	actions := strings.Split(trail, ",")
	at := slices.Index(actions, alert)
	if at < 0 {
		return trail
	}
	actions = slices.Delete(actions, at, at+1)
	if i := slices.Index(actions[at:], detected); i >= 0 {
		actions = slices.Delete(actions, at+i, at+i+1)
	}
	return strings.Join(actions, ",")
}

func TestWithoutRestartOutage(t *testing.T) {
	const outage, detected = "session.reevaluation_unavailable", "session.alert.detected"
	for _, c := range []struct{ trail, want string }{
		{"recording.read,auth.login,recording.read", "recording.read,auth.login,recording.read"},
		{"recording.read," + outage + ",auth.login,recording.read," + detected, "recording.read,auth.login,recording.read"},
		{"recording.read," + outage + "," + detected + ",auth.login,recording.read", "recording.read,auth.login,recording.read"},
		// Neither a detection of something else nor a second outage is hidden.
		{"auth.login,recording.read," + detected, "auth.login,recording.read," + detected},
		{outage + ",recording.read," + outage, "recording.read," + outage},
	} {
		if got := withoutRestartOutage(c.trail); got != c.want {
			t.Errorf("%q: %q, want %q", c.trail, got, c.want)
		}
	}
}

func readEnvFile(t *testing.T, path string) map[string]string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if k, v, ok := strings.Cut(sc.Text(), "="); ok && !strings.HasPrefix(k, "#") {
			out[k] = v
		}
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the env file is not private: %v %v", info.Mode(), err)
	}
	return out
}

func TestComposeRecordingCredentialsUpgradeIsAdditiveAndIdempotent(t *testing.T) {
	root := repoRoot(t)
	dir := t.TempDir()
	baseEnv := filepath.Join(dir, ".env")
	recordingEnv := filepath.Join(dir, ".env.recording")
	original := []byte("# Existing installation\nPG_SUPERUSER_PASSWORD=preserved\n")
	if err := os.WriteFile(baseEnv, original, 0o600); err != nil {
		t.Fatal(err)
	}

	run := func() string {
		t.Helper()
		cmd := exec.Command(filepath.Join(root, "deploy/docker-compose/init-recording.sh"), baseEnv, recordingEnv)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("init-recording.sh: %v\n%s", err, out)
		}
		return string(out)
	}
	firstOutput := run()
	recording := readEnvFile(t, recordingEnv)
	wantKeys := []string{"PG_PASSWORD_VIDEO_RECORDER", "VIDEO_RECORDER_S3_ACCESS_KEY", "VIDEO_RECORDER_S3_SECRET_KEY", "RECORDING_PROVISIONER_S3_ACCESS_KEY", "RECORDING_PROVISIONER_S3_SECRET_KEY"}
	if len(recording) != len(wantKeys) {
		t.Fatalf("recording env has %d values, want %d", len(recording), len(wantKeys))
	}
	for _, key := range wantKeys {
		value := recording[key]
		if len(value) != 64 || strings.Trim(value, "0123456789abcdef") != "" {
			t.Fatalf("%s is not a 64-character lowercase hex value", key)
		}
		if strings.Contains(firstOutput, value) {
			t.Fatalf("init-recording.sh printed the value of %s", key)
		}
	}
	if got, err := os.ReadFile(baseEnv); err != nil || string(got) != string(original) {
		t.Fatalf("the existing env file changed: %v", err)
	}

	before, err := os.ReadFile(recordingEnv)
	if err != nil {
		t.Fatal(err)
	}
	run()
	after, err := os.ReadFile(recordingEnv)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatal("a repeated init changed the recording credentials")
	}

	partialEnv := filepath.Join(dir, ".env.partial")
	if err := os.WriteFile(partialEnv, []byte(string(original)+"PG_PASSWORD_VIDEO_RECORDER=present\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	partialOut := filepath.Join(dir, ".env.partial.recording")
	cmd := exec.Command(filepath.Join(root, "deploy/docker-compose/init-recording.sh"), partialEnv, partialOut)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("a partially configured env should be completed additively: %v\n%s", err, out)
	}
	partial := readEnvFile(t, partialOut)
	if len(partial) != 4 {
		t.Fatalf("partial recording env has %d new values, want 4", len(partial))
	}
	for _, key := range []string{"VIDEO_RECORDER_S3_ACCESS_KEY", "VIDEO_RECORDER_S3_SECRET_KEY", "RECORDING_PROVISIONER_S3_ACCESS_KEY", "RECORDING_PROVISIONER_S3_SECRET_KEY"} {
		if value := partial[key]; len(value) != 64 || strings.Trim(value, "0123456789abcdef") != "" {
			t.Fatalf("%s is not a 64-character lowercase hex value", key)
		}
	}
	partialBase := readEnvFile(t, partialEnv)
	if partialBase["PG_PASSWORD_VIDEO_RECORDER"] != "present" {
		t.Fatal("the existing partial credential was not preserved")
	}
}

func TestComposeRecordingDatabaseUpgradeOnExistingVolume(t *testing.T) {
	if os.Getenv("COMPOSE_TEST") == "" {
		t.Skip("COMPOSE_TEST not set — this test starts an isolated PostgreSQL Compose stack")
	}
	root := repoRoot(t)
	dir := t.TempDir()
	fullEnv := filepath.Join(dir, ".env.full")
	oldEnv := filepath.Join(dir, ".env")
	recordingEnv := filepath.Join(dir, ".env.recording")
	init := exec.Command("sh", filepath.Join(root, "deploy/docker-compose/init.sh"), fullEnv)
	if out, err := init.CombinedOutput(); err != nil {
		t.Fatalf("init.sh: %v\n%s", err, out)
	}
	full, err := os.ReadFile(fullEnv)
	if err != nil {
		t.Fatal(err)
	}
	var old strings.Builder
	for _, line := range strings.Split(string(full), "\n") {
		if strings.HasPrefix(line, "PG_PASSWORD_VIDEO_RECORDER=") ||
			strings.HasPrefix(line, "VIDEO_RECORDER_S3_ACCESS_KEY=") ||
			strings.HasPrefix(line, "VIDEO_RECORDER_S3_SECRET_KEY=") ||
			strings.HasPrefix(line, "RECORDING_PROVISIONER_S3_ACCESS_KEY=") ||
			strings.HasPrefix(line, "RECORDING_PROVISIONER_S3_SECRET_KEY=") {
			continue
		}
		old.WriteString(line + "\n")
	}
	if err := os.WriteFile(oldEnv, []byte(old.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	initRecording := exec.Command(filepath.Join(root, "deploy/docker-compose/init-recording.sh"), oldEnv, recordingEnv)
	if out, err := initRecording.CombinedOutput(); err != nil {
		t.Fatalf("init-recording.sh: %v\n%s", err, out)
	}

	project := fmt.Sprintf("ob-video-db-upgrade-%d", os.Getpid())
	compose := func(recording bool, envFiles []string, args ...string) *exec.Cmd {
		cmdArgs := []string{"compose"}
		for _, path := range envFiles {
			cmdArgs = append(cmdArgs, "--env-file", path)
		}
		cmdArgs = append(cmdArgs, "-f", filepath.Join(root, "deploy/docker-compose/docker-compose.yml"), "-p", project)
		if recording {
			cmdArgs = append(cmdArgs, "--profile", "recording")
		}
		return exec.Command("docker", append(cmdArgs, args...)...)
	}
	t.Cleanup(func() {
		out, err := compose(true, []string{oldEnv, recordingEnv}, "down", "-v", "--remove-orphans").CombinedOutput()
		if err != nil {
			t.Logf("temporary Compose cleanup: %v\n%s", err, out)
		}
	})
	run := func(cmd *exec.Cmd) string {
		t.Helper()
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("docker compose: %v\n%s", err, out)
		}
		return string(out)
	}
	run(compose(false, []string{oldEnv}, "up", "-d", "--wait", "--wait-timeout", "120", "postgres"))
	// ADR-0188: no other container is given the superuser password; PostgreSQL itself makes the
	// Video Recorder's role and database once the recording credentials reach it.
	cfg := run(compose(true, []string{oldEnv, recordingEnv}, "config", "--format", "json"))
	var config struct {
		Services map[string]struct {
			Environment map[string]*string `json:"environment"`
		} `json:"services"`
	}
	if err := json.Unmarshal([]byte(cfg[strings.Index(cfg, "{"):]), &config); err != nil {
		t.Fatalf("compose config: %v", err)
	}
	superuser := ""
	for line := range strings.SplitSeq(string(full), "\n") {
		if v, ok := strings.CutPrefix(line, "PG_SUPERUSER_PASSWORD="); ok {
			superuser = strings.TrimSpace(v)
		}
	}
	if superuser == "" {
		t.Fatal("init.sh drew no superuser password")
	}
	for name, svc := range config.Services {
		for key, v := range svc.Environment {
			if v != nil && *v == superuser && !(name == "postgres" && key == "POSTGRES_PASSWORD") {
				t.Errorf("service %s is given the superuser password (%s)", name, key)
			}
		}
	}
	if _, ok := config.Services["video-recorder-db-init"]; ok {
		t.Error("the superuser bootstrap job is still declared")
	}
	run(compose(true, []string{oldEnv, recordingEnv}, "up", "-d", "--wait", "--wait-timeout", "120", "postgres"))
	got := strings.TrimSpace(run(compose(true, []string{oldEnv, recordingEnv}, "exec", "-T", "postgres", "psql",
		"--no-password", "-U", "openbastion", "-d", "postgres", "-Atc",
		"SELECT (SELECT rolname FROM pg_roles WHERE rolname='video_recorder') || ':' || (SELECT pg_get_userbyid(datdba) FROM pg_database WHERE datname='video_recorder')")))
	if got != "video_recorder:video_recorder" {
		t.Fatalf("upgraded Video Recorder database ownership: got %q", got)
	}
}
