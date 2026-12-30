package integration_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/workbench/pgtest"
)

// ADR-0240 (c), from the public API to a real PostgreSQL, across real processes: each connection of a
// session is somebody of its own on the database, never the creator, and nobody once the session ends.
func TestSessionAccounts_AcrossTheWholePlatform(t *testing.T) {
	rig := startWorkbenchRig(t, 20920, "", "")
	gateway, admin, alice, target := rig.gateway, rig.admin, rig.alice, rig.target
	const creatorSecret = "canary-password-of-the-creator"
	target.Psql(t, `CREATE ROLE app_rw NOLOGIN; GRANT SELECT, INSERT ON public.customers TO app_rw; GRANT CREATE ON SCHEMA public TO app_rw;
		CREATE ROLE maker LOGIN CREATEROLE PASSWORD '`+creatorSecret+`'; GRANT app_rw TO maker WITH ADMIN OPTION, INHERIT FALSE, SET FALSE;`)
	account := "acc_maker_" + rig.run
	gateway.must(admin, http.MethodPost, "/vault/accounts", map[string]any{"id": account, "name": account, "username": "maker", "targetHost": target.Addr, "protocol": "postgresql",
		"databaseName": "postgres", "rotationPolicy": "manual", "initialSecret": []byte(creatorSecret)}, http.StatusCreated)
	set := func(what string, body map[string]any) {
		t.Helper()
		gateway.must(admin, http.MethodPut, "/vault/accounts/"+account+"/"+what, body, http.StatusOK)
	}
	set("tls-pin", map[string]any{"tlsCertificateSha256": target.Fingerprint, "targetDomain": pgtest.ServerName})
	set("database-identity", map[string]any{"databaseIdentity": "per_session", "databaseProfile": "app_rw"})

	onTarget := func() []string {
		t.Helper()
		return strings.Fields(target.Psql(t, `SELECT rolname FROM pg_roles WHERE rolname LIKE 'ob\_%' ORDER BY 1`))
	}
	who := func(tab *workbenchTab) string {
		t.Helper()
		if tab.first["type"] != "ready" {
			t.Fatalf("%v", tab.first)
		}
		role, as, _ := strings.Cut(cell(tab.run("SELECT session_user || '|' || current_user")), "|")
		if !strings.HasPrefix(role, "ob_") || as != "app_rw" {
			t.Fatalf("%q as %q", role, as)
		}
		return role
	}

	// Read only holds for it as for any account; a session that is asked for makes nothing.
	one := rig.session(account)
	if left := onTarget(); len(left) != 0 {
		t.Fatalf("before any connection: %v", left)
	}
	reader := gateway.open(alice, one)
	first := who(reader)
	if got := reader.run("SELECT name FROM customers"); cell(got) != "canary-of-the-data" {
		t.Fatalf("%v", got)
	}
	if got := reader.run("INSERT INTO customers VALUES (2, 'x')"); got["state"] == "ok" {
		t.Fatalf("a read-only session wrote: %v", got)
	}
	set("database-mode", map[string]any{"databaseMode": "read_write"})
	writer := gateway.open(alice, one)
	second := who(writer)
	two := rig.session(account)
	other := gateway.open(alice, two)
	third := who(other)
	if roles := onTarget(); len(roles) != 3 || !slices.Contains(roles, first) || !slices.Contains(roles, second) || !slices.Contains(roles, third) {
		t.Fatalf("%v, for %s, %s and %s", roles, first, second, third)
	}
	// The sessions cannot reach each other's connection.
	if got := other.run("SELECT count(pg_terminate_backend(pid)) FROM pg_stat_activity WHERE usename = '" + second + "'"); got["state"] == "ok" {
		t.Errorf("one session ended the connection of another: %v", got)
	}

	// psql says the profile; neither the creator nor another role is taken.
	ask := func() nativeTicket {
		t.Helper()
		out := gateway.must(alice, http.MethodPost, "/sessions/"+one+"/connect", map[string]any{"transport": "native"}, http.StatusOK)
		var ticket nativeTicket
		if err := json.Unmarshal([]byte(out), &ticket); err != nil || ticket.DatabaseUser != "app_rw" || strings.Contains(out, "maker") {
			t.Fatalf("%s, %v", out, err)
		}
		return ticket
	}
	ticket := ask()
	if out, err := rig.psql(ticket, ticket.Ticket, "SELECT session_user, current_user;\nINSERT INTO customers VALUES (3, 'kept');\nCREATE TABLE of_psql (id int);\n"); err != nil || !strings.HasPrefix(out, "ob_") || !strings.Contains(out, "|app_rw") {
		t.Fatalf("%v: %s", err, out)
	}
	for _, user := range []string{"maker", second} {
		ticket = ask()
		ticket.DatabaseUser = user
		if out, err := rig.psql(ticket, ticket.Ticket, "SELECT 1;"); err == nil || !strings.Contains(out, "another user") || strings.Contains(out, "app_rw") {
			t.Errorf("as %s: %v, %s", user, err, out)
		}
	}
	if owner := target.Psql(t, `SELECT tableowner FROM pg_tables WHERE tablename = 'of_psql'`); owner != "app_rw" {
		t.Errorf("what psql made belongs to %q", owner)
	}

	// Its holder takes a password of their own and goes around the bastion: the end cuts that too.
	const taken = "taken-by-its-holder"
	for _, statement := range []string{"RESET ROLE", "SET ROLE NONE", "ALTER ROLE " + second + " CONNECTION LIMIT 5", "ALTER ROLE " + second + " PASSWORD '" + taken + "'"} {
		if got := writer.run(statement); got["state"] != "ok" && !strings.Contains(statement, "LIMIT") {
			t.Fatalf("%s: %v", statement, got)
		}
	}
	_ = writer.conn.CloseNow() // the only connection it may have
	host, port, _ := net.SplitHostPort(target.Addr)
	around, err := sql.Open("postgres", fmt.Sprintf("host=%s port=%s user=%s password=%s dbname=postgres sslmode=require", host, port, second, taken))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = around.Close() })
	around.SetMaxOpenConns(1)
	var direct *sql.Conn
	waitUntil(t, 10*time.Second, "the direct connection", func() bool { direct, err = around.Conn(context.Background()); return err == nil })
	if _, err := direct.ExecContext(context.Background(), "SELECT 1"); err != nil {
		t.Fatal(err)
	}

	gateway.must(alice, http.MethodDelete, "/sessions/"+one, nil, http.StatusOK)
	if got := reader.read(); got["code"] != "revoked" {
		t.Errorf("%v", got)
	}
	waitUntil(t, 20*time.Second, "the accounts of the first session to go", func() bool { return slices.Equal(onTarget(), []string{third}) })
	if _, err := direct.ExecContext(context.Background(), "SELECT 1"); err == nil {
		t.Error("the direct connection outlives the session")
	}
	if who(other) != third {
		t.Error("the other session was cut")
	}
	if n := target.Psql(t, `SELECT string_agg(id::text, ',' ORDER BY id) FROM customers`); n != "1,3" {
		t.Errorf("rows %s", n)
	}

	// The account cannot be made: the person reads why, and never gets the creator instead.
	target.Psql(t, `ALTER ROLE maker NOCREATEROLE`)
	if got := gateway.open(alice, two).first; got["type"] != "end" || got["code"] != "session_account_failed" {
		t.Errorf("%v", got)
	}
	one = two
	ticket = ask()
	if out, err := rig.psql(ticket, ticket.Ticket, "SELECT 1;"); err == nil || !strings.Contains(out, "session_account_failed") {
		t.Errorf("%v: %s", err, out)
	}
	target.Psql(t, `ALTER ROLE maker CREATEROLE`)
	gateway.must(alice, http.MethodDelete, "/sessions/"+two, nil, http.StatusOK)
	waitUntil(t, 20*time.Second, "every account to go", func() bool { return len(onTarget()) == 0 })

	// The trail leads from the name on the database to the person who opened the session.
	var person string
	if err := rig.db.QueryRow(`SELECT u.username FROM audit_events e JOIN users u ON u.id = e.actor_id
		WHERE e.action = 'vault.database_account_created' AND e.success AND e.details->>'role' = $1`, third).Scan(&person); err != nil || person != "alice"+rig.run {
		t.Errorf("%s is %q, %v", third, person, err)
	}
	for name, proc := range map[string]*mtlsProc{"audit": rig.audit, "vault": rig.vault, "recorder": rig.recorder, "proxy": rig.proxy, "broker": rig.broker} {
		if out := proc.out.String(); strings.Contains(out, "canary") || strings.Contains(out, taken) {
			t.Errorf("the log of %s holds a secret:\n%s", name, out)
		}
	}
}
