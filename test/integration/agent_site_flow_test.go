package integration_test

import (
	"bytes"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/mtls/pki"
)

// front is what stands before the instances of a service: each connection to the next one that answers.
type front struct {
	addr  string
	next  atomic.Int64
	mu    sync.Mutex
	conns map[net.Conn]bool
	up    bool
}

func newFront(t *testing.T, backends ...string) *front {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &front{addr: ln.Addr().String(), conns: map[net.Conn]bool{}, up: true}
	t.Cleanup(func() { _ = ln.Close(); f.cut(true) })
	go func() {
		for {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(in, backends)
		}
	}()
	return f
}

func (f *front) serve(in net.Conn, backends []string) {
	defer in.Close()
	var out net.Conn
	for range backends {
		c, err := net.DialTimeout("tcp", backends[int(f.next.Add(1))%len(backends)], time.Second)
		if err == nil {
			out = c
			break
		}
	}
	if out == nil {
		return
	}
	defer out.Close()
	f.mu.Lock()
	if !f.up {
		f.mu.Unlock()
		return
	}
	f.conns[in], f.conns[out] = true, true
	f.mu.Unlock()
	go func() { _, _ = io.Copy(out, in); _ = out.Close() }()
	_, _ = io.Copy(in, out)
	f.mu.Lock()
	delete(f.conns, in)
	delete(f.conns, out)
	f.mu.Unlock()
}

// cut ends every connection; down also refuses the next ones, until cut(false).
func (f *front) cut(down bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.up = !down
	for c := range f.conns {
		_ = c.Close()
	}
}

// ADR-0250 (a) across real processes, under mutual TLS and on PostgreSQL: a target of a remote site is
// reached through its agent and never otherwise, two instances of Agent Control share the site, and each
// loss — of the agent, of the network, of an instance, of the right to be there — ends as it must.
func TestPostgresFlow_ATargetOfARemoteSite_IsReachedThroughItsAgentAndNeverOtherwise(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set — skipping the real PostgreSQL test")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	root, p := repoRoot(t), newTestPKI(t)
	run := fmt.Sprint(time.Now().UnixNano())
	site, account := "paris-"+run, "acc_250_"+run
	truncateAuditEvents(t, db)
	t.Cleanup(func() { truncateAuditEvents(t, db) })

	bins := map[string]string{}
	for name, path := range map[string]string{
		"audit": "./services/recording-audit/audit-service/cmd/audit-service", "authorization": "./services/access/authorization/cmd/authorization",
		"authentication": "./services/access/authentication/cmd/authentication", "vault": "./services/vault/password-vault/cmd/password-vault",
		"workflow": "./services/access/workflow-service/cmd/workflow-service", "recorder": "./services/recording-audit/command-recorder/cmd/command-recorder",
		"broker": "./services/access/session-broker/cmd/session-broker", "ssh-proxy": "./services/proxy/ssh-proxy/cmd/ssh-proxy",
		"gateway": "./services/access/api-gateway/cmd/api-gateway", "agent-control": "./services/proxy/agent-control/cmd/agent-control",
		"agent": "./agent/openbastion-agent/cmd/openbastion-agent",
	} {
		bins[name] = buildBinary(t, root, path, name+"-250")
	}
	const auditURL, authzURL, authnURL, vaultURL, workflowURL, recorderURL, brokerURL, proxyURL, gatewayURL = "https://127.0.0.1:21001", "https://127.0.0.1:21002",
		"https://127.0.0.1:21003", "https://127.0.0.1:21004", "https://127.0.0.1:21005", "https://127.0.0.1:21006", "https://127.0.0.1:21007", "https://127.0.0.1:21008", "http://127.0.0.1:21010"
	startMTLSService(t, root, bins["audit"], "21001", p, mtls.AuditService, "DATABASE_URL="+dsn, "AUDIT_CHAIN_KEY_HEX="+testKMSKeyHex(t), "AUDIT_ANCHOR_FILE="+t.TempDir()+"/anchors.jsonl")
	startMTLSService(t, root, bins["authorization"], "21002", p, mtls.Authorization, "AUDIT_URL="+auditURL, "AUTHENTICATION_URL="+authnURL)
	startMTLSService(t, root, bins["authentication"], "21003", p, mtls.Authentication, "SKIP_DEMO_SEED=1", "AUDIT_URL="+auditURL)
	startMTLSService(t, root, bins["vault"], "21004", p, mtls.PasswordVault, "DATABASE_URL="+dsn, "KMS_KEY_HEX="+testKMSKeyHex(t), "SKIP_DEMO_SEED=1", "AUTHORIZATION_URL="+authzURL, "AUDIT_URL="+auditURL)
	startMTLSService(t, root, bins["workflow"], "21005", p, mtls.WorkflowService, "AUTHENTICATION_URL="+authnURL, "AUTHORIZATION_URL="+authzURL, "AUDIT_URL="+auditURL)
	startMTLSService(t, root, bins["recorder"], "21006", p, mtls.CommandRecorder, "AUTHORIZATION_URL="+authzURL, "AUDIT_URL="+auditURL)

	// Two instances behind one address for the agents, and one for the proxy.
	public, internal := newFront(t, "127.0.0.1:21021", "127.0.0.1:21022"), newFront(t, "127.0.0.1:21011", "127.0.0.1:21012")
	control := map[string]*mtlsProc{}
	for i, name := range []string{"one", "two"} {
		control[name] = startMTLSService(t, root, bins["agent-control"], fmt.Sprint(21011+i), p, mtls.AgentControl, "DATABASE_URL="+dsn, "AUTHORIZATION_URL="+authzURL,
			"AUDIT_URL="+auditURL, fmt.Sprintf("AGENT_LISTEN=127.0.0.1:%d", 21021+i), "AGENT_PUBLIC_ENDPOINT="+public.addr, "AGENT_CONTROL_INSTANCE="+name+run)
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("one:\n%s\ntwo:\n%s", control["one"].out, control["two"].out)
		}
	})

	// This proxy may not connect to the loopback, where the target is: what opens, opens elsewhere.
	proxy := startMTLSService(t, root, bins["ssh-proxy"], "21008", p, mtls.SSHProxy, "SSH_PORT=21009", "VAULT_URL="+vaultURL, "AUDIT_URL="+auditURL, "RECORDER_URL="+recorderURL,
		"RECORDING_POLICY=required", "TARGET_ALLOWED_CIDRS=", "AGENT_CONTROL_URL=https://"+internal.addr)
	startMTLSService(t, root, bins["broker"], "21007", p, mtls.SessionBroker, "AUTHORIZATION_URL="+authzURL, "VAULT_URL="+vaultURL, "AUDIT_URL="+auditURL,
		"SSH_PROXY_URL="+proxyURL, "WORKFLOW_SERVICE_URL="+workflowURL, "AUTHENTICATION_URL="+authnURL)
	startService(t, root, bins["gateway"], "21010", p.env(mtls.APIGateway, "AUTHENTICATION_URL="+authnURL, "SESSION_BROKER_URL="+brokerURL, "VAULT_URL="+vaultURL,
		"AUTHORIZATION_URL="+authzURL, "COMMAND_RECORDER_URL="+recorderURL, "AUDIT_URL="+auditURL, "WORKFLOW_SERVICE_URL="+workflowURL, "AGENT_CONTROL_URL=https://"+internal.addr,
		"CLIENT_REQUEST_BURST=1000", "CLIENT_REQUEST_RATE_PER_MINUTE=6000", "CLIENT_LOGIN_BURST=20", "SESSION_REQUEST_BURST=100", "SESSION_ACTION_BURST=100", "OPENBASTION_ENV=test")...)

	admin := p.clientAs(t, mtls.AdminCLI)
	mtlsCreateUser(t, admin, authnURL, "root-admin", "root-pw-123456", []string{"platform-admin", "vault-admin", "site-admin"})
	mtlsCreateUser(t, admin, authnURL, "operator", "op-password-123", []string{"dba"})
	adminToken, _ := gatewayLogin(t, gatewayURL, "root-admin", "root-pw-123456")
	operatorToken, _ := gatewayLogin(t, gatewayURL, "operator", "op-password-123")
	for _, pol := range [][3]string{{"vault-admins", "vault-admin", "vault:account-admin:*"}, {"dba", "dba", "vault:account:*"}, {"sites", "site-admin", "agent-site:*"}} {
		if status := gatewayCreatePolicy(t, gatewayURL, adminToken, pol[0], pol[1], pol[2], "allow", "ignored"); status != http.StatusCreated {
			t.Fatalf("policy %s: %d", pol[0], status)
		}
	}
	api := func(token, method, path string, body any) (int, string) {
		t.Helper()
		raw, _ := json.Marshal(body)
		req, _ := http.NewRequest(method, gatewayURL+path, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(out)
	}
	expect := func(what string, want int, got int, raw string) {
		t.Helper()
		if got != want {
			t.Fatalf("%s: %d %s, want %d", what, got, raw, want)
		}
	}
	events := func(action string) []map[string]string {
		t.Helper()
		rows, err := db.Query(`SELECT COALESCE(actor_id, ''), resource_id, success, details FROM audit_events WHERE action = $1 AND details->>'site' = $2 ORDER BY seq`, action, site)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []map[string]string
		for rows.Next() {
			var actor, resource, raw string
			var success bool
			if err := rows.Scan(&actor, &resource, &success, &raw); err != nil {
				t.Fatal(err)
			}
			e := map[string]string{}
			if err := json.Unmarshal([]byte(raw), &e); err != nil {
				t.Fatalf("%s: %v", raw, err)
			}
			e["actor"], e["resource"], e["success"] = actor, resource, fmt.Sprint(success)
			out = append(out, e)
		}
		return out
	}

	// The sites belong to who may administer them.
	status, raw := api(operatorToken, "POST", "/sites", map[string]any{"name": site, "actorRoles": []string{"site-admin"}})
	expect("a site declared by an operator who says they are an administrator", 403, status, raw)
	status, raw = api(operatorToken, "GET", "/sites", nil)
	expect("the sites read by an operator", 403, status, raw)

	const secret = "site-target-secret"
	target := startInteractiveTargetSSHServer(t, secret)
	onboard := func(id, site string) int {
		return gatewayOnboardAccountWith(t, gatewayURL, adminToken, map[string]any{"id": id, "name": id, "username": "root", "targetHost": target, "site": site,
			"protocol": "ssh", "rotationPolicy": "manual", "initialSecret": []byte(secret)})
	}
	if status := onboard(account, site); status != http.StatusBadRequest {
		t.Fatalf("an account on a site nobody declared: %d", status)
	}
	status, raw = api(adminToken, "POST", "/sites", map[string]any{"name": site, "description": "the machine room"})
	expect("a site", 201, status, raw)
	if status := onboard(account, site); status != http.StatusCreated {
		t.Fatalf("the account: %d", status)
	}
	if got, _ := gatewayGetAccount(t, gatewayURL, adminToken, account); got["site"] != site {
		t.Fatalf("the account does not say its site: %v", got)
	}
	if status := onboard("acc_direct_"+run, ""); status != http.StatusCreated {
		t.Fatalf("the same address, reached directly: %d", status)
	}

	// The agent: its key is born with it, its token serves once.
	status, raw = api(adminToken, "POST", "/sites/"+site+"/agents", map[string]any{"name": "a1"})
	expect("an agent", 201, status, raw)
	enrolment := filepath.Join(t.TempDir(), "enrolment.json")
	if err := os.WriteFile(enrolment, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "agent")
	agent := func(args ...string) *exec.Cmd {
		cmd := exec.Command(bins["agent"], append([]string{"--dir", dir}, args...)...)
		cmd.Env = buildEnv(root)
		return cmd
	}
	if out, err := agent("enroll", "--file", enrolment).CombinedOutput(); err != nil {
		t.Fatalf("enrol: %v %s", err, out)
	}
	dir2 := dir
	dir = filepath.Join(t.TempDir(), "thief")
	if out, err := agent("enroll", "--file", enrolment).CombinedOutput(); err == nil || !strings.Contains(string(out), "used or expired") {
		t.Fatalf("the token served twice: %v %s", err, out)
	}
	dir = dir2
	startAgent := func() (stop func(), out *syncBuffer) {
		cmd, out := agent("run"), &syncBuffer{}
		cmd.Stdout, cmd.Stderr = out, out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		var once sync.Once
		stop = func() { once.Do(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }) }
		t.Cleanup(stop)
		return stop, out
	}
	// ready: the site has waiting links on n instances, as the API shows it.
	ready := func(n int) {
		t.Helper()
		waitUntil(t, 30*time.Second, fmt.Sprintf("links on %d instances", n), func() bool {
			_, raw := api(adminToken, "GET", "/sites", nil)
			var got struct {
				Items []struct {
					Name   string
					Agents []struct {
						Presence []struct {
							Instance     string
							WaitingLinks int
						}
					}
				}
			}
			_ = json.Unmarshal([]byte(raw), &got)
			for _, s := range got.Items {
				if s.Name == site && len(s.Agents) == 1 {
					live := 0
					for _, p := range s.Agents[0].Presence {
						if strings.HasSuffix(p.Instance, run) && p.WaitingLinks > 0 {
							live++
						}
					}
					return live == n
				}
			}
			return false
		})
	}
	open := func(account string) (*shell, string) {
		t.Helper()
		sess, status := gatewayCreateSession(t, gatewayURL, operatorToken, "x", nil, account)
		if status != http.StatusCreated {
			t.Fatalf("a session: %d", status)
		}
		_, ticket, status := gatewayConnect(t, gatewayURL, operatorToken, sess.ID)
		if status != http.StatusOK {
			t.Fatalf("connect: %d\n%s", status, proxy.out)
		}
		return openShell(t, "127.0.0.1:21009", ticket), sess.ID
	}
	works := func(sh *shell, word string) {
		t.Helper()
		fmt.Fprint(sh.stdin, word+"\r")
		sh.waitFor("out:" + word)
	}
	ended := func(what string, sh *shell, within time.Duration) {
		t.Helper()
		select {
		case <-sh.closed:
		case <-time.After(within):
			t.Fatalf("%s: the session is still open after %s", what, within)
		}
	}

	stopAgent, agentOut := startAgent()
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("agent:\n%s", agentOut)
		}
	})
	ready(2)

	// The administrator of the site has allowed nothing yet.
	sh, _ := open(account)
	sh.waitFor("target_unreachable")
	ended("a refused target", sh, 5*time.Second)
	waitUntil(t, 5*time.Second, "the refusal on the trail", func() bool { return len(events("agent.tunnel_failed")) == 1 })
	if e := events("agent.tunnel_failed")[0]; e["said_by"] != "agent" || e["address"] != target || e["success"] != "false" {
		t.Fatalf("the refusal: %v", e)
	}
	_, port, _ := net.SplitHostPort(target)
	if err := os.WriteFile(filepath.Join(dir, "allowed-targets"), []byte("127.0.0.0/8:"+port+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	sh, session := open(account)
	works(sh, "through-the-agent")
	requested := events("agent.tunnel_requested")
	last := requested[len(requested)-1]
	if last["resource"] != session || last["actor"] != userIDOf(t, operatorToken) || last["account_id"] != account || last["agent"] != "a1" || last["address"] != target {
		t.Fatalf("the tunnel on the trail: %v", last)
	}
	if e := events("session.connect"); len(e) == 0 || e[len(e)-1]["resource"] != session {
		t.Fatalf("session.connect does not say the site: %v", e)
	}
	// The same address without a site is this proxy's own network, where it is refused.
	direct, _ := open("acc_direct_" + run)
	ended("the same address, directly", direct, 5*time.Second)

	// Who else opens a tunnel: remote_site_test.go.
	status, raw = mustCall(t, p.clientAs(t, mtls.SSHProxy), http.MethodPost, "https://"+internal.addr+"/agents/v1/sites", map[string]any{"name": "rome", "actorRoles": []string{"site-admin"}, "actorId": "x"})
	if status != http.StatusForbidden || raw != guardRefusal {
		t.Fatalf("a proxy declares a site: %d %s", status, raw)
	}
	key, err := os.ReadFile(filepath.Join(dir, "agent.key"))
	if err != nil || !bytes.Contains(key, []byte("PRIVATE KEY")) {
		t.Fatalf("the key of the agent: %v", err)
	}
	for what, c := range map[string]struct {
		service, protocol string
	}{"a stolen service certificate on the port of the agents": {mtls.SSHProxy, "openbastion-agent/1"}, "admin-cli there": {mtls.AdminCLI, "openbastion-agent/1"}} {
		cert, err := tls.LoadX509KeyPair(pki.CertFile(p.dir, c.service), pki.KeyFile(p.dir, c.service))
		if err != nil {
			t.Fatal(err)
		}
		conn, err := tls.Dial("tcp", public.addr, &tls.Config{MinVersion: tls.VersionTLS13, NextProtos: []string{c.protocol}, Certificates: []tls.Certificate{cert}, InsecureSkipVerify: true}) // the attacker does not mind who answers
		if err == nil {
			_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
			_, err = conn.Read(make([]byte, 1))
			_ = conn.Close()
		}
		if err == nil || !strings.Contains(err.Error(), "tls:") {
			t.Fatalf("%s: %v", what, err)
		}
	}
	// A Broker that forgets the site, or names another, gets no scope.
	for _, other := range []string{"", "rome"} {
		status, raw := mustCall(t, p.clientAs(t, mtls.SessionBroker), http.MethodPost, vaultURL+"/vault/v1/authorize-scope", map[string]any{"privileged_account_id": account, "session_id": "s",
			"proxy_service_id": mtls.SSHProxy, "ttl_seconds": 60, "site": other})
		if status < 400 || status >= 500 {
			t.Fatalf("a scope for site %q: %d %s", other, status, raw)
		}
	}

	// The network goes, and comes back: the agent returns by itself.
	public.cut(true)
	ended("the network of the site was cut", sh, 10*time.Second)
	public.cut(false)
	ready(2)
	sh, _ = open(account)
	works(sh, "after-the-cut")

	// Two hundred tunnels at once, as many people would have: more than the links that wait. Each carries
	// its own bytes, and all of them end when their proxy closes them.
	{
		ssh, err := mtls.SetupWith(mtls.SSHProxy, mtls.Settings{Mode: mtls.Required, CertFile: pki.CertFile(p.dir, mtls.SSHProxy), KeyFile: pki.KeyFile(p.dir, mtls.SSHProxy), CAFile: pki.CAFile(p.dir), TrustDomain: p.domain})
		if err != nil {
			t.Fatal(err)
		}
		dialer := &agentlink.Dialer{Runtime: ssh, Address: "https://" + internal.addr}
		const many = 200
		conns, took := make([]net.Conn, many), make([]time.Duration, many)
		var opening sync.WaitGroup
		start := time.Now()
		for i := range many {
			opening.Go(func() {
				conn, err := dialer.Dial(t.Context(), agentlink.TunnelRequest{Site: site, Address: target, SessionID: fmt.Sprintf("many-%d", i)})
				if err != nil {
					t.Errorf("tunnel %d: %v", i, err)
					return
				}
				_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
				banner := make([]byte, 4)
				if _, err := io.ReadFull(conn, banner); err != nil || string(banner) != "SSH-" {
					t.Errorf("tunnel %d: %q, %v", i, banner, err)
				}
				conns[i], took[i] = conn, time.Since(start)
			})
		}
		opening.Wait()
		slices.Sort(took)
		t.Logf("%d tunnels asked at once: half were open after %s, all after %s", many, took[many/2].Round(time.Millisecond), took[many-1].Round(time.Millisecond))
		works(sh, "among-many")
		for _, c := range conns {
			if c != nil {
				_ = c.Close()
			}
		}
		waitUntil(t, 20*time.Second, "the end of every tunnel", func() bool {
			var n int
			if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE action = 'agent.tunnel_closed' AND resource_id LIKE 'many-%'`).Scan(&n); err != nil {
				t.Fatal(err)
			}
			return n == many
		})
		ready(2)
	}

	// An instance dies: the sessions it did not carry stay, and new ones open.
	shells := map[string]*shell{}
	for range 4 {
		s, id := open(account)
		works(s, "spread")
		shells[id] = s
	}
	carried := map[string]string{}
	for _, e := range events("agent.tunnel_requested") {
		if shells[e["resource"]] != nil {
			carried[e["resource"]] = e["instance"]
		}
	}
	if err := control["one"].cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	kept := 0
	for id, s := range shells {
		if carried[id] == "one"+run {
			ended("the instance that carried it was killed", s, 10*time.Second)
			continue
		}
		works(s, "still-here")
		kept++
	}
	t.Logf("of 4 sessions, %d were on the instance that stayed", kept)
	if kept == 0 || kept == 4 {
		t.Fatalf("the sessions were not spread between the instances: %v", carried)
	}
	sh, _ = open(account)
	works(sh, "on-the-other-instance")

	// The agent dies.
	stopAgent()
	ended("the agent was killed", sh, 10*time.Second)
	sh, _ = open(account)
	ended("a site without an agent", sh, 15*time.Second) // ten seconds for an agent to come back
	sh.waitFor("site_unreachable")
	waitUntil(t, 5*time.Second, "the unreachable site on the trail", func() bool { return len(events("agent.site_unreachable")) == 1 })
	downSince := func() (since string) {
		_, raw := api(adminToken, "GET", "/sites", nil)
		var list struct {
			Items []struct{ Name, UnreachableSince string }
		}
		if err := json.Unmarshal([]byte(raw), &list); err != nil {
			t.Fatal(err)
		}
		for _, s := range list.Items {
			if s.Name == site {
				since = s.UnreachableSince
			}
		}
		return since
	}
	waitUntil(t, 10*time.Second, "since when the site is down", func() bool { return downSince() != "" })
	_, agentOut = startAgent()
	ready(1)
	if got := downSince(); got != "" {
		t.Fatalf("the site is down since %s with an agent connected", got)
	}
	sh, _ = open(account)
	works(sh, "after-the-restart")

	// Revoked: its sessions end, and it does not come back.
	start := time.Now()
	status, raw = api(adminToken, "POST", "/sites/"+site+"/agents/a1/revocation", nil)
	expect("the revocation", 204, status, raw)
	ended("the agent was revoked", sh, 6*time.Second)
	t.Logf("the session ended %s after the revocation was asked", time.Since(start).Round(time.Millisecond))
	waitUntil(t, 10*time.Second, "the end of the tunnel on the trail", func() bool {
		e := events("agent.tunnel_closed")
		return len(e) > 0 && e[len(e)-1]["reason"] == "agent_revoked"
	})
	sh, _ = open(account)
	ended("a site without an agent", sh, 15*time.Second) // ten seconds for an agent to come back
	sh.waitFor("site_unreachable")

	// Nothing of the target's secret, of the token or of the session went where it should not.
	var given struct{ Enrollment struct{ Token string } }
	text, _ := os.ReadFile(enrolment)
	_ = json.Unmarshal(text, &given)
	for name, out := range map[string]*syncBuffer{"one": control["one"].out, "two": control["two"].out, "agent": agentOut} {
		for _, s := range []string{secret, given.Enrollment.Token, "after-the-restart"} {
			if s == "" || strings.Contains(out.String(), s) {
				t.Errorf("%s wrote %q", name, s)
			}
		}
	}
	var leaked int
	if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE details::text LIKE '%' || $1 || '%'`, given.Enrollment.Token).Scan(&leaked); err != nil || leaked != 0 {
		t.Errorf("the token is on the trail: %d, %v", leaked, err)
	}
}
