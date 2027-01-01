package integration_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// ADR-0245 (c) on real processes over mutual TLS and a real PostgreSQL: a statement waits for the Audit
// Service and runs once when it is back; stopped, or its session over, it never runs. What has run waits to
// say how it ended.
func TestDatabaseWorkbench_AStatementWaitsForTheAudit(t *testing.T) {
	rig := startWorkbenchRig(t, 20980, "", "")
	rig.gateway.must(rig.admin, http.MethodPut, "/vault/accounts/"+rig.good+"/database-mode", map[string]any{"databaseMode": "read_write"}, http.StatusOK)
	insert := func(n int) string { return fmt.Sprintf("INSERT INTO customers VALUES (%d, 'waits')", n) }
	ran := func(n int) string {
		return rig.target.Psql(t, fmt.Sprintf("SELECT count(*) FROM customers WHERE id = %d", n))
	}
	send := func(tab *workbenchTab, id, text string) {
		tab.send(map[string]any{"type": "query", "id": id, "text": text})
	}
	entries := func(session string) (n, unconfirmed int) {
		t.Helper()
		if err := rig.db.QueryRow(`SELECT (SELECT count(*) FROM session_command_entries WHERE session_id = $1),
			(SELECT count(*) FROM recording_checkpoint_outbox WHERE session_id = $1 AND status <> 'delivered')`, session).Scan(&n, &unconfirmed); err != nil {
			t.Fatal(err)
		}
		return
	}

	id := rig.session(rig.good)
	tab, stopped := rig.gateway.open(rig.alice, id), rig.gateway.open(rig.alice, id)
	tab.run("SELECT 1")

	stopService(t, rig.audit.runningService)
	send(tab, "q", insert(50))
	send(stopped, "s", insert(51))
	time.Sleep(time.Second)
	stopped.send(map[string]any{"type": "cancel", "id": "s"})
	time.Sleep(2 * time.Second)
	if ran(50) != "0" {
		t.Fatal("a statement ran before it was recorded")
	}
	rig.audit = rig.startAudit()
	if got := tab.read(); got["state"] != "ok" || got["id"] != "q" || ran(50) != "1" {
		t.Errorf("%v; it ran %s time(s)", got, ran(50))
	}
	if got := stopped.read(); got["state"] != "refused" || got["code"] != "not_sent" || ran(51) != "0" {
		t.Errorf("stopped: %v; it ran %s time(s)", got, ran(51))
	}
	if got := stopped.run("SELECT 'goes on'"); cell(got) != "goes on" {
		t.Errorf("after: %v", got)
	}

	// The Audit Service leaves while a statement runs.
	send(tab, "q", "INSERT INTO customers SELECT 52, 'waits' FROM pg_sleep(1)")
	waitUntil(t, 10*time.Second, "the statement to run", func() bool {
		return rig.target.Psql(t, "SELECT count(*) FROM pg_stat_activity WHERE usename = 'app' AND wait_event = 'PgSleep'") == "1"
	})
	rig.toAudit.set(true)
	waitUntil(t, 10*time.Second, "the statement to end", func() bool { return ran(52) == "1" })
	time.Sleep(time.Second)
	rig.toAudit.set(false)
	if got := tab.read(); got["state"] != "ok" || ran(52) != "1" {
		t.Errorf("%v; it ran %s time(s)", got, ran(52))
	}

	// PostgreSQL's own client, and an answer that is lost once the statement is recorded.
	ticket := rig.nativeTicket(t, id)
	rig.toRecorder.loseNextAnswer()
	if out, err := rig.psql(ticket, ticket.Ticket, insert(53)+";"); err != nil || out != "INSERT 0 1" || ran(53) != "1" || rig.toRecorder.answersLost() != 1 {
		t.Errorf("psql: %v %q; it ran %s time(s), %d answer(s) lost", err, out, ran(53), rig.toRecorder.answersLost())
	}
	// A statement and an outcome for each of the six.
	if n, unconfirmed := entries(id); n != 12 || unconfirmed != 0 {
		t.Errorf("%d entries, %d unconfirmed, for 6 statements", n, unconfirmed)
	}

	// A session that is over does not wait; an absence that lasts ends the others.
	other := rig.session(rig.good)
	revoked := rig.gateway.open(rig.alice, other)
	revoked.run("SELECT 1")
	rig.toAudit.set(true)
	begun := time.Now()
	send(tab, "q", insert(54))
	send(revoked, "q", insert(55))
	time.Sleep(time.Second)
	rig.gateway.must(rig.alice, http.MethodDelete, "/sessions/"+other, nil, http.StatusOK)
	if got := revoked.read(); got["code"] != "revoked" || time.Since(begun) > 8*time.Second {
		t.Errorf("the session that was ended: %v after %v", got, time.Since(begun))
	}
	if got := tab.read(); got["code"] != "recording_lost" || time.Since(begun) < 25*time.Second || time.Since(begun) > 36*time.Second {
		t.Errorf("an absence that lasts: %v after %v", got, time.Since(begun))
	}
	rig.toAudit.set(false)
	if ran(54) != "0" || ran(55) != "0" || rig.target.Received(t, "VALUES (55") {
		t.Error("a statement that was never confirmed reached the target")
	}
	if strings.Contains(rig.proxy.out.String(), "INSERT INTO") {
		t.Error("the log of the proxy holds a statement")
	}
}
