package integration_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
	"github.com/openbastion/openbastion/pkg/mtls"
)

// hostAgent speaks the protocol of a Security Agent: what an intruder who holds its key could do.
type hostAgent struct {
	client *http.Client
	first  int64
}

func (a *hostAgent) post(path string, body []byte) (int, string) {
	resp, err := a.client.Post("https://host-telemetry"+path, "application/json", bytes.NewReader(body))
	if err != nil {
		return 0, err.Error()
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out)
}

// say sends the next events.
func (a *hostAgent) say(t *testing.T, events ...hostevents.Event) {
	t.Helper()
	body, n, err := hostevents.Batch{First: a.first, Version: "v1", Arch: "amd64", Events: events}.Encode()
	if err != nil || n != len(events) {
		t.Fatal(n, err)
	}
	if status, raw := a.post(hostevents.BatchPath, body); status != http.StatusOK {
		t.Fatalf("a batch: %d %s", status, raw)
	}
	a.first += int64(n)
}

// ADR-0251 (a) across real processes, under mutual TLS and on PostgreSQL: what the agent of a host says is
// kept under that host's name and read by whoever may, two instances share the agents, and what an intruder
// does with its key is refused or said.
func TestPostgresFlow_WhatASecurityAgentSaysIsReadByWhoeverMay(t *testing.T) {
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
	web, shop := "web-"+run, "shop-"+run
	truncateAuditEvents(t, db)
	t.Cleanup(func() { truncateAuditEvents(t, db) })

	bins := map[string]string{}
	for name, path := range map[string]string{
		"audit": "./services/recording-audit/audit-service/cmd/audit-service", "authorization": "./services/access/authorization/cmd/authorization",
		"authentication": "./services/access/authentication/cmd/authentication", "gateway": "./services/access/api-gateway/cmd/api-gateway",
		"host-telemetry": "./services/recording-audit/host-telemetry/cmd/host-telemetry",
	} {
		bins[name] = buildBinary(t, root, path, name+"-251")
	}
	const auditURL, authzURL, authnURL, gatewayURL = "https://127.0.0.1:21031", "https://127.0.0.1:21032", "https://127.0.0.1:21033", "http://127.0.0.1:21040"
	auditEnv := []string{"DATABASE_URL=" + dsn, "AUDIT_CHAIN_KEY_HEX=" + testKMSKeyHex(t), "AUDIT_ANCHOR_FILE=" + t.TempDir() + "/anchors.jsonl"}
	audit := startMTLSService(t, root, bins["audit"], "21031", p, mtls.AuditService, auditEnv...)
	startMTLSService(t, root, bins["authorization"], "21032", p, mtls.Authorization, "AUDIT_URL="+auditURL, "AUTHENTICATION_URL="+authnURL)
	startMTLSService(t, root, bins["authentication"], "21033", p, mtls.Authentication, "SKIP_DEMO_SEED=1", "AUDIT_URL="+auditURL)
	public, internal := newFront(t, "127.0.0.1:21036", "127.0.0.1:21037"), newFront(t, "127.0.0.1:21034", "127.0.0.1:21035")
	telemetry := map[string]*mtlsProc{}
	for i, name := range []string{"one", "two"} {
		telemetry[name] = startMTLSService(t, root, bins["host-telemetry"], fmt.Sprint(21034+i), p, mtls.HostTelemetry, "DATABASE_URL="+dsn, "AUTHORIZATION_URL="+authzURL,
			"AUDIT_URL="+auditURL, fmt.Sprintf("HOST_AGENT_LISTEN=127.0.0.1:%d", 21036+i), "HOST_AGENT_PUBLIC_ENDPOINT="+public.addr,
			"HOST_TELEMETRY_BASTION_ADDRESSES=192.0.2.0/24", "SESSION_BROKER_URL=https://127.0.0.1:1")
	}
	kill := func(proc *mtlsProc) { _ = proc.cmd.Process.Kill(); _ = proc.cmd.Wait() }
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("one:\n%s\ntwo:\n%s", telemetry["one"].out, telemetry["two"].out)
		}
	})
	startService(t, root, bins["gateway"], "21040", p.env(mtls.APIGateway, "AUTHENTICATION_URL="+authnURL, "AUTHORIZATION_URL="+authzURL, "AUDIT_URL="+auditURL, "HOST_TELEMETRY_URL=https://"+internal.addr,
		"SESSION_BROKER_URL=https://127.0.0.1:1", "VAULT_URL=https://127.0.0.1:2", "COMMAND_RECORDER_URL=https://127.0.0.1:3", "WORKFLOW_SERVICE_URL=https://127.0.0.1:4",
		"CLIENT_REQUEST_BURST=1000", "CLIENT_REQUEST_RATE_PER_MINUTE=6000", "CLIENT_LOGIN_BURST=20", "VAULT_ACCOUNT_ACTION_BURST=100", "OPENBASTION_ENV=test")...)

	admin := p.clientAs(t, mtls.AdminCLI)
	tokens := map[string]string{}
	for name, roles := range map[string][]string{"root-admin": {"platform-admin"}, "hosts": {"host-admin"}, "reader": {"host-reader"}, "web-reader": {"web-reader"}, "nobody": {"dba"}} {
		mtlsCreateUser(t, admin, authnURL, name, "password-123456", roles)
		tokens[name], _ = gatewayLogin(t, gatewayURL, name, "password-123456")
	}
	for _, pol := range [][3]string{{"host-admins", "host-admin", "host-agent:*"}, {"host-readers", "host-reader", "host-telemetry:*"}, {"web-readers", "web-reader", "host-telemetry:" + web}} {
		if status := gatewayCreatePolicy(t, gatewayURL, tokens["root-admin"], pol[0], pol[1], pol[2], "allow", "ignored"); status != http.StatusCreated {
			t.Fatalf("policy %s: %d", pol[0], status)
		}
	}
	api := func(as, method, path string, body any) (int, string) {
		t.Helper()
		raw, _ := json.Marshal(body)
		req, _ := http.NewRequest(method, gatewayURL+path, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+tokens[as])
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(out)
	}
	expect := func(as, method, path string, body any, want int) string {
		t.Helper()
		status, raw := api(as, method, path, body)
		if status != want {
			t.Fatalf("%s: %s %s: %d %s, want %d", as, method, path, status, raw, want)
		}
		return raw
	}
	trail := func(host string) (out []string) {
		t.Helper()
		rows, err := db.Query(`SELECT action, success, emitter, coalesce(details->>'reason', '') FROM audit_events WHERE resource_type = 'host' AND resource_id = $1 ORDER BY seq`, host)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var action, emitter, reason string
			var success bool
			if err := rows.Scan(&action, &success, &emitter, &reason); err != nil {
				t.Fatal(err)
			}
			if emitter != mtls.HostTelemetry {
				t.Errorf("%s comes from %q", action, emitter)
			}
			out = append(out, strings.TrimSpace(fmt.Sprint(action, " ", success, " ", reason)))
		}
		return out
	}
	eventually := func(what string, within time.Duration, is func() bool) {
		t.Helper()
		for end := time.Now().Add(within); !is(); time.Sleep(100 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("not within %s: %s", within, what)
			}
		}
	}
	type page struct {
		Items []struct {
			ID             int64     `json:"id"`
			Host           string    `json:"host"`
			Kind           string    `json:"kind"`
			At             time.Time `json:"at"`
			ReceivedAt     time.Time `json:"receivedAt"`
			Account        string    `json:"account"`
			ClaimedSession string    `json:"claimedSession"`
		} `json:"items"`
		NextCursor string `json:"nextCursor"`
	}
	read := func(as, query string) page {
		t.Helper()
		var out page
		if err := json.Unmarshal([]byte(expect(as, "GET", "/host-events"+query, nil, 200)), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	// The hosts belong to who administers them, whatever the body says of who asks.
	declare := func(name string) map[string]any {
		return map[string]any{"name": name, "addresses": []string{name + ".example"}, "actorRoles": []string{"host-admin"}}
	}
	for _, as := range []string{"nobody", "reader", "web-reader", "root-admin"} {
		expect(as, "POST", "/hosts", declare(web), 403)
		expect(as, "GET", "/hosts", nil, 403)
	}
	connect := func(protocol string, key tls.Certificate) *http.Client {
		transport := &http.Transport{MaxConnsPerHost: 1, DialTLSContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&tls.Dialer{Config: agentlink.Telemetry.ClientTLS(protocol, key, p.roots(), p.domain)}).DialContext(ctx, "tcp", public.addr)
		}}
		t.Cleanup(transport.CloseIdleConnections)
		return &http.Client{Transport: transport, Timeout: 15 * time.Second}
	}
	secrets := []string{}
	enrol := func(name string) (*hostAgent, tls.Certificate) {
		t.Helper()
		e, err := agentlink.ReadEnrollment([]byte(expect("hosts", "POST", "/hosts", declare(name), 201)))
		if err != nil || e.Server != public.addr {
			t.Fatalf("%+v: %v", e, err)
		}
		secrets = append(secrets, e.Token)
		key, _, err := agentlink.NewKey()
		if err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(hostevents.EnrollRequest{Token: e.Token})
		if status, raw := (&hostAgent{client: connect(agentlink.Telemetry.Enroll, key)}).post(hostevents.EnrollPath, body); status != 200 || !strings.Contains(raw, name) {
			t.Fatalf("%d %s", status, raw)
		}
		other, _, _ := agentlink.NewKey()
		if status, _ := (&hostAgent{client: connect(agentlink.Telemetry.Enroll, other)}).post(hostevents.EnrollPath, body); status != 403 {
			t.Fatalf("a token serves twice: %d", status)
		}
		return &hostAgent{client: connect(agentlink.Telemetry.Link, key), first: 1}, key
	}
	onWeb, webKey := enrol(web)
	onShop, _ := enrol(shop)
	expect("hosts", "POST", "/hosts/"+web+"/enrollment", nil, 409)
	expect("hosts", "POST", "/hosts", declare(web), 409)

	now := time.Now().UTC().Truncate(time.Microsecond)
	login := func(account, session string, ago time.Duration) hostevents.Event {
		return hostevents.Event{Kind: hostevents.KindLogin, At: now.Add(-ago), Account: account, Method: "publickey", Address: "192.0.2.7", Port: 4022, Session: session}
	}
	onWeb.say(t, hostevents.Event{Kind: hostevents.KindStarted, At: now.Add(-time.Hour)}, login("alice", "session_ffffffffffffffff", 30*time.Minute), login("bob", "", 20*time.Minute))
	onShop.say(t, login("carol"+run, "", 10*time.Minute))

	// Each reads what they may; nothing of it is for who administers, and each reading is audited first.
	if got := read("reader", "?account=carol"+run); len(got.Items) != 1 || got.Items[0].Host != shop {
		t.Fatalf("%+v", got)
	}
	if got := read("web-reader", "?host="+web+"&kind=ssh.login"); len(got.Items) != 2 || got.Items[0].Account != "bob" || got.Items[1].ClaimedSession != "session_ffffffffffffffff" {
		t.Fatalf("%+v", got)
	}
	for as, query := range map[string]string{"hosts": "", "nobody": "", "web-reader": "", "root-admin": "?host=" + web} {
		expect(as, "GET", "/host-events"+query, nil, 403)
	}
	expect("web-reader", "GET", "/host-events?host="+shop, nil, 403)
	var readings int
	if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE action = 'host.telemetry_read' AND actor_id <> '' AND emitter = 'host-telemetry'`).Scan(&readings); err != nil || readings != 2 {
		t.Fatalf("%d readings audited: %v", readings, err)
	}
	first := read("reader", "?host="+web+"&limit=2")
	if rest := read("reader", "?host="+web+"&limit=2&cursor="+url.QueryEscape(first.NextCursor)); len(first.Items) != 2 || len(rest.Items) != 1 || rest.NextCursor != "" || rest.Items[0].Kind != hostevents.KindStarted {
		t.Fatalf("%+v, then %+v", first, rest)
	}

	// S2, T6: an agent names no other host, and puts nothing in the past of its own: when each event came is
	// Host Telemetry's word.
	forged := fmt.Sprintf(`{"first":%d,"events":[{"host":%q,"kind":"collection.started","at":%q}]}`, onWeb.first, shop, now.Format(time.RFC3339))
	if status, _ := onWeb.post(hostevents.BatchPath, []byte(forged)); status != 400 {
		t.Fatalf("an event that names another host: %d", status)
	}
	onWeb.say(t, login("alice", "", 20*time.Hour))
	if got := read("reader", "?host="+web+"&to="+url.QueryEscape(now.Add(-19*time.Hour).Format(time.RFC3339))+"&from="+url.QueryEscape(now.Add(-21*time.Hour).Format(time.RFC3339))); len(got.Items) != 1 || time.Since(got.Items[0].ReceivedAt) > time.Minute {
		t.Fatalf("%+v", got)
	}

	// T5: a batch sent again is kept once, through whichever instance; another content under the same number
	// and a gap are refused and said, and said once.
	same, _, _ := hostevents.Batch{First: onWeb.first, Events: []hostevents.Event{login("dave", "", time.Minute)}}.Encode()
	for range 4 {
		public.cut(false)
		if status, raw := onWeb.post(hostevents.BatchPath, same); status != 200 {
			if status, raw = onWeb.post(hostevents.BatchPath, same); status != 200 { // the connection it held was cut
				t.Fatalf("%d %s", status, raw)
			}
		}
	}
	if got := read("reader", "?host="+web+"&account=dave"); len(got.Items) != 1 {
		t.Fatalf("%+v", got)
	}
	for _, body := range [][]byte{bytes.Replace(same, []byte("dave"), []byte("erin"), 1), bytes.Replace(same, []byte(`"first":5`), []byte(`"first":50`), 1)} {
		if status, raw := onWeb.post(hostevents.BatchPath, body); status != 409 || !strings.Contains(raw, `"last":5`) {
			t.Fatalf("%d %s", status, raw)
		}
	}
	onWeb.first++
	eventually("the conflict is on the audit trail", 40*time.Second, func() bool { return slices.Contains(trail(web), "host.agent_conflict false already_sent") })
	if got := trail(web); !slices.Equal(got, []string{"host.declared true", "host.enrolled true", "host.declared true", "host.declared false", "host.agent_conflict false already_sent"}) {
		t.Fatalf("%q", got)
	}

	// T3, D5: its key opens nothing else, and the services' certificates are worth nothing at the agents' port.
	if resp, err := (&http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{Certificates: []tls.Certificate{webKey}, RootCAs: p.roots(), ServerName: "localhost"}}}).Get("https://" + internal.addr + "/host-telemetry/v1/hosts"); err == nil {
		_ = resp.Body.Close()
		t.Errorf("the key of an agent opens the internal port: %d", resp.StatusCode)
	}
	if resp, err := p.clientAs(t, mtls.SSHProxy).Get("https://" + internal.addr + "/host-telemetry/v1/hosts?actorRoles=host-admin"); err != nil || resp.StatusCode != 403 {
		t.Errorf("another service reads the hosts: %v %v", resp, err)
	}

	// D1: an instance is lost, and the agents go on with the other.
	kill(telemetry["one"])
	eventually("the other instance takes the agents", 10*time.Second, func() bool {
		status, _ := onShop.post(hostevents.BatchPath, []byte(fmt.Sprintf(`{"first":%d}`, onShop.first)))
		return status == 200
	})
	if !strings.Contains(expect("hosts", "GET", "/hosts", nil, 200), shop) {
		t.Error("the hosts are not read through the other instance")
	}

	// A host that says nothing is shown as such, whether or not its alert is out.
	if _, err := db.Exec(`UPDATE monitored_hosts SET last_seen_at = now() - interval '6 minutes' WHERE name = $1`, shop); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(expect("hosts", "GET", "/hosts", nil, 200), `"status":"silent"`) {
		t.Error("a silent host is shown as one that reports")
	}

	// R1: without the audit trail, nothing is read and nothing is administered; the agents are still heard.
	kill(audit)
	expect("reader", "GET", "/host-events", nil, 503)
	expect("hosts", "POST", "/hosts/"+web+"/revocation", nil, 503)
	onWeb.say(t, login("frank", "", time.Second))
	startMTLSService(t, root, bins["audit"], "21031", p, mtls.AuditService, auditEnv...)
	if got := read("reader", "?host="+web+"&account=frank"); len(got.Items) != 1 {
		t.Fatalf("%+v", got)
	}

	// Revoked, an agent is heard no more, on the connection it holds as on another, and its name serves again.
	onWeb.say(t, login("grace", "", time.Second))
	expect("hosts", "POST", "/hosts/"+web+"/revocation", nil, 204)
	for range 2 {
		if status, _ := onWeb.post(hostevents.BatchPath, []byte(fmt.Sprintf(`{"first":%d}`, onWeb.first))); status == 200 {
			t.Fatal("a revoked agent is heard")
		}
	}
	if got := read("reader", "?host="+web+"&account=grace"); len(got.Items) != 1 {
		t.Fatalf("what it said is gone: %+v", got)
	}
	enrol(web)

	// I3: no token in any log, nor in the database.
	var inClear int
	if err := db.QueryRow(`SELECT count(*) FROM monitored_hosts WHERE row_to_json(monitored_hosts)::text LIKE '%obh_%'`).Scan(&inClear); err != nil || inClear != 0 {
		t.Errorf("%d tokens are kept in clear: %v", inClear, err)
	}
	for name, proc := range telemetry {
		for _, s := range secrets {
			if strings.Contains(proc.out.String(), s) {
				t.Errorf("a token is in the log of %s", name)
			}
		}
	}
}

// ADR-0251 (b) across real processes: a login is the session it claims to be only if the Session Broker says
// so, and one that went around OpenBastion is said on the audit trail.
func TestPostgresFlow_ALoginOnAHostIsRelatedToItsSession(t *testing.T) {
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
	web, shop, account := "web-"+run, "shop-"+run, "acc_251_"+run
	truncateAuditEvents(t, db)
	t.Cleanup(func() { truncateAuditEvents(t, db) })
	bins := map[string]string{}
	for name, path := range map[string]string{
		"audit": "./services/recording-audit/audit-service/cmd/audit-service", "authorization": "./services/access/authorization/cmd/authorization",
		"authentication": "./services/access/authentication/cmd/authentication", "gateway": "./services/access/api-gateway/cmd/api-gateway",
		"host-telemetry": "./services/recording-audit/host-telemetry/cmd/host-telemetry", "vault": "./services/vault/password-vault/cmd/password-vault",
		"broker": "./services/access/session-broker/cmd/session-broker",
	} {
		bins[name] = buildBinary(t, root, path, name+"-251")
	}
	const auditURL, authzURL, authnURL, vaultURL, brokerURL, gatewayURL = "https://127.0.0.1:21031", "https://127.0.0.1:21032", "https://127.0.0.1:21033", "https://127.0.0.1:21038", "https://127.0.0.1:21039", "http://127.0.0.1:21040"
	startMTLSService(t, root, bins["audit"], "21031", p, mtls.AuditService, "DATABASE_URL="+dsn, "AUDIT_CHAIN_KEY_HEX="+testKMSKeyHex(t), "AUDIT_ANCHOR_FILE="+t.TempDir()+"/anchors.jsonl")
	startMTLSService(t, root, bins["authorization"], "21032", p, mtls.Authorization, "AUDIT_URL="+auditURL, "AUTHENTICATION_URL="+authnURL)
	startMTLSService(t, root, bins["authentication"], "21033", p, mtls.Authentication, "SKIP_DEMO_SEED=1", "AUDIT_URL="+auditURL)
	startMTLSService(t, root, bins["vault"], "21038", p, mtls.PasswordVault, "DATABASE_URL="+dsn, "KMS_KEY_HEX="+testKMSKeyHex(t), "SKIP_DEMO_SEED=1", "AUTHORIZATION_URL="+authzURL, "AUDIT_URL="+auditURL)
	broker := startMTLSService(t, root, bins["broker"], "21039", p, mtls.SessionBroker, "AUTHORIZATION_URL="+authzURL, "VAULT_URL="+vaultURL, "AUDIT_URL="+auditURL, "AUTHENTICATION_URL="+authnURL, "SSH_PROXY_URL=https://127.0.0.1:1")
	telemetry := startMTLSService(t, root, bins["host-telemetry"], "21034", p, mtls.HostTelemetry, "DATABASE_URL="+dsn, "AUTHORIZATION_URL="+authzURL, "AUDIT_URL="+auditURL,
		"SESSION_BROKER_URL="+brokerURL, "HOST_AGENT_LISTEN=127.0.0.1:21036", "HOST_AGENT_PUBLIC_ENDPOINT=127.0.0.1:21036", "HOST_TELEMETRY_BASTION_ADDRESSES=192.0.2.0/28")
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("host-telemetry:\n%s\nbroker:\n%s", telemetry.out, broker.out)
		}
	})
	startService(t, root, bins["gateway"], "21040", p.env(mtls.APIGateway, "AUTHENTICATION_URL="+authnURL, "AUTHORIZATION_URL="+authzURL, "AUDIT_URL="+auditURL, "HOST_TELEMETRY_URL=https://127.0.0.1:21034",
		"SESSION_BROKER_URL="+brokerURL, "VAULT_URL="+vaultURL, "COMMAND_RECORDER_URL=https://127.0.0.1:3", "WORKFLOW_SERVICE_URL=https://127.0.0.1:4",
		"CLIENT_REQUEST_BURST=1000", "CLIENT_REQUEST_RATE_PER_MINUTE=6000", "CLIENT_LOGIN_BURST=20", "VAULT_ACCOUNT_ACTION_BURST=100", "OPENBASTION_ENV=test")...)
	mtlsCreateUser(t, p.clientAs(t, mtls.AdminCLI), authnURL, "root-admin", "password-123456", []string{"platform-admin", "vault-admin", "dba"})
	token, _ := gatewayLogin(t, gatewayURL, "root-admin", "password-123456")
	for _, resource := range []string{"vault:account-admin:*", "vault:account:*", "host-agent:*", "host-telemetry:*"} {
		if status := gatewayCreatePolicy(t, gatewayURL, token, resource, "dba", resource, "allow", "ignored"); status != http.StatusCreated {
			t.Fatalf("policy %s: %d", resource, status)
		}
	}
	api := func(method, path string, body any, want int) []byte {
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
		if resp.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, out)
		}
		return out
	}
	if status := gatewayOnboardAccountWith(t, gatewayURL, token, map[string]any{"id": account, "name": account, "username": "deploy", "targetHost": strings.ToUpper(web) + ".example:22",
		"protocol": "ssh", "rotationPolicy": "manual", "initialSecret": []byte("x-123456789")}); status != http.StatusCreated {
		t.Fatalf("onboarding: %d", status)
	}
	sess, status := gatewayCreateSession(t, gatewayURL, token, "", nil, account)
	if status != http.StatusCreated {
		t.Fatalf("session: %d", status)
	}

	agent := func(name string) *hostAgent {
		t.Helper()
		e, err := agentlink.ReadEnrollment(api("POST", "/hosts", map[string]any{"name": name, "addresses": []string{name + ".example"}}, 201))
		if err != nil {
			t.Fatal(err)
		}
		key, _, err := agentlink.NewKey()
		if err != nil {
			t.Fatal(err)
		}
		connect := func(protocol string) *hostAgent {
			transport := &http.Transport{DialTLSContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&tls.Dialer{Config: agentlink.Telemetry.ClientTLS(protocol, key, p.roots(), p.domain)}).DialContext(ctx, "tcp", e.Server)
			}}
			t.Cleanup(transport.CloseIdleConnections)
			return &hostAgent{client: &http.Client{Transport: transport, Timeout: 15 * time.Second}, first: 1}
		}
		body, _ := json.Marshal(hostevents.EnrollRequest{Token: e.Token})
		if status, raw := connect(agentlink.Telemetry.Enroll).post(hostevents.EnrollPath, body); status != 200 {
			t.Fatalf("%d %s", status, raw)
		}
		return connect(agentlink.Telemetry.Link)
	}
	onWeb, onShop := agent(web), agent(shop)
	now := time.Now().UTC().Truncate(time.Second)
	login := func(at time.Time, account, address, session string) hostevents.Event {
		return hostevents.Event{Kind: hostevents.KindLogin, At: at, Account: account, Method: "publickey", Address: address, Port: 4022, Session: session}
	}
	type seen struct{ Account, Origin, ClaimedSession, ClaimRefused string }
	origins := func(host string) map[string]string {
		t.Helper()
		var page struct{ Items []seen }
		if err := json.Unmarshal(api("GET", "/host-events?to="+url.QueryEscape(now.Add(24*time.Hour).Format(time.RFC3339))+"&from="+url.QueryEscape(now.Add(-time.Hour).Format(time.RFC3339))+"&host="+host, nil, 200), &page); err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, e := range page.Items {
			out[e.Account+"/"+e.ClaimedSession] += strings.TrimSpace(e.Origin + " " + e.ClaimRefused)
		}
		return out
	}
	eventually := func(what string, is func() bool) {
		t.Helper()
		for end := time.Now().Add(50 * time.Second); !is(); time.Sleep(200 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("not in time: %s\n%v\n%v", what, origins(web), origins(shop))
			}
		}
	}

	// The Broker does not answer: what claims a session waits, and the rest does not.
	if err := broker.cmd.Process.Signal(syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = broker.cmd.Process.Signal(syscall.SIGCONT) })
	onWeb.say(t, login(now, "deploy", "203.0.113.5", sess.ID), login(now, "bastion", "192.0.2.7", ""), login(now, "alice", "192.0.2.77", ""), login(now, "bob", "203.0.113.5", ""))
	outside := func(host string) (n int, details map[string]string) {
		t.Helper()
		var raw []byte
		if err := db.QueryRow(`SELECT count(*), coalesce((array_agg(details ORDER BY seq DESC))[1], '{}') FROM audit_events WHERE action = 'host.login_outside_bastion' AND resource_id = $1 AND NOT success AND emitter = 'host-telemetry'`, host).Scan(&n, &raw); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &details); err != nil {
			t.Fatal(err)
		}
		return n, details
	}
	eventually("the alert does not wait for the Broker", func() bool { n, _ := outside(web); return n == 1 })
	if _, details := outside(web); details["count"] != "2" || details["account"] != "bob" || details["address"] != "203.0.113.5" || details["said_by"] != "agent" {
		t.Errorf("%v", details)
	}
	if got := origins(web); got["deploy/"+sess.ID] != "pending" || got["bastion/"] != "bastion" || got["alice/"] != "outside" || got["bob/"] != "outside" {
		t.Fatalf("%v", got)
	}

	// T2: the same number on another host, as another account or too late, and one nobody gave.
	if err := broker.cmd.Process.Signal(syscall.SIGCONT); err != nil {
		t.Fatal(err)
	}
	onShop.say(t, login(now, "deploy", "192.0.2.7", sess.ID))
	onWeb.say(t, login(now, "root", "192.0.2.7", sess.ID), login(now.Add(20*time.Hour), "deploy", "192.0.2.7", "session_ffffffffffffffff"))
	eventually("the Broker answered", func() bool {
		return origins(shop)["deploy/"+sess.ID] == "outside other_host" && origins(web)["deploy/"+sess.ID] == "session" &&
			origins(web)["root/"+sess.ID] == "outside other_account" && origins(web)["deploy/session_ffffffffffffffff"] == "outside unknown_session"
	})
	onShop.say(t, login(now.Add(20*time.Hour), "late", "192.0.2.7", sess.ID))
	eventually("after its end, it is not open", func() bool { return origins(shop)["late/"+sess.ID] == "outside not_open" })
	eventually("the other host has its own alert", func() bool { n, _ := outside(shop); return n == 1 })
	if n, _ := outside(web); n != 1 {
		t.Errorf("%d alerts in ten minutes", n)
	}
	if _, details := outside(shop); details["claimed_session"] != sess.ID || details["reason"] != "other_host" {
		t.Errorf("%v", details)
	}

	// Nobody else asks the Broker, and its answer says nothing of the session.
	ask := func(as string) (int, string) {
		resp, err := p.clientAs(t, as).Post(brokerURL+"/internal/v1/recognise-login", "application/json", strings.NewReader(fmt.Sprintf(`{"session_id":%q,"site":"","addresses":[%q],"account":"deploy","at":%q}`, sess.ID, shop+".example", now.Format(time.RFC3339))))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, strings.TrimSpace(string(raw))
	}
	if status, raw := ask(mtls.HostTelemetry); status != 200 || raw != `{"recognised":false,"reason":"other_host"}` {
		t.Errorf("%d %s", status, raw)
	}
	for _, as := range []string{mtls.APIGateway, mtls.SSHProxy} {
		if status, _ := ask(as); status != 403 {
			t.Errorf("%s: %d", as, status)
		}
	}
}
