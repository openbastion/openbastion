// ADR-0235 on real processes: the services of one machine meet on Unix sockets, under the same
// mutual TLS, and open no TCP port but the ones people use: the Gateway's and the SSH Proxy's.
package integration_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/mtls"
)

// socketHost is one machine whose services meet in a directory.
type socketHost struct {
	root, dir string
	p         *testPKI
}

func newSocketHost(t *testing.T) *socketHost {
	t.Helper()
	// Not t.TempDir: the path of a socket holds 107 bytes at most.
	dir, err := os.MkdirTemp("", "ob")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return &socketHost{root: repoRoot(t), dir: dir, p: newTestPKI(t)}
}

func (h *socketHost) path(service string) string {
	return filepath.Join(h.dir, service, "internal.sock")
}
func (h *socketHost) address(service string) string { return "unix://" + h.path(service) }

// start runs service, told where the sockets of its machine are and not where to listen, and returns
// once its own healthcheck, told nothing more, says it is up.
func (h *socketHost) start(t *testing.T, bin, service string, extraEnv ...string) *mtlsProc {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(h.path(service)), 0o750); err != nil {
		t.Fatal(err)
	}
	env := append(append(buildEnv(h.root), "INTERNAL_SOCKET_DIR="+h.dir), h.p.env(service, extraEnv...)...)
	cmd := exec.Command(bin)
	cmd.Env = env
	out := &syncBuffer{}
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", service, err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	var last string
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		probe := exec.Command(bin, "probe", "--path", "/healthz")
		probe.Env = env
		said, err := probe.CombinedOutput()
		if err == nil {
			return &mtlsProc{runningService: &runningService{cmd: cmd}, out: out}
		}
		last = string(said)
	}
	t.Fatalf("%s did not become healthy on its socket: %s\noutput so far:\n%s", service, last, out.String())
	return nil
}

// tcpPorts is the ports this test's user listens on, as the kernel has them. Not those of one
// process: the services hide their open files, the test's user included.
func tcpPorts(t *testing.T) map[string]bool {
	t.Helper()
	ports := map[string]bool{}
	for _, table := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		raw, err := os.ReadFile(table)
		if table == "/proc/net/tcp6" && os.IsNotExist(err) {
			continue // a kernel with no IPv6
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(raw), "\n") {
			const listening = "0A"
			c := strings.Fields(line)
			if len(c) < 8 || c[3] != listening || c[7] != strconv.Itoa(os.Getuid()) {
				continue
			}
			port, err := strconv.ParseUint(c[1][strings.LastIndex(c[1], ":")+1:], 16, 16)
			if err != nil {
				t.Fatalf("%s: %q: %v", table, line, err)
			}
			ports[strconv.FormatUint(port, 10)] = true
		}
	}
	return ports
}

// opened is the ports of after that before does not have, in order.
func opened(before, after map[string]bool) []string {
	var ports []string
	for port := range after {
		if !before[port] {
			ports = append(ports, port)
		}
	}
	slices.Sort(ports)
	return ports
}

func TestSockets_ASessionAcrossRealProcessesWithoutTheirPorts(t *testing.T) {
	h := newSocketHost(t)
	build := func(pkg string) string { return buildBinary(t, h.root, "./"+pkg, filepath.Base(pkg)+"-socket") }
	auditBin := build("services/recording-audit/audit-service/cmd/audit-service")
	gatewayBin := build("services/access/api-gateway/cmd/api-gateway")
	cliBin := build("cli/openbastion-cli")
	const (
		gatewayURL = "http://127.0.0.1:20621"
		sshPort    = "20623"
	)
	before := tcpPorts(t)
	services := map[string]*mtlsProc{}
	for _, service := range []struct {
		name, pkg string
		env       []string
	}{ // none is told where another is: they meet on their sockets by default
		{mtls.AuditService, "services/recording-audit/audit-service", nil},
		{mtls.Authorization, "services/access/authorization", nil},
		{mtls.PasswordVault, "services/vault/password-vault", []string{"SKIP_DEMO_SEED=1"}},
		{mtls.Authentication, "services/access/authentication", []string{"SKIP_DEMO_SEED=1"}},
		{mtls.WorkflowService, "services/access/workflow-service", nil},
		{mtls.CommandRecorder, "services/recording-audit/command-recorder", nil},
		{mtls.SessionBroker, "services/access/session-broker", nil},
		{mtls.SSHProxy, "services/proxy/ssh-proxy", []string{"RECORDING_POLICY=required", "SSH_PORT=" + sshPort, "RECORDER_URL=" + h.address(mtls.CommandRecorder)}},
	} {
		bin := auditBin
		if service.name != mtls.AuditService {
			bin = build(service.pkg + "/cmd/" + filepath.Base(service.pkg))
		}
		services[service.name] = h.start(t, bin, service.name, service.env...)
	}
	proxy := services[mtls.SSHProxy]
	startService(t, h.root, gatewayBin, "20621", h.p.env(mtls.APIGateway, "INTERNAL_SOCKET_DIR="+h.dir,
		"WEB_SSH_TERMINAL_ENABLED=true", "WEB_SSH_TERMINAL_STORE=memory", "OPENBASTION_ENV=test")...)
	if ports := opened(before, tcpPorts(t)); !slices.Equal(ports, []string{"20621", sshPort}) {
		t.Errorf("only the Gateway and the SSH Proxy have a port, for people, and these are open: %v", ports)
	}

	// The operator's tool takes the same addresses.
	cli := func(stdin string, args ...string) string {
		t.Helper()
		cmd := exec.Command(cliBin, args...)
		cmd.Env = append(buildEnv(h.root), h.p.env(mtls.AdminCLI)...)
		cmd.Stdin = strings.NewReader(stdin)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("openbastion-cli %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}
	for user, roles := range map[string]string{"root-admin": "platform-admin,vault-admin", "operator": "dba", "auditor": "session-auditor"} {
		cli(user+"-password\n", "user", "create", "-authn", h.address(mtls.Authentication), "-username", user, "-roles", roles)
	}
	login := func(user string) string {
		t.Helper()
		token, status := gatewayLogin(t, gatewayURL, user, user+"-password")
		if status != http.StatusOK {
			t.Fatalf("login of %s: %d", user, status)
		}
		return token
	}
	admin, operator, auditor := login("root-admin"), login("operator"), login("auditor")

	// One session, from its rights to its recording: every service calls the others on the way.
	const account = "acc_socket"
	for role, resource := range map[string]string{"vault-admin": "vault:account-admin:*", "dba": "vault:account:" + account, "session-auditor": "recording:session:*"} {
		if status := gatewayCreatePolicy(t, gatewayURL, admin, role, role, resource, "allow", ""); status != http.StatusCreated {
			t.Fatalf("policy of %s: %d", role, status)
		}
	}
	if status := gatewayOnboardAccount(t, gatewayURL, admin, account, "socket-account", "root", startInteractiveTargetSSHServer(t, "socket-target-secret"), "socket-target-secret"); status != http.StatusCreated {
		t.Fatalf("onboarding: %d", status)
	}
	session, status := gatewayCreateSession(t, gatewayURL, operator, "", nil, account)
	if status != http.StatusCreated {
		t.Fatalf("session: %d", status)
	}
	_, ticket, status := gatewayConnect(t, gatewayURL, operator, session.ID)
	if status != http.StatusOK {
		t.Fatalf("connect: %d", status)
	}
	shell := openShell(t, "127.0.0.1:"+sshPort, ticket)
	fmt.Fprint(shell.stdin, "whoami\r")
	shell.waitFor("out:whoami")
	waitUntil(t, 5*time.Second, "the command in the recording", func() bool {
		_, raw, _ := gatewayGetRecording(t, gatewayURL, auditor, session.ID, "")
		return strings.Contains(string(raw), "whoami")
	})

	// The same account in the browser: the Broker sends the Gateway to the SSH Proxy's socket.
	inBrowser, status := gatewayCreateSession(t, gatewayURL, operator, "", nil, account)
	if status != http.StatusCreated {
		t.Fatalf("session in the browser: %d", status)
	}
	attach := screenAPI{t: t, url: gatewayURL}.connectWith(operator, inBrowser.ID, map[string]string{"transport": "web_terminal"})
	terminal, err := tryDialAttached(gatewayURL, attach, "openbastion.terminal.v1")
	if err != nil {
		t.Fatalf("terminal in the browser: %v\n%s", err, proxy.out.String())
	}
	defer terminal.CloseNow()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	seen := ""
	for typed := false; !strings.Contains(seen, "out:whoami"); {
		_, data, err := terminal.Read(ctx)
		if err != nil {
			t.Fatalf("terminal in the browser: %v after %q\n%s", err, seen, proxy.out.String())
		}
		if seen += string(data); !typed && strings.Contains(seen, `"type":"attached"`) {
			typed = true
			if err := terminal.Write(ctx, websocket.MessageBinary, []byte("whoami\r")); err != nil {
				t.Fatal(err)
			}
		}
	}

	// A command that waits for another person: the SSH Proxy asks the Broker (ADR-0228 (c)).
	const reviewed = "acc_socket_review"
	bash, home := startBashTargetSSHServer(t, "socket-bash-secret")
	if status := gatewayOnboardAccount(t, gatewayURL, admin, reviewed, "socket-review", "root", bash, "socket-bash-secret"); status != http.StatusCreated {
		t.Fatalf("onboarding of the reviewed account: %d", status)
	}
	for role, resource := range map[string]string{"dba": "vault:account:" + reviewed, "session-auditor": "command-review:account:" + reviewed} {
		if status := gatewayCreatePolicy(t, gatewayURL, admin, role+"-review", role, resource, "allow", ""); status != http.StatusCreated {
			t.Fatalf("policy of %s: %d", role, status)
		}
	}
	if code, _, answer := rawRequest(t, http.MethodPut, gatewayURL+"/vault/accounts/"+reviewed+"/command-policy", admin,
		`{"commandPolicy":{"rules":[{"command":"touch","outcome":"review"}],"otherwise":"allow"}}`); code != http.StatusOK {
		t.Fatalf("a policy with a review: %d %s", code, answer)
	}
	held, status := gatewayCreateSession(t, gatewayURL, operator, "", nil, reviewed)
	if status != http.StatusCreated {
		t.Fatalf("reviewed session: %d", status)
	}
	if _, ticket, status = gatewayConnect(t, gatewayURL, operator, held.ID); status != http.StatusOK {
		t.Fatalf("connect to the reviewed account: %d", status)
	}
	bashShell := openShell(t, "127.0.0.1:"+sshPort, ticket)
	bashShell.waitFor("ready> ")
	fmt.Fprint(bashShell.stdin, "touch approved\r")
	var waiting struct{ Items []struct{ ID string } }
	waitUntil(t, 10*time.Second, "the command to wait for its review\n"+proxy.out.String(), func() bool {
		code, _, raw := rawRequest(t, http.MethodGet, gatewayURL+"/command-reviews", auditor, "")
		return code == http.StatusOK && json.Unmarshal([]byte(raw), &waiting) == nil && len(waiting.Items) == 1
	})
	if code, _, raw := rawRequest(t, http.MethodPost, gatewayURL+"/command-reviews/"+waiting.Items[0].ID+"/approve", auditor, `{"revision":1}`); code != http.StatusOK {
		t.Fatalf("approval: %d %s", code, raw)
	}
	waitUntil(t, 10*time.Second, "the approved command to run", func() bool {
		_, err := os.Stat(filepath.Join(home, "approved"))
		return err == nil
	})

	if status, body := gatewayJSONRequest(t, gatewayURL, http.MethodGet, "/approval-hierarchy", admin, nil, nil); status == http.StatusBadGateway || status == http.StatusServiceUnavailable {
		t.Errorf("the Workflow Service through the Gateway: %d %s", status, body)
	}
	cli("", "audit", "verify-chain", "-audit", h.address(mtls.AuditService))

	t.Run("a killed service takes its socket back, a second instance does not", func(t *testing.T) {
		first := services[mtls.AuditService]
		out := runUntilExit(t, h.root, auditBin, h.p.env(mtls.AuditService, "INTERNAL_LISTEN="+h.address(mtls.AuditService))...)
		if !strings.Contains(out, "another running instance") {
			t.Errorf("the second instance does not say why it stopped:\n%s", out)
		}
		_ = first.cmd.Process.Kill()
		_ = first.cmd.Wait()
		if _, err := os.Lstat(h.path(mtls.AuditService)); err != nil {
			t.Fatalf("a killed process is expected to leave its socket: %v", err)
		}
		if _, status := gatewayLogin(t, gatewayURL, "operator", "operator-password"); status == http.StatusOK {
			t.Error("a login with the audit down")
		}
		h.start(t, auditBin, mtls.AuditService)
		login("operator")
	})
}

// The same machine for a screen: the Gateway reaches the RDP/VNC Proxy where that proxy says it is,
// and both reach the Video Recorder's gRPC, through sockets.
func TestScreenFlow_VNCAcrossRealProcessesWithoutTheirPorts(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set: the Video Recorder needs PostgreSQL")
	}
	h := newSocketHost(t)
	build := func(pkg string) string {
		return buildBinary(t, h.root, "./services/"+pkg+"/cmd/"+filepath.Base(pkg), filepath.Base(pkg)+"-screen-socket")
	}
	const gatewayURL, secret = "http://127.0.0.1:20626", "VNC-Socket-42"
	target := newFakeRFBTarget(t, "vnc-target.test", secret)
	rootsFile := filepath.Join(t.TempDir(), "roots.pem")
	if err := os.WriteFile(rootsFile, target.certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	store := newFakeObjectStore(t)
	before := tcpPorts(t)
	services := map[string]*mtlsProc{
		mtls.AuditService:   h.start(t, build("recording-audit/audit-service"), mtls.AuditService),
		mtls.Authorization:  h.start(t, build("access/authorization"), mtls.Authorization),
		mtls.PasswordVault:  h.start(t, build("vault/password-vault"), mtls.PasswordVault, "SKIP_DEMO_SEED=1"),
		mtls.Authentication: h.start(t, build("access/authentication"), mtls.Authentication, "SKIP_DEMO_SEED=1"),
		mtls.VideoRecorder: h.start(t, build("recording-audit/video-recorder"), mtls.VideoRecorder,
			"DATABASE_URL="+dsn, "VIDEO_RECORDER_KMS_KEY_HEX="+strings.Repeat("ab", 32), "S3_ENDPOINT="+store.URL, "S3_BUCKET=screens",
			"S3_ACCESS_KEY=test", "S3_SECRET_KEY=test-secret", "S3_ALLOW_HTTP=true", "S3_CREATE_BUCKET=true"),
		mtls.RDPVNCProxy:   h.start(t, build("proxy/rdp-vnc-proxy"), mtls.RDPVNCProxy, "TARGET_TLS_ROOTS_FILE="+rootsFile),
		mtls.SessionBroker: h.start(t, build("access/session-broker"), mtls.SessionBroker),
	}
	gateway := startService(t, h.root, build("access/api-gateway"), "20626", h.p.env(mtls.APIGateway, "INTERNAL_SOCKET_DIR="+h.dir)...)
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("proxy:\n%s\nrecorder:\n%s\ngateway:\n%s", services[mtls.RDPVNCProxy].out, services[mtls.VideoRecorder].out, gateway.out)
		}
	})
	if ports := opened(before, tcpPorts(t)); !slices.Equal(ports, []string{"20626"}) {
		t.Errorf("only the Gateway has a port, and these are open: %v", ports)
	}

	authnPeer, err := h.p.runtime(t, mtls.AdminCLI).Upstream(mtls.Authentication, h.address(mtls.Authentication))
	if err != nil {
		t.Fatal(err)
	}
	tokens := map[string]string{}
	for user, role := range map[string]string{"socket-admin": "platform-admin,vault-admin", "socket-operator": "screen-ops", "socket-auditor": "session-auditor"} {
		mtlsCreateUser(t, authnPeer.Client, authnPeer.BaseURL, user, user+"-password", strings.Split(role, ","))
		token, status := gatewayLogin(t, gatewayURL, user, user+"-password")
		if status != http.StatusOK {
			t.Fatalf("login of %s: %d", user, status)
		}
		tokens[user] = token
	}
	const account = "screen_socket"
	for role, resource := range map[string]string{"vault-admin": "vault:account-admin:*", "screen-ops": "vault:account:" + account, "session-auditor": "recording:session:*"} {
		if status := gatewayCreatePolicy(t, gatewayURL, tokens["socket-admin"], "socket-"+role, role, resource, "allow", ""); status != http.StatusCreated {
			t.Fatalf("policy of %s: %d", role, status)
		}
	}
	api := screenAPI{t: t, url: gatewayURL}
	for _, step := range []struct {
		method, path string
		body         map[string]any
		want         int
	}{
		{http.MethodPost, "/vault/accounts", map[string]any{"id": account, "name": account, "username": "operator", "targetHost": target.address,
			"protocol": "vnc", "rotationPolicy": "manual", "initialSecret": []byte(secret)}, http.StatusCreated},
		{http.MethodPut, "/vault/accounts/" + account + "/tls-pin", map[string]any{"tlsCertificateSha256": target.pin().fingerprint, "targetDomain": target.pin().domain}, http.StatusOK},
	} {
		if status, raw := api.call(tokens["socket-admin"], step.method, step.path, step.body); status != step.want {
			t.Fatalf("%s: %d %s", step.path, status, raw)
		}
	}
	status, raw := api.call(tokens["socket-operator"], http.MethodPost, "/sessions", map[string]any{"targetAccountId": account, "protocol": "vnc", "justification": "ADR-0235", "durationMinutes": 10})
	if status != http.StatusCreated {
		t.Fatalf("session: %d %s", status, raw)
	}
	session := jsonField(t, raw, "id")
	attach := api.connect(tokens["socket-operator"], session)
	if strings.Contains(attach.body, h.dir) {
		t.Errorf("the browser is told of a socket: %s", attach.body)
	}
	conn := dialScreen(t, gatewayURL, attach)
	defer conn.CloseNow()
	first := readFrame(t, conn)
	writeScreen(t, conn, inputKey(0x61, true))
	waitUntil(t, 5*time.Second, "the key to reach the target", func() bool { return target.sawKey(0x61) })
	if status, raw := api.call(tokens["socket-operator"], http.MethodDelete, "/sessions/"+session, nil); status/100 != 2 {
		t.Fatalf("terminate: %d %s", status, raw)
	}
	if end := readUntilEnd(t, conn); end.endText != "session_revoked" {
		t.Errorf("the screen ended with %q", end.endText)
	}

	// Written by the proxy and read by the Gateway, both over gRPC.
	var segment struct {
		Frames []struct {
			FrameData string `json:"frameData"`
		} `json:"frames"`
	}
	waitUntil(t, 10*time.Second, "the recording to be readable", func() bool {
		status, raw := api.call(tokens["socket-auditor"], http.MethodGet, "/sessions/"+session+"/recording/video/segments/1", nil)
		return status == http.StatusOK && json.Unmarshal([]byte(raw), &segment) == nil && len(segment.Frames) > 0
	})
	if replayed, err := base64.StdEncoding.DecodeString(segment.Frames[0].FrameData); err != nil || !bytes.Equal(replayed, first.png) {
		t.Errorf("the first frame replayed is not the one shown (%v)", err)
	}
}

// What a service asked for a socket will not do instead: start on a port, or without mutual TLS.
func TestSockets_AServiceRefusesToStartRatherThanOpenAPort(t *testing.T) {
	h := newSocketHost(t)
	bin := buildBinary(t, h.root, "./services/recording-audit/audit-service/cmd/audit-service", "audit-service-socket-refusals")
	dir := filepath.Dir(h.path(mtls.AuditService))
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	socket := "INTERNAL_LISTEN=" + h.address(mtls.AuditService)
	for name, c := range map[string]struct {
		env  []string
		want string
	}{
		"a socket and PORT":         {h.p.env(mtls.AuditService, socket, "PORT=20624"), "INTERNAL_LISTEN and PORT are both set"},
		"a socket and no TLS":       {[]string{"INTERNAL_TLS=disabled", socket}, "mutual TLS only"},
		"an unknown scheme":         {h.p.env(mtls.AuditService, "INTERNAL_LISTEN=fd://"), "must begin with unix:// or tcp://"},
		"a directory not made":      {h.p.env(mtls.AuditService, "INTERNAL_LISTEN=unix://"+h.dir+"/absent/internal.sock"), "must exist"},
		"one address of two is bad": {h.p.env(mtls.AuditService, "INTERNAL_LISTEN=tcp://127.0.0.1:20624,unix://"+h.dir+"/absent/internal.sock"), "must exist"},
	} {
		if out := runUntilExit(t, h.root, bin, c.env...); !strings.Contains(out, c.want) {
			t.Errorf("%s: want %q in\n%s", name, c.want, out)
		}
	}
	if _, err := os.Lstat(h.path(mtls.AuditService)); err == nil {
		t.Error("a refused start left a socket")
	}

	// A peer that cannot be reached that way is said at the start, not at the first request.
	authz := buildBinary(t, h.root, "./services/access/authorization/cmd/authorization", "authorization-socket-refusals")
	for name, address := range map[string]string{"a relative path": "unix://run/audit.sock", "an unknown scheme": "ssh://audit-service"} {
		if out := runUntilExit(t, h.root, authz, h.p.env(mtls.Authorization, "PORT=20625", "AUDIT_URL="+address)...); !strings.Contains(out, address) {
			t.Errorf("%s: the refusal does not name %s:\n%s", name, address, out)
		}
	}
}
