// ADR-0235 on real processes: the services of one machine listen on Unix sockets, under the same
// mutual TLS, and open no TCP port of their own. The SSH Proxy still listens on a port as well,
// which is how the Session Broker is told to reach it until the ADR's second pull request.
package integration_test

import (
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

// start runs service where INTERNAL_LISTEN says, on its socket when extraEnv does not say, and
// returns once its own healthcheck, given no port, says it is up.
func (h *socketHost) start(t *testing.T, bin, service string, extraEnv ...string) *mtlsProc {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(h.path(service)), 0o750); err != nil {
		t.Fatal(err)
	}
	env := append(append(buildEnv(h.root), "INTERNAL_LISTEN="+h.address(service)), h.p.env(service, extraEnv...)...)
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
		sshProxy   = "127.0.0.1:20622" // its internal API
		sshPort    = "20623"
	)
	audit, authz, authn := "AUDIT_URL="+h.address(mtls.AuditService), "AUTHORIZATION_URL="+h.address(mtls.Authorization), "AUTHENTICATION_URL="+h.address(mtls.Authentication)
	vault, workflow, broker := "VAULT_URL="+h.address(mtls.PasswordVault), "WORKFLOW_SERVICE_URL="+h.address(mtls.WorkflowService), "SESSION_BROKER_URL="+h.address(mtls.SessionBroker)

	before := tcpPorts(t)
	services := map[string]*mtlsProc{
		mtls.AuditService:    h.start(t, auditBin, mtls.AuditService),
		mtls.Authorization:   h.start(t, build("services/access/authorization/cmd/authorization"), mtls.Authorization, audit, authn),
		mtls.PasswordVault:   h.start(t, build("services/vault/password-vault/cmd/password-vault"), mtls.PasswordVault, "SKIP_DEMO_SEED=1", authz, audit),
		mtls.Authentication:  h.start(t, build("services/access/authentication/cmd/authentication"), mtls.Authentication, "SKIP_DEMO_SEED=1", audit),
		mtls.WorkflowService: h.start(t, build("services/access/workflow-service/cmd/workflow-service"), mtls.WorkflowService, authn, authz, audit),
		mtls.CommandRecorder: h.start(t, build("services/recording-audit/command-recorder/cmd/command-recorder"), mtls.CommandRecorder, authz, audit),
		mtls.SessionBroker: h.start(t, build("services/access/session-broker/cmd/session-broker"), mtls.SessionBroker,
			authz, vault, audit, workflow, authn, "SSH_PROXY_URL=https://"+sshProxy),
	}
	h.start(t, build("services/proxy/ssh-proxy/cmd/ssh-proxy"), mtls.SSHProxy, vault, audit, "RECORDER_URL="+h.address(mtls.CommandRecorder),
		"RECORDING_POLICY=required", "SSH_PORT="+sshPort, "INTERNAL_LISTEN="+h.address(mtls.SSHProxy)+",tcp://"+sshProxy)
	startService(t, h.root, gatewayBin, "20621", h.p.env(mtls.APIGateway, authn, broker, vault, authz, audit, workflow,
		"COMMAND_RECORDER_URL="+h.address(mtls.CommandRecorder))...)
	if ports := opened(before, tcpPorts(t)); !slices.Equal(ports, []string{"20621", "20622", sshPort}) {
		t.Errorf("only the Gateway and the SSH Proxy were given ports, and these are open: %v", ports)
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
