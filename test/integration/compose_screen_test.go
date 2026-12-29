// ADR-0071 on the real installation: the images, the networks and the secrets of
// deploy/docker-compose, with its profiles recording and rdp-vnc. screen_flow_test.go proves the
// behaviours on processes; this one proves that what an administrator deploys can do it.
//
// The target stays on the host, where the test can ask it what it received. The Video Recorder uses
// a local key, through an override: Transit and its renewal are proved by transit_flow_test.go, and
// a deployment without one refuses to start.
package integration_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestCompose_AVNCSessionOnTheRealStackWithItsProfiles(t *testing.T) {
	if os.Getenv("COMPOSE_TEST") == "" {
		t.Skip("COMPOSE_TEST not set — skipping the docker-compose test (it builds and starts the whole stack)")
	}
	root := repoRoot(t)
	dir := t.TempDir()
	// A new installation: init.sh has drawn the recording credentials with the others.
	envFile := filepath.Join(dir, ".env")
	// Named (ADR-0239): the object store, too, is looked for in the installation's own trust domain.
	if out, err := exec.Command("sh", filepath.Join(root, "deploy/docker-compose/init.sh"), "--name", "compose-screen", "--gateway-port", "18981", "--ssh-port", "18923", envFile).CombinedOutput(); err != nil {
		t.Fatalf("init.sh: %v\n%s", err, out)
	}
	// The takeover (ADR-0206), turned on as docs/administration/session-takeover.md says.
	settings, err := os.OpenFile(envFile, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintf(settings, "SESSION_TAKEOVER_ENABLED=true\nWEB_TAKEOVER_ATTACH_STORE=redis\nMFA_REQUIRED_ROLES=takeover-admin\nMFA_SECRET_KEY_HEX=%s\n", strings.Repeat("a7", 32)); err != nil {
		t.Fatal(err)
	}
	if err := settings.Close(); err != nil {
		t.Fatal(err)
	}

	const secret = "the-vault-secret-of-the-target"
	target := newFakeRFBTarget(t, "vnc-target.test", secret, fakeRFBBehavior{listen: "0.0.0.0:0"})
	_, targetPort, err := net.SplitHostPort(target.address)
	if err != nil {
		t.Fatal(err)
	}
	// The service runs as an unprivileged user: a bind-mounted secret keeps the mode of its file.
	caFile := filepath.Join(dir, "screen-target-ca.pem")
	if err := os.WriteFile(caFile, target.certPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	override := filepath.Join(dir, "override.yml")
	if err := os.WriteFile(override, []byte("services:\n  video-recorder:\n    environment:\n      VIDEO_RECORDER_KMS_KEY_HEX: "+strings.Repeat("cd", 32)+"\n      TRANSIT_TOKEN_FILE: \"\"\n      TRANSIT_CA_FILE: \"\"\n  api-gateway:\n    environment:\n      CLIENT_LOGIN_BURST: \"20\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	const project, gatewayPort, sshPort = "obcompose-screen", "18981", "18923"
	compose := func(args ...string) *exec.Cmd {
		cmd := exec.Command("docker", append([]string{"compose", "-f", filepath.Join(root, "deploy/docker-compose/docker-compose.yml"), "-f", override,
			"--env-file", envFile, "-p", project,
			"--profile", "recording", "--profile", "rdp-vnc"}, args...)...)
		cmd.Env = append(os.Environ(), "OB_GATEWAY_PORT="+gatewayPort, "OB_SSH_PORT="+sshPort, "SCREEN_TARGET_CA_FILE="+caFile)
		return cmd
	}
	run := func(t *testing.T, stdin string, args ...string) string {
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
	run(t, "", "up", "-d", "--build", "--wait", "--wait-timeout", "240")
	gatewayURL := "http://127.0.0.1:" + gatewayPort
	waitUntil(t, 60*time.Second, "the Gateway to answer", func() bool {
		resp, err := http.Get(gatewayURL + "/healthz")
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	})

	// From a container, the host is the gateway of its network.
	raw, err := exec.Command("docker", "network", "inspect", project+"_internal", "--format", "{{(index .IPAM.Config 0).Gateway}}").CombinedOutput()
	if err != nil {
		t.Fatalf("docker network inspect: %v\n%s", err, raw)
	}
	targetAddress := net.JoinHostPort(strings.TrimSpace(string(raw)), targetPort)

	t.Run("the object store's configuration job runs again, with its one capability", func(t *testing.T) {
		run(t, "", "run", "--rm", "seaweedfs-config")
	})

	t.Run("neither the screen proxy nor the object store is published", func(t *testing.T) {
		for _, service := range []string{"rdp-vnc-proxy", "video-recorder", "seaweedfs"} {
			if ports := strings.TrimSpace(run(t, "", "ps", "--format", "{{.Publishers}}", service)); strings.Contains(ports, "127.0.0.1") || strings.Contains(ports, "0.0.0.0") {
				t.Fatalf("%s is published: %s", service, ports)
			}
		}
	})

	// ADR-0187: the master, volume and filer of SeaweedFS take no credential — whoever reaches them
	// deletes every recording — so they listen on its loopback only; S3 alone is on the network, and
	// the Video Recorder's identity reads, writes and lists its bucket but neither makes nor deletes
	// one. Probed from a container on the internal network, with the recorder's S3 credentials.
	t.Run("the object store answers only S3 on the network, and the recorder's identity makes and deletes no bucket", func(t *testing.T) {
		raw, err := os.ReadFile(envFile)
		if err != nil {
			t.Fatal(err)
		}
		var accessKey, secretKey string
		for _, line := range strings.Split(string(raw), "\n") {
			if v, ok := strings.CutPrefix(line, "VIDEO_RECORDER_S3_ACCESS_KEY="); ok {
				accessKey = strings.TrimSpace(v)
			}
			if v, ok := strings.CutPrefix(line, "VIDEO_RECORDER_S3_SECRET_KEY="); ok {
				secretKey = strings.TrimSpace(v)
			}
		}
		if accessKey == "" || secretKey == "" {
			t.Fatal("init.sh drew no S3 credentials for the Video Recorder")
		}
		const probe = `
for p in 9333 19333 8080 18080 8888 18888; do
  curl -s -o /dev/null -m 3 "http://seaweedfs:$p/"; echo "port$p $?"
done
curl -s -o /dev/null -m 3 -k "https://seaweedfs:8333/"; echo "s3port $?"
s3() { curl -s -o /dev/null -w '%{http_code}' -m 5 --aws-sigv4 "aws:amz:us-east-1:s3" --user "$AK:$SK" \
  --cacert /pki/ca.pem --cert /pki/cert.pem --key /pki/key.pem "$@"; }
echo "head-own $(s3 -I https://seaweedfs:8333/openbastion-recordings)"
echo "make-other $(s3 -X PUT https://seaweedfs:8333/ob-intruder)"
echo "delete-own $(s3 -X DELETE https://seaweedfs:8333/openbastion-recordings)"
echo "head-own-after $(s3 -I https://seaweedfs:8333/openbastion-recordings)"
`
		out := run(t, "", "run", "--rm", "--no-deps", "-T", "-e", "AK="+accessKey, "-e", "SK="+secretKey,
			"--entrypoint", "sh", "seaweedfs", "-c", probe)
		got := map[string]string{}
		for _, line := range strings.Split(out, "\n") {
			if f := strings.Fields(line); len(f) == 2 {
				got[f[0]] = f[1]
			}
		}
		// curl's 7: the connection was refused — nothing listens there for the network.
		for _, port := range []string{"9333", "19333", "8080", "18080", "8888", "18888"} {
			if got["port"+port] != "7" {
				t.Errorf("SeaweedFS port %s from the network: curl exit %q, want 7 (refused)\n%s", port, got["port"+port], out)
			}
		}
		if c := got["s3port"]; c == "" || c == "7" {
			t.Errorf("S3 itself is not reachable (curl exit %q): the probe proves nothing\n%s", c, out)
		}
		want := map[string]string{"head-own": "200", "make-other": "403", "delete-own": "403", "head-own-after": "200"}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("%s: %q, want %s\n%s", k, got[k], v, out)
			}
		}
	})

	cliUser := func(name, password, roles string) {
		t.Helper()
		out := run(t, password+"\n", "run", "--rm", "-T", "cli", "user", "create",
			"-authn", "unix:///run/openbastion/authentication/internal.sock", "-username", name, "-roles", roles)
		if !strings.Contains(out, "user "+name+" created") {
			t.Fatalf("cli user create %s: %s", name, out)
		}
	}
	cliUser("root-admin", "root-pw-123456", "platform-admin,vault-admin")
	cliUser("operator", "op-password-123", "screen-ops")
	cliUser("auditor", "aud-password-123", "session-auditor")
	adminToken, status := gatewayLogin(t, gatewayURL, "root-admin", "root-pw-123456")
	if status != http.StatusOK {
		t.Fatalf("admin login: %d", status)
	}
	operatorToken, _ := gatewayLogin(t, gatewayURL, "operator", "op-password-123")
	auditorToken, _ := gatewayLogin(t, gatewayURL, "auditor", "aud-password-123")
	for _, pol := range []struct{ name, role, resource string }{
		{"vault-admins", "vault-admin", "vault:account-admin:*"},
		{"operators", "screen-ops", "vault:account:*"},
		{"auditors", "session-auditor", "recording:session:*"},
		{"journal", "session-auditor", "audit:journal:all"},
		{"takeover", "takeover-admin", "session-takeover:account:acc_screen"},
	} {
		// This installation has a second factor, and its administrator none: they could create no allow (ADR-0232).
		sql := fmt.Sprintf("INSERT INTO policies (id, name, role, resource_pattern, action_pattern, effect) VALUES ('%[1]s', '%[1]s', '%[2]s', '%[3]s', '*', 'allow')", pol.name, pol.role, pol.resource)
		if out, err := compose("exec", "-T", "postgres", "psql", "-U", "openbastion", "-d", "authorization", "-v", "ON_ERROR_STOP=1", "-c", sql).CombinedOutput(); err != nil {
			t.Fatalf("policy %s: %v %s", pol.name, err, out)
		}
	}

	api := screenAPI{t: t, url: gatewayURL}
	const account = "acc_screen"
	if status, body := api.call(adminToken, http.MethodPost, "/vault/accounts", map[string]any{
		"id": account, "name": account, "username": "operator", "targetHost": targetAddress, "protocol": "vnc", "rotationPolicy": "manual", "initialSecret": []byte(secret),
	}); status != http.StatusCreated {
		t.Fatalf("onboarding: %d %s", status, body)
	}
	pin := target.pin()
	if status, body := api.call(adminToken, http.MethodPut, "/vault/accounts/"+account+"/tls-pin", map[string]any{"tlsCertificateSha256": pin.fingerprint, "targetDomain": pin.domain}); status != http.StatusOK {
		t.Fatalf("pinning: %d %s", status, body)
	}
	status, body := api.call(operatorToken, http.MethodPost, "/sessions", map[string]any{"targetAccountId": account, "protocol": "vnc", "justification": "ADR-0071", "durationMinutes": 10})
	if status != http.StatusCreated {
		t.Fatalf("session: %d %s", status, body)
	}
	session := jsonField(t, body, "id")

	attach := api.connect(operatorToken, session)
	conn := dialScreen(t, gatewayURL, attach)
	defer conn.Close(websocket.StatusNormalClosure, "")
	if hello := readScreen(t, conn); hello.kind != 2 || hello.helloProtocol != 2 || hello.helloSession != session {
		t.Fatalf("first message: %+v", hello)
	}
	first := readFrame(t, conn)
	if _, err := png.Decode(bytes.NewReader(first.png)); err != nil {
		t.Fatalf("the frame is not a PNG: %v", err)
	}
	if got := target.lastPassword(); got != secret {
		t.Fatalf("the target received %q", got)
	}

	writeScreen(t, conn, inputKey(0x61, true))
	writeScreen(t, conn, inputKey(0x61, false))
	waitUntil(t, 10*time.Second, "the key to reach the target", func() bool { return target.sawKey(0x61) })

	// ADR-0206: an administrator types in the operator's session, with their consent, through the shared
	// registry of the stack's Redis. The image's interfaces carry the controls of it.
	t.Run("an administrator takes the session over and gives it back", func(t *testing.T) {
		if !servesTakeoverControls(t, gatewayURL) {
			t.Fatal("the image was built without the takeover's controls")
		}
		cliUser("helper", "helper-password-123", "takeover-admin")
		b := &takeoverBench{account: account, protocol: "vnc", target: takeoverTarget{keys: target.keySequence}, rdpScreenStack: &rdpScreenStack{
			gatewayURL: gatewayURL, haGatewayURL: gatewayURL, api: api, haAPI: api, stepUpToken: operatorToken, auditorToken: auditorToken}}
		admin := &takeoverAdmin{}
		admin.token, admin.secret, admin.step = enrollSecondFactor(t, gatewayURL, "helper", "helper-password-123", func() string {
			out := run(t, "", "run", "--rm", "-T", "cli", "mfa", "enrollment-code", "-authn", "unix:///run/openbastion/authentication/internal.sock", "-local", "helper")
			code := enrollmentCodeIn.FindStringSubmatch(out)
			if code == nil {
				t.Fatalf("no enrollment code: %s", out)
			}
			return code[1]
		})
		// The account has not been opened to it yet: having the right is not enough.
		if status, body := api.in(t).call(admin.token, http.MethodPost, "/sessions/"+session+"/takeover-step-up", nil); status != http.StatusForbidden {
			t.Fatalf("takeover on an account that does not allow it: %d %s", status, body)
		}
		if status, body := api.in(t).call(adminToken, http.MethodPut, "/vault/accounts/"+account+"/shadow-policy",
			map[string]any{"enabled": true, "consentRequired": true, "defaultDurationMinutes": 5, "takeoverMaxMinutes": 5}); status != http.StatusOK {
			t.Fatalf("policy of the account: %d %s", status, body)
		}
		request := b.approved(t, admin, session, "shared", 5)
		ticket, status, body := b.ticket(t, admin, session, request)
		if status != http.StatusCreated {
			t.Fatalf("attach: %d %s", status, body)
		}
		screen := b.dial(t, ticket)
		screen.opened(t)
		screen.key(t, 0x7a)
		b.reached(t, "the administrator", 0x7a)
		if status, body := api.in(t).call(operatorToken, http.MethodPost, "/sessions/"+session+"/takeover-requests/"+request+"/restore", map[string]any{}); status != http.StatusOK {
			t.Fatalf("the operator takes the control back: %d %s", status, body)
		}
		screen.waitClosed(t, 10*time.Second, "after the restitution")
		writeScreen(t, conn, inputKey(0x62, true))
		writeScreen(t, conn, inputKey(0x62, false))
		b.reached(t, "the operator", 0x62)
		for _, action := range []string{"session.takeover_requested", "session.takeover_started"} {
			if n := b.audited(t, action, session); n != 1 {
				t.Errorf("%s: %d event(s), want 1", action, n)
			}
		}
		b.endedOnce(t, session)
	})

	target.change()
	if status, body := api.call(operatorToken, http.MethodDelete, "/sessions/"+session, nil); status/100 != 2 {
		t.Fatalf("terminate: %d %s", status, body)
	}
	if end := readUntilEnd(t, conn); end.endText != "session_revoked" {
		t.Fatalf("END = %q, want session_revoked", end.endText)
	}
	waitUntil(t, 10*time.Second, "the target connection to be cut", func() bool { return target.openConnections() == 0 })

	t.Run("what the operator saw is what an auditor replays, sealed in the real object store", func(t *testing.T) {
		var segment struct {
			Complete bool `json:"complete"`
			Frames   []struct {
				FrameData string `json:"frameData"`
			} `json:"frames"`
		}
		var last string
		waitUntil(t, 20*time.Second, "the segment to be readable", func() bool {
			status, raw := api.in(t).call(auditorToken, http.MethodGet, "/sessions/"+session+"/recording/video/segments/1", nil)
			last = raw
			return status == http.StatusOK && json.Unmarshal([]byte(raw), &segment) == nil && len(segment.Frames) > 0
		})
		replayed, err := base64.StdEncoding.DecodeString(segment.Frames[0].FrameData)
		if err != nil {
			t.Fatalf("%v: %s", err, last)
		}
		if !bytes.Equal(replayed, first.png) {
			t.Fatalf("replayed %d bytes differ from the %d shown", len(replayed), len(first.png))
		}
		if !segment.Complete {
			t.Fatal("the recording of an ended session is not sealed")
		}
	})

	t.Run("the audit chain verifies, by the CLI", func(t *testing.T) {
		out := run(t, "", "run", "--rm", "-T", "cli", "audit", "verify-chain", "-audit", "unix:///run/openbastion/audit-service/internal.sock")
		if !strings.Contains(out, "the audit chain verifies") {
			t.Fatalf("cli audit verify-chain: %s", out)
		}
	})

	t.Run("with the recorder stopped, the stack refuses before the target is contacted", func(t *testing.T) {
		api := api.in(t)
		status, body := api.call(operatorToken, http.MethodPost, "/sessions", map[string]any{"targetAccountId": account, "protocol": "vnc", "justification": "ADR-0071", "durationMinutes": 10})
		if status != http.StatusCreated {
			t.Fatalf("session: %d %s", status, body)
		}
		id := jsonField(t, body, "id")
		before := target.connections()
		run(t, "", "stop", "video-recorder")
		if status, body := api.call(operatorToken, http.MethodPost, "/sessions/"+id+"/connect", nil); status != http.StatusServiceUnavailable {
			t.Fatalf("connect without a recorder: %d %s", status, body)
		}
		if target.connections() != before {
			t.Fatal("the target was contacted without a recorder")
		}
	})

	t.Run("no secret of the target is in any log of the stack", func(t *testing.T) {
		if logs := run(t, "", "logs", "--no-color"); strings.Contains(logs, secret) {
			t.Fatal("the target's secret is in the logs of the stack")
		}
	})
}

// enrollmentCodeIn is the code of `openbastion-cli mfa enrollment-code`, printed once.
var enrollmentCodeIn = regexp.MustCompile(`\(shown once\):\n(\S+)`)

// servesTakeoverControls reads the scripts of the Admin UI and the User Portal, as a browser would.
// Both have the controls, or neither.
func servesTakeoverControls(t *testing.T, gatewayURL string) bool {
	t.Helper()
	get := func(path string) string {
		resp, err := http.Get(gatewayURL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: %d %v", path, resp.StatusCode, err)
		}
		return string(raw)
	}
	has := map[string]bool{}
	for app, control := range map[string]string{"/ui/": "/takeover-step-up", "/portal/": "data-takeover-status"} {
		scripts := regexp.MustCompile(`src="([^"]+\.js)"`).FindAllStringSubmatch(get(app), -1)
		if len(scripts) == 0 {
			t.Fatalf("%s loads no script", app)
		}
		for _, script := range scripts {
			has[app] = has[app] || strings.Contains(get(script[1]), control)
		}
	}
	if has["/ui/"] != has["/portal/"] {
		t.Fatalf("one interface has the takeover's controls and not the other: %v", has)
	}
	return has["/ui/"]
}

// ADR-0206: nothing of the takeover is on in an installation that did not ask for it, one setting turns
// on the interfaces, the Broker and the proxy together, and an installation older than its Redis
// secrets still starts.
func TestCompose_TheTakeoverIsOffUnlessAsked(t *testing.T) {
	if os.Getenv("COMPOSE_TEST") == "" {
		t.Skip("COMPOSE_TEST not set — skipping the docker-compose test")
	}
	root := repoRoot(t)
	envFile := filepath.Join(t.TempDir(), ".env")
	if out, err := exec.Command("sh", filepath.Join(root, "deploy/docker-compose/init.sh"), envFile).CombinedOutput(); err != nil {
		t.Fatalf("init.sh: %v\n%s", err, out)
	}
	drawn, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	older := regexp.MustCompile(`(?m)^TAKEOVER_.*\n`).ReplaceAllString(string(drawn), "")
	if older == string(drawn) {
		t.Fatal("init.sh drew no secret for the takeover")
	}
	for name, c := range map[string]struct{ env, enabled, store string }{
		"a new installation":           {string(drawn), "false", "disabled"},
		"one older than the takeover":  {older, "false", "disabled"},
		"one that asks for a takeover": {string(drawn) + "SESSION_TAKEOVER_ENABLED=true\nWEB_TAKEOVER_ATTACH_STORE=redis\n", "true", "redis"},
	} {
		if err := os.WriteFile(envFile, []byte(c.env), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("docker", "compose", "-f", filepath.Join(root, "deploy/docker-compose/docker-compose.yml"), "--env-file", envFile,
			"--profile", "recording", "--profile", "rdp-vnc", "config", "--format", "json")
		var stderr strings.Builder
		cmd.Stderr = &stderr
		raw, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s: docker compose config: %v\n%s", name, err, stderr.String())
		}
		var config struct {
			Services map[string]struct {
				Environment map[string]any
				Build       struct{ Args map[string]any }
			}
		}
		if err := json.Unmarshal(raw, &config); err != nil {
			t.Fatal(err)
		}
		s := config.Services
		for what, got := range map[string]any{
			"the Broker":     s["session-broker"].Environment["SESSION_TAKEOVER_ENABLED"],
			"the proxy":      s["rdp-vnc-proxy"].Environment["RDPVNC_TAKEOVER_ENABLED"],
			"the interfaces": s["authentication"].Build.Args["VITE_SESSION_TAKEOVER_ENABLED"],
		} {
			if got != c.enabled {
				t.Errorf("%s: %s: %v, want %s", name, what, got, c.enabled)
			}
		}
		if got := s["api-gateway"].Environment["WEB_TAKEOVER_ATTACH_STORE"]; got != c.store {
			t.Errorf("%s: the Gateway's registry: %v, want %s", name, got, c.store)
		}
	}
}
