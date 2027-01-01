package integration_test

// ADR-0251 (d) on a real cluster: what the agents of twenty hosts send while Host Telemetry, its database or a node
// fails. An agent here is the protocol of the real one, with its waits: systemd and a journal are not to be had in
// a container, and TestRealHost has them.

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
)

// watchedHost says a login every 200 ms, and nothing else until that one is kept: as an agent does.
type watchedHost struct {
	name  string
	agent *hostAgent

	mu   sync.Mutex
	sent int         // logins that are kept
	kept []time.Time // when each was
	lost []string    // what the centre answered otherwise
	stop chan struct{}
	done chan struct{}
}

// enrolHost is the agent of a host, from what the API gave when it was declared: with the waits of the real one.
// at is where to connect when the name it was given is not in the DNS.
func enrolHost(t *testing.T, enrolment string, at ...string) *hostAgent {
	t.Helper()
	e, err := agentlink.ReadEnrollment([]byte(enrolment))
	if err != nil {
		t.Fatal(err)
	}
	key, _, err := agentlink.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(e.Authority)) {
		t.Fatal("the enrolment holds no authority")
	}
	connect := func(protocol string) *hostAgent {
		transport := &http.Transport{MaxConnsPerHost: 1, IdleConnTimeout: 90 * time.Second, ResponseHeaderTimeout: 20 * time.Second,
			DialTLSContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				ctx, cancel := context.WithTimeout(ctx, agentlink.AnswerTimeout)
				defer cancel()
				config := agentlink.Telemetry.ClientTLS(protocol, key, roots, e.TrustDomain)
				config.ServerName, _, _ = net.SplitHostPort(e.Server) // as tls.Dialer does
				return (&tls.Dialer{Config: config}).DialContext(ctx, "tcp", append(at, e.Server)[0])
			}}
		t.Cleanup(transport.CloseIdleConnections)
		return &hostAgent{client: &http.Client{Transport: transport, Timeout: 30 * time.Second}, first: 1}
	}
	body, _ := json.Marshal(hostevents.EnrollRequest{Token: e.Token})
	if status, raw := connect(agentlink.Telemetry.Enroll).post(hostevents.EnrollPath, body); status != http.StatusOK {
		t.Fatalf("enrolling: %d %s", status, raw)
	}
	return connect(agentlink.Telemetry.Link)
}

// addHost declares a host and enrols its agent, as docs/administration/host-monitoring.md does.
func (l *helmLab) addHost(t *testing.T, j *helmJourney, name, address string) *watchedHost {
	t.Helper()
	status, answer := l.request(j, j.admin, http.MethodPost, "/hosts", object{"name": name, "addresses": []string{address}})
	if status != http.StatusCreated {
		t.Fatalf("the host %s: %d %s", name, status, answer)
	}
	return &watchedHost{name: name, agent: enrolHost(t, answer), kept: []time.Time{time.Now()}, stop: make(chan struct{}), done: make(chan struct{})}
}

func (h *watchedHost) run() {
	defer close(h.done)
	for {
		h.mu.Lock()
		port := h.sent + 1 // its number: nothing else tells two logins apart
		h.mu.Unlock()
		e := hostevents.Event{Kind: hostevents.KindLogin, At: time.Now().UTC(), Account: "root", Method: "publickey", Address: "203.0.113.9", Port: port}
		body, _, err := hostevents.Batch{First: h.agent.first, Version: "v1", Arch: "amd64", Events: []hostevents.Event{e}}.Encode()
		if err != nil {
			panic(err)
		}
		for wait := time.Second; ; wait = min(2*wait, time.Minute) {
			status, raw := h.agent.post(hostevents.BatchPath, body)
			h.mu.Lock()
			if status == http.StatusOK {
				h.agent.first++
				h.sent++
				h.kept = append(h.kept, time.Now())
				h.mu.Unlock()
				break
			}
			h.lost = append(h.lost, fmt.Sprintf("%d %.120s", status, raw))
			h.mu.Unlock()
			time.Sleep(wait)
		}
		select {
		case <-h.stop:
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// resumed waits until every host is heard without a gap again, and gives the longest silence since then.
func resumed(t *testing.T, hosts []*watchedHost, since time.Time, limit time.Duration) (longest time.Duration, refusals []string) {
	t.Helper()
	waitUntil(t, limit, "every host to be heard for five seconds", func() bool {
		for _, h := range hosts {
			h.mu.Lock()
			n := len(h.kept)
			steady := n > 20 && h.kept[n-1].Sub(h.kept[n-15]) < 5*time.Second && h.kept[n-15].After(since) && time.Since(h.kept[n-1]) < time.Second
			h.mu.Unlock()
			if !steady {
				return false
			}
		}
		return true
	})
	for _, h := range hosts {
		h.mu.Lock()
		for i := 1; i < len(h.kept); i++ {
			if h.kept[i].After(since) {
				longest = max(longest, h.kept[i].Sub(h.kept[i-1]))
			}
		}
		refusals = append(refusals, h.lost...)
		h.lost = nil
		h.mu.Unlock()
	}
	return longest, refusals
}

// loginsOf is every login the centre keeps of a host, by what its agent numbered it.
func (l *helmLab) loginsOf(t *testing.T, j *helmJourney, host string) (ports map[int]int) {
	t.Helper()
	ports = map[int]int{}
	for cursor := ""; ; {
		filter := url.Values{"limit": {"500"}, "kind": {hostevents.KindLogin}, "host": {host}}
		if cursor != "" {
			filter.Set("cursor", cursor)
		}
		status, answer := l.request(j, j.admin, http.MethodGet, "/host-events?"+filter.Encode(), nil)
		if status != http.StatusOK {
			t.Fatalf("reading %s: %d %s", host, status, answer)
		}
		var page struct {
			Items      []struct{ Port int }
			NextCursor string
		}
		if err := json.Unmarshal([]byte(answer), &page); err != nil {
			t.Fatal(err)
		}
		for _, e := range page.Items {
			ports[e.Port]++
		}
		if cursor = page.NextCursor; cursor == "" {
			return ports
		}
	}
}

func TestHelmHosts_EveryFailureLosesNoLoginOnThreeNodes(t *testing.T) {
	const port = 30844
	l := startHelmLab(t, 3)
	l.kube(t, "-n", "kube-system", "scale", "deployment/coredns", "--replicas=2")
	l.prepareService(t, "host-telemetry")
	nodes := []string{l.ip(10), l.ip(11), l.ip(12)}
	l.install(t, "install", l.values(2, object{
		"monitoredHosts": object{"enabled": true, "publicEndpoint": l.balancer(t, port), "bastionAddresses": nodes, "service": object{"type": "NodePort", "nodePort": port}},
		// The balancer is on this machine, and a node may hand its connection to another.
		"networkPolicies": object{"hostClients": []object{{"ipBlock": object{"cidr": l.subnet + ".0/24"}}, {"ipBlock": object{"cidr": "10.42.0.0/16"}}}},
		"services":        object{"api-gateway": object{"settings": object{"VAULT_ACCOUNT_ACTION_BURST": 50}}}})) // twenty hosts declared at once
	j := l.begin(t)
	for _, resource := range []string{"host-agent", "host-telemetry"} {
		if status := gatewayCreatePolicy(t, j.gateway, j.admin, resource, "vault-admin", resource+":*", "allow", "ignored"); status != http.StatusCreated {
			t.Fatalf("the policy of %s: %d", resource, status)
		}
	}
	report := func(what string, d time.Duration, failures []string) {
		t.Logf("MEASURED | %s | %s | %d refusals %.400q", what, d.Round(100*time.Millisecond), len(failures), slices.Compact(slices.Sorted(slices.Values(failures))))
	}

	// What the centre asks the Session Broker, through the network policies: a session that is open, one that
	// never was, and a login from a node, which is how this cluster leaves.
	target := l.addHost(t, j, "target", l.ip(labTarget))
	id, _, sh := l.open(t, j)
	now := time.Now().UTC()
	login := hostevents.Event{Kind: hostevents.KindLogin, At: now, Account: "root", Method: "publickey", Address: "203.0.113.9"}
	for i, session := range []string{id, "session_0000000000000000", ""} {
		e := login
		if e.Session, e.Port = session, i+1; session == "" {
			e.Address = nodes[0]
		}
		target.agent.say(t, e)
	}
	waitUntil(t, 30*time.Second, "what each login is", func() bool {
		_, answer := l.request(j, j.admin, http.MethodGet, "/host-events?host=target", nil)
		var page struct {
			Items []struct {
				Port   int
				Origin string
			}
		}
		_ = json.Unmarshal([]byte(answer), &page)
		got := map[int]string{}
		for _, e := range page.Items {
			got[e.Port] = e.Origin
		}
		return got[1] == "session" && got[2] == "outside" && got[3] == "bastion"
	})

	var hosts []*watchedHost
	for i := range 20 {
		h := l.addHost(t, j, fmt.Sprintf("host-%d", i), fmt.Sprintf("host-%d.example", i))
		hosts = append(hosts, h)
		go h.run()
	}
	resumed(t, hosts, time.Now(), time.Minute)

	t.Run("a crash of one Host Telemetry", func(t *testing.T) {
		start := time.Now()
		l.crash(t, l.nodeNamed(t, l.podsOf(t, "host-telemetry")[0]), "host-telemetry")
		longest, failures := resumed(t, hosts, start, time.Minute)
		report("crash of one Host Telemetry: no login kept", longest, failures)
	})

	t.Run("none is left, and the sessions go on", func(t *testing.T) {
		start := time.Now()
		l.kube(t, "scale", "deployment/host-telemetry", "--replicas=0")
		l.kube(t, "wait", "--for=delete", "pod", "-l", "app.kubernetes.io/component=host-telemetry", "--timeout=60s")
		p := l.probe(j)
		_, failures := p.steady(t, 25, time.Minute)
		if len(failures) != 0 {
			t.Errorf("sessions are refused without Host Telemetry: %q", failures)
		}
		if err := sh.answers("without-host-telemetry"); err != nil {
			t.Errorf("the open session: %v", err)
		}
		if status, _ := l.request(j, j.admin, http.MethodGet, "/host-events", nil); status != http.StatusBadGateway {
			t.Errorf("reading without it: %d, want 502", status)
		}
		back := time.Now()
		l.kube(t, "scale", "deployment/host-telemetry", "--replicas=2")
		longest, refusals := resumed(t, hosts, back, 3*time.Minute)
		report(fmt.Sprintf("no Host Telemetry for %s: no login kept", back.Sub(start).Round(time.Second)), longest, refusals)
	})

	t.Run("an update", func(t *testing.T) {
		start := time.Now()
		l.kube(t, "rollout", "restart", "deployment/host-telemetry")
		l.kube(t, "rollout", "status", "deployment/host-telemetry", "--timeout=2m")
		longest, failures := resumed(t, hosts, start, time.Minute)
		report("an update of Host Telemetry: no login kept", longest, failures)
	})

	t.Run("the database stops", func(t *testing.T) {
		start := time.Now()
		l.docker(t, "kill", l.network+"-postgres")
		time.Sleep(10 * time.Second)
		l.docker(t, "start", l.network+"-postgres")
		longest, failures := resumed(t, hosts, start, 2*time.Minute)
		report("PostgreSQL is killed, and started 10 s later: no login kept", longest, failures)
	})

	t.Run("a node is lost", func(t *testing.T) {
		pod := l.podsOf(t, "host-telemetry")[0]
		node := l.nodeNamed(t, pod)
		for _, h := range hosts { // its database back, one instance may have taken them all
			h.agent.client.CloseIdleConnections()
		}
		resumed(t, hosts, time.Now(), time.Minute)
		start := time.Now()
		l.docker(t, "kill", l.network+"-"+node)
		longest, failures := resumed(t, hosts, start, 4*time.Minute)
		report("the node of one Host Telemetry is lost: no login kept", longest, failures)
		l.docker(t, "start", l.network+"-"+node)
		waitUntil(t, 2*time.Minute, "the node to be back", func() bool {
			ready, _ := l.try("", l.kubectl, "get", "node", node, "-o", `jsonpath={.status.conditions[?(@.type=="Ready")].status}`)
			return ready == "True"
		})
	})

	for _, h := range hosts {
		close(h.stop)
	}
	total := 0
	for _, h := range hosts {
		<-h.done
		waitUntil(t, 2*time.Minute, "the logins to be read", func() bool {
			status, _ := l.request(j, j.admin, http.MethodGet, "/host-events?limit=1&host="+h.name, nil)
			return status == http.StatusOK
		})
		ports := l.loginsOf(t, j, h.name)
		for n := 1; n <= h.sent; n++ {
			if ports[n] != 1 {
				t.Errorf("%s: login %d of %d is there %d times", h.name, n, h.sent, ports[n])
			}
		}
		if len(ports) != h.sent {
			t.Errorf("%s: %d logins are kept of %d", h.name, len(ports), h.sent)
		}
		total += h.sent
	}
	t.Logf("MEASURED | logins sent through all of it, each there once | %d | ", total)
	l.verifyChain(t)
}
