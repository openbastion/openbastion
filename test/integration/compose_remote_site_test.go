package integration_test

// Remote sites on a Docker Compose installation (ADR-0250 d), as deploy/docker-compose/README.md adds them:
// to an installation that exists, from before Agent Control. The site is a Docker network that the stack is
// not on; its agent runs from the same image. COMPOSE_NO_BUILD=1 takes the images that are there.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCompose_ARemoteSiteAddedToAnInstallation(t *testing.T) {
	if os.Getenv("COMPOSE_TEST") == "" {
		t.Skip("COMPOSE_TEST not set — skipping the docker-compose test (it builds and starts the whole stack)")
	}
	root, dir := repoRoot(t), t.TempDir()
	deploy := filepath.Join(root, "deploy/docker-compose")
	script := func(name string, args ...string) {
		t.Helper()
		if out, err := exec.Command("sh", append([]string{filepath.Join(deploy, name)}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
	}
	envFile := filepath.Join(dir, ".env")
	script("init.sh", "--name", "compose-site", "--gateway-port", "18981", "--ssh-port", "18923", envFile)
	raw, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	var old []string // as it was drawn before the remote sites
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.HasPrefix(line, "PG_PASSWORD_AGENT_CONTROL=") {
			old = append(old, line)
		}
	}
	if err := os.WriteFile(envFile, []byte(strings.Join(old, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}

	docker := func(args ...string) string {
		t.Helper()
		out, err := dockerRun(args...)
		if err != nil {
			t.Fatalf("docker %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return strings.TrimSpace(out)
	}
	const project, site, volume, agentDir = "obcompose-site", "obcompose-remote", "obcompose-agent", "/var/lib/openbastion/agent"
	sites := false
	compose := func(args ...string) *exec.Cmd {
		files := []string{"compose", "--env-file", envFile, "-p", project, "-f", filepath.Join(deploy, "docker-compose.yml")}
		if sites {
			files = append(files, "-f", filepath.Join(deploy, "docker-compose.remote-sites.yml"))
		}
		return exec.Command("docker", append(files, args...)...)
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
	up := func() {
		t.Helper()
		args := []string{"up", "-d", "--wait", "--wait-timeout", "180"}
		if os.Getenv("COMPOSE_NO_BUILD") == "" {
			args = append(args, "--build")
		}
		run("", args...)
	}
	t.Cleanup(func() {
		if t.Failed() {
			out, _ := compose("logs", "--no-color", "--tail", "30").CombinedOutput()
			agent, _ := dockerRun("logs", "--tail", "30", volume)
			t.Logf("stack logs:\n%s\nagent:\n%s", out, agent)
		}
		_, _ = dockerRun("rm", "-f", volume, site+"-target")
		_, _ = compose("--profile", "cli", "down", "-v", "--remove-orphans").CombinedOutput()
		_, _ = dockerRun("volume", "rm", volume)
		_, _ = dockerRun("network", "rm", site)
	})

	up()
	const gatewayURL = "http://127.0.0.1:18981"
	for _, u := range [][3]string{{"root-admin", "root-pw-123456", "platform-admin,vault-admin,site-admin"}, {"operator", "op-password-123", "dba"}} {
		run(u[1]+"\n", "run", "--rm", "-T", "cli", "user", "create", "-authn", "unix:///run/openbastion/authentication/internal.sock", "-username", u[0], "-roles", u[2])
	}
	admin, _ := gatewayLogin(t, gatewayURL, "root-admin", "root-pw-123456")
	operator, _ := gatewayLogin(t, gatewayURL, "operator", "op-password-123")
	for _, p := range [][3]string{{"vault-admins", "vault-admin", "vault:account-admin:*"}, {"dba", "dba", "vault:account:*"}, {"sites", "site-admin", "agent-site:*"}} {
		if status := gatewayCreatePolicy(t, gatewayURL, admin, p[0], p[1], p[2], "allow", "ignored"); status != http.StatusCreated {
			t.Fatalf("policy %s: %d", p[0], status)
		}
	}
	api := func(method, path string, body any) (int, string) {
		t.Helper()
		return gatewayJSONRequest(t, gatewayURL, method, path, admin, body, nil)
	}
	if status, answer := api(http.MethodPost, "/sites", map[string]any{"name": "remote"}); status != http.StatusNotImplemented {
		t.Fatalf("a site without Agent Control: %d %s", status, answer)
	}

	// The site, and what the README adds.
	docker("network", "create", site)
	gateway := docker("network", "inspect", "-f", "{{(index .IPAM.Config 0).Gateway}}", site)
	docker("run", "-d", "--name", site+"-target", "--network", site, "--network-alias", "machine.remote.test", "-e", "DEMO_TARGET_PASSWORD=the-secret-of-the-site",
		"--entrypoint", "/usr/local/bin/demo-ssh-target", "openbastion:dev")
	script("init-remote-sites.sh", envFile)
	script("init-remote-sites.sh", envFile) // twice changes nothing
	f, err := os.OpenFile(envFile, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(f, "AGENT_PUBLIC_ENDPOINT=%[1]s:18943\nOB_AGENTS_BIND=%[1]s\nOB_AGENTS_PORT=18943\n", gateway)
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	sites = true
	up()

	waitUntil(t, 30*time.Second, "the Gateway to know the sites", func() bool {
		time.Sleep(time.Second) // each client has a budget of requests (ADR-0014)
		status, _ := api(http.MethodGet, "/sites", nil)
		return status == http.StatusOK
	})
	if status, answer := api(http.MethodPost, "/sites", map[string]any{"name": "remote"}); status != http.StatusCreated {
		t.Fatalf("a site: %d %s", status, answer)
	}
	status, enrolment := api(http.MethodPost, "/sites/remote/agents", map[string]any{"name": "a1"})
	if status != http.StatusCreated {
		t.Fatalf("an agent: %d %s", status, enrolment)
	}
	// The agent, as docs/administration/remote-sites.md runs it in a container.
	enroll := exec.Command("docker", "run", "--rm", "-i", "--network", site, "-v", volume+":"+agentDir, "openbastion:dev", "/usr/local/bin/openbastion-agent", "--dir", agentDir, "enroll")
	enroll.Stdin = strings.NewReader(enrolment)
	if out, err := enroll.CombinedOutput(); err != nil {
		t.Fatalf("enrolling: %v\n%s", err, out)
	}
	list := filepath.Join(dir, "allowed-targets")
	subnet := docker("network", "inspect", "-f", "{{(index .IPAM.Config 0).Subnet}}", site)
	if err := os.WriteFile(list, []byte(subnet+":2022\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	docker("run", "-d", "--name", volume, "--network", site, "--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "-v", volume+":"+agentDir,
		"-v", list+":"+agentDir+"/allowed-targets:ro", "openbastion:dev", "/usr/local/bin/openbastion-agent", "--dir", agentDir, "run")

	var hostKey string
	waitUntil(t, 10*time.Second, "the key of the target", func() bool {
		_, rest, ok := strings.Cut(docker("logs", site+"-target"), "demo-ssh-target host key: ")
		hostKey, _, _ = strings.Cut(rest, "\n")
		return ok
	})
	if status := gatewayOnboardAccountWith(t, gatewayURL, admin, map[string]any{"id": "acc_remote", "name": "remote", "username": "root", "targetHost": "machine.remote.test:2022", "site": "remote",
		"protocol": "ssh", "rotationPolicy": "manual", "initialSecret": []byte("the-secret-of-the-site"), "hostKey": strings.TrimSpace(hostKey)}); status != http.StatusCreated {
		t.Fatalf("the account: %d", status)
	}
	waitUntil(t, 30*time.Second, "the agent to wait", func() bool {
		time.Sleep(time.Second)
		_, answer := api(http.MethodGet, "/sites", nil)
		var got struct {
			Items []struct {
				Agents []struct {
					Presence []struct{ WaitingLinks int }
				}
			}
		}
		_ = json.Unmarshal([]byte(answer), &got)
		return len(got.Items) == 1 && len(got.Items[0].Agents) == 1 && len(got.Items[0].Agents[0].Presence) == 1 && got.Items[0].Agents[0].Presence[0].WaitingLinks > 0
	})
	sess, status := gatewayCreateSession(t, gatewayURL, operator, "someone-else", nil, "acc_remote")
	if status != http.StatusCreated {
		t.Fatalf("a session: %d", status)
	}
	_, ticket, status := gatewayConnect(t, gatewayURL, operator, sess.ID)
	if status != http.StatusOK {
		t.Fatalf("connect: %d", status)
	}
	sh := openShell(t, "127.0.0.1:18923", ticket)
	fmt.Fprint(sh.stdin, "whoami\r")
	sh.waitFor("out:whoami")
}
