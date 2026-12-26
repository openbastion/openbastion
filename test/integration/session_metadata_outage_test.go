package integration_test

import (
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// ADR-0234 across real processes: break-glass sessions expire while the Audit Service is down, which
// changes each of them twice (the expiry, then the Vault told). Once it is back, two Brokers find them
// readable, one of them is reviewed, and the trail holds every revision once, in order.
func TestPostgresFlow_SessionsThatExpireDuringAnAuditOutageAreRepaired(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	root := repoRoot(t)
	auditBin := buildBinary(t, root, "./services/recording-audit/audit-service/cmd/audit-service", "audit-0234")
	brokerBin := buildBinary(t, root, "./services/access/session-broker/cmd/session-broker", "session-broker-0234")
	peers := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/check-access") {
			fmt.Fprint(w, `{"allowed":true}`)
			return
		}
		fmt.Fprint(w, `{"owed":true}`) // the Vault takes the notice without the Audit Service
	}))
	t.Cleanup(peers.Close)

	truncateAuditEvents(t, db)
	t.Cleanup(func() { truncateAuditEvents(t, db) })
	auditEnv := []string{"DATABASE_URL=" + dsn, "AUDIT_CHAIN_KEY_HEX=" + testKMSKeyHex(t), "AUDIT_ANCHOR_FILE=" + t.TempDir() + "/anchors.jsonl"}
	audit := startService(t, root, auditBin, "19958", auditEnv...)
	env := []string{"DATABASE_URL=" + dsn, "AUTHORIZATION_URL=" + peers.URL, "AUDIT_URL=" + audit.baseURL,
		"VAULT_URL=" + peers.URL, "SSH_PROXY_URL=http://127.0.0.1:1", "SESSION_EXPIRY_SWEEP_SECONDS=1"}
	brokers := []*runningService{startService(t, root, brokerBin, "19959", env...), startService(t, root, brokerBin, "19960", env...)}
	if _, err := db.Exec(emptySessions); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec(emptySessions) })
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("the Brokers said:\n%s\n%s", brokers[0].out.String(), brokers[1].out.String())
		}
	})

	read := func(broker *runningService, id string) int {
		t.Helper()
		resp, err := http.Get(broker.baseURL + "/sessions/" + id + "?callerId=user_a")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	now := time.Now().UTC()
	var ids []string
	for i := 0; i < 5; i++ {
		id := fmt.Sprintf("session_outage_%d_%d", i, now.UnixNano())
		insertSignedSession(t, db, signedSessionRow{ID: id, Status: "active", Protocol: "ssh", RequestedBy: "user_a", Account: "acc_1",
			Justification: "P1 incident", CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(4 * time.Second),
			BreakGlass: true, ReviewOwed: true, DecidedBy: "user_b"})
		if code := read(brokers[0], id); code != http.StatusOK { // attests the first revision
			t.Fatalf("before the outage: %d", code)
		}
		ids = append(ids, id)
	}
	stopService(t, audit)
	waitUntil(t, 20*time.Second, "every session expired and the Vault told, during the outage", func() bool {
		var n int
		return db.QueryRow(`SELECT count(*) FROM sessions WHERE metadata_revision = 3 AND status = 'expired' AND NOT after_use_owed`).Scan(&n) == nil && n == len(ids)
	})
	if code := read(brokers[0], ids[0]); code != http.StatusServiceUnavailable {
		t.Fatalf("during the outage: %d, want 503", code)
	}

	startService(t, root, auditBin, "19958", auditEnv...)
	for i, id := range ids {
		if code := read(brokers[i%2], id); code != http.StatusOK {
			t.Errorf("session %d after the outage: %d, want 200", i, code)
		}
	}
	resp, err := http.Post(brokers[1].baseURL+"/sessions/"+ids[0]+"/review", "application/json",
		strings.NewReader(`{"reviewedBy":"carol","actorRoles":["reviewer"],"outcome":"justified","note":"matches the incident"}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("the review after the outage: %d %s", resp.StatusCode, body)
	}

	for i, id := range ids {
		want := "1,2,3"
		if i == 0 {
			want = "1,2,3,4" // the review
		}
		var got string
		if err := db.QueryRow(`SELECT coalesce(string_agg(details->>'revision', ',' ORDER BY seq), '') FROM audit_events
			WHERE action = 'session.metadata_attested' AND resource_id = $1`, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("session %d: revisions %q in the trail, want %q", i, got, want)
		}
	}
	var left int
	if err := db.QueryRow(`SELECT count(*) FROM session_metadata_unattested`).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d entries left, %v", left, err)
	}
	resp, err = http.Get(audit.baseURL + "/audit/v1/verify-chain")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("verify-chain: %d", resp.StatusCode)
	}
}
