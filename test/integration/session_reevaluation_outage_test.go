package integration_test

import (
	"database/sql"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// The control plane goes away while sessions are open (ADR-0223 §3, §6 and §7): two Brokers on one
// PostgreSQL, a real Authorization Service that is stopped and comes back, a real Audit Service
// behind a spy that can be told to be down.
func TestSessionReevaluation_AnOutageCutsAfterTheGrace_AcrossTwoBrokers(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set — skipping PostgreSQL-backed integration test (see /NOTES_SANDBOX.md)")
	}
	root := repoRoot(t)
	authzBin := buildBinary(t, root, "./services/access/authorization/cmd/authorization", "authorization-223b")
	auditBin := buildBinary(t, root, "./services/recording-audit/audit-service/cmd/audit-service", "audit-223b")
	brokerBin := buildBinary(t, root, "./services/access/session-broker/cmd/session-broker", "broker-223b")

	t.Run("a value out of bounds stops the Broker", func(t *testing.T) {
		for _, kv := range []string{"SESSION_REEVALUATION_SECONDS=0", "SESSION_REEVALUATION_SECONDS=9", "SESSION_REEVALUATION_SECONDS=3601", "SESSION_REEVALUATION_SECONDS=off",
			"SESSION_REEVALUATION_GRACE_SECONDS=0", "SESSION_REEVALUATION_GRACE_SECONDS=59", "SESSION_REEVALUATION_GRACE_SECONDS=3601", "SESSION_REEVALUATION_GRACE_SECONDS=never"} {
			if out := runUntilExit(t, root, brokerBin, "PORT=20324", kv); !strings.Contains(out, strings.Split(kv, "=")[0]) {
				t.Errorf("%s: the Broker does not say what stopped it: %s", kv, out)
			}
		}
	})

	audit := startService(t, root, auditBin, "20321")
	spy := startAuditSpy(t, audit.baseURL)
	authz := startService(t, root, authzBin, "20322")
	playVaultAccounts(t, "20323")
	proxyURL := newLocalServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/v1/revoke-session" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"tickets_revoked":0,"connections_cut":1}`))
	}))
	env := []string{"DATABASE_URL=" + dsn, "AUTHORIZATION_URL=" + authz.baseURL, "AUTHENTICATION_URL=" + everyoneIs(t, "dba"),
		"VAULT_URL=http://127.0.0.1:20323", "AUDIT_URL=" + spy.baseURL, "SSH_PROXY_URL=" + proxyURL,
		"BREAKGLASS_MAX_MINUTES=30", "BREAKGLASS_APPROVAL=disabled",
		"SESSION_REEVALUATION_SECONDS=10", "SESSION_REEVALUATION_GRACE_SECONDS=60"}
	brokerA := startService(t, root, brokerBin, "20324", env...)
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// The sweep takes every session of the database: this scenario starts from none.
	const empty = `TRUNCATE session_reevaluations, session_shadow_requests, session_shadow_budgets, session_workflow_outbox, sessions`
	if _, err := db.Exec(empty); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec(empty) })
	brokerB := startService(t, root, brokerBin, "20325", env...)

	const account = "acc_reevaluation_outage"
	allow := func(resource string) {
		authzCreatePolicy(t, authz.baseURL, []string{"platform-admin"}, "dba", resource+account, "allow")
	}
	allow("vault:account:")
	allow("breakglass:account:")
	open := func(breakGlass bool) string {
		t.Helper()
		s, sess := postJSONTo(t, brokerA.baseURL+"/sessions", map[string]any{"requestedBy": "it-user1", "actorRoles": []string{"dba"},
			"targetAccountId": account, "protocol": "ssh", "justification": "the database is down", "durationMinutes": 30, "breakGlass": breakGlass})
		id, _ := sess["id"].(string)
		if s != http.StatusCreated || sess["status"] != "active" || id == "" {
			t.Fatalf("open a session (break-glass=%v): %d %+v", breakGlass, s, sess)
		}
		return id
	}
	ordinary, second, emergency := open(false), open(false), open(true)
	status := func(id string) (s string) {
		t.Helper()
		if err := db.QueryRow(`SELECT status FROM sessions WHERE id = $1`, id).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	count := func(query string) (n int) {
		t.Helper()
		if err := db.QueryRow(query).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	alerts := func() (n int) {
		spy.mu.Lock()
		defer spy.mu.Unlock()
		for _, e := range spy.events {
			if e.Action == "session.reevaluation_unavailable" {
				n++
			}
		}
		return n
	}
	waitUntil(t, 15*time.Second, "the three sessions reevaluated once", func() bool {
		return count(`SELECT count(*) FROM session_reevaluations WHERE due_at > now()`) == 3
	})

	stopService(t, authz)
	waitUntil(t, 25*time.Second, "the three sessions without an answer", func() bool {
		return count(`SELECT count(*) FROM session_reevaluations WHERE first_failed_at IS NOT NULL`) == 3
	})
	// Noted as written, too: a Broker killed between the two writes it again (at least once, as for
	// an expiry).
	waitUntil(t, 5*time.Second, "the alert", func() bool {
		return alerts() > 0 && count(`SELECT count(*) FROM session_reevaluations WHERE alert_due_at IS NOT NULL`) == 0
	})

	// A Broker that restarts does not give the sessions a new grace. Fifty-five of its sixty
	// seconds are spent here by moving the date of the first failure, not by waiting.
	stopService(t, brokerA)
	if _, err := db.Exec(`UPDATE session_reevaluations SET first_failed_at = first_failed_at - interval '55 seconds'`); err != nil {
		t.Fatal(err)
	}
	if status(ordinary) != "active" || status(second) != "active" {
		t.Fatal("cut before the end of the grace")
	}
	spy.setDown(true) // and nobody to tell it to
	startService(t, root, brokerBin, "20324", env...)
	waitUntil(t, 30*time.Second, "the ordinary sessions cut", func() bool { return status(ordinary) == "terminated" && status(second) == "terminated" })
	if s := status(emergency); s != "active" {
		t.Fatalf("the break-glass session is %s: an outage must not end it", s)
	}
	if len(spy.cuts(ordinary)) != 0 {
		t.Fatal("an event while the audit is down")
	}
	spy.setDown(false)
	waitUntil(t, 45*time.Second, "the events owed", func() bool { return len(spy.cuts(ordinary)) > 0 && len(spy.cuts(second)) > 0 })
	for _, id := range []string{ordinary, second} {
		if e := spy.cuts(id)[0]; e.ActorID != "" || e.Details["reason"] != "reevaluation_unavailable" || e.Details["cause"] != "authorization" {
			t.Fatalf("the event of the cut: %+v", e)
		}
	}

	// Authorization comes back without its policies: a refusal, which break-glass yields to.
	startService(t, root, authzBin, "20322")
	waitUntil(t, 30*time.Second, "the break-glass session cut by a refusal", func() bool { return len(spy.cuts(emergency)) > 0 })
	if e := spy.cuts(emergency)[0]; e.Details["reason"] != "access_revoked" || e.Details["cause"] != "policy" {
		t.Fatalf("the event of the cut: %+v", e)
	}
	for _, id := range []string{ordinary, second, emergency} {
		if n := len(spy.cuts(id)); n != 1 {
			t.Errorf("%d cuts of %s in the audit of two Brokers, want one", n, id)
		}
	}
	if n := alerts(); n != 1 {
		t.Errorf("%d alerts for one outage, want one", n)
	}
	resp, err := http.Get(brokerB.baseURL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if body := string(raw); !strings.Contains(body, `openbastion_session_reevaluations_total{outcome="unanswered"}`) || !strings.Contains(body, "openbastion_db_pool") {
		t.Errorf("the metrics: %s", body)
	}
}
