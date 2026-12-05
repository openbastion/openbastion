package infrastructure_test

// ADR-0160 on a real PostgreSQL, in a schema of its own: the report is counted on what the
// database returns, its read is written there, and the same period gives the same digest.

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
)

func TestPostgresActivityReport_CountsWhatTheDatabaseHolds_AndWritesItsRead(t *testing.T) {
	db := isolatedAuditDB(t)
	ctx := context.Background()
	store := infrastructure.NewPostgresStore(db)
	svc := application.NewAuditService(store)
	from := time.Now().UTC().Add(-time.Minute)
	for i, protocol := range []string{"ssh", "ssh", "rdp"} {
		if _, err := svc.EmitEventAsWithDetails(ctx, "session-broker", "user-"+strconv.Itoa(i), "session.create", "session", "s"+strconv.Itoa(i), map[string]string{"protocol": protocol}, true); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.EmitEventAs(ctx, "session-broker", "user-9", "session.create", "session", "s9", false); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	// Truncated as event stamps are: a period may end at the service's microsecond, not inside it.
	to := time.Now().UTC().Truncate(time.Microsecond)

	first, err := svc.PrivilegedActivityReport(ctx, from, to, "auditor")
	if err != nil {
		t.Fatal(err)
	}
	r := first.Report
	if r.EventsInPeriod != 4 || len(r.Sessions) != 2 || r.Sessions[0] != (application.ProtocolSessions{Protocol: "rdp", Created: 1}) ||
		r.Sessions[1] != (application.ProtocolSessions{Protocol: "ssh", Created: 2}) ||
		len(r.ByAction) != 1 || r.ByAction[0] != (application.ActionCount{Action: "session.create", Succeeded: 3, Failed: 1}) {
		t.Fatalf("report %+v", r)
	}
	var actor, digest string
	if err := db.QueryRowContext(ctx, `SELECT actor_id, details->>'report_digest' FROM audit_events WHERE id = $1 AND action = $2`,
		first.ServedEventID, application.ActivityReportServedAction).Scan(&actor, &digest); err != nil {
		t.Fatalf("the read of the report is not in the database: %v", err)
	}
	if actor != "auditor" || digest != first.ReportDigest {
		t.Fatalf("read written as %s / %s", actor, digest)
	}
	// A second read, after the first was written, verifies the chain again and finds the same period.
	again, err := svc.PrivilegedActivityReport(ctx, from, to, "auditor")
	if err != nil || again.ReportDigest != first.ReportDigest {
		t.Fatalf("second read: %v, digest %s vs %s", err, again.ReportDigest, first.ReportDigest)
	}
}

// TestPostgresActivityReport_Measure is the measure ADR-0160 §3 asks for, opt-in:
// ACTIVITY_REPORT_EVENTS=100000 writes that many events, then times one report over all of them.
func TestPostgresActivityReport_Measure(t *testing.T) {
	n, _ := strconv.Atoi(os.Getenv("ACTIVITY_REPORT_EVENTS"))
	if n <= 0 {
		t.Skip("ACTIVITY_REPORT_EVENTS not set")
	}
	db := isolatedAuditDB(t)
	ctx := context.Background()
	svc := application.NewAuditService(infrastructure.NewPostgresStore(db))
	from := time.Now().UTC().Add(-time.Minute)
	start := time.Now()
	for i := 0; i < n; i++ {
		if _, err := svc.EmitEventAsWithDetails(ctx, "session-broker", "user", "session.create", "session", "s"+strconv.Itoa(i), map[string]string{"protocol": "ssh"}, true); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("%d events written in %s", n, time.Since(start))
	time.Sleep(2 * time.Millisecond)
	// Truncated as event stamps are: a period may end at the service's microsecond, not inside it.
	to := time.Now().UTC().Truncate(time.Microsecond)
	start = time.Now()
	got, err := svc.PrivilegedActivityReport(ctx, from, to, "auditor")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("report over %d events: %s", got.Report.EventsInPeriod, time.Since(start))
}

// TestPostgresMyActivity_ReadsWhatTheDatabaseHolds_AndWritesNothing is ADR-0163 on a real
// PostgreSQL: the user's events and the refusals under their name, the newest first, and no
// event written by the read.
func TestPostgresMyActivity_ReadsWhatTheDatabaseHolds_AndWritesNothing(t *testing.T) {
	db := isolatedAuditDB(t)
	ctx := context.Background()
	svc := application.NewAuditService(infrastructure.NewPostgresStore(db))
	from := time.Now().UTC().Add(-time.Minute)
	if _, err := svc.EmitEventAs(ctx, "authentication", "u-alice", "auth.login", "account", "alice", true); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.EmitEventAsWithDetails(ctx, "authentication", "", "auth.login_refused", "login", "alice", map[string]string{"reason": "password"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.EmitEventAs(ctx, "session-broker", "u-bob", "session.create", "session", "s2", true); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	to := time.Now().UTC().Truncate(time.Microsecond)
	got, err := svc.MyActivity(ctx, "u-alice", "alice", from, to)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Events) != 2 || got.Events[0].Action != "auth.login_refused" || got.Events[1].Action != "auth.login" || got.Truncated {
		t.Fatalf("activity %+v", got)
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM audit_events`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("%d events in the database after the read (%v), want 3", n, err)
	}
}

// TestPostgresMyActivity_Measure is the measure ADR-0163 §3 asks for, opt-in:
// ACTIVITY_REPORT_EVENTS=100000 writes that many events, then times one user's read over them.
func TestPostgresMyActivity_Measure(t *testing.T) {
	n, _ := strconv.Atoi(os.Getenv("ACTIVITY_REPORT_EVENTS"))
	if n <= 0 {
		t.Skip("ACTIVITY_REPORT_EVENTS not set")
	}
	db := isolatedAuditDB(t)
	ctx := context.Background()
	svc := application.NewAuditService(infrastructure.NewPostgresStore(db))
	from := time.Now().UTC().Add(-time.Minute)
	for i := 0; i < n; i++ {
		actor := "user-" + strconv.Itoa(i%100)
		if _, err := svc.EmitEventAs(ctx, "session-broker", actor, "session.create", "session", "s"+strconv.Itoa(i), true); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(2 * time.Millisecond)
	to := time.Now().UTC().Truncate(time.Microsecond)
	for range 3 {
		start := time.Now()
		got, err := svc.MyActivity(ctx, "user-7", "", from, to)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("one user's activity over %d events: %d served (truncated %v) in %s", n, len(got.Events), got.Truncated, time.Since(start))
	}
}
