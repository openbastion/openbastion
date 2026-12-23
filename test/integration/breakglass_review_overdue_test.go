package integration_test

// The alert of a break-glass review that is late (ADR-0193 §7), on a real Session Broker, a real
// Audit Service and a real PostgreSQL.
//
// The Broker's own tests speak to a fake audit. The real one bounds what the key of a detail may
// hold (ADR-0025), refused those of this alert, and the alert was never written, nor its webhook
// sent. This is that, written first and seen to fail.
//
// The shortest delay is an hour and the Broker has no clock to set: the sessions are written with an
// end already in the past, signed as the Broker signs them (ADR-0116).

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"
)

func TestPostgresFlow_ALateBreakGlassReview_IsOnTheRealTrailOnce_ThenTheWebhookIsCalled(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set — skipping PostgreSQL-backed integration test (see /NOTES_SANDBOX.md)")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	root := repoRoot(t)
	auditBin := buildBinary(t, root, "./services/recording-audit/audit-service/cmd/audit-service", "audit-service-193")
	brokerBin := buildBinary(t, root, "./services/access/session-broker/cmd/session-broker", "session-broker-193")
	unreachable := "http://127.0.0.1:1"
	const (
		action = "session.breakglass_review_overdue"
		event  = "breakglass.review_overdue"
	)
	// Unique: the Audit Service keeps the head of every session it has seen (ADR-0116 §3), and a new
	// row under an old name would be refused as altered.
	run := fmt.Sprint(time.Now().UnixNano())
	approved, alone, recent := "session_late_approved_"+run, "session_late_no_approver_"+run, "session_within_delay_"+run

	truncateAuditEvents(t, db)
	t.Cleanup(func() { truncateAuditEvents(t, db) })
	const clear = `TRUNCATE session_reevaluations, session_shadow_requests, session_shadow_budgets, session_workflow_outbox, sessions`
	if _, err := db.Exec(clear); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec(clear) })
	insert := func(id, approver string, end time.Time) {
		t.Helper()
		insertSignedSession(t, db, signedSessionRow{ID: id, Status: "expired", Protocol: "ssh", RequestedBy: "user_a", Account: "acc_1",
			Justification: "P1 incident", CreatedAt: end.Add(-10 * time.Minute), ExpiresAt: end, BreakGlass: true, ReviewOwed: true, DecidedBy: approver})
	}
	insert(approved, "user_b", time.Now().Add(-2*time.Hour))
	insert(alone, "", time.Now().Add(-2*time.Hour))
	insert(recent, "user_b", time.Now().Add(-30*time.Minute))

	audit := startService(t, root, auditBin, "19221", "DATABASE_URL="+dsn, "AUDIT_CHAIN_KEY_HEX="+testKMSKeyHex(t),
		"AUDIT_ANCHOR_FILE="+t.TempDir()+"/anchors.jsonl")
	spy := startAuditSpy(t, audit.baseURL)
	spy.setDown(true) // the first sweeps cannot write: nobody may be told before the trail is
	hook := newHookSpy(t)
	broker := startService(t, root, brokerBin, "19222", "DATABASE_URL="+dsn, "AUTHORIZATION_URL="+unreachable,
		"AUDIT_URL="+spy.baseURL, "VAULT_URL="+unreachable, "SSH_PROXY_URL="+unreachable, "SESSION_EXPIRY_SWEEP_SECONDS=1",
		"BREAKGLASS_MAX_MINUTES=30", "BREAKGLASS_REVIEW_DUE_HOURS=1", "BREAKGLASS_NOTIFY_URL="+hook.srv.URL+"/hook")

	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("the Broker said:\n%s", broker.out.String())
		}
	})

	// What the real Audit Service holds, not what it was sent.
	onTrail := func(id string) int {
		t.Helper()
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE action = $1 AND resource_id = $2`, action, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	waitUntil(t, 10*time.Second, "both late reviews claimed", func() bool {
		var n int
		_ = db.QueryRow(`SELECT count(*) FROM sessions WHERE breakglass_review_overdue_at IS NOT NULL`).Scan(&n)
		return n == 2
	})
	time.Sleep(2500 * time.Millisecond) // several more sweeps
	if n := len(hook.deliveries(event, "")); n != 0 {
		t.Fatalf("the webhook was called %d time(s) for an alert that is not on the trail", n)
	}
	spy.setDown(false)

	for _, want := range []struct {
		id      string
		details map[string]string
	}{
		{approved, map[string]string{"requested_by": "user_a", "approved_by": "user_b", "due_hours": "1"}},
		{alone, map[string]string{"requested_by": "user_a", "due_hours": "1"}},
	} {
		waitUntil(t, 10*time.Second, "the alert of "+want.id+" on the trail of the Audit Service", func() bool { return onTrail(want.id) > 0 })
		var actor, resourceType, raw string
		var success bool
		if err := db.QueryRow(`SELECT COALESCE(actor_id, ''), resource_type, success, details FROM audit_events WHERE action = $1 AND resource_id = $2`,
			action, want.id).Scan(&actor, &resourceType, &success, &raw); err != nil {
			t.Fatal(err)
		}
		var details map[string]string
		if err := json.Unmarshal([]byte(raw), &details); err != nil {
			t.Fatal(err)
		}
		if actor != "" || resourceType != "session" || !success || !reflect.DeepEqual(details, want.details) {
			t.Fatalf("the alert of %s: actor %q, on a %q, success %v, details %v; want a system action on the session saying %v",
				want.id, actor, resourceType, success, details, want.details)
		}
		// The webhook's own fields are another contract, in camelCase.
		if d := hook.waitFor(t, event, want.id); d.Body["requestedBy"] != "user_a" || d.Body["accountId"] != "acc_1" {
			t.Fatalf("the webhook is told %s", d.Raw)
		}
	}

	time.Sleep(2500 * time.Millisecond) // several more sweeps: once each, and nothing for the recent one
	for id, want := range map[string]int{approved: 1, alone: 1, recent: 0} {
		if n := onTrail(id); n != want {
			t.Errorf("%s: %d alert(s) on the trail, want %d", id, n, want)
		}
		if n := len(hook.deliveries(event, id)); n != want {
			t.Errorf("%s: the webhook was called %d time(s), want %d", id, n, want)
		}
	}
}
