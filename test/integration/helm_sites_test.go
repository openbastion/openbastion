package integration_test

// ADR-0250 (d) on a real cluster: a site the cluster does not reach, its two agents, and each failure between
// them, with its duration. The site is a Docker network; its agents are on that network and on the one that
// stands for the Internet.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

const siteAgentDir = "/var/lib/openbastion/agent"

// prepareSites is what the guide asks before remoteSites.enabled. It gives the values for the address the agents
// will call.
func (l *helmLab) prepareSites(t *testing.T, endpoint string, service object, clients ...object) object {
	t.Helper()
	l.prepareService(t, "agent-control")
	return object{"remoteSites": object{"enabled": true, "publicEndpoint": endpoint, "service": service}, "networkPolicies": object{"agentClients": clients}}
}

// prepareService is what an operator makes for a service that is not in every installation: its database and its
// identity.
func (l *helmLab) prepareService(t *testing.T, service string) {
	t.Helper()
	role, password := strings.ReplaceAll(service, "-", "_"), randomHex(t, 16)
	waitUntil(t, time.Minute, "PostgreSQL", func() bool {
		_, err := dockerRun("exec", l.network+"-postgres", "pg_isready", "-h", "127.0.0.1")
		return err == nil
	})
	l.sql(t, "postgres", `CREATE ROLE `+role+` LOGIN PASSWORD '`+password+`'`)
	l.sql(t, "postgres", `CREATE DATABASE `+role+` OWNER `+role)
	l.sql(t, "postgres", `REVOKE ALL ON DATABASE `+role+` FROM PUBLIC`)
	leaf := l.leaf(t, l.ca, service, []net.IP{net.IPv4(127, 0, 0, 1)}, service, "localhost")
	secret := func(name string, data map[string]string) object {
		return object{"apiVersion": "v1", "kind": "Secret", "metadata": object{"name": name, "namespace": helmNamespace}, "stringData": data}
	}
	l.apply(t, secret("openbastion-"+service+"-tls", map[string]string{"tls.crt": string(leaf.CertPEM), "tls.key": string(leaf.KeyPEM), "ca.crt": string(l.ca.CertPEM())}),
		secret("openbastion-"+service, map[string]string{"DATABASE_URL": fmt.Sprintf("postgres://%s:%s@%s:5432/%s?sslmode=verify-full&sslrootcert=/postgres/ca.crt", role, password, l.ip(labPostgres), role)}))
}

// podsOf is the pods of a service that are not leaving.
func (l *helmLab) podsOf(t *testing.T, service string) []string {
	t.Helper()
	return strings.Fields(l.kube(t, "get", "pods", "-l", "app.kubernetes.io/component="+service, "--field-selector=status.phase=Running", "-o", `jsonpath={.items[*].metadata.name}`))
}

// helmSite is a site and the agents in it.
type helmSite struct {
	l       *helmLab
	j       *helmJourney
	network string
	hosts   []string // what an agent needs in /etc/hosts
}

// addSite makes the site, its one machine, and the account acc_remote on it.
func (l *helmLab) addSite(t *testing.T, j *helmJourney, hosts ...string) *helmSite {
	t.Helper()
	s := &helmSite{l: l, j: j, network: l.network + "-site", hosts: hosts}
	l.docker(t, "network", "create", s.network)
	t.Cleanup(func() {
		containers, _ := dockerRun("ps", "-aq", "--filter", "network="+s.network)
		if t.Failed() {
			for _, name := range []string{"a1", "a2"} {
				if out, err := dockerRun("logs", "--tail", "25", s.network+"-"+name); err == nil {
					t.Logf("agent %s:\n%s", name, out)
				}
			}
		}
		if ids := strings.Fields(containers); len(ids) > 0 {
			_, _ = dockerRun(append([]string{"rm", "-f", "-v"}, ids...)...)
		}
		_, _ = dockerRun("network", "rm", s.network)
		_, _ = dockerRun("volume", "rm", s.network+"-a1", s.network+"-a2")
	})
	l.docker(t, "run", "-d", "--name", s.network+"-target", "--network", s.network, "--network-alias", "machine.remote.test", "-e", "DEMO_TARGET_PASSWORD=the-secret-of-the-site",
		"--entrypoint", "/usr/local/bin/demo-ssh-target", l.image)

	if status := gatewayCreatePolicy(t, j.gateway, j.admin, "sites", "vault-admin", "agent-site:*", "allow", "ignored"); status != http.StatusCreated {
		t.Fatalf("the policy of the sites: %d", status)
	}
	if status, answer := l.request(j, j.admin, http.MethodPost, "/sites", object{"name": "remote"}); status != http.StatusCreated {
		t.Fatalf("a site: %d %s", status, answer)
	}
	var key string
	waitUntil(t, 10*time.Second, "the key of the target", func() bool {
		_, rest, ok := strings.Cut(l.docker(t, "logs", s.network+"-target"), "demo-ssh-target host key: ")
		key, _, _ = strings.Cut(rest, "\n")
		return ok
	})
	if status := gatewayOnboardAccountWith(t, j.gateway, j.admin, map[string]any{"id": "acc_remote", "name": "remote", "username": "root", "targetHost": "machine.remote.test:2022", "site": "remote",
		"protocol": "ssh", "rotationPolicy": "manual", "initialSecret": []byte("the-secret-of-the-site"), "hostKey": strings.TrimSpace(key)}); status != http.StatusCreated {
		t.Fatalf("the account of the site: %d", status)
	}
	return s
}

// addAgent enrols and starts an agent, as docs/administration/remote-sites.md runs it in a container.
func (s *helmSite) addAgent(t *testing.T, name string) {
	t.Helper()
	l, container := s.l, s.network+"-"+name
	status, enrolment := l.request(s.j, s.j.admin, http.MethodPost, "/sites/remote/agents", object{"name": name})
	if status != http.StatusCreated {
		t.Fatalf("the agent %s: %d %s", name, status, enrolment)
	}
	command := []string{l.image, "/usr/local/bin/openbastion-agent", "--dir", siteAgentDir}
	var hosts []string
	for _, host := range s.hosts {
		hosts = append(hosts, "--add-host", host)
	}
	enroll := exec.Command("docker", slices.Concat([]string{"run", "--rm", "-i", "--network", l.network, "-v", container + ":" + siteAgentDir}, hosts, command, []string{"enroll"})...)
	enroll.Stdin = strings.NewReader(enrolment)
	if out, err := enroll.CombinedOutput(); err != nil {
		t.Fatalf("enrolling %s: %v\n%s", name, err, out)
	}
	list := l.write(t, "allowed-targets", []byte(l.docker(t, "network", "inspect", "-f", "{{(index .IPAM.Config 0).Subnet}}", s.network)+":2022\n"))
	args := []string{"create", "--name", container, "--network", s.network, "--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		"-v", container + ":" + siteAgentDir, "-v", list + ":" + siteAgentDir + "/allowed-targets:ro"}
	l.docker(t, slices.Concat(args, hosts, command, []string{"run"})...)
	l.docker(t, "network", "connect", l.network, container)
	l.docker(t, "start", container)
}

// present says on how many instances of Agent Control each agent waits.
func (s *helmSite) present() map[string]int {
	_, answer := s.l.request(s.j, s.j.admin, http.MethodGet, "/sites", nil)
	var page struct {
		Items []struct {
			Agents []struct {
				Name     string
				Presence []struct{ WaitingLinks int }
			}
		}
	}
	_ = json.Unmarshal([]byte(answer), &page)
	on := map[string]int{}
	for _, site := range page.Items {
		for _, agent := range site.Agents {
			for _, p := range agent.Presence {
				if p.WaitingLinks > 0 {
					on[agent.Name]++
				}
			}
		}
	}
	return on
}

// open is a shell on the machine of the site that has answered once, or what stopped it.
func (s *helmSite) open(t *testing.T) (*shell, error) {
	l, j := s.l, s.j
	id, err := l.sessionOn(j, "acc_remote")
	if err != nil {
		return nil, err
	}
	status, answer := l.request(j, j.operator, http.MethodPost, "/sessions/"+id+"/connect", nil)
	if status != http.StatusOK {
		return nil, fmt.Errorf("connect: %d %.120s", status, answer)
	}
	var given struct{ ProxyEndpoint, Ticket string }
	m := regexp.MustCompile(`^ssh-(\d)\.`)
	if err := json.Unmarshal([]byte(answer), &given); err != nil || !m.MatchString(given.ProxyEndpoint) {
		return nil, fmt.Errorf("connect: %s", answer)
	}
	index := m.FindStringSubmatch(given.ProxyEndpoint)[1]
	node, err := l.try("", l.kubectl, "-n", helmNamespace, "get", "pod", "ssh-proxy-"+index, "-o", "jsonpath={.status.hostIP}")
	if err != nil {
		return nil, fmt.Errorf("ssh-proxy-%s is nowhere", index)
	}
	client, err := ssh.Dial("tcp", net.JoinHostPort(node, "3002"+string('2'+index[0]-'0')), &ssh.ClientConfig{User: "operator", Auth: []ssh.AuthMethod{ssh.Password(given.Ticket)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 3 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("the proxy: %w", err)
	}
	sh := &shell{t: t, closed: make(chan struct{}), close: client.Close}
	session, err := client.NewSession()
	if err == nil {
		sh.stdin, _ = session.StdinPipe()
		stdout, _ := session.StdoutPipe()
		go func() {
			defer close(sh.closed)
			for buf := make([]byte, 256); ; {
				n, err := stdout.Read(buf)
				sh.mu.Lock()
				sh.out.Write(buf[:n])
				sh.mu.Unlock()
				if err != nil {
					return
				}
			}
		}()
		err = errors.Join(session.RequestPty("xterm", 80, 40, ssh.TerminalModes{}), session.Shell())
		if err == nil {
			err = sh.answersWithin("first", 15*time.Second)
		}
	}
	if err != nil {
		client.Close()
		return nil, fmt.Errorf("the target: %w %q", err, sh.output())
	}
	return sh, nil
}

// several is n open shells.
func (s *helmSite) several(t *testing.T, n int) (shells []*shell) {
	t.Helper()
	for range n {
		sh, err := s.open(t)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = sh.close() })
		shells = append(shells, sh)
	}
	return shells
}

// split says which shells still answer, and how long the others took to close.
func split(t *testing.T, shells []*shell, since time.Time) (alive int, slowest time.Duration) {
	t.Helper()
	for i, sh := range shells {
		if sh.answers(fmt.Sprintf("after-%d", i)) == nil {
			alive++
			continue
		}
		select {
		case <-sh.closed:
			slowest = max(slowest, time.Since(since))
		case <-time.After(90 * time.Second):
			t.Errorf("shell %d neither answers nor closes", i)
		}
	}
	return alive, slowest
}

// balancer is what an operator has before the nodes: it gives each connection to one that takes it, and knows
// nothing of TLS.
func (l *helmLab) balancer(t *testing.T, port int) (address string) {
	t.Helper()
	listener, err := net.Listen("tcp", l.ip(1)+":0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	var turn atomic.Int64
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				first := int(turn.Add(1))
				for i := range l.nodes {
					node, err := net.DialTimeout("tcp", fmt.Sprintf("%s:%d", l.ip(10+(first+i)%len(l.nodes)), port), time.Second)
					if err != nil {
						continue
					}
					go func() { _, _ = io.Copy(node, conn); node.Close() }()
					_, _ = io.Copy(conn, node)
					return
				}
			}()
		}
	}()
	return listener.Addr().String()
}

func TestHelmSites_EveryFailureOfARemoteSiteOnThreeNodes(t *testing.T) {
	const port = 30843
	// Kubernetes draws the Agent Control of each session, and the loss of a node takes half of the SSH proxies
	// too: with 10 sessions, one run in 32 had none that could go on. With 40, one in a million.
	const many = 40
	l := startHelmLab(t, 3)
	l.kube(t, "-n", "kube-system", "scale", "deployment/coredns", "--replicas=2")
	sites := l.prepareSites(t, l.balancer(t, port), object{"type": "NodePort", "nodePort": port}, object{"ipBlock": object{"cidr": l.subnet + ".0/24"}})
	l.install(t, "install", l.values(2, sites, object{"proxies": object{"drainSeconds": 45}}))
	j := l.begin(t)
	s := l.addSite(t, j)
	if _, err := s.open(t); err == nil || !strings.Contains(err.Error(), "site_unreachable") {
		t.Errorf("without an agent: %v", err)
	}
	s.addAgent(t, "a1")
	s.addAgent(t, "a2")
	everywhere := func(t *testing.T) {
		t.Helper()
		waitUntil(t, 90*time.Second, "both agents on both instances", func() bool { on := s.present(); return on["a1"] == 2 && on["a2"] == 2 })
	}
	everywhere(t)
	report := func(what string, d time.Duration, failures []string) {
		t.Logf("MEASURED | %s | %s | %d refusals %.400q", what, d.Round(100*time.Millisecond), len(failures), slices.Compact(slices.Sorted(slices.Values(failures))))
	}
	probe := func() *prober {
		return probeWith(func() error {
			sh, err := s.open(t)
			if err == nil {
				_ = sh.close()
			}
			return err
		})
	}

	t.Run("a crash of one Agent Control", func(t *testing.T) {
		shells := s.several(t, many)
		p := probe()
		start := time.Now()
		l.crash(t, "node-1", "agent-control")
		alive, slowest := split(t, shells, start)
		longest, failures := p.steady(t, 15, time.Minute)
		report(fmt.Sprintf("crash of one Agent Control: %d of %d sessions go on, the others close", alive, many), slowest, nil)
		report("crash of one Agent Control: no new session", longest, failures)
		if alive == 0 || alive == many {
			t.Errorf("%d of %d sessions go on: those of the other instance should", alive, many)
		}
		everywhere(t)
		report("crash of one Agent Control: both agents are on both instances again", time.Since(start), nil)
	})

	t.Run("the machine of one agent stops", func(t *testing.T) {
		shells := s.several(t, many)
		p := probe()
		start := time.Now()
		l.docker(t, "kill", s.network+"-a1")
		alive, slowest := split(t, shells, start)
		longest, failures := p.steady(t, 15, time.Minute)
		report(fmt.Sprintf("one agent is killed: %d of %d sessions go on, the others close", alive, many), slowest, nil)
		report("one agent is killed: no new session", longest, failures)
		if alive == 0 || alive == many {
			t.Errorf("%d of %d sessions go on: those of the other agent should", alive, many)
		}
		l.docker(t, "start", s.network+"-a1")
		everywhere(t)
	})

	t.Run("an update of Agent Control lets the open sessions go on", func(t *testing.T) {
		shells := s.several(t, 10)
		p := probe()
		start := time.Now()
		l.kube(t, "rollout", "restart", "deployment/agent-control")
		for time.Since(start) < 30*time.Second { // all of them in their drain by then
			time.Sleep(3 * time.Second)
			for i, sh := range shells {
				if err := sh.answers(fmt.Sprintf("during-%d", time.Since(start).Milliseconds())); err != nil {
					t.Fatalf("session %d, %s after the start: %v", i, time.Since(start).Round(time.Second), err)
				}
			}
		}
		if old := l.kube(t, "get", "pods", "-l", "app.kubernetes.io/component=agent-control", "-o", "jsonpath={.items[*].metadata.deletionTimestamp}"); len(strings.Fields(old)) != 2 {
			t.Errorf("leaving: %q: with less than two this proves nothing", old)
		}
		longest, failures := p.steady(t, 15, time.Minute)
		report("an update of Agent Control: no new session", longest, failures)
		everywhere(t)
	})

	t.Run("a node is lost", func(t *testing.T) {
		shells := s.several(t, many)
		node := "node-1" // not the one of the Audit Service: without it nothing opens, and another test says so
		if l.nodeNamed(t, "audit-service-0") == node {
			node = "node-2"
		}
		p := probe()
		start := time.Now()
		l.docker(t, "kill", l.network+"-"+node)
		// What has two instances answers again. A session given to the SSH proxy of that node is refused until a
		// person has said that the node is stopped, whether its target is on a site or not.
		waitUntil(t, 3*time.Minute, "sessions through what is left", func() bool {
			p.mu.Lock()
			defer p.mu.Unlock()
			return p.opened[len(p.opened)-1].Sub(start) > 15*time.Second
		})
		report("a node is lost: sessions open again through the other SSH proxy", time.Since(start), nil)
		decided := time.Now()
		l.kube(t, "taint", "node", node, "node.kubernetes.io/out-of-service=nodeshutdown:NoExecute")
		_, failures := p.steady(t, 15, 2*time.Minute)
		report("the node is marked out of service: 15 sessions in a row, with the refusals since its loss", time.Since(decided), failures)
		alive := 0
		for _, sh := range shells {
			if sh.answers("on-the-other-node") == nil {
				alive++
			}
		}
		report(fmt.Sprintf("a node is lost: %d of %d sessions go on", alive, many), time.Since(start), nil)
		if alive == 0 {
			t.Error("no session goes on")
		}
	})
	l.verifyChain(t)
}
