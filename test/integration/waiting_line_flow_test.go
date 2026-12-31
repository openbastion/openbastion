package integration_test

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
)

const waitingNotice, givenUpNotice = "this command waits for its recording", "given up, nothing was run"

// tcpGate carries connections to a service, unless it is shut. It reads nothing of them: they are mutual
// TLS from one end to the other.
type tcpGate struct {
	url, to string
	mu      sync.Mutex
	open    map[net.Conn]bool
	shut    bool
	lose    bool // the next answer
	lost    int
}

func startGate(t *testing.T, service string) *tcpGate {
	t.Helper()
	u, err := url.Parse(service)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	g := &tcpGate{url: "https://" + ln.Addr().String(), to: u.Host, open: map[net.Conn]bool{}}
	go func() {
		for {
			from, err := ln.Accept()
			if err != nil {
				return
			}
			go g.carry(from)
		}
	}()
	return g
}

func (g *tcpGate) carry(from net.Conn) {
	defer from.Close()
	g.mu.Lock()
	if g.shut {
		g.mu.Unlock()
		return
	}
	g.open[from] = true
	g.mu.Unlock()
	to, err := net.Dial("tcp", g.to)
	if err != nil {
		return
	}
	defer to.Close()
	go func() { _, _ = io.Copy(to, from); _ = to.Close() }()
	buffer := make([]byte, 32<<10)
	for {
		n, err := to.Read(buffer)
		if err != nil {
			return
		}
		g.mu.Lock()
		lose := g.lose
		if lose {
			g.lose = false
			g.lost++
		}
		g.mu.Unlock()
		if lose {
			return
		}
		if _, err := from.Write(buffer[:n]); err != nil {
			return
		}
	}
}

func (g *tcpGate) set(shut bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.shut = shut
	if shut {
		for conn := range g.open {
			_ = conn.Close()
		}
		g.open = map[net.Conn]bool{}
	}
}

func (g *tcpGate) loseNextAnswer() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.lose = true
}

func (g *tcpGate) answersLost() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.lost
}

// ADR-0245 (b) on real processes over mutual TLS, a real bash and PostgreSQL: a line waits for the Audit
// Service, runs once when it is back, and never runs when it was given up, when its session is over, or
// after 30 seconds.
func TestPostgresFlow_ALineWaitsForTheAuditInsteadOfEndingItsSession(t *testing.T) {
	dsn, db := ownDatabase(t, "waiting")
	root, pki := repoRoot(t), newTestPKI(t)
	bin := func(pkg, name string) string { return buildBinary(t, root, pkg, "waiting-"+name) }
	auditBin := bin("./services/recording-audit/audit-service/cmd/audit-service", "audit")
	auditEnv := []string{"DATABASE_URL=" + dsn, "AUDIT_CHAIN_KEY_HEX=" + testKMSKeyHex(t), "AUDIT_ANCHOR_FILE=" + t.TempDir() + "/anchors.jsonl"}
	startAudit := func() *mtlsProc {
		return startMTLSService(t, root, auditBin, "20841", pki, mtls.AuditService, auditEnv...)
	}
	audit := startAudit()
	const authnURL, brokerURL = "https://127.0.0.1:20843", "https://127.0.0.1:20847"
	authz := startMTLSService(t, root, bin("./services/access/authorization/cmd/authorization", "authz"), "20842", pki, mtls.Authorization,
		"AUDIT_URL="+audit.baseURL, "AUTHENTICATION_URL="+authnURL)
	authn := startMTLSService(t, root, bin("./services/access/authentication/cmd/authentication", "authn"), "20843", pki, mtls.Authentication,
		"SKIP_DEMO_SEED=1", "AUDIT_URL="+audit.baseURL, "AUTHORIZATION_URL="+authz.baseURL)
	vault := startMTLSService(t, root, bin("./services/vault/password-vault/cmd/password-vault", "vault"), "20844", pki, mtls.PasswordVault,
		"SKIP_DEMO_SEED=1", "AUDIT_URL="+audit.baseURL, "AUTHORIZATION_URL="+authz.baseURL)
	// The recorder alone loses the Audit Service, so that a session can still be ended meanwhile.
	toAudit := startGate(t, audit.baseURL)
	recorder := startMTLSService(t, root, bin("./services/recording-audit/command-recorder/cmd/command-recorder", "recorder"), "20846", pki, mtls.CommandRecorder,
		"DATABASE_URL="+dsn, "KMS_KEY_HEX="+testKMSKeyHex(t), "AUDIT_URL="+toAudit.url, "AUTHORIZATION_URL="+authz.baseURL)
	toRecorder := startGate(t, recorder.baseURL)
	proxy := startMTLSService(t, root, bin("./services/proxy/ssh-proxy/cmd/ssh-proxy", "proxy"), "20848", pki, mtls.SSHProxy,
		"VAULT_URL="+vault.baseURL, "AUDIT_URL="+audit.baseURL, "RECORDER_URL="+toRecorder.url, "SESSION_BROKER_URL="+brokerURL,
		"RECORDING_POLICY=required", "SSH_PORT=20849", "SSH_PUBLIC_ENDPOINT=127.0.0.1:20849")
	broker := startMTLSService(t, root, bin("./services/access/session-broker/cmd/session-broker", "broker"), "20847", pki, mtls.SessionBroker,
		"AUTHENTICATION_URL="+authn.baseURL, "AUTHORIZATION_URL="+authz.baseURL, "VAULT_URL="+vault.baseURL, "AUDIT_URL="+audit.baseURL, "SSH_PROXY_URL="+proxy.baseURL)
	gateway := startService(t, root, bin("./services/access/api-gateway/cmd/api-gateway", "gateway"), "20840", pki.env(mtls.APIGateway,
		"AUTHENTICATION_URL="+authn.baseURL, "SESSION_BROKER_URL="+broker.baseURL, "VAULT_URL="+vault.baseURL, "AUTHORIZATION_URL="+authz.baseURL,
		"AUDIT_URL="+audit.baseURL, "COMMAND_RECORDER_URL="+recorder.baseURL, "CLIENT_LOGIN_BURST=50", "CLIENT_REQUEST_BURST=1000")...)

	const bare, judged, secret = "acc_waiting", "acc_waiting_policy", "waiting-target-secret"
	target, home := startBashTargetSSHServer(t, secret)
	admin := pki.clientAs(t, mtls.AdminCLI)
	login := func(name, role string) string {
		t.Helper()
		mtlsCreateUser(t, admin, authn.baseURL, name, name+"-long-password", strings.Split(role, ","))
		token, status := gatewayLogin(t, gateway.baseURL, name, name+"-long-password")
		if status != http.StatusOK {
			t.Fatalf("login %s: %d", name, status)
		}
		return token
	}
	adminToken := login("waiting-admin", "platform-admin,vault-admin")
	for _, p := range [][3]string{{"waiting-vault", "vault-admin", "vault:account-admin:*"}, {"waiting-open", "dba", "vault:account:*"}} {
		if got := gatewayCreatePolicy(t, gateway.baseURL, adminToken, p[0], p[1], p[2], "allow", ""); got != http.StatusCreated {
			t.Fatalf("policy %s: %d", p[0], got)
		}
	}
	for _, account := range []string{bare, judged} {
		if got := gatewayOnboardAccount(t, gateway.baseURL, adminToken, account, account, "root", target, secret); got != http.StatusCreated {
			t.Fatalf("onboard: %d", got)
		}
	}
	if code, _, answer := rawRequest(t, http.MethodPut, gateway.baseURL+"/vault/accounts/"+judged+"/command-policy", adminToken,
		`{"commandPolicy":{"rules":[{"command":"reboot","outcome":"deny"}],"otherwise":"allow"}}`); code != http.StatusOK {
		t.Fatalf("command policy: %d %s", code, answer)
	}
	holder := login("waiting-holder", "dba")
	connect := func(account string) (string, *shell) {
		t.Helper()
		sess, status := gatewayCreateSession(t, gateway.baseURL, holder, "", nil, account)
		if status != http.StatusCreated {
			t.Fatalf("create: %d", status)
		}
		endpoint, ticket, status := gatewayConnect(t, gateway.baseURL, holder, sess.ID)
		if status != http.StatusOK {
			t.Fatalf("connect: %d", status)
		}
		sh := openShell(t, endpoint, ticket)
		sh.waitFor("ready> ")
		return sess.ID, sh
	}
	typeKeys := func(sh *shell, keys ...string) {
		t.Helper()
		for _, k := range keys {
			if _, err := io.WriteString(sh.stdin, k); err != nil {
				t.Fatal(err)
			}
			time.Sleep(350 * time.Millisecond)
		}
	}
	made := func(name string) bool {
		_, err := os.Stat(filepath.Join(home, name))
		return err == nil
	}
	appears := func(name string) {
		t.Helper()
		waitUntil(t, 10*time.Second, name+" to be made", func() bool { return made(name) })
	}
	runs := func(name string) string { // what `echo x >> name` wrote: one line each time it ran
		raw, _ := os.ReadFile(filepath.Join(home, name))
		return string(raw)
	}
	recorded := func(session string) (entries, unconfirmed int) {
		t.Helper()
		if err := db.QueryRow(`SELECT (SELECT count(*) FROM session_command_entries WHERE session_id = $1),
			(SELECT count(*) FROM recording_checkpoint_outbox WHERE session_id = $1 AND status <> 'delivered')`, session).Scan(&entries, &unconfirmed); err != nil {
			t.Fatal(err)
		}
		return
	}

	t.Run("the Audit Service restarts while a command is typed", func(t *testing.T) {
		id, sh := connect(bare)
		typeKeys(sh, "echo x >> before\r")
		appears("before")
		stopService(t, audit.runningService)
		typeKeys(sh, "echo x >> during\r")
		sh.waitFor(waitingNotice)
		typeKeys(sh, "echo x >> ignored\r")
		if made("during") {
			t.Fatal("the command ran before it was recorded")
		}
		audit = startAudit()
		appears("during")
		typeKeys(sh, "echo x >> after\r")
		appears("after")
		if made("ignored") || runs("during") != "x\n" {
			t.Errorf("what was typed meanwhile ran: %v; the command ran as %q", made("ignored"), runs("during"))
		}
		if n, unconfirmed := recorded(id); n != 3 || unconfirmed != 0 {
			t.Errorf("%d entries, %d unconfirmed, for 3 commands", n, unconfirmed)
		}
	})

	t.Run("the answer is lost after the command was recorded", func(t *testing.T) {
		id, sh := connect(bare)
		typeKeys(sh, "echo x >> first\r")
		appears("first")
		toRecorder.loseNextAnswer()
		typeKeys(sh, "echo x >> lost\r")
		appears("lost")
		if n, unconfirmed := recorded(id); toRecorder.answersLost() != 1 || runs("lost") != "x\n" || n != 2 || unconfirmed != 0 {
			t.Errorf("%d answers lost, ran as %q, %d entries, %d unconfirmed", toRecorder.answersLost(), runs("lost"), n, unconfirmed)
		}
	})

	for _, account := range []string{bare, judged} {
		t.Run("Ctrl-C, on "+account, func(t *testing.T) {
			_, sh := connect(account)
			toAudit.set(true)
			never, after := "never-"+account, "after-"+account
			typeKeys(sh, "touch "+never, "\r")
			sh.waitFor(waitingNotice)
			typeKeys(sh, "\x03")
			sh.waitFor(givenUpNotice)
			toAudit.set(false)
			typeKeys(sh, "\r", "touch "+after+"\r")
			appears(after)
			if made(never) {
				t.Error("a command that was given up ran")
			}
			if strings.Contains(sh.output(), "session ended") {
				t.Errorf("the session ended: %q", sh.output())
			}
		})
	}

	t.Run("a session that is over, and an absence that lasts", func(t *testing.T) {
		revokedID, revoked := connect(bare)
		leftID, left := connect(bare)
		_, long := connect(bare)
		judgedID, cut := connect(judged)
		toAudit.set(true)
		begun := time.Now()
		for name, sh := range map[string]*shell{"revoked": revoked, "left": left, "long": long, "cut": cut} {
			if _, err := io.WriteString(sh.stdin, "touch "+name+"\r"); err != nil {
				t.Fatal(err)
			}
		}
		for _, sh := range []*shell{revoked, left, long, cut} {
			sh.waitFor(waitingNotice)
		}
		for _, id := range []string{revokedID, judgedID} {
			if code, _, raw := rawRequest(t, http.MethodDelete, gateway.baseURL+"/sessions/"+id, holder, ""); code/100 != 2 {
				t.Fatalf("end the session: %d %s", code, raw)
			}
		}
		_ = left.close()
		revoked.waitClosed()
		cut.waitClosed()
		if took := time.Since(begun); took > 15*time.Second {
			t.Errorf("a revoked session waited %v", took)
		}
		select {
		case <-long.closed:
		case <-time.After(40 * time.Second):
			t.Fatal("the session goes on")
		}
		if took := time.Since(begun); took < 25*time.Second || took > 36*time.Second || !strings.Contains(long.output(), "recording is unavailable") {
			t.Errorf("ended after %v: %q", took, long.output())
		}
		toAudit.set(false)
		mark := func() (n int) {
			if err := db.QueryRow(`SELECT count(*) FROM session_command_entries WHERE session_id = $1`, leftID).Scan(&n); err != nil {
				t.Fatal(err)
			}
			return n
		}
		// The Command Recorder has the line, unconfirmed, and what says that it did not run.
		waitUntil(t, 10*time.Second, "the recording to say that the line was given up", func() bool { return mark() == 2 })
		for _, name := range []string{"revoked", "left", "long", "cut"} {
			if made(name) {
				t.Errorf("%s: the command reached the target", name)
			}
		}
	})
	if out := fmt.Sprint(proxy.out, recorder.out); strings.Contains(out, "touch never") {
		t.Error("a log has the command")
	}
}

// The same in a pod of a real cluster, from the terminal of a browser.
func TestKubernetesFlow_ALineWaitsForTheAuditInsteadOfEndingItsSession(t *testing.T) {
	rig := startKubernetesRig(t, 20950, "", "")
	account := rig.account("waiting", nil)
	open := func() (string, *podTerminal) {
		t.Helper()
		id := rig.session(account)
		term, ready := rig.gateway.attachPod(rig.alice, id)
		if !ready {
			t.Fatalf("no shell: %+v\n%s", term.closed, rig.proxy.out)
		}
		term.typeKeys("cd /tmp\r")
		term.until("/tmp # ")
		return id, term
	}
	reads := func(name string) string {
		return rig.cluster.inPod(t, "web-0", "cat /tmp/"+name+" 2>/dev/null || echo none")
	}
	id, term := open()
	_, closed := open()

	stopService(t, rig.audit.runningService)
	term.typeKeys("echo x >> during\r")
	closed.typeKeys("echo x >> closed\r")
	closed.until(waitingNotice)
	_ = closed.conn.CloseNow()
	term.until(waitingNotice)
	term.typeKeys("echo x >> ignored\r")
	time.Sleep(time.Second)
	if got := reads("during"); got != "none" {
		t.Fatalf("the command ran before it was recorded: %q", got)
	}
	rig.audit = rig.startAudit()
	waitUntil(t, 10*time.Second, "the command to run", func() bool { return reads("during") == "x" })

	stopService(t, rig.audit.runningService)
	term.typeKeys("echo x >> never")
	term.typeKeys("\r")
	term.until(waitingNotice)
	term.typeKeys("\x03")
	term.until(givenUpNotice)
	rig.audit = rig.startAudit()
	term.typeKeys("echo x >> after\r")
	waitUntil(t, 10*time.Second, "the next command to run", func() bool { return reads("after") == "x" })
	for _, name := range []string{"closed", "ignored", "never"} {
		if got := reads(name); got != "none" {
			t.Errorf("%s ran: %q", name, got)
		}
	}
	recording := rig.gateway.must(rig.auditor, http.MethodGet, "/sessions/"+id+"/recording?pageSize=100", nil, http.StatusOK)
	if n := strings.Count(recording, "during"); n != 1 {
		t.Errorf("the command is recorded %d times: %s", n, recording)
	}
	if !strings.Contains(recording, "given up before it was recorded, and not run: echo x") {
		t.Errorf("the recording does not say what was given up: %s", recording)
	}
}
