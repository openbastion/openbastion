package integration_test

// ADR-0238 on real processes over mutual TLS, against a real cluster (k3s): the shell that opens is in
// the pod that was checked, a line runs only once it is recorded, and the token is seen by nobody.

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/terminalstream"
	"github.com/openbastion/openbastion/pkg/workbench/pgtest"
)

// podTerminal is the web terminal of a session, as a browser opens it.
type podTerminal struct {
	t      *testing.T
	conn   *websocket.Conn
	screen string
	closed websocket.CloseError
}

// attachPod opens the terminal of a session. ready is false when the shell did not open: why is in closed.
func (a workbenchAPI) attachPod(token, session string) (term *podTerminal, ready bool) {
	a.t.Helper()
	term, first := a.attachTerminal(token, session)
	return term, strings.Contains(first, `"attached"`)
}

// attachTerminal opens the terminal of a session, and returns the first text it is told.
func (a workbenchAPI) attachTerminal(token, session string) (term *podTerminal, first string) {
	a.t.Helper()
	status, out, header := a.call(token, http.MethodPost, "/sessions/"+session+"/connect", map[string]any{"transport": "web_terminal"})
	if status != http.StatusOK {
		a.t.Fatalf("connect: %d %s", status, out)
	}
	cookie := strings.Split(header.Get("Set-Cookie"), ";")[0]
	req, _ := http.NewRequest(http.MethodPost, a.url+"/sessions/"+session+"/attach-ticket", strings.NewReader(`{"attachId":"`+jsonField(a.t, out, "attachId")+`"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Cookie", cookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer resp.Body.Close()
	issued, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		a.t.Fatalf("attach-ticket: %d %s", resp.StatusCode, issued)
	}
	conn, _, err := websocket.Dial(context.Background(), a.url+jsonField(a.t, out, "attach"), &websocket.DialOptions{HTTPHeader: http.Header{"Cookie": {cookie}}, Subprotocols: []string{terminalstream.BrowserSubprotocol}})
	if err != nil {
		a.t.Fatal(err)
	}
	a.t.Cleanup(func() { _ = conn.CloseNow() })
	term = &podTerminal{t: a.t, conn: conn}
	if err := conn.Write(context.Background(), websocket.MessageText, []byte(`{"type":"attach","ticket":"`+jsonField(a.t, string(issued), "ticket")+`"}`)); err != nil {
		a.t.Fatal(err)
	}
	kind, first := term.read()
	if kind != websocket.MessageText {
		return term, ""
	}
	return term, first
}

// read returns the next message; once the terminal is closed, nothing, and closed says why.
func (p *podTerminal) read() (websocket.MessageType, string) {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	kind, data, err := p.conn.Read(ctx)
	if err != nil && !errors.As(err, &p.closed) {
		p.t.Fatalf("the terminal ended without a word: %v; it showed %q", err, p.screen)
	}
	return kind, string(data)
}

func (p *podTerminal) typeKeys(keys string) {
	p.t.Helper()
	if err := p.conn.Write(context.Background(), websocket.MessageBinary, []byte(keys)); err != nil {
		p.t.Fatal(err)
	}
}

// until reads until the terminal has shown text, since the last call.
func (p *podTerminal) until(text string) {
	p.t.Helper()
	for !strings.Contains(p.screen, text) {
		kind, data := p.read()
		if kind != websocket.MessageBinary {
			p.t.Fatalf("closed (%s) before %q; it showed %q", p.closed.Reason, text, p.screen)
		}
		p.screen += data
	}
	p.screen = p.screen[strings.Index(p.screen, text)+len(text):]
}

// end reads to the end, and returns the reason given.
func (p *podTerminal) end() string {
	p.t.Helper()
	for p.closed.Code == 0 {
		_, data := p.read()
		p.screen += data
	}
	return p.closed.Reason
}

type kubernetesRig struct {
	db                                                  *sql.DB
	cluster                                             *kubernetesCluster
	gateway                                             workbenchAPI
	admin, alice, auditor, oncall                       string // tokens
	run, token                                          string
	audit, vault, recorder, proxy, broker, gw, workflow *mtlsProc
	startRecorder, startAudit                           func() *mtlsProc
	account                                             func(name string, change func(body, kubernetes map[string]any)) string
	session                                             func(account string) string
}

func startKubernetesRig(t *testing.T, base int, adminUI, portal string) *kubernetesRig {
	t.Helper()
	return startKubernetesRigIn(t, base, "127.0.0.0/8", nil, adminUI, portal)
}

// startKubernetesRigIn is that installation, whose own network holds the cluster if reached does. With site,
// the cluster is in that remote site instead (ADR-0250).
func startKubernetesRigIn(t *testing.T, base int, reached string, site *remoteSite, adminUI, portal string) *kubernetesRig {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set — skipping PostgreSQL-backed integration test (see /NOTES_SANDBOX.md)")
	}
	cluster := startKubernetes(t)
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	// The proxy listens where a deployment puts it: on its socket, and its two callers look for it there.
	host := newSocketHost(t)
	root, p := host.root, host.p
	port := func(n int) string { return strconv.Itoa(base + n) }
	at := func(n int) string { return "https://127.0.0.1:" + port(n) }
	bin := func(path, name string) string { return buildBinary(t, root, path, name+"-238") }
	run := fmt.Sprint(time.Now().UnixNano())

	truncateAuditEvents(t, db)
	t.Cleanup(func() { truncateAuditEvents(t, db) })
	auditBin := bin("./services/recording-audit/audit-service/cmd/audit-service", "audit")
	auditEnv := []string{"DATABASE_URL=" + dsn, "AUDIT_CHAIN_KEY_HEX=" + testKMSKeyHex(t), "AUDIT_ANCHOR_FILE=" + t.TempDir() + "/anchors.jsonl"}
	startAudit := func() *mtlsProc {
		return startMTLSService(t, root, auditBin, port(1), p, mtls.AuditService, auditEnv...)
	}
	audit := startAudit()
	startMTLSService(t, root, bin("./services/access/authorization/cmd/authorization", "authorization"), port(2), p, mtls.Authorization,
		"DATABASE_URL="+dsn, "AUDIT_URL="+at(1), "AUTHENTICATION_URL="+at(3))
	startMTLSService(t, root, bin("./services/access/authentication/cmd/authentication", "authentication"), port(3), p, mtls.Authentication,
		"DATABASE_URL="+dsn, "AUDIT_URL="+at(1), "TOKEN_SIGNING_KEY_HEX="+testKMSKeyHex(t), "SKIP_DEMO_SEED=1")
	vault := startMTLSService(t, root, bin("./services/vault/password-vault/cmd/password-vault", "password-vault"), port(4), p, mtls.PasswordVault,
		"DATABASE_URL="+dsn, "KMS_KEY_HEX="+testKMSKeyHex(t), "SKIP_DEMO_SEED=1", "AUTHORIZATION_URL="+at(2), "AUDIT_URL="+at(1))
	recorderBin, recorderKey := bin("./services/recording-audit/command-recorder/cmd/command-recorder", "command-recorder"), testKMSKeyHex(t)
	startRecorder := func() *mtlsProc {
		return startMTLSService(t, root, recorderBin, port(5), p, mtls.CommandRecorder,
			"DATABASE_URL="+dsn, "KMS_KEY_HEX="+recorderKey, "AUTHORIZATION_URL="+at(2), "AUDIT_URL="+at(1))
	}
	recorder := startRecorder()
	siteEnv := site.start(t, root, p, base, dsn)
	proxy := host.start(t, bin("./services/proxy/kubernetes-proxy/cmd/kubernetes-proxy", "kubernetes-proxy"), mtls.KubernetesProxy, append(siteEnv,
		"VAULT_URL="+at(4), "AUDIT_URL="+at(1), "COMMAND_RECORDER_URL="+at(5), "SESSION_BROKER_URL="+at(8), "KUBERNETES_ENABLED=true", "TARGET_ALLOWED_CIDRS="+reached, "PROXY_DRAIN_SECONDS=600")...)
	workflow := startMTLSService(t, root, bin("./services/access/workflow-service/cmd/workflow-service", "workflow-service"), port(6), p, mtls.WorkflowService,
		"AUTHENTICATION_URL="+at(3), "AUTHORIZATION_URL="+at(2), "AUDIT_URL="+at(1))
	broker := startMTLSService(t, root, bin("./services/access/session-broker/cmd/session-broker", "session-broker"), port(8), p, mtls.SessionBroker,
		"AUTHORIZATION_URL="+at(2), "AUTHENTICATION_URL="+at(3), "VAULT_URL="+at(4), "AUDIT_URL="+at(1), "WORKFLOW_SERVICE_URL="+at(6),
		"INTERNAL_SOCKET_DIR="+host.dir, "BREAKGLASS_MAX_MINUTES=30", "BREAKGLASS_APPROVAL=disabled")
	gateway := workbenchAPI{t, startService(t, root, bin("./services/access/api-gateway/cmd/api-gateway", "api-gateway"), port(9), p.env(mtls.APIGateway, append(siteEnv, "INTERNAL_SOCKET_DIR="+host.dir,
		"AUTHENTICATION_URL="+at(3), "AUTHORIZATION_URL="+at(2), "SESSION_BROKER_URL="+at(8), "WORKFLOW_SERVICE_URL="+at(6), "VAULT_URL="+at(4), "COMMAND_RECORDER_URL="+at(5), "AUDIT_URL="+at(1),
		"WEB_SSH_TERMINAL_ENABLED=true", "WEB_SSH_TERMINAL_STORE=memory", "OPENBASTION_ENV=test",
		"CLIENT_LOGIN_BURST=100", "CLIENT_REQUEST_BURST=600", "SESSION_ACTION_BURST=100", "SESSION_REQUEST_BURST=100", "VAULT_ACCOUNT_ACTION_BURST=50", "ADMIN_UI_DIR="+adminUI, "USER_PORTAL_DIR="+portal)...)...).baseURL}

	asCLI := p.clientAs(t, mtls.AdminCLI)
	login := func(name, role string) string {
		t.Helper()
		if status, raw := mustCall(t, asCLI, http.MethodPost, at(3)+"/auth/v1/users", map[string]any{"username": name + run, "displayName": name, "password": "a-long-password", "roles": []string{role + run}}); status != http.StatusCreated {
			t.Fatalf("user: %d %s", status, raw)
		}
		return jsonField(t, gateway.must("", http.MethodPost, "/auth/login", map[string]any{"username": name + run, "password": "a-long-password"}, http.StatusOK), "accessToken")
	}
	admin, alice, auditor, oncall := login("admin", "adm"), login("alice", "ops"), login("auditor", "aud"), login("oncall", "sre")
	for i, rule := range [][3]string{
		{"adm", "vault:account-admin:*", "*"}, {"ops", "vault:account:*", "session:create"}, {"ops", "breakglass:account:*", "session:breakglass"}, {"aud", "recording:session:*", "*"},
		{"ops", "command-review:account:*", "*"}, {"sre", "command-review:account:*", "*"}, {"adm", "agent-site:*", "*"},
	} {
		if _, err := db.Exec(`INSERT INTO policies (id, name, role, resource_pattern, action_pattern, effect) VALUES ($1, 'it', $2, $3, $4, 'allow')`, fmt.Sprintf("it238-%d-%s", i, run), rule[0]+run, rule[1], rule[2]); err != nil {
			t.Fatal(err)
		}
	}
	site.join(t, gateway, admin)
	site.allow(t, cluster.addr)
	rig := &kubernetesRig{db: db, cluster: cluster, gateway: gateway, admin: admin, alice: alice, auditor: auditor, oncall: oncall, run: run, token: cluster.token(t, "openbastion"),
		audit: audit, vault: vault, recorder: recorder, proxy: proxy, broker: broker, workflow: workflow, startRecorder: startRecorder, startAudit: startAudit}
	rig.account = func(name string, change func(body, kubernetes map[string]any)) string {
		t.Helper()
		id := "acc_k8s_" + name + "_" + run
		kubernetes := map[string]any{"certificateAuthority": cluster.authority, "serverName": "kubernetes", "namespace": "shop", "pod": "web-0", "container": "app", "command": []string{"/bin/sh"}}
		body := map[string]any{"id": id, "name": id, "username": "openbastion", "targetHost": cluster.addr, "site": site.called(), "protocol": "kubernetes", "rotationPolicy": "manual", "initialSecret": []byte(rig.token), "kubernetes": kubernetes}
		if change != nil {
			change(body, kubernetes)
		}
		gateway.must(admin, http.MethodPost, "/vault/accounts", body, http.StatusCreated)
		return id
	}
	rig.session = func(account string) string {
		t.Helper()
		return jsonField(t, gateway.must(alice, http.MethodPost, "/sessions", map[string]any{"targetAccountId": account, "protocol": "kubernetes", "justification": "ADR-0238", "durationMinutes": 10}, http.StatusCreated), "id")
	}
	return rig
}

// events returns the details of the audit events of a session, oldest first.
func (rig *kubernetesRig) events(t *testing.T, session, action string) []map[string]string {
	t.Helper()
	rows, err := rig.db.Query(`SELECT COALESCE(details::text, '{}') FROM audit_events WHERE action = $1 AND resource_id = $2 ORDER BY seq`, action, session)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []map[string]string
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		details := map[string]string{}
		if err := json.Unmarshal([]byte(raw), &details); err != nil {
			t.Fatal(err)
		}
		out = append(out, details)
	}
	return out
}

func TestKubernetesShell_AcrossRealProcesses_OverMutualTLS(t *testing.T) {
	rig := startKubernetesRig(t, 20880, "", "")
	cluster, gateway, alice := rig.cluster, rig.gateway, rig.alice
	good := rig.account("good", nil)

	id := rig.session(good)
	term, ready := gateway.attachPod(alice, id)
	if !ready {
		t.Fatalf("no shell: %+v\n%s", term.closed, rig.proxy.out)
	}
	t.Run("the shell is in the pod, and its lines are recorded", func(t *testing.T) {
		term.typeKeys("echo in-$(hostname) > /tmp/first; cat /tmp/first\r")
		term.until("in-web-0")
		if got := cluster.inPod(t, "web-0", "cat /tmp/first"); got != "in-web-0" {
			t.Fatalf("the pod holds %q", got)
		}
		uid := cluster.run(t, "kubectl", "-n", "shop", "get", "pod", "web-0", "-o", "jsonpath={.metadata.uid}")
		opened := rig.events(t, id, "session.kubernetes_opened")
		if len(opened) != 1 || opened[0]["pod_uid"] != uid || opened[0]["service_account"] != "web" || opened[0]["namespace"] != "shop" || opened[0]["container"] != "app" {
			t.Fatalf("audited %v, the pod is %s", opened, uid)
		}
		if recording := gateway.must(rig.auditor, http.MethodGet, "/sessions/"+id+"/recording?pageSize=100", nil, http.StatusOK); !strings.Contains(recording, "/tmp/first") {
			t.Fatalf("the record: %s", recording)
		}
	})
	t.Run("the size of the terminal is the browser's", func(t *testing.T) {
		if err := term.conn.Write(context.Background(), websocket.MessageText, []byte(`{"type":"resize","cols":97,"rows":31}`)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(300 * time.Millisecond) // a resize has no answer
		term.typeKeys("stty size\r")
		term.until("31 97")
	})
	t.Run("the cluster's own audit names the session", func(t *testing.T) {
		log := cluster.run(t, "cat", "/audit.log")
		if !strings.Contains(log, `"auditID":"`+id+`"`) || !strings.Contains(log, "system:serviceaccount:shop:openbastion") {
			t.Fatalf("session %s: %s", id, log)
		}
	})
	t.Run("an emergency does not open a pod, nor does somebody else", func(t *testing.T) {
		gateway.must(alice, http.MethodPost, "/sessions", map[string]any{"targetAccountId": good, "protocol": "kubernetes", "justification": "x", "durationMinutes": 10, "breakGlass": true}, http.StatusConflict)
		if status, out, _ := gateway.call(rig.admin, http.MethodPost, "/sessions/"+id+"/connect", map[string]any{"transport": "web_terminal"}); status != http.StatusForbidden {
			t.Fatalf("somebody else's session: %d %s", status, out)
		}
		if status, out, _ := gateway.call(alice, http.MethodPost, "/sessions/"+id+"/connect", map[string]any{}); status == http.StatusOK || strings.Contains(out, "ticket") {
			t.Fatalf("a client that is not the web terminal: %d %s", status, out)
		}
	})

	t.Run("what is refused never opens a shell", func(t *testing.T) {
		_, _, stranger, _, _, err := pgtest.Issue()
		if err != nil {
			t.Fatal(err)
		}
		strong := cluster.token(t, "strong")
		set := func(key string, value any) func(_, _ map[string]any) {
			return func(_, kubernetes map[string]any) { kubernetes[key] = value }
		}
		for name, c := range map[string]struct {
			change func(body, kubernetes map[string]any)
			reason string
		}{
			"authority": {set("certificateAuthority", string(stranger)), "pin_mismatch"},
			"name":      {set("serverName", "kubernetes.example"), "pin_mismatch"},
			"strong":    {func(body, _ map[string]any) { body["initialSecret"] = []byte(strong) }, "token_too_broad"},
			"badtoken": {func(body, _ map[string]any) {
				body["initialSecret"] = []byte(rig.token[:len(rig.token)-8] + "AAAAAAAA")
			}, "target_auth_failed"},
			"nopod":   {set("pod", "web-9"), "pod_unavailable"},
			"nobox":   {set("container", "other"), "pod_unavailable"},
			"node":    {set("pod", "node-0"), "node_access"},
			"noshell": {set("command", []string{"/bin/none"}), "shell_unavailable"},
		} {
			session := rig.session(rig.account(name, c.change))
			refused, ready := gateway.attachPod(alice, session)
			reason := refused.end()
			events := rig.events(t, session, "session.kubernetes_refused")
			// Only the runtime of the node knows that a program does not exist, once the shell was asked for.
			late := name == "noshell"
			if ready != late || reason != c.reason || len(events) != 1 || events[0]["reason"] != c.reason {
				t.Errorf("%s: ready=%t reason=%q, audited %v, want %s", name, ready, refused.closed.Reason, events, c.reason)
			}
			if opened := rig.events(t, session, "session.kubernetes_opened"); !late && len(opened) != 0 {
				t.Errorf("%s: audited as opened: %v", name, opened)
			}
		}
	})

	t.Run("the node is reached only once the account says so", func(t *testing.T) {
		account := rig.account("allowed", func(_, kubernetes map[string]any) { kubernetes["pod"] = "node-0" })
		gateway.must(alice, http.MethodPut, "/vault/accounts/"+account+"/kubernetes-node-access", map[string]any{"nodeAccessAllowed": true}, http.StatusForbidden)
		gateway.must(rig.admin, http.MethodPut, "/vault/accounts/"+account+"/kubernetes-node-access", map[string]any{"nodeAccessAllowed": true}, http.StatusOK)
		session := rig.session(account)
		node, ready := gateway.attachPod(alice, session)
		if !ready {
			t.Fatalf("%+v", node.closed)
		}
		if opened := rig.events(t, session, "session.kubernetes_opened"); len(opened) != 1 || opened[0]["node_access"] == "" {
			t.Fatalf("%v", opened)
		}
		_ = node.conn.CloseNow()
	})

	t.Run("a session cut while a program runs stops it, and says when it could not", func(t *testing.T) {
		for _, c := range []struct {
			name, line, process string
			remains             int
		}{
			{"a program that listens", "tail -f /etc/hostname", "tail -f /etc/hostname", 0},
			{"a program that does not", "trap '' INT; tail -f /etc/passwd", "tail -f /etc/passwd", 1},
		} {
			session := rig.session(good)
			busy, ready := gateway.attachPod(alice, session)
			if !ready {
				t.Fatalf("%s: %+v", c.name, busy.closed)
			}
			busy.typeKeys(c.line + "\r")
			waitUntil(t, 10*time.Second, c.name, func() bool { return cluster.programs(t, c.process) == "1" })
			gateway.must(alice, http.MethodDelete, "/sessions/"+session, nil, http.StatusOK)
			if reason := busy.end(); reason != "session_revoked" {
				t.Errorf("%s: the browser is told %q", c.name, reason)
			}
			// What did not stop may remain: under load, the runtime sometimes kills it when the proxy leaves.
			if n := cluster.programs(t, c.process); n != "0" && c.remains == 0 {
				t.Errorf("%s: %s left in the pod, want none", c.name, n)
			}
			if remain := rig.events(t, session, "session.process_may_remain"); len(remain) != c.remains {
				t.Errorf("%s: %d warning(s) in the audit, want %d", c.name, len(remain), c.remains)
			}
		}
	})

	t.Run("the operator chooses among the pods of a selection, and among no others", func(t *testing.T) {
		selection := func(token string) func(body, kubernetes map[string]any) {
			return func(body, kubernetes map[string]any) {
				delete(kubernetes, "pod")
				kubernetes["podSelector"] = "app=web"
				body["initialSecret"] = []byte(token)
			}
		}
		account := rig.account("picked", selection(cluster.token(t, "picker")))
		// node-0 has the label, and reaches its node; db-0 has another label.
		const offer = `{"type":"choose-pod","protocol":"kubernetes","channel":"terminal","pods":["web-0","web-1"],"cut":false}`
		choose := func(session, pod string) (*podTerminal, string) {
			t.Helper()
			picked, first := gateway.attachTerminal(alice, session)
			if first != offer {
				t.Fatalf("offered %q (%+v)", first, picked.closed)
			}
			if err := picked.conn.Write(context.Background(), websocket.MessageText, []byte(`{"type":"choose-pod","pod":"`+pod+`"}`)); err != nil {
				t.Fatal(err)
			}
			_, answer := picked.read()
			return picked, answer
		}
		session := rig.session(account)
		picked, answer := choose(session, "web-1")
		if !strings.Contains(answer, `"attached"`) {
			t.Fatalf("%q %+v\n%s", answer, picked.closed, rig.proxy.out)
		}
		picked.typeKeys("echo in-$(hostname) > /tmp/picked; cat /tmp/picked\r")
		picked.until("in-web-1")
		if opened := rig.events(t, session, "session.kubernetes_opened"); len(opened) != 1 || opened[0]["pod"] != "web-1" || opened[0]["pod_selector"] != "app=web" {
			t.Errorf("audited %v", opened)
		}
		_ = picked.conn.CloseNow()

		// The token of the account may open a shell in both: only the proxy keeps them closed.
		for _, pod := range []string{"db-0", "node-0"} {
			session := rig.session(account)
			refused, answer := choose(session, pod)
			if reason := refused.end(); answer != "" || reason != "pod_not_chosen" {
				t.Errorf("%s, named by hand: %q %q", pod, answer, reason)
			}
			if opened, events := rig.events(t, session, "session.kubernetes_opened"), rig.events(t, session, "session.kubernetes_refused"); len(opened) != 0 || len(events) != 1 || events[0]["reason"] != "pod_not_chosen" {
				t.Errorf("%s: opened %v, refused %v", pod, opened, events)
			}
		}

		session = rig.session(account)
		waiting, first := gateway.attachTerminal(alice, session)
		if first != offer {
			t.Fatalf("offered %q", first)
		}
		gateway.must(alice, http.MethodDelete, "/sessions/"+session, nil, http.StatusOK)
		if reason := waiting.end(); reason != "session_revoked" {
			t.Errorf("a session ended during the choice: %q", reason)
		}

		// A token that may read one pod by its name, but not list them.
		denied, first := gateway.attachTerminal(alice, rig.session(rig.account("nolist", selection(rig.token))))
		if reason := denied.end(); first != "" || reason != "cluster_forbidden" {
			t.Errorf("a token that cannot list: %q %q", first, reason)
		}
	})

	t.Run("without the recorder no line runs", func(t *testing.T) {
		_ = rig.recorder.cmd.Process.Kill()
		_ = rig.recorder.cmd.Wait()
		term.typeKeys("touch /tmp/must-not-exist\r")
		if reason := term.end(); reason != "recording_unavailable" {
			t.Fatalf("the browser is told %q", reason)
		}
		if got := cluster.inPod(t, "web-0", "ls /tmp"); got != "first" {
			t.Fatalf("a line nobody recorded ran: /tmp holds %q", got)
		}
		if status, out, _ := gateway.call(alice, http.MethodPost, "/sessions/"+rig.session(good)+"/connect", map[string]any{"transport": "web_terminal"}); status == http.StatusOK {
			t.Fatalf("a shell without a recorder: %s", out)
		}
		rig.recorder = rig.startRecorder()
	})

	t.Run("the proxy that stops takes no new shell, then ends those that are left", func(t *testing.T) {
		session := rig.session(good)
		last, ready := gateway.attachPod(alice, session)
		if !ready {
			t.Fatalf("%+v", last.closed)
		}
		last.typeKeys("tail -f /etc/group\r")
		waitUntil(t, 10*time.Second, "the program", func() bool { return cluster.programs(t, "tail -f /etc/group") == "1" })
		_ = rig.proxy.cmd.Process.Signal(syscall.SIGTERM)
		waitUntil(t, 5*time.Second, "the proxy to say it stops", func() bool { return strings.Contains(rig.proxy.out.String(), "no new session; 1 open") })
		if status, out, _ := gateway.call(alice, http.MethodPost, "/sessions/"+rig.session(good)+"/connect", map[string]any{"transport": "web_terminal"}); status != http.StatusServiceUnavailable {
			t.Errorf("a new shell: %d %s", status, out)
		}
		if n := cluster.programs(t, "tail -f /etc/group"); n != "1" {
			t.Errorf("%s program(s) while the proxy waits, want 1", n)
		}
		_ = rig.proxy.cmd.Process.Signal(syscall.SIGTERM) // told again: it does not wait any more
		if reason := last.end(); reason != "proxy_stopping" {
			t.Errorf("the browser is told %q", reason)
		}
		_ = rig.proxy.cmd.Wait()
		if n := cluster.programs(t, "tail -f /etc/group"); n != "0" {
			t.Errorf("%s program(s) left", n)
		}
	})

	t.Run("the token is nowhere", func(t *testing.T) {
		// The signature is the token's own; its base64 is how JSON carries a secret between services.
		signature := rig.token[strings.LastIndex(rig.token, ".")+1:]
		encoded := base64.StdEncoding.EncodeToString([]byte(rig.token))
		for name, proc := range map[string]*mtlsProc{"audit": rig.audit, "vault": rig.vault, "recorder": rig.recorder, "proxy": rig.proxy, "broker": rig.broker} {
			if out := proc.out.String(); out == "" || strings.Contains(out, signature) || strings.Contains(out, encoded[len(encoded)-100:]) {
				t.Errorf("the log of %s is empty, or holds the token", name)
			}
		}
		seen := gateway.must(rig.admin, http.MethodGet, "/vault/accounts?pageSize=100", nil, http.StatusOK) + gateway.must(rig.admin, http.MethodGet, "/vault/accounts/"+good, nil, http.StatusOK)
		if !strings.Contains(seen, good) || strings.Contains(seen, signature) || strings.Contains(seen, encoded[len(encoded)-100:]) {
			t.Error("the accounts lack this one, or hold the token")
		}
		for _, query := range []string{`SELECT count(*) FROM audit_events WHERE details::text LIKE '%' || $1 || '%'`, `SELECT count(*) FROM privileged_accounts a WHERE a::text LIKE '%' || $1 || '%'`} {
			var n int
			if err := rig.db.QueryRow(query, signature).Scan(&n); err != nil || n != 0 {
				t.Errorf("%s: %d (%v)", query, n, err)
			}
		}
	})
}
