package integration_test

// ADR-0237 (e): the workbench on real SQL Servers, the oldest version maintained and the last,
// through the real services over mutual TLS.

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/workbench/mssqltest"
)

// startSQLServerTargets starts both servers, each with a table and the accounts "app" and "reader".
func startSQLServerTargets(t *testing.T) []*mssqltest.Server {
	t.Helper()
	servers, err := mssqltest.StartBoth()
	for _, s := range servers {
		t.Cleanup(s.Stop)
	}
	if err != nil {
		if mssqltest.Required() {
			t.Fatal(err)
		}
		t.Skip("no SQL Server image: ", err)
	}
	for _, s := range servers {
		s.Prepare(t)
		s.Shop(t, "CREATE TABLE customers (id int PRIMARY KEY, name nvarchar(40), ran int NOT NULL DEFAULT 0)\nINSERT INTO customers (id, name) VALUES (1, N'canary-of-the-data')")
	}
	return servers
}

// sqlserverAccount onboards an account of the target, and returns the session a person asks on it.
func (rig *workbenchRig) sqlserverAccount(t *testing.T, target *mssqltest.Server, login, pin, mode string) (account, session string) {
	t.Helper()
	account = "acc_mssql" + target.Flavour + "_" + login + "_" + mode + "_" + pin[:4] + "_" + rig.run
	rig.gateway.must(rig.admin, http.MethodPost, "/vault/accounts", map[string]any{"id": account, "name": account, "username": login, "targetHost": target.Addr, "protocol": "sqlserver",
		"databaseName": mssqltest.Database, "rotationPolicy": "manual", "initialSecret": []byte(mssqltest.Secret)}, http.StatusCreated)
	rig.gateway.must(rig.admin, http.MethodPut, "/vault/accounts/"+account+"/tls-pin", map[string]any{"tlsCertificateSha256": pin, "targetDomain": mssqltest.ServerName}, http.StatusOK)
	if mode == "read_write" {
		rig.gateway.must(rig.admin, http.MethodPut, "/vault/accounts/"+account+"/database-mode", map[string]any{"databaseMode": mode}, http.StatusOK)
	}
	return account, jsonField(t, rig.gateway.must(rig.alice, http.MethodPost, "/sessions",
		map[string]any{"targetAccountId": account, "protocol": "sqlserver", "justification": "ADR-0237", "durationMinutes": 10}, http.StatusCreated), "id")
}

func TestDatabaseWorkbench_SQLServer_AcrossRealProcesses(t *testing.T) {
	servers := startSQLServerTargets(t)
	rig := startWorkbenchRig(t, 20760, "", "", servers[0].Authority, servers[1].Authority)
	for _, target := range servers {
		t.Run(target.Flavour, func(t *testing.T) { sqlserverJourney(t, rig, target) })
	}
	for name, proc := range map[string]*mtlsProc{"audit": rig.audit, "authorization": rig.authorization, "vault": rig.vault, "recorder": rig.recorder, "proxy": rig.proxy, "broker": rig.broker} {
		if out := proc.out.String(); strings.Contains(out, "canary") || strings.Contains(out, "App-secret") || strings.Contains(out, "customers") {
			t.Errorf("the log of %s holds a secret, data or a statement:\n%s", name, out)
		}
	}
	var leaked int
	if err := rig.db.QueryRow(`SELECT count(*) FROM audit_events WHERE details::text LIKE '%canary%' OR details::text LIKE '%App-secret%' OR details::text LIKE '%customers%'`).Scan(&leaked); err != nil || leaked != 0 {
		t.Errorf("%d event(s) hold a secret, data or a statement (%v)", leaked, err)
	}
}

func sqlserverJourney(t *testing.T, rig *workbenchRig, target *mssqltest.Server) {
	gateway, alice := rig.gateway, rig.alice
	// What the proxy has open on the target, running or not.
	open := func(more string) string {
		return target.Admin(t, "SELECT COUNT(*) FROM sys.dm_exec_sessions s LEFT JOIN sys.dm_exec_requests r ON r.session_id = s.session_id WHERE s.program_name = 'OpenBastion'"+more)
	}

	// A server with another certificate than the pinned one never hears of the account.
	_, stranger := rig.sqlserverAccount(t, target, "reader", strings.Repeat("ab", 32), "read_only")
	if got := gateway.open(alice, stranger).first; got["type"] != "end" || got["code"] != "pin_mismatch" {
		t.Fatalf("%v", got)
	}
	// An account that may write is not opened read only.
	_, wide := rig.sqlserverAccount(t, target, "app", target.Fingerprint, "read_only")
	if got := gateway.open(alice, wide).first; got["type"] != "end" || got["code"] != "account_too_powerful" {
		t.Fatalf("%v", got)
	}

	_, id := rig.sqlserverAccount(t, target, "reader", target.Fingerprint, "read_only")
	tab := gateway.open(alice, id)
	if tab.first["type"] != "ready" || tab.first["mode"] != "read_only" || tab.first["protocol"] != "sqlserver" {
		t.Fatalf("%v", tab.first)
	}
	const read = "DECLARE @id int = 1;\nSELECT name FROM customers WHERE id = @id"
	if got := tab.run(read); got["state"] != "ok" || cell(got) != "canary-of-the-data" {
		t.Fatalf("%v", got)
	}
	tab.send(map[string]any{"type": "explore", "id": "e", "what": "relations", "schema": "dbo"})
	if got := tab.read(); got["state"] != "ok" || cell(got) != "customers" {
		t.Fatalf("the explorer: %v", got)
	}
	const remove = "SELECT 1; DELETE FROM customers"
	for _, text := range []string{remove, "UPDATE customers SET name = NULL", "INSERT INTO customers (id) VALUES (2)", "DROP TABLE customers", "SELECT * INTO copy FROM customers",
		"EXEC ('DELETE FROM customers')", "EXECUTE AS USER = 'app'; DELETE FROM customers", "EXEC xp_cmdshell 'id'", "ALTER ROLE db_owner ADD MEMBER reader"} {
		if got := tab.run(text); got["state"] != "error" {
			t.Errorf("%s: %v", text, got)
		}
	}
	if after := target.Shop(t, "SELECT CONCAT(COUNT(*), ' ', MAX(name), ' ', (SELECT COUNT(*) FROM sys.tables)) FROM customers"); after != "1 canary-of-the-data 2" {
		t.Fatalf("a read-only session wrote: %s", after)
	}
	// What a batch leaves open does not outlive it, nor hold a lock.
	if got := tab.run("BEGIN TRANSACTION; SELECT * FROM customers WITH (TABLOCKX, HOLDLOCK)"); got["state"] != "ok" || got["transaction"] != "idle" {
		t.Fatalf("%v", got)
	}
	target.Shop(t, "SET LOCK_TIMEOUT 2000; UPDATE customers SET ran = 0")

	_, writing := rig.sqlserverAccount(t, target, "app", target.Fingerprint, "read_write")
	writer := gateway.open(alice, writing)
	if writer.first["mode"] != "read_write" {
		t.Fatalf("%v", writer.first)
	}
	const insert = "INSERT INTO customers (id, name) VALUES (3, N'kept é')"
	if got := writer.run("BEGIN TRANSACTION"); got["state"] != "ok" || got["transaction"] != "open" {
		t.Fatalf("%v", got)
	}
	if got := writer.run(insert); got["state"] != "ok" || got["transaction"] != "open" {
		t.Fatalf("%v", got)
	}
	if got := writer.run("COMMIT"); got["state"] != "ok" || got["transaction"] != "idle" {
		t.Fatalf("%v", got)
	}
	if got := target.Shop(t, "SELECT name FROM customers WHERE id = 3"); got != "kept é" {
		t.Fatalf("%s", got)
	}

	// The end of the session does not wait for the batch that runs; that one is never sent again.
	const slow = "UPDATE customers SET ran = ran + 1 WHERE id = 3; WAITFOR DELAY '00:00:20'"
	writer.send(map[string]any{"type": "query", "id": "q", "text": slow})
	waitUntil(t, 10*time.Second, "the batch to run", func() bool { return open(" AND r.wait_type = 'WAITFOR'") == "1" })
	began := time.Now()
	gateway.must(alice, http.MethodDelete, "/sessions/"+writing, nil, http.StatusOK)
	if took := time.Since(began); took > 2000*time.Millisecond {
		t.Errorf("ending the session took %s", took)
	}
	if got := writer.read(); got["type"] != "end" || got["code"] != "revoked" {
		t.Fatalf("%v", got)
	}
	gateway.must(alice, http.MethodDelete, "/sessions/"+id, nil, http.StatusOK)
	waitUntil(t, 15*time.Second, "the connections to close on the target", func() bool { return open("") == "0" })
	if n := target.Shop(t, "SELECT ran FROM customers WHERE id = 3"); n != "1" {
		t.Fatalf("the batch ran %s times", n)
	}

	recorded := func(session string) map[string]string {
		recording := gateway.must(rig.auditor, http.MethodGet, "/sessions/"+session+"/recording?pageSize=100", nil, http.StatusOK)
		if strings.Contains(recording, "canary-of-the-data") {
			t.Error("the record holds the data")
		}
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
				ended[e.Statement] = strings.TrimSpace(e.Outcome.State + " " + e.Outcome.Code)
			}
		}
		for _, e := range page.Entries {
			if e.Kind == "statement" {
				texts[e.Command] = ended[e.Statement]
			}
		}
		return texts
	}
	reads, writes := recorded(id), recorded(writing)
	for text, want := range map[string]string{read: "ok", remove: "error 229"} {
		if reads[text] != want {
			t.Errorf("%s: %q, want %q", text, reads[text], want)
		}
	}
	for text, want := range map[string]string{insert: "ok", "COMMIT": "ok", slow: "cancelled"} {
		if writes[text] != want {
			t.Errorf("%s: %q, want %q", text, writes[text], want)
		}
	}
	explored := false
	for text, state := range reads {
		explored = explored || (strings.Contains(text, "sys.all_objects") && state == "ok")
	}
	if !explored {
		t.Errorf("the explorer's read is not recorded: %v", reads)
	}
}
