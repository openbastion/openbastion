package integration_test

// ADR-0237 (j) on real processes over mutual TLS: Microsoft's own sqlcmd, through the public address of
// the Database Proxy, with a ticket and never the target's secret.

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/workbench/mssqltest"
)

func TestDatabaseNativeSQLServer_AcrossRealProcesses_OverMutualTLS(t *testing.T) {
	servers := startSQLServerTargets(t)
	rig := startWorkbenchRig(t, 20860, "", "", servers[0].Authority, servers[1].Authority)
	for _, target := range servers {
		t.Run(target.Flavour, func(t *testing.T) { nativeSQLServerJourney(t, rig, target) })
	}
	for name, proc := range map[string]*mtlsProc{"audit": rig.audit, "vault": rig.vault, "recorder": rig.recorder, "proxy": rig.proxy, "broker": rig.broker} {
		if out := proc.out.String(); strings.Contains(out, "canary") || strings.Contains(out, "customers") {
			t.Errorf("the log of %s holds a secret, data or a statement:\n%s", name, out)
		}
	}
	for query, want := range map[string]int{
		`SELECT count(*) FROM audit_events WHERE action = 'session.database_opened' AND details->>'client' = 'native' AND details->>'protocol' = 'sqlserver'`: 4,
		`SELECT count(*) FROM audit_events WHERE action = 'session.database_identity_refused'`:                                                                2,
		`SELECT count(*) FROM audit_events WHERE details::text LIKE '%canary%' OR details::text LIKE '%customers%'`:                                           0,
	} {
		var n int
		if err := rig.db.QueryRow(query).Scan(&n); err != nil || n != want {
			t.Errorf("%s: %d, want %d (%v)", query, n, want, err)
		}
	}
}

func nativeSQLServerJourney(t *testing.T, rig *workbenchRig, target *mssqltest.Server) {
	ticketOf := func(id, user string) string {
		t.Helper()
		ticket := rig.nativeTicketOf(t, id, "sqlserver", rig.nativeSQLServer, mssqltest.Database)
		if ticket.DatabaseUser != user {
			t.Fatalf("%+v", ticket)
		}
		return ticket.Ticket
	}
	sqlcmd := func(user, password, script string) string {
		t.Helper()
		cmd := target.Client(t, rig.nativeAuthority, "-S", "tcp:"+mssqltest.ServerName+strings.Replace(rig.nativeSQLServer, "127.0.0.1:", ",", 1), "-U", user, "-d", mssqltest.Database, "-N") // the command of the console
		cmd.Env = append(os.Environ(), "SQLCMDPASSWORD="+password)
		cmd.Stdin = strings.NewReader(script)
		timer := time.AfterFunc(time.Minute, func() { _ = cmd.Process.Kill() })
		defer timer.Stop()
		out, _ := cmd.CombinedOutput()
		return string(out)
	}

	_, id := rig.sqlserverAccount(t, target, "reader", target.Fingerprint, "read_only")
	first := ticketOf(id, "reader")
	if out := sqlcmd("reader", first, "SELECT name FROM customers\nGO\nDELETE FROM customers\nGO\n"); !strings.Contains(out, "canary-of-the-data") || !strings.Contains(out, "Msg 229") {
		t.Fatalf("%s", out)
	}
	if got := target.Shop(t, "SELECT COUNT(*) FROM customers"); got != "1" {
		t.Fatalf("a read-only session wrote: %s", got)
	}
	for name, password := range map[string]string{"a spent ticket": first, "the target's secret": mssqltest.Secret} {
		if out := sqlcmd("reader", password, "SELECT name FROM customers\nGO\n"); !strings.Contains(out, "already used") || strings.Contains(out, "canary") {
			t.Errorf("%s: %s", name, out)
		}
	}
	if out := sqlcmd("sa", ticketOf(id, "reader"), "SELECT name FROM customers\nGO\n"); !strings.Contains(out, "another user") || strings.Contains(out, "canary") {
		t.Errorf("another user: %s", out)
	}
	if status, out, _ := rig.gateway.call(rig.admin, http.MethodPost, "/sessions/"+id+"/connect", map[string]any{"transport": "native"}); status != http.StatusForbidden {
		t.Errorf("somebody else's session: %d %s", status, out)
	}

	// The end of the session ends what runs, its open transaction, and its ticket.
	_, writing := rig.sqlserverAccount(t, target, "app", target.Fingerprint, "read_write")
	ran, ended := ticketOf(writing, "app"), make(chan string, 1)
	go func() {
		ended <- sqlcmd("app", ran, "INSERT INTO customers (id, name) VALUES (2, N'kept')\nGO\nBEGIN TRANSACTION\nINSERT INTO customers (id, name) VALUES (3, N'undone')\nWAITFOR DELAY '00:00:40'\nCOMMIT\nGO\n")
	}()
	running := func() bool {
		return target.Admin(t, "SELECT COUNT(*) FROM sys.dm_exec_requests WHERE wait_type = 'WAITFOR'") != "0"
	}
	waitUntil(t, 20*time.Second, "the statement to run", running)
	unused, began := ticketOf(writing, "app"), time.Now()
	rig.gateway.must(rig.alice, http.MethodDelete, "/sessions/"+writing, nil, http.StatusOK)
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("ending the session took %s", took)
	}
	<-ended
	waitUntil(t, 10*time.Second, "the statement to stop", func() bool { return !running() })
	if out := sqlcmd("app", unused, "SELECT name FROM customers\nGO\n"); strings.Contains(out, "canary") || !strings.Contains(out, "already used") {
		t.Errorf("a ticket outlived its session: %s", out)
	}
	waitUntil(t, 10*time.Second, "the connections to close on the target", func() bool {
		return target.Admin(t, "SELECT COUNT(*) FROM sys.dm_exec_sessions WHERE login_name IN ('app', 'reader')") == "0"
	})
	if got := target.Shop(t, "SELECT STRING_AGG(name, ',') WITHIN GROUP (ORDER BY id) FROM customers"); got != "canary-of-the-data,kept" {
		t.Errorf("what is left: %q", got)
	}

	for session, texts := range map[string][]string{id: {"SELECT name FROM customers\n", "DELETE FROM customers\n"}, writing: {"INSERT INTO customers (id, name) VALUES (2, N'kept')\n"}} {
		recording := rig.gateway.must(rig.auditor, http.MethodGet, "/sessions/"+session+"/recording?pageSize=100", nil, http.StatusOK)
		for _, text := range texts {
			if quoted, _ := json.Marshal(text); !strings.Contains(recording, string(quoted)) {
				t.Errorf("%s is not in the record", text)
			}
		}
		for _, secret := range []string{"canary", first, ran, unused} {
			if strings.Contains(recording, secret) || strings.Contains(rig.proxy.out.String()+rig.broker.out.String(), secret) {
				t.Error("a record or a log holds a secret, a ticket or data")
			}
		}
	}
}
