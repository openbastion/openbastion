package integration_test

// ADR-0139 (ADR-0237 f) on real processes over mutual TLS: PostgreSQL's own client and a common driver,
// through the public address of the Database Proxy, with a ticket and never the target's secret.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"
	"github.com/openbastion/openbastion/pkg/workbench/pgtest"
)

type nativeTicket struct {
	Protocol, ProxyEndpoint, Ticket, DatabaseUser, DatabaseName string
	ExpiresAt                                                   time.Time
}

func (rig *workbenchRig) nativeTicket(t *testing.T, session string) nativeTicket {
	t.Helper()
	return rig.nativeTicketOf(t, session, "postgresql", rig.native, "postgres")
}

// nativeTicketOf asks for the ticket of an engine, whose clients connect to that address.
func (rig *workbenchRig) nativeTicketOf(t *testing.T, session, protocol, address, database string) nativeTicket {
	t.Helper()
	out := rig.gateway.must(rig.alice, http.MethodPost, "/sessions/"+session+"/connect", map[string]any{"transport": "native"}, http.StatusOK)
	var ticket nativeTicket
	if err := json.Unmarshal([]byte(out), &ticket); err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(address)
	if ticket.ProxyEndpoint != pgtest.ServerName+":"+port || ticket.Protocol != protocol || (ticket.DatabaseUser != "app" && protocol != "sqlserver") || ticket.DatabaseName != database ||
		time.Until(ticket.ExpiresAt) > 5*time.Minute || strings.Contains(out, "canary") || strings.Contains(out, ".sock") {
		t.Fatalf("%s", out)
	}
	return ticket
}

// conninfo is the address of the ticket as a person writes it; the name is not in any DNS here.
func (rig *workbenchRig) conninfo(ticket nativeTicket) string {
	_, port, _ := net.SplitHostPort(rig.native)
	return fmt.Sprintf("host=%s hostaddr=127.0.0.1 port=%s user=%s dbname=%s sslmode=verify-full sslrootcert=%s", pgtest.ServerName, port, ticket.DatabaseUser, ticket.DatabaseName, rig.nativeAuthority)
}

func (rig *workbenchRig) psql(ticket nativeTicket, password, script string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, rig.target.Client(), "-X", "-A", "-t", rig.conninfo(ticket))
	cmd.Env = []string{"PGPASSWORD=" + password, "HOME=/nonexistent", "PGCLIENTENCODING=UTF8"}
	cmd.Stdin = strings.NewReader(script)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func TestDatabaseNativeClients_AcrossRealProcesses_OverMutualTLS(t *testing.T) {
	rig := startWorkbenchRig(t, 20780, "", "")
	db, target, gateway, good := rig.db, rig.target, rig.gateway, rig.good
	id := rig.session(good)

	// psql reads, and writes nothing until the administrator says otherwise.
	ticket := rig.nativeTicket(t, id)
	out, err := rig.psql(ticket, ticket.Ticket, "SELECT name FROM customers;\n\\d customers\nINSERT INTO customers VALUES (2, 'x');\n")
	if err != nil || !strings.Contains(out, "canary-of-the-data") || !strings.Contains(out, "id|integer") || !strings.Contains(out, "read-only transaction") {
		t.Fatalf("%v: %s", err, out)
	}
	// The ticket is spent; the target's own secret never was one; somebody else has none.
	for _, password := range []string{ticket.Ticket, "canary-password-of-the-target"} {
		if out, err := rig.psql(ticket, password, "SELECT 1;"); err == nil || !strings.Contains(out, "ticket") {
			t.Errorf("%s", out)
		}
	}
	if status, out, _ := gateway.call(rig.admin, http.MethodPost, "/sessions/"+id+"/connect", map[string]any{"transport": "native"}); status != http.StatusForbidden {
		t.Errorf("somebody else's session: %d %s", status, out)
	}
	wrong := rig.nativeTicket(t, id)
	wrong.DatabaseUser = "postgres"
	if out, err := rig.psql(wrong, wrong.Ticket, "SELECT 1;"); err == nil || !strings.Contains(out, "another user") {
		t.Errorf("another role: %s", out)
	}
	stranger := rig.session(rig.stranger)
	refused := rig.nativeTicket(t, stranger)
	if out, err := rig.psql(refused, refused.Ticket, "SELECT 1;"); err == nil || !strings.Contains(out, "pin_mismatch") {
		t.Errorf("another certificate: %s", out)
	}

	// A common driver, with its prepared statements and its transactions.
	gateway.must(rig.admin, http.MethodPut, "/vault/accounts/"+good+"/database-mode", map[string]any{"databaseMode": "read_write"}, http.StatusOK)
	ticket = rig.nativeTicket(t, id)
	driver, err := sql.Open("postgres", rig.conninfo(ticket)+" password="+ticket.Ticket)
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close()
	driver.SetMaxOpenConns(1)
	prepared, err := driver.Prepare("INSERT INTO customers VALUES ($1, $2)")
	if err != nil {
		t.Fatal(err)
	}
	for i := 10; i < 13; i++ {
		if _, err := prepared.Exec(i, fmt.Sprintf("canary-of-a-value-%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	tx, err := driver.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec("INSERT INTO customers VALUES (99, 'undone')"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := driver.QueryRow("SELECT count(*) FROM customers WHERE id >= $1", 10).Scan(&n); err != nil || n != 3 {
		t.Fatalf("%d rows, %v", n, err)
	}
	// What the driver stops, by a request of its own, is stopped on the target.
	ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err := driver.ExecContext(ctx, "SELECT pg_sleep(600)"); err == nil || time.Since(started) > 20*time.Second {
		t.Fatalf("%v after %s", err, time.Since(started))
	}
	waitUntil(t, 10*time.Second, "the statement to be stopped", func() bool {
		return target.Psql(t, "SELECT count(*) FROM pg_stat_activity WHERE usename = 'app' AND state = 'active'") == "0"
	})
	_ = driver.Close()

	// The recorder is gone: what is asked does not reach the target.
	ticket = rig.nativeTicket(t, id)
	driver, err = sql.Open("postgres", rig.conninfo(ticket)+" password="+ticket.Ticket)
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close()
	held, err := driver.Conn(context.Background()) // the pool would open another one, with a ticket that is spent
	if err != nil {
		t.Fatal(err)
	}
	_ = rig.recorder.cmd.Process.Kill()
	_ = rig.recorder.cmd.Wait()
	if _, err = held.ExecContext(context.Background(), "SELECT 'must-not-reach-the-target'"); err == nil {
		t.Fatal("a statement ran without a recorder")
	}
	if target.Received(t, "must-not-reach-the-target") {
		t.Fatal("a statement nobody recorded reached the target")
	}
	rig.recorder = rig.startRecorder()

	// The end of the session ends what runs, and voids the ticket nobody used.
	ticket = rig.nativeTicket(t, id)
	unused := make(chan string, 1)
	go func() {
		out, _ := rig.psql(ticket, ticket.Ticket, "SELECT pg_sleep(600);")
		unused <- out
	}()
	waitUntil(t, 10*time.Second, "the statement to run", func() bool {
		return target.Psql(t, "SELECT count(*) FROM pg_stat_activity WHERE usename = 'app' AND state = 'active'") == "1"
	})
	last := rig.nativeTicket(t, id)
	gateway.must(rig.alice, http.MethodDelete, "/sessions/"+id, nil, http.StatusOK)
	if n := target.Psql(t, "SELECT count(*) FROM pg_stat_activity WHERE usename = 'app'"); n != "0" {
		t.Fatalf("%s connection(s) after the end was confirmed", n)
	}
	<-unused
	if out, err := rig.psql(last, last.Ticket, "SELECT 1;"); err == nil {
		t.Fatalf("a ticket outlived its session: %s", out)
	}
	gateway.must(rig.alice, http.MethodPost, "/sessions/"+id+"/connect", map[string]any{"transport": "native"}, http.StatusConflict)

	// The record holds what ran, word for word, and neither the values nor the data.
	recording := gateway.must(rig.auditor, http.MethodGet, "/sessions/"+id+"/recording?pageSize=100", nil, http.StatusOK)
	for _, text := range []string{"SELECT name FROM customers;", "INSERT INTO customers VALUES ($1, $2)", "INSERT INTO customers VALUES (99, 'undone')", "ROLLBACK", "SELECT pg_sleep(600)"} {
		quoted, _ := json.Marshal(text)
		if !strings.Contains(recording, string(quoted)) {
			t.Errorf("%s is not in the record", text)
		}
	}
	if strings.Contains(recording, "canary") {
		t.Error("the record holds a value, or data")
	}
	var native int
	if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE action = 'session.database_opened' AND details->>'client' = 'native'`).Scan(&native); err != nil || native != 4 {
		t.Errorf("%d native connection(s) audited, want 4 (%v)", native, err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE action = 'session.database_identity_refused'`).Scan(&native); err != nil || native != 1 {
		t.Errorf("%d identity refused, want 1 (%v)", native, err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE action = 'session.connect' AND details->>'transport' = 'native'`).Scan(&native); err != nil || native != 7 {
		t.Errorf("%d native ticket(s) audited, want 7 (%v)", native, err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE details::text LIKE '%canary%' OR details::text LIKE '%customers%'`).Scan(&native); err != nil || native != 0 {
		t.Errorf("%d event(s) hold a secret, data or a statement (%v)", native, err)
	}
	for name, proc := range map[string]*mtlsProc{"proxy": rig.proxy, "broker": rig.broker, "vault": rig.vault, "recorder": rig.recorder, "audit": rig.audit} {
		out := proc.out.String()
		if strings.Contains(out, "canary") || strings.Contains(out, "customers") || strings.Contains(out, last.Ticket) {
			t.Errorf("the log of %s holds a secret, a ticket, data or a statement:\n%s", name, out)
		}
	}
}
