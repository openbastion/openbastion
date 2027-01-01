package integration_test

// ADR-0237 (a) on real processes over mutual TLS, against a real PostgreSQL that speaks TLS: what the
// workbench runs is what is recorded, and nothing runs that is not.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/workbench"
	"github.com/openbastion/openbastion/pkg/workbench/pgtest"
)

type workbenchAPI struct {
	t   *testing.T
	url string
}

func (a workbenchAPI) call(token, method, path string, body any) (int, string, http.Header) {
	a.t.Helper()
	data, _ := json.Marshal(body)
	req, err := http.NewRequest(method, a.url+path, strings.NewReader(string(data)))
	if err != nil {
		a.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, strings.TrimSpace(string(out)), resp.Header
}

func (a workbenchAPI) must(token, method, path string, body any, want int) string {
	a.t.Helper()
	status, out, _ := a.call(token, method, path, body)
	if status != want {
		a.t.Fatalf("%s %s: %d %s, want %d", method, path, status, out, want)
	}
	return out
}

// workbenchTab is one connection of a session, as a browser opens it.
type workbenchTab struct {
	t     *testing.T
	conn  *websocket.Conn
	first map[string]any
}

func (a workbenchAPI) open(token, session string) *workbenchTab {
	a.t.Helper()
	status, out, header := a.call(token, http.MethodPost, "/sessions/"+session+"/connect", map[string]any{"transport": "workbench"})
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
	conn, _, err := websocket.Dial(context.Background(), a.url+jsonField(a.t, out, "attach"), &websocket.DialOptions{HTTPHeader: http.Header{"Cookie": {cookie}}, Subprotocols: []string{workbench.BrowserSubprotocol}})
	if err != nil {
		a.t.Fatal(err)
	}
	a.t.Cleanup(func() { _ = conn.CloseNow() })
	conn.SetReadLimit(workbench.MaxResponseBytes)
	tab := &workbenchTab{t: a.t, conn: conn}
	tab.send(map[string]any{"type": "attach", "ticket": jsonField(a.t, string(issued), "ticket")})
	tab.first = tab.read()
	return tab
}

func (w *workbenchTab) send(message map[string]any) {
	w.t.Helper()
	data, _ := json.Marshal(message)
	if err := w.conn.Write(context.Background(), websocket.MessageText, data); err != nil {
		w.t.Fatal(err)
	}
}

func (w *workbenchTab) read() map[string]any {
	w.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second) // a statement waits 30 for its recording
	defer cancel()
	_, data, err := w.conn.Read(ctx)
	if err != nil {
		w.t.Fatalf("the workbench closed without a word: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		w.t.Fatal(err)
	}
	return out
}

func (w *workbenchTab) run(text string) map[string]any {
	w.t.Helper()
	w.send(map[string]any{"type": "query", "id": "q", "text": text})
	return w.read()
}

func cell(answer map[string]any) string {
	rows, _ := answer["rows"].([]any)
	if len(rows) == 0 {
		return "no row"
	}
	return fmt.Sprint(rows[0].([]any)[0])
}

// workbenchRig is an installation that opens one real PostgreSQL, and others if there are: its services as processes over
// mutual TLS, on the ten ports from base, and three people.
type workbenchRig struct {
	db                                                   *sql.DB
	target                                               *pgtest.Server
	gateway                                              workbenchAPI
	admin, alice, auditor                                string // tokens
	run, good, stranger                                  string
	ask                                                  map[string]any
	session                                              func(account string) string
	audit, authorization, vault, recorder, proxy, broker *mtlsProc
	startRecorder, startAudit                            func() *mtlsProc
	toAudit, toRecorder                                  *tcpGate // of the recorder, and of the proxy
	native, nativeRedis, nativeMySQL, nativeMongoDB      string   // where native clients connect
	nativeSQLServer                                      string
	nativeAuthority                                      string // the file of the authority they check
	site                                                 *remoteSite
}

func startWorkbenchRig(t *testing.T, base int, adminUI, portal string, others ...[]byte) *workbenchRig {
	t.Helper()
	return startWorkbenchRigIn(t, base, "127.0.0.0/8", nil, adminUI, portal, others...)
}

// startWorkbenchRigIn is that installation, whose own network holds the targets of reached. With site, they
// are in that remote site instead (ADR-0250).
func startWorkbenchRigIn(t *testing.T, base int, reached string, site *remoteSite, adminUI, portal string, others ...[]byte) *workbenchRig {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set — skipping PostgreSQL-backed integration test (see /NOTES_SANDBOX.md)")
	}
	target, stop, err := pgtest.Start()
	if err != nil {
		if os.Getenv("REQUIRE_POSTGRES_SERVER") != "" {
			t.Fatal(err)
		}
		t.Skip("no PostgreSQL server programs: ", err)
	}
	t.Cleanup(stop)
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
	bin := func(path, name string) string { return buildBinary(t, root, path, name+"-237") }
	run := fmt.Sprint(time.Now().UnixNano())
	const secret = "canary-password-of-the-target"
	target.Psql(t, `CREATE ROLE app LOGIN PASSWORD '`+secret+`'; CREATE TABLE public.customers (id int, name text);
		INSERT INTO public.customers VALUES (1, 'canary-of-the-data'); GRANT SELECT, INSERT ON public.customers TO app;`)
	authority, authorities := filepath.Join(t.TempDir(), "targets.pem"), target.Authority
	for _, other := range others {
		authorities = append(authorities, other...)
	}
	if err := os.WriteFile(authority, authorities, 0o600); err != nil {
		t.Fatal(err)
	}

	truncateAuditEvents(t, db)
	t.Cleanup(func() { truncateAuditEvents(t, db) })
	auditBin := bin("./services/recording-audit/audit-service/cmd/audit-service", "audit")
	auditKey, anchors := testKMSKeyHex(t), t.TempDir()+"/anchors.jsonl"
	startAudit := func() *mtlsProc {
		return startMTLSService(t, root, auditBin, port(1), p, mtls.AuditService, "DATABASE_URL="+dsn, "AUDIT_CHAIN_KEY_HEX="+auditKey, "AUDIT_ANCHOR_FILE="+anchors)
	}
	audit := startAudit()
	toAudit, toRecorder := startGate(t, at(1)), startGate(t, at(5))
	authorization := startMTLSService(t, root, bin("./services/access/authorization/cmd/authorization", "authorization"), port(2), p, mtls.Authorization,
		"DATABASE_URL="+dsn, "AUDIT_URL="+at(1), "AUTHENTICATION_URL="+at(3))
	startMTLSService(t, root, bin("./services/access/authentication/cmd/authentication", "authentication"), port(3), p, mtls.Authentication,
		"DATABASE_URL="+dsn, "AUDIT_URL="+at(1), "TOKEN_SIGNING_KEY_HEX="+testKMSKeyHex(t), "SKIP_DEMO_SEED=1")
	siteEnv := site.start(t, root, p, base, dsn)
	vault := startMTLSService(t, root, bin("./services/vault/password-vault/cmd/password-vault", "password-vault"), port(4), p, mtls.PasswordVault, append(siteEnv,
		"SKIP_DEMO_SEED=1", "AUTHORIZATION_URL="+at(2), "AUDIT_URL="+at(1),
		"DATABASE_PER_SESSION_ACCOUNTS=true", "TARGET_TLS_ROOTS_FILE="+authority, "TARGET_ALLOWED_CIDRS="+reached)...)
	recorderBin := bin("./services/recording-audit/command-recorder/cmd/command-recorder", "command-recorder")
	recorderKey := testKMSKeyHex(t)
	startRecorder := func() *mtlsProc {
		return startMTLSService(t, root, recorderBin, port(5), p, mtls.CommandRecorder,
			"DATABASE_URL="+dsn, "KMS_KEY_HEX="+recorderKey, "AUTHORIZATION_URL="+at(2), "AUDIT_URL="+toAudit.url)
	}
	recorder := startRecorder()
	// The certificate of the native listener is one that people's software checks: not the internal one.
	certificate, certificateKey, clientAuthority, _, _, err := pgtest.Issue()
	if err != nil {
		t.Fatal(err)
	}
	files := t.TempDir()
	for name, content := range map[string][]byte{"native.pem": certificate, "native.key": certificateKey, "native-ca.pem": clientAuthority} {
		if err := os.WriteFile(filepath.Join(files, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	proxy := host.start(t, bin("./services/proxy/database-proxy/cmd/database-proxy", "database-proxy"), mtls.DatabaseProxy, append(siteEnv,
		"VAULT_URL="+at(4), "AUDIT_URL="+at(1), "COMMAND_RECORDER_URL="+toRecorder.url, "DATABASE_ENGINES=postgresql,mysql,redis,mongodb,sqlserver", "PROXY_DRAIN_SECONDS=600",
		"TARGET_TLS_ROOTS_FILE="+authority, "TARGET_ALLOWED_CIDRS="+reached,
		"DATABASE_NATIVE_LISTEN=postgresql=127.0.0.1:"+port(7)+",mysql=127.0.0.1:"+port(10)+",redis=127.0.0.1:"+port(6)+",mongodb=127.0.0.1:"+port(11)+",sqlserver=127.0.0.1:"+port(12),
		"DATABASE_NATIVE_PUBLIC_ENDPOINT=postgresql="+pgtest.ServerName+":"+port(7)+",mysql="+pgtest.ServerName+":"+port(10)+",redis="+pgtest.ServerName+":"+port(6)+",mongodb="+pgtest.ServerName+":"+port(11)+",sqlserver="+pgtest.ServerName+":"+port(12),
		"DATABASE_NATIVE_TLS_CERT_FILE="+filepath.Join(files, "native.pem"), "DATABASE_NATIVE_TLS_KEY_FILE="+filepath.Join(files, "native.key"))...)
	broker := startMTLSService(t, root, bin("./services/access/session-broker/cmd/session-broker", "session-broker"), port(8), p, mtls.SessionBroker, append(site.brokerEnv(),
		"AUTHORIZATION_URL="+at(2), "AUTHENTICATION_URL="+at(3), "VAULT_URL="+at(4), "AUDIT_URL="+at(1),
		"INTERNAL_SOCKET_DIR="+host.dir, "BREAKGLASS_MAX_MINUTES=30", "BREAKGLASS_APPROVAL=disabled")...)
	gateway := workbenchAPI{t, startService(t, root, bin("./services/access/api-gateway/cmd/api-gateway", "api-gateway"), port(9), p.env(mtls.APIGateway, append(append(siteEnv, site.gatewayEnv()...), "INTERNAL_SOCKET_DIR="+host.dir,
		"AUTHENTICATION_URL="+at(3), "AUTHORIZATION_URL="+at(2), "SESSION_BROKER_URL="+at(8), "VAULT_URL="+at(4),
		"COMMAND_RECORDER_URL="+at(5), "AUDIT_URL="+at(1), "CLIENT_LOGIN_BURST=100", "CLIENT_REQUEST_BURST=600", "SESSION_ACTION_BURST=100", "SESSION_REQUEST_BURST=100", "VAULT_ACCOUNT_ACTION_BURST=50", "ADMIN_UI_DIR="+adminUI, "USER_PORTAL_DIR="+portal)...)...).baseURL}

	asCLI := p.clientAs(t, mtls.AdminCLI)
	login := func(name, role string) string {
		t.Helper()
		if status, raw := mustCall(t, asCLI, http.MethodPost, at(3)+"/auth/v1/users", map[string]any{"username": name + run, "displayName": name, "password": "a-long-password", "roles": []string{role + run}}); status != http.StatusCreated {
			t.Fatalf("user: %d %s", status, raw)
		}
		return jsonField(t, gateway.must("", http.MethodPost, "/auth/login", map[string]any{"username": name + run, "password": "a-long-password"}, http.StatusOK), "accessToken")
	}
	admin, alice, auditor := login("admin", "adm"), login("alice", "dba"), login("auditor", "aud")
	good, stranger := "acc_db_"+run, "acc_stranger_"+run
	for i, rule := range [][3]string{
		{"adm", "vault:account-admin:*", "*"}, {"dba", "vault:account:*", "session:create"}, {"dba", "breakglass:account:*", "session:breakglass"}, {"aud", "recording:session:*", "*"},
		{"adm", "agent-site:*", "*"},
	} {
		if _, err := db.Exec(`INSERT INTO policies (id, name, role, resource_pattern, action_pattern, effect) VALUES ($1, 'it', $2, $3, $4, 'allow')`, fmt.Sprintf("it237-%d-%s", i, run), rule[0]+run, rule[1], rule[2]); err != nil {
			t.Fatal(err)
		}
	}
	site.join(t, gateway, admin)
	site.allow(t, target.Addr)
	for id, pin := range map[string]string{good: target.Fingerprint, stranger: strings.Repeat("ab", 32)} {
		gateway.must(admin, http.MethodPost, "/vault/accounts", map[string]any{"id": id, "name": id, "username": "app", "targetHost": target.Addr, "protocol": "postgresql", "site": site.called(),
			"databaseName": "postgres", "rotationPolicy": "manual", "initialSecret": []byte(secret)}, http.StatusCreated)
		gateway.must(admin, http.MethodPut, "/vault/accounts/"+id+"/tls-pin", map[string]any{"tlsCertificateSha256": pin, "targetDomain": pgtest.ServerName}, http.StatusOK)
	}
	ask := map[string]any{"targetAccountId": good, "protocol": "postgresql", "justification": "ADR-0237", "durationMinutes": 10}
	session := func(account string) string {
		t.Helper()
		ask["targetAccountId"] = account
		return jsonField(t, gateway.must(alice, http.MethodPost, "/sessions", ask, http.StatusCreated), "id")
	}
	return &workbenchRig{site: site, db: db, target: target, gateway: gateway, admin: admin, alice: alice, auditor: auditor, run: run, good: good, stranger: stranger, ask: ask, session: session,
		audit: audit, authorization: authorization, vault: vault, recorder: recorder, proxy: proxy, broker: broker, startRecorder: startRecorder, startAudit: startAudit, toAudit: toAudit, toRecorder: toRecorder,
		native: "127.0.0.1:" + port(7), nativeRedis: "127.0.0.1:" + port(6), nativeMySQL: "127.0.0.1:" + port(10), nativeMongoDB: "127.0.0.1:" + port(11), nativeSQLServer: "127.0.0.1:" + port(12), nativeAuthority: filepath.Join(files, "native-ca.pem")}
}

func TestDatabaseWorkbench_AcrossRealProcesses_OverMutualTLS(t *testing.T) {
	rig := startWorkbenchRig(t, 20660, "", "")
	db, target, gateway, run, ask, session := rig.db, rig.target, rig.gateway, rig.run, rig.ask, rig.session
	admin, alice, auditor, good, stranger := rig.admin, rig.alice, rig.auditor, rig.good, rig.stranger

	// Read only, until the administrator says otherwise.
	id := session(good)
	tab := gateway.open(alice, id)
	if tab.first["type"] != "ready" || tab.first["mode"] != "read_only" || tab.first["protocol"] != "postgresql" || strings.Contains(fmt.Sprint(tab.first), "127.0.0.1") {
		t.Fatalf("%v", tab.first)
	}
	if got := tab.run("SELECT name FROM customers"); got["state"] != "ok" || cell(got) != "canary-of-the-data" {
		t.Fatalf("%v", got)
	}
	marker := filepath.Join(os.TempDir(), "workbench-"+run)
	for _, text := range []string{"INSERT INTO customers VALUES (2, 'x')", "COPY customers TO PROGRAM 'touch " + marker + "'", "COMMIT; INSERT INTO customers VALUES (2, 'x')", "COPY customers TO STDOUT"} {
		if got := tab.run(text); got["state"] == "ok" {
			t.Errorf("%s: %v", text, got)
		}
	}
	if n := target.Psql(t, "SELECT count(*) FROM customers"); n != "1" {
		t.Fatalf("a read-only session wrote: %s rows", n)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the target ran a program")
	}
	gateway.must(admin, http.MethodPut, "/vault/accounts/"+good+"/database-mode", map[string]any{"databaseMode": "read_write"}, http.StatusOK)
	writer := gateway.open(alice, id)
	if writer.first["mode"] != "read_write" {
		t.Fatalf("%v", writer.first)
	}
	if got := tab.run("INSERT INTO customers VALUES (2, 'x')"); got["state"] != "error" {
		t.Fatalf("the open connection changed its mode: %v", got)
	}
	if got := writer.run("BEGIN"); got["transaction"] != "open" {
		t.Fatalf("%v", got)
	}
	writer.run("INSERT INTO customers VALUES (2, 'undone')")
	writer.run("ROLLBACK")
	if got := writer.run("INSERT INTO customers VALUES (3, 'kept')"); got["state"] != "ok" || got["rowCount"] != 1.0 {
		t.Fatalf("%v", got)
	}
	if n := target.Psql(t, "SELECT string_agg(id::text, ',' ORDER BY id) FROM customers"); n != "1,3" {
		t.Fatalf("rows %s", n)
	}

	// The certificate is not the one pinned: the target never hears of the account.
	if got := gateway.open(alice, session(stranger)).first; got["type"] != "end" || got["code"] != "pin_mismatch" {
		t.Fatalf("%v", got)
	}
	// An emergency does not open a database, nor does a client that did not say what it is.
	ask["targetAccountId"], ask["breakGlass"] = good, true
	gateway.must(alice, http.MethodPost, "/sessions", ask, http.StatusConflict)
	delete(ask, "breakGlass")
	if out := gateway.must(alice, http.MethodPost, "/sessions/"+id+"/connect", map[string]any{}, http.StatusConflict); strings.Contains(out, "ticket") {
		t.Fatal(out)
	}
	if status, out, _ := gateway.call(admin, http.MethodPost, "/sessions/"+id+"/connect", map[string]any{"transport": "workbench"}); status != http.StatusForbidden {
		t.Fatalf("somebody else's session: %d %s", status, out)
	}

	// The recorder is gone: the statement does not reach the target, and the whole session ends.
	_ = rig.recorder.cmd.Process.Kill()
	_ = rig.recorder.cmd.Wait()
	if got := tab.run("SELECT 'must-not-reach-the-target'"); got["type"] != "end" || got["code"] != "recording_lost" {
		t.Fatalf("%v", got)
	}
	if got := writer.read(); got["code"] != "recording_lost" {
		t.Fatalf("the other tab: %v", got)
	}
	if target.Received(t, "must-not-reach-the-target") {
		t.Fatal("a statement nobody recorded reached the target")
	}
	if status, out, _ := gateway.call(alice, http.MethodPost, "/sessions/"+id+"/connect", map[string]any{"transport": "workbench"}); status != http.StatusServiceUnavailable {
		t.Fatalf("a connection without a recorder: %d %s", status, out)
	}
	rig.recorder = rig.startRecorder()

	// The end of the session stops what runs, on the target too, before it is confirmed.
	sleeper := gateway.open(alice, id)
	sleeper.send(map[string]any{"type": "query", "id": "q", "text": "SELECT pg_sleep(600)"})
	running := func() string {
		return target.Psql(t, "SELECT count(*) FROM pg_stat_activity WHERE usename = 'app' AND state = 'active'")
	}
	waitUntil(t, 10*time.Second, "the statement to run", func() bool { return running() == "1" })
	gateway.must(alice, http.MethodDelete, "/sessions/"+id, nil, http.StatusOK)
	if n := target.Psql(t, "SELECT count(*) FROM pg_stat_activity WHERE usename = 'app'"); n != "0" {
		t.Fatalf("%s connection(s) after the end was confirmed", n)
	}
	if got := sleeper.read(); got["type"] != "end" || got["code"] != "revoked" {
		t.Fatalf("%v", got)
	}

	// The record: each statement word for word, and how it ended.
	recording := gateway.must(auditor, http.MethodGet, "/sessions/"+id+"/recording?pageSize=100", nil, http.StatusOK)
	var page struct {
		Entries []struct {
			Kind, Command string
			Statement     int64
			Outcome       struct{ State, Code string }
		}
	}
	if err := json.Unmarshal([]byte(recording), &page); err != nil {
		t.Fatal(err)
	}
	ended, texts := map[int64]string{}, map[string]string{}
	for _, e := range page.Entries {
		if e.Kind == "outcome" {
			ended[e.Statement] = e.Outcome.State + " " + e.Outcome.Code
		}
	}
	for _, e := range page.Entries {
		if e.Kind == "statement" {
			texts[e.Command] = strings.TrimSpace(ended[e.Statement])
		}
	}
	for text, want := range map[string]string{"SELECT name FROM customers": "ok", "INSERT INTO customers VALUES (2, 'x')": "error 25006", "INSERT INTO customers VALUES (3, 'kept')": "ok", "SELECT pg_sleep(600)": "cancelled 57014"} {
		if texts[text] != want {
			t.Errorf("%s: %q, want %q", text, texts[text], want)
		}
	}
	if strings.Contains(recording, "canary-of-the-data") {
		t.Error("the record holds the data")
	}

	for action, want := range map[string]int{"vault.database_mode_set": 1, "session.database_opened": 3, "session.tls_certificate_mismatch": 1, "session.recording_lost": 2, "session.revoked": 1} {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE action = $1`, action).Scan(&n); err != nil || n != want {
			t.Errorf("%s: %d event(s), want %d (%v)", action, n, want, err)
		}
	}
	var leaked int
	if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE details::text LIKE '%canary%' OR details::text LIKE '%customers%'`).Scan(&leaked); err != nil || leaked != 0 {
		t.Errorf("%d event(s) hold a secret, data or a statement (%v)", leaked, err)
	}
	for name, proc := range map[string]*mtlsProc{"audit": rig.audit, "authorization": rig.authorization, "vault": rig.vault, "recorder": rig.recorder, "proxy": rig.proxy, "broker": rig.broker} {
		if out := proc.out.String(); strings.Contains(out, "canary") || strings.Contains(out, "customers") {
			t.Errorf("the log of %s holds a secret, data or a statement:\n%s", name, out)
		}
	}
}
