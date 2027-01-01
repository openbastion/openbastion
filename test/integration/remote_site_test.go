package integration_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/mtls/pki"
	"github.com/openbastion/openbastion/pkg/workbench/pgtest"
)

// remoteSite is a site an installation reaches through its agent alone (ADR-0250): one Agent Control, one
// agent. A nil one is an installation that has none, which is what most of the tests have.
type remoteSite struct {
	name            string
	allowed         []string // what the administrator of the site lets the agent reach
	screens         func(port func(int) string, env []string) (broker, gateway []string)
	bin, dir        string
	pki             *testPKI
	broker, gateway []string
	control         *mtlsProc
	agent           *exec.Cmd
	stopped         sync.Once
}

func (s *remoteSite) called() string {
	if s == nil {
		return ""
	}
	return s.name
}

func (s *remoteSite) brokerEnv() []string {
	if s == nil {
		return nil
	}
	return s.broker
}

func (s *remoteSite) gatewayEnv() []string {
	if s == nil {
		return nil
	}
	return s.gateway
}

// start runs Agent Control on the ports base+13 and base+14, and returns what the services that go through
// it are told.
func (s *remoteSite) start(t *testing.T, root string, p *testPKI, base int, dsn string) []string {
	t.Helper()
	if s == nil {
		return nil
	}
	s.pki = p
	at := func(n int) string { return fmt.Sprintf("https://127.0.0.1:%d", base+n) }
	agents := fmt.Sprintf("127.0.0.1:%d", base+14)
	s.bin = buildBinary(t, root, "./agent/openbastion-agent/cmd/openbastion-agent", "agent-250b")
	s.control = startMTLSService(t, root, buildBinary(t, root, "./services/proxy/agent-control/cmd/agent-control", "agent-control-250b"), fmt.Sprint(base+13), p, mtls.AgentControl,
		"DATABASE_URL="+dsn, "AUTHORIZATION_URL="+at(2), "AUDIT_URL="+at(1), "AGENT_LISTEN="+agents, "AGENT_PUBLIC_ENDPOINT="+agents, "AGENT_CONTROL_INSTANCE="+s.name)
	env := []string{"AGENT_CONTROL_URL=" + at(13)} // of capacity 1: each service appends its own
	if s.screens != nil {
		s.broker, s.gateway = s.screens(func(n int) string { return fmt.Sprint(base + n) }, env)
	}
	return env
}

// join declares the site, and runs its agent until the test ends.
func (s *remoteSite) join(t *testing.T, gateway workbenchAPI, admin string) {
	t.Helper()
	if s == nil {
		return
	}
	gateway.must(admin, http.MethodPost, "/sites", map[string]any{"name": s.name}, http.StatusCreated)
	s.dir = filepath.Join(t.TempDir(), "agent")
	enrolment := filepath.Join(t.TempDir(), "enrolment.json")
	if err := os.WriteFile(enrolment, []byte(gateway.must(admin, http.MethodPost, "/sites/"+s.name+"/agents", map[string]any{"name": "a1"}, http.StatusCreated)), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(s.bin, "--dir", s.dir, "enroll", "--file", enrolment).CombinedOutput(); err != nil {
		t.Fatalf("enrol: %v %s", err, out)
	}
	s.allow(t)
	out := &syncBuffer{}
	s.agent = exec.Command(s.bin, "--dir", s.dir, "run")
	s.agent.Env = append(os.Environ(), "TARGET_ALLOWED_CIDRS=127.0.0.0/8") // it alone may connect there
	s.agent.Stdout, s.agent.Stderr = out, out
	if err := s.agent.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		s.stop()
		if t.Failed() {
			t.Logf("agent:\n%s\nagent-control:\n%s", out, s.control.out)
		}
	})
	waitUntil(t, 20*time.Second, "the agent to have links", func() bool {
		raw := gateway.must(admin, http.MethodGet, "/sites", nil, http.StatusOK)
		at := strings.Index(raw, `"name":"`+s.name+`"`)
		return at >= 0 && strings.Contains(raw[at:], `"waitingLinks":`) && !strings.Contains(raw[at:], `"waitingLinks":0`)
	})
}

// allow adds targets to what the administrator of the site lets its agent reach.
func (s *remoteSite) allow(t *testing.T, targets ...string) {
	t.Helper()
	if s == nil {
		return
	}
	s.allowed = append(s.allowed, targets...)
	s.write(t, s.allowed...)
}

func (s *remoteSite) write(t *testing.T, targets ...string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(s.dir, "allowed-targets"), []byte(strings.Join(targets, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// stop kills the agent.
func (s *remoteSite) stop() {
	s.stopped.Do(func() { _ = s.agent.Process.Kill(); _ = s.agent.Wait() })
}

// in is the same API, failing the subtest that uses it.
func in(t *testing.T, a workbenchAPI) workbenchAPI { return workbenchAPI{t, a.url} }

// tunnels are the addresses asked of the site for resource, a session or an account.
func (s *remoteSite) tunnels(t *testing.T, db *sql.DB, kind, resource string) (out []map[string]string) {
	t.Helper()
	rows, err := db.Query(`SELECT COALESCE(actor_id, ''), details FROM audit_events WHERE action = 'agent.tunnel_requested' AND success AND resource_type = $1 AND resource_id = $2 AND details->>'site' = $3 ORDER BY seq`, kind, resource, s.name)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var actor, raw string
		if err := rows.Scan(&actor, &raw); err != nil {
			t.Fatal(err)
		}
		e := map[string]string{}
		if err := json.Unmarshal([]byte(raw), &e); err != nil {
			t.Fatal(err)
		}
		e["actor"] = actor
		out = append(out, e)
	}
	return out
}

// ADR-0250 (b) across real processes: what holds a secret for a target of a site reaches it through the
// agent, and only there. Neither the proxies nor the Vault may connect to the loopback, where every
// target of this test is: what opens, opens elsewhere.
func TestSite_ADatabaseAScreenAndARotation_ThroughTheAgent(t *testing.T) {
	const screenSecret = "VNC-site-42"
	screen := newFakeRFBTarget(t, "vnc-target.test", screenSecret)
	site := &remoteSite{name: fmt.Sprint("lyon-", time.Now().UnixNano())}
	var rig *workbenchRig
	var screenProxy *mtlsProc
	rig = startWorkbenchRigIn(t, 21040, "", site.withScreens(t, screen.certPEM, &screenProxy), "", "")
	gateway, admin, alice, target := rig.gateway, rig.admin, rig.alice, rig.target

	t.Run("a database, in the console and in psql", func(t *testing.T) {
		id := rig.session(rig.good)
		tab := in(t, gateway).open(alice, id)
		if tab.first["type"] != "ready" {
			t.Fatalf("%v\n%s", tab.first, rig.proxy.out)
		}
		if got := cell(tab.run("SELECT name FROM customers")); got != "canary-of-the-data" {
			t.Fatalf("%v", got)
		}
		ticket := rig.nativeTicket(t, id)
		if out, err := rig.psql(ticket, ticket.Ticket, "SELECT name FROM customers;"); err != nil || !strings.Contains(out, "canary-of-the-data") {
			t.Fatalf("%v: %s", err, out)
		}
		asked := site.tunnels(t, rig.db, "session", id)
		if len(asked) < 2 || asked[0]["address"] != target.Addr || asked[0]["actor"] == "" || asked[0]["purpose"] != "" {
			t.Fatalf("asked %v", asked)
		}
	})

	t.Run("the account of a session", func(t *testing.T) {
		target.Psql(t, `CREATE ROLE app_rw NOLOGIN; GRANT SELECT ON public.customers TO app_rw; CREATE ROLE maker LOGIN CREATEROLE PASSWORD 'maker-secret'; GRANT app_rw TO maker WITH ADMIN OPTION, INHERIT FALSE, SET FALSE;`)
		account := "acc_maker_" + rig.run
		gateway := in(t, gateway)
		gateway.must(admin, http.MethodPost, "/vault/accounts", map[string]any{"id": account, "name": account, "username": "maker", "targetHost": target.Addr, "protocol": "postgresql", "site": site.name,
			"databaseName": "postgres", "rotationPolicy": "manual", "initialSecret": []byte("maker-secret")}, http.StatusCreated)
		gateway.must(admin, http.MethodPut, "/vault/accounts/"+account+"/tls-pin", map[string]any{"tlsCertificateSha256": target.Fingerprint, "targetDomain": pgtest.ServerName}, http.StatusOK)
		gateway.must(admin, http.MethodPut, "/vault/accounts/"+account+"/database-identity", map[string]any{"databaseIdentity": "per_session", "databaseProfile": "app_rw"}, http.StatusOK)
		id := rig.session(account)
		tab := gateway.open(alice, id)
		if who := cell(tab.run("SELECT session_user")); !strings.HasPrefix(who, "ob_") {
			t.Fatalf("%v: %q", tab.first, who)
		}
		gateway.must(alice, http.MethodDelete, "/sessions/"+id, nil, http.StatusOK)
		waitUntil(t, 20*time.Second, "the account of the session to go", func() bool {
			return target.Psql(t, `SELECT count(*) FROM pg_roles WHERE rolname LIKE 'ob\_%'`) == "0"
		})
		purposes := ""
		for _, e := range append(site.tunnels(t, rig.db, "account", account), site.tunnels(t, rig.db, "session", id)...) {
			purposes += e["purpose"] + ";"
		}
		// Checked when it was set, made, used by the session, and removed.
		if purposes != "database_account;database_account;;database_account;" {
			t.Errorf("tunnels for %q", purposes)
		}
	})

	t.Run("a rotation", func(t *testing.T) {
		machine := startRotatableTarget(t, map[string]string{"root": "root-secret-1", "app": "app-secret-1"})
		gateway := in(t, gateway)
		site.allow(t, machine.addr)
		onboard := func(id, user, secret, reconciliation, site string, want int) {
			t.Helper()
			body := map[string]any{"id": id + rig.run, "name": id, "username": user, "targetHost": machine.addr, "protocol": "ssh", "site": site, "rotationPolicy": "manual", "initialSecret": []byte(secret), "hostKey": targetHostKey}
			if reconciliation != "" {
				body["reconciliationAccountId"] = reconciliation + rig.run
			}
			gateway.must(admin, http.MethodPost, "/vault/accounts", body, want)
		}
		onboard("root_here_", "root", "root-secret-1", "", "", http.StatusCreated)
		onboard("root_there_", "root", "root-secret-1", "", site.name, http.StatusCreated)
		onboard("app_", "app", "app-secret-1", "root_here_", site.name, http.StatusConflict) // the same address, in another network
		onboard("app_", "app", "app-secret-1", "root_there_", site.name, http.StatusCreated)
		account := "app_" + rig.run
		if status := gatewayRotate(t, gateway.url, admin, account); status >= 300 {
			t.Fatalf("the rotation: %d\n%s", status, rig.vault.out)
		}
		if got := machine.password("app"); got == "app-secret-1" || got == "" {
			t.Fatalf("the password is %q", got)
		}
		asked := site.tunnels(t, rig.db, "account", account)
		if len(asked) < 2 || asked[0]["purpose"] != "rotation" || asked[0]["address"] != machine.addr || asked[0]["actor"] == "" {
			t.Fatalf("asked %v", asked)
		}
	})

	attach := func(t *testing.T) (string, screenAttachment) {
		t.Helper()
		id := jsonField(t, in(t, gateway).must(alice, http.MethodPost, "/sessions", map[string]any{"targetAccountId": "screen_" + rig.run, "protocol": "vnc", "justification": "ADR-0250", "durationMinutes": 10}, http.StatusCreated), "id")
		return id, (screenAPI{t, gateway.url}).connect(alice, id)
	}
	t.Run("a screen", func(t *testing.T) {
		gateway := in(t, gateway)
		account := "screen_" + rig.run
		gateway.must(admin, http.MethodPost, "/vault/accounts", map[string]any{"id": account, "name": account, "username": "operator", "targetHost": screen.address, "protocol": "vnc", "site": site.name,
			"rotationPolicy": "manual", "initialSecret": []byte(screenSecret)}, http.StatusCreated)
		gateway.must(admin, http.MethodPut, "/vault/accounts/"+account+"/tls-pin", map[string]any{"tlsCertificateSha256": screen.pin().fingerprint, "targetDomain": screen.domain}, http.StatusOK)
		site.allow(t, screen.address)
		id, attached := attach(t)
		conn := dialScreen(t, gateway.url, attached)
		defer conn.CloseNow()
		if f := readFrame(t, conn); len(f.png) == 0 {
			t.Fatalf("no image\n%s", screenProxy.out)
		}
		asked := site.tunnels(t, rig.db, "session", id)
		if len(asked) != 1 || asked[0]["address"] != screen.address || asked[0]["account_id"] != account {
			t.Fatalf("asked %v", asked)
		}
	})

	t.Run("what the site does not allow", func(t *testing.T) {
		site.write(t, "127.0.0.1:1")
		if got := in(t, gateway).open(alice, rig.session(rig.good)).first; got["code"] != "target_refused" {
			t.Errorf("%v", got)
		}
		site.allow(t)
	})

	t.Run("no other service opens a tunnel in its name", func(t *testing.T) {
		body := map[string]any{"site": site.name, "address": target.Addr, "account_id": "acc", "purpose": "rotation"}
		control := strings.TrimPrefix(site.gateway[0], "AGENT_CONTROL_URL=")
		for _, service := range pki.StandardServices {
			status, raw := mustCall(t, site.pki.clientAs(t, service), http.MethodPost, control+"/agents/v1/tunnels", body)
			switch service {
			case mtls.AgentControl, mtls.PasswordVault, mtls.SSHProxy, mtls.RDPVNCProxy, mtls.DatabaseProxy, mtls.KubernetesProxy:
				// Let in, and then held to what each may ask: interfaces_test.go of Agent Control.
			default:
				if status != http.StatusForbidden || raw != guardRefusal {
					t.Errorf("%s: %d %s", service, status, raw)
				}
			}
		}
	})

	t.Run("without an agent", func(t *testing.T) {
		site.stop()
		_, attached := attach(t)
		var wait sync.WaitGroup
		wait.Go(func() {
			if got := in(t, gateway).open(alice, rig.session(rig.good)).first; got["code"] != "site_unreachable" {
				t.Errorf("a database: %v", got)
			}
		})
		conn := dialScreen(t, gateway.url, attached)
		defer conn.CloseNow()
		if end := readUntilEnd(t, conn); end.endText != "site_unreachable" {
			t.Errorf("a screen: %q", end.endText)
		}
		wait.Wait()
		if status := gatewayRotate(t, gateway.url, admin, "app_"+rig.run); status < 400 {
			t.Errorf("a rotation: %d", status)
		}
	})
}

// A shell in a pod of a cluster that only the agent of its site reaches.
func TestKubernetesShell_InARemoteSite(t *testing.T) {
	site := &remoteSite{name: fmt.Sprint("nice-", time.Now().UnixNano())}
	rig := startKubernetesRigIn(t, 21060, "", site, "", "")
	account := rig.account("site", nil)
	id := rig.session(account)
	term, ready := rig.gateway.attachPod(rig.alice, id)
	if !ready {
		t.Fatalf("no shell: %+v\n%s", term.closed, rig.proxy.out)
	}
	term.typeKeys("echo in-$(hostname)\r")
	term.until("in-web-0")
	asked := site.tunnels(t, rig.db, "session", id)
	if len(asked) == 0 || asked[0]["address"] != rig.cluster.addr {
		t.Fatalf("asked %v", asked)
	}
	site.stop()
	if got := term.end(); got == "" {
		t.Error("the shell outlives the agent")
	}
	term, ready = rig.gateway.attachPod(rig.alice, rig.session(account))
	if got := term.end(); ready || got != "site_unreachable" {
		t.Errorf("without an agent: ready %t, %q", ready, got)
	}
}

// withScreens adds the Video Recorder and the RDP/VNC Proxy to the installation, on the ports base+15 to
// base+17.
func (s *remoteSite) withScreens(t *testing.T, authority []byte, proxy **mtlsProc) *remoteSite {
	s.screens = func(port func(int) string, env []string) (broker, gateway []string) {
		t.Helper()
		root, p, at := repoRoot(t), s.pki, func(n int) string { return "https://127.0.0.1:" + port(n) }
		roots := filepath.Join(t.TempDir(), "screens.pem")
		if err := os.WriteFile(roots, authority, 0o600); err != nil {
			t.Fatal(err)
		}
		store := newFakeObjectStore(t)
		startMTLSService(t, root, buildBinary(t, root, "./services/recording-audit/video-recorder/cmd/video-recorder", "video-250b"), port(15), p, mtls.VideoRecorder,
			"GRPC_PORT="+port(16), "DATABASE_URL="+os.Getenv("TEST_DATABASE_URL"), "VIDEO_RECORDER_KMS_KEY_HEX="+strings.Repeat("ab", 32), "S3_ENDPOINT="+store.URL, "S3_BUCKET=screens", "S3_ACCESS_KEY=test",
			"S3_SECRET_KEY=test-secret", "S3_ALLOW_HTTP=true", "S3_CREATE_BUCKET=true", "AUTHORIZATION_URL="+at(2), "AUDIT_URL="+at(1))
		*proxy = startMTLSService(t, root, buildBinary(t, root, "./services/proxy/rdp-vnc-proxy/cmd/rdp-vnc-proxy", "rdp-vnc-250b"), port(17), p, mtls.RDPVNCProxy, append(env,
			"VAULT_URL="+at(4), "AUDIT_URL="+at(1), "VIDEO_RECORDER_GRPC_URL="+at(16), "TARGET_TLS_ROOTS_FILE="+roots, "SESSION_BROKER_URL="+at(8), "RDP_VNC_PROXY_PUBLIC_ENDPOINT=127.0.0.1:"+port(17), "TARGET_ALLOWED_CIDRS=")...)
		return []string{"RDP_VNC_PROXY_URLS=" + at(17)}, append(env, "VIDEO_RECORDER_GRPC_URL="+at(16))
	}
	return s
}
