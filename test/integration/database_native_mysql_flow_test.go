package integration_test

// ADR-0237 (h) on real processes over mutual TLS: the own clients of MySQL and MariaDB, through the
// public address of the Database Proxy, with a ticket and never the target's secret.

import (
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/workbench/mytest"
)

func TestDatabaseNativeMySQL_AcrossRealProcesses_OverMutualTLS(t *testing.T) {
	servers := startMySQLTargets(t)
	rig := startWorkbenchRig(t, 20820, "", "", servers[0].Authority, servers[1].Authority)
	for _, target := range servers {
		t.Run(target.Flavour, func(t *testing.T) { nativeMySQLJourney(t, rig, target) })
	}
	for name, proc := range map[string]*mtlsProc{"audit": rig.audit, "vault": rig.vault, "recorder": rig.recorder, "proxy": rig.proxy, "broker": rig.broker} {
		if out := proc.out.String(); strings.Contains(out, "canary") || strings.Contains(out, "customers") {
			t.Errorf("the log of %s holds a secret, data or a statement:\n%s", name, out)
		}
	}
	for query, want := range map[string]int{
		`SELECT count(*) FROM audit_events WHERE action = 'session.database_opened' AND details->>'client' = 'native' AND details->>'protocol' = 'mysql'`: 4,
		`SELECT count(*) FROM audit_events WHERE action = 'session.database_identity_refused'`:                                                            2,
		`SELECT count(*) FROM audit_events WHERE details::text LIKE '%canary%' OR details::text LIKE '%customers%'`:                                       0,
	} {
		var n int
		if err := rig.db.QueryRow(query).Scan(&n); err != nil || n != want {
			t.Errorf("%s: %d, want %d (%v)", query, n, want, err)
		}
	}
}

func nativeMySQLJourney(t *testing.T, rig *workbenchRig, target *mytest.Server) {
	account, id := rig.mysqlAccount(t, target, "native_"+target.Flavour, target.Fingerprint)
	ticket := func() string { return rig.nativeTicketOf(t, id, "mysql", rig.nativeMySQL, "shop").Ticket }
	_, port, _ := net.SplitHostPort(rig.nativeMySQL)
	cli := func(user, password, script string) string {
		t.Helper()
		args := []string{"--host=127.0.0.1", "--port=" + port, "--user=" + user, "--database=shop", "--ssl-ca=" + rig.nativeAuthority, "--batch", "--force"}
		if target.Flavour == mytest.MySQL {
			args = append(args, "--ssl-mode=VERIFY_CA")
		}
		cmd := target.Client(args...)
		cmd.Env = append(cmd.Env, "MYSQL_PWD="+password)
		cmd.Stdin = strings.NewReader(script)
		timer := time.AfterFunc(time.Minute, func() { _ = cmd.Process.Kill() })
		defer timer.Stop()
		out, _ := cmd.CombinedOutput()
		return string(out)
	}

	first := ticket()
	if out := cli("app", first, "SELECT name FROM customers;\nDELETE FROM customers;\n"); !strings.Contains(out, "canary-of-the-data") || !strings.Contains(out, "ERROR") {
		t.Fatalf("%s", out)
	}
	if got := target.Admin(t, "SELECT COUNT(*) FROM shop.customers"); got != "1" {
		t.Fatalf("a read-only session wrote: %s", got)
	}
	for name, password := range map[string]string{"a spent ticket": first, "the target's secret": mysqlSecret} {
		if out := cli("app", password, "SELECT name FROM customers;\n"); !strings.Contains(out, "ERROR 1045") || strings.Contains(out, "canary") {
			t.Errorf("%s: %s", name, out)
		}
	}
	if out := cli("root", ticket(), "SELECT name FROM customers;\n"); !strings.Contains(out, "another user") || strings.Contains(out, "canary") {
		t.Errorf("another user: %s", out)
	}
	if status, out, _ := rig.gateway.call(rig.admin, http.MethodPost, "/sessions/"+id+"/connect", map[string]any{"transport": "native"}); status != http.StatusForbidden {
		t.Errorf("somebody else's session: %d %s", status, out)
	}

	// It writes once the administrator says so; the end of the session ends what runs, and its ticket.
	target.Admin(t, "GRANT ALL ON shop.* TO app")
	rig.gateway.must(rig.admin, http.MethodPut, "/vault/accounts/"+account+"/database-mode", map[string]any{"databaseMode": "read_write"}, http.StatusOK)
	ran, ended := ticket(), make(chan string, 1)
	go func() {
		ended <- cli("app", ran, "INSERT INTO customers VALUES (2, 'kept');\nSELECT SLEEP(30), 'long';\n")
	}()
	running := func() bool {
		return target.Admin(t, "SELECT COUNT(*) FROM information_schema.PROCESSLIST WHERE USER = 'app' AND INFO LIKE '%SLEEP(30)%'") != "0"
	}
	waitUntil(t, 10*time.Second, "the statement to run", running)
	unused, began := ticket(), time.Now()
	rig.gateway.must(rig.alice, http.MethodDelete, "/sessions/"+id, nil, http.StatusOK)
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("ending the session took %s", took)
	}
	<-ended
	waitUntil(t, 10*time.Second, "the statement to stop", func() bool { return !running() })
	if out := cli("app", unused, "SELECT name FROM customers;\n"); strings.Contains(out, "canary") || !strings.Contains(out, "ERROR 1045") {
		t.Errorf("a ticket outlived its session: %s", out)
	}
	waitUntil(t, 10*time.Second, "the connections to close on the target", func() bool {
		return target.Admin(t, "SELECT COUNT(*) FROM information_schema.PROCESSLIST WHERE USER = 'app'") == "0"
	})
	if got := target.Admin(t, "SELECT name FROM shop.customers WHERE id = 2"); got != "kept" {
		t.Errorf("what it wrote before is gone: %q", got)
	}

	recording := rig.gateway.must(rig.auditor, http.MethodGet, "/sessions/"+id+"/recording?pageSize=100", nil, http.StatusOK)
	for _, text := range []string{"SELECT name FROM customers", "DELETE FROM customers", "INSERT INTO customers VALUES (2, 'kept')", "SELECT SLEEP(30), 'long'"} {
		quoted, _ := json.Marshal(text)
		if !strings.Contains(recording, string(quoted)) {
			t.Errorf("%s is not in the record", text)
		}
	}
	for _, secret := range []string{"canary", first, ran, unused} {
		if strings.Contains(recording, secret) || strings.Contains(rig.proxy.out.String()+rig.broker.out.String(), secret) {
			t.Error("a record or a log holds a secret, a ticket or data")
		}
	}
}
