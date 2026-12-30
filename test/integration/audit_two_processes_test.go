package integration_test

import (
	"context"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"
)

// Two Audit Services never run on purpose (ADR-0028), but an update that starts the new one before
// it stops the old one makes them overlap. The chain survives it: every event is written, none
// twice on the same head, and either process still verifies the whole (ADR-0241 §15).
func TestPostgresFlow_TwoAuditServicesAtOnceDoNotBreakTheChain(t *testing.T) {
	dsn, db := ownDatabase(t, "two_audits")
	root := repoRoot(t)
	bin := buildBinary(t, root, "./services/recording-audit/audit-service/cmd/audit-service", "audit-service-two")
	key, dir := testKMSKeyHex(t), t.TempDir()
	var processes []*runningService
	for i, port := range []string{"19461", "19462"} {
		processes = append(processes, startService(t, root, bin, port, "DATABASE_URL="+dsn,
			"AUDIT_CHAIN_KEY_HEX="+key, "AUDIT_ANCHOR_FILE="+dir+"/anchors-"+string(rune('a'+i))))
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	const each = 200
	var wg sync.WaitGroup
	for _, p := range processes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			emitter := &httpAuditEmitter{baseURL: p.baseURL}
			for range each {
				if err := emitter.EmitEvent(ctx, "session.connect", "session", "overlap", true); err != nil {
					t.Errorf("%s: %v", p.baseURL, err)
				}
			}
		}()
	}
	wg.Wait()
	for _, p := range processes {
		resp, err := http.Get(p.baseURL + "/audit/v1/verify-chain")
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s: verify-chain %d: %s", p.baseURL, resp.StatusCode, body)
		}
	}
	var events, forks int
	if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE action = 'session.connect'`).Scan(&events); err != nil || events != 2*each {
		t.Errorf("%d events, want %d (%v)", events, 2*each, err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM (SELECT 1 FROM audit_events GROUP BY prev_hash HAVING count(*) > 1) f`).Scan(&forks); err != nil || forks != 0 {
		t.Errorf("%d heads extended twice (%v)", forks, err)
	}
}
