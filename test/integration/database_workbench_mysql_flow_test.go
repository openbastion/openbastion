package integration_test

// ADR-0237 (b): the workbench on a real MySQL and a real MariaDB, through the real services over
// mutual TLS.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/workbench/mytest"
)

const mysqlSecret = "canary-password-of-the-target"

// startMySQLTargets starts both servers, each with a database of its own and an account that reads it.
func startMySQLTargets(t *testing.T) []*mytest.Server {
	t.Helper()
	var servers []*mytest.Server
	for _, flavour := range []string{mytest.MySQL, mytest.MariaDB} {
		s, err := mytest.Start(flavour)
		if err != nil {
			if os.Getenv("REQUIRE_MYSQL_SERVERS") != "" {
				t.Fatal(err)
			}
			t.Skipf("no %s server programs: %v", flavour, err)
		}
		t.Cleanup(s.Stop)
		s.Admin(t, "CREATE DATABASE shop CHARACTER SET utf8mb4; CREATE TABLE shop.customers (id int PRIMARY KEY, name text); INSERT INTO shop.customers VALUES (1, 'canary-of-the-data');"+
			"CREATE USER app IDENTIFIED BY '"+mysqlSecret+"'; GRANT SELECT ON shop.* TO app")
		servers = append(servers, s)
	}
	return servers
}

// mysqlAccount onboards an account of the target, and returns the session a person asks on it.
func (rig *workbenchRig) mysqlAccount(t *testing.T, target *mytest.Server, name, pin string) (account, session string) {
	t.Helper()
	account = "acc_" + name + "_" + rig.run
	rig.gateway.must(rig.admin, http.MethodPost, "/vault/accounts", map[string]any{"id": account, "name": account, "username": "app", "targetHost": target.Addr, "protocol": "mysql",
		"databaseName": "shop", "rotationPolicy": "manual", "initialSecret": []byte(mysqlSecret)}, http.StatusCreated)
	rig.gateway.must(rig.admin, http.MethodPut, "/vault/accounts/"+account+"/tls-pin", map[string]any{"tlsCertificateSha256": pin, "targetDomain": mytest.ServerName}, http.StatusOK)
	return account, jsonField(t, rig.gateway.must(rig.alice, http.MethodPost, "/sessions",
		map[string]any{"targetAccountId": account, "protocol": "mysql", "justification": "ADR-0237", "durationMinutes": 10}, http.StatusCreated), "id")
}

func TestDatabaseWorkbench_MySQLAndMariaDB_AcrossRealProcesses(t *testing.T) {
	servers := startMySQLTargets(t)
	rig := startWorkbenchRig(t, 20700, "", "", servers[0].Authority, servers[1].Authority)
	for _, target := range servers {
		t.Run(target.Flavour, func(t *testing.T) { mysqlJourney(t, rig, target) })
	}
	for name, proc := range map[string]*mtlsProc{"audit": rig.audit, "authorization": rig.authorization, "vault": rig.vault, "recorder": rig.recorder, "proxy": rig.proxy, "broker": rig.broker} {
		if out := proc.out.String(); strings.Contains(out, "canary") || strings.Contains(out, "customers") {
			t.Errorf("the log of %s holds a secret, data or a statement:\n%s", name, out)
		}
	}
	var leaked int
	if err := rig.db.QueryRow(`SELECT count(*) FROM audit_events WHERE details::text LIKE '%canary%' OR details::text LIKE '%customers%'`).Scan(&leaked); err != nil || leaked != 0 {
		t.Errorf("%d event(s) hold a secret, data or a statement (%v)", leaked, err)
	}
}

func mysqlJourney(t *testing.T, rig *workbenchRig, target *mytest.Server) {
	gateway, alice := rig.gateway, rig.alice
	connected := func() string {
		return target.Admin(t, "SELECT COUNT(*) FROM information_schema.processlist WHERE user = 'app'")
	}

	// A server with another certificate than the pinned one never hears of the account.
	_, stranger := rig.mysqlAccount(t, target, target.Flavour+"_stranger", strings.Repeat("ab", 32))
	if got := gateway.open(alice, stranger).first; got["type"] != "end" || got["code"] != "pin_mismatch" {
		t.Fatalf("%v", got)
	}
	if target.Received(t, "app@") {
		t.Fatal("the account reached a server that was not proven")
	}

	account, id := rig.mysqlAccount(t, target, target.Flavour, target.Fingerprint)
	// FILE writes a file of the server from a read-only transaction: such an account does not open.
	target.Admin(t, "GRANT FILE ON *.* TO app")
	if got := gateway.open(alice, id).first; got["type"] != "end" || got["code"] != "account_too_powerful" {
		t.Fatalf("with FILE: %v", got)
	}
	target.Admin(t, "REVOKE FILE ON *.* FROM app; GRANT CREATE ON shop.* TO app")
	if got := gateway.open(alice, id).first; got["type"] != "end" || got["code"] != "account_too_powerful" {
		t.Fatalf("with CREATE: %v", got)
	}
	target.Admin(t, "REVOKE CREATE ON shop.* FROM app")

	tab := gateway.open(alice, id)
	if tab.first["type"] != "ready" || tab.first["mode"] != "read_only" || tab.first["protocol"] != "mysql" || strings.Contains(tab.first["version"].(string), "MariaDB") != (target.Flavour == mytest.MariaDB) {
		t.Fatalf("%v", tab.first)
	}
	if got := tab.run("SELECT name FROM customers"); got["state"] != "ok" || cell(got) != "canary-of-the-data" {
		t.Fatalf("%v", got)
	}
	tab.send(map[string]any{"type": "explore", "id": "e", "what": "relations", "schema": "shop"})
	if got := tab.read(); got["state"] != "ok" || cell(got) != "customers" {
		t.Fatalf("the explorer: %v", got)
	}
	written := filepath.Join(target.Dir(), "workbench")
	for _, text := range []string{"INSERT INTO customers VALUES (2, 'x')", "SET PASSWORD = 'other'", "SELECT 1; INSERT INTO customers VALUES (2, 'x')", "SELECT 1 INTO OUTFILE '" + written + "'",
		"BEGIN NOT ATOMIC COMMIT; SET SESSION TRANSACTION READ WRITE; SET PASSWORD = PASSWORD('other'); END", "LOAD DATA LOCAL INFILE '/etc/hosts' INTO TABLE customers"} {
		if got := tab.run(text); got["state"] == "ok" {
			t.Errorf("%s: %v", text, got)
		}
	}
	if n := target.Admin(t, "SELECT COUNT(*) FROM shop.customers"); n != "1" {
		t.Fatalf("a read-only session wrote: %s rows", n)
	}
	if _, err := os.Stat(written); err == nil {
		t.Fatal("the target wrote a file")
	}

	target.Admin(t, "GRANT ALL ON shop.* TO app")
	rig.gateway.must(rig.admin, http.MethodPut, "/vault/accounts/"+account+"/database-mode", map[string]any{"databaseMode": "read_write"}, http.StatusOK)
	writer := gateway.open(alice, id)
	if writer.first["mode"] != "read_write" {
		t.Fatalf("%v", writer.first)
	}
	if got := writer.run("START TRANSACTION"); got["transaction"] != "open" {
		t.Fatalf("%v", got)
	}
	writer.run("INSERT INTO customers VALUES (2, 'undone')")
	if got := writer.run("ROLLBACK"); got["transaction"] != "idle" {
		t.Fatalf("%v", got)
	}
	if got := writer.run("INSERT INTO customers VALUES (3, 'kept')"); got["state"] != "ok" || got["rowCount"] != 1.0 {
		t.Fatalf("%v", got)
	}
	// The server may read files of its clients: this one offers none.
	if got := writer.run("LOAD DATA LOCAL INFILE '/etc/hosts' INTO TABLE customers"); got["state"] != "error" {
		t.Fatalf("%v", got)
	}
	if n := target.Admin(t, "SELECT GROUP_CONCAT(id ORDER BY id) FROM shop.customers"); n != "1,3" {
		t.Fatalf("rows %s", n)
	}

	// The end of the session stops what runs, on the target too, before it is confirmed.
	writer.send(map[string]any{"type": "query", "id": "q", "text": "SELECT SLEEP(600)"})
	waitUntil(t, 10*time.Second, "the statement to run", func() bool {
		return target.Admin(t, "SELECT COUNT(*) FROM information_schema.processlist WHERE user = 'app' AND info = 'SELECT SLEEP(600)'") == "1"
	})
	gateway.must(alice, http.MethodDelete, "/sessions/"+id, nil, http.StatusOK)
	waitUntil(t, 3*time.Second, "the connections to close on the target", func() bool { return connected() == "0" })
	if got := writer.read(); got["type"] != "end" || got["code"] != "revoked" {
		t.Fatalf("%v", got)
	}

	recording := gateway.must(rig.auditor, http.MethodGet, "/sessions/"+id+"/recording?pageSize=100", nil, http.StatusOK)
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
	ended := map[int64]string{}
	for _, e := range page.Entries {
		if e.Kind == "outcome" {
			ended[e.Statement] = strings.TrimSpace(e.Outcome.State + " " + e.Outcome.Code)
		}
	}
	texts := map[string]string{}
	for _, e := range page.Entries {
		if e.Kind == "statement" {
			texts[e.Command] = ended[e.Statement]
		}
	}
	for text, want := range map[string]string{"SELECT name FROM customers": "ok", "INSERT INTO customers VALUES (2, 'x')": "error 1142", "INSERT INTO customers VALUES (3, 'kept')": "ok"} {
		if texts[text] != want {
			t.Errorf("%s: %q, want %q", text, texts[text], want)
		}
	}
	if texts["SELECT SLEEP(600)"] == "" {
		t.Error("the end of the stopped statement is not recorded")
	}
	if strings.Contains(recording, "canary-of-the-data") {
		t.Error("the record holds the data")
	}
}
