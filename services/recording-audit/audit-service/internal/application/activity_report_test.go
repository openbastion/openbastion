package application

// The privileged-activity report (ADR-0160).

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
)

func at(h int) time.Time { return time.Date(2026, time.November, 2, h, 0, 0, 0, time.UTC) }

// reportService has a clock the test moves, and writes events at the hour it says.
func reportService(t *testing.T) (*AuditService, *infrastructure.InMemoryStore, *clock) {
	t.Helper()
	store := infrastructure.NewInMemoryStore()
	c := &clock{t: at(0)}
	svc := NewAuditService(store)
	svc.now = c.now
	return svc, store, c
}

func emitAt(t *testing.T, svc *AuditService, c *clock, hour int, emitter, action, resource string, details map[string]string, success bool) {
	t.Helper()
	c.t = at(hour)
	if _, err := svc.EmitEventAsWithDetails(context.Background(), emitter, "user-1", action, "session", resource, details, success); err != nil {
		t.Fatalf("emit %s: %v", action, err)
	}
}

func TestActivityReport_CountsTheVerifiedEventsOfThePeriod(t *testing.T) {
	svc, store, c := reportService(t)
	ssh := map[string]string{"protocol": "ssh"}
	// Before the period: not counted.
	emitAt(t, svc, c, 1, "session-broker", "session.create", "s0", ssh, true)
	// The period is [2h, 10h).
	emitAt(t, svc, c, 2, "session-broker", "session.create", "s1", ssh, true)
	emitAt(t, svc, c, 2, "session-broker", "session.create", "s2", nil, true) // no protocol: unknown
	emitAt(t, svc, c, 3, "session-broker", "session.create", "s3", map[string]string{"protocol": "RDP!"}, true)
	emitAt(t, svc, c, 3, "session-broker", "session.create", "s4", ssh, false) // refused: by_action only
	emitAt(t, svc, c, 4, "session-broker", "session.connect", "s1", ssh, true)
	emitAt(t, svc, c, 4, "session-broker", "session.terminate", "s1", ssh, true)
	emitAt(t, svc, c, 5, "session-broker", "session.expire", "s2", nil, true)
	emitAt(t, svc, c, 5, "session-broker", "session.approval_requested", "s5", nil, true)
	emitAt(t, svc, c, 5, "session-broker", "session.approval_approved", "s5", nil, true)
	emitAt(t, svc, c, 5, "session-broker", "session.approval_rejected", "s6", nil, true)
	emitAt(t, svc, c, 6, "session-broker", "session.breakglass_requested", "s7", nil, true)
	emitAt(t, svc, c, 6, "session-broker", "session.breakglass_rejected", "s7", nil, true)
	emitAt(t, svc, c, 6, "audit-service", "session.alert.detected", "s1", map[string]string{"severity": "high"}, true)
	emitAt(t, svc, c, 6, "audit-service", "session.alert.detected", "s1", map[string]string{"severity": "loud"}, true)
	emitAt(t, svc, c, 7, "audit-service", "session.alert.acknowledged", "s1", map[string]string{"severity": "high"}, true)
	inj := func(id string) map[string]string {
		return map[string]string{"injection_id": id, "protocol": "ssh", "account_id": "acc"}
	}
	emitAt(t, svc, c, 8, "ssh-proxy", "session.secret_injection_started", "s1", inj("0123456789abcdef0123456789abcdef"), true)
	emitAt(t, svc, c, 8, "ssh-proxy", "session.secret_injected", "s1", inj("0123456789abcdef0123456789abcdef"), true)
	emitAt(t, svc, c, 9, "ssh-proxy", "session.secret_injection_started", "s1", inj("1123456789abcdef0123456789abcdef"), true)
	// After the period: not counted.
	emitAt(t, svc, c, 10, "session-broker", "session.create", "s9", ssh, true)
	c.t = at(12)

	got, err := svc.PrivilegedActivityReport(context.Background(), at(2), at(10), "auditor")
	if err != nil {
		t.Fatal(err)
	}
	r := got.Report
	if r.EventsInPeriod != 18 {
		t.Fatalf("events in period %d, want 18: %+v", r.EventsInPeriod, r.ByAction)
	}
	want := map[string]ProtocolSessions{
		"ssh":     {Protocol: "ssh", Created: 1, Connected: 1, Terminated: 1},
		"unknown": {Protocol: "unknown", Created: 2, Expired: 1},
	}
	if len(r.Sessions) != len(want) {
		t.Fatalf("sessions %+v", r.Sessions)
	}
	for _, p := range r.Sessions {
		if p != want[p.Protocol] {
			t.Fatalf("sessions %+v, want %+v", p, want[p.Protocol])
		}
	}
	var create ActionCount
	for _, a := range r.ByAction {
		if a.Action == "session.create" {
			create = a
		}
	}
	if create != (ActionCount{Action: "session.create", Succeeded: 3, Failed: 1}) {
		t.Fatalf("session.create %+v", create)
	}
	if r.Approvals != (DecisionCounts{Requested: 1, Approved: 1, Rejected: 1}) || r.BreakGlass != (DecisionCounts{Requested: 1, Rejected: 1}) {
		t.Fatalf("approvals %+v break-glass %+v", r.Approvals, r.BreakGlass)
	}
	if r.Alerts.Detected != (SeverityCounts{High: 1, Unknown: 1}) || r.Alerts.Acknowledged != (SeverityCounts{High: 1}) {
		t.Fatalf("alerts %+v", r.Alerts)
	}
	if r.SecretInjections != (InjectionCounts{Completed: 1, OutcomeUnknown: 1}) {
		t.Fatalf("injections %+v", r.SecretInjections)
	}

	// The read is written to the chain, in the reader's name, after the period.
	all, _ := store.All(context.Background())
	last := all[len(all)-1]
	if last.ID != got.ServedEventID || last.Action != ActivityReportServedAction || last.ActorID != "auditor" ||
		last.Emitter != selfEmitter || last.Details["report_digest"] != got.ReportDigest || last.Details["last_event_id"] != r.LastEventID {
		t.Fatalf("the read of the report is not in the chain as it should be: %+v", last)
	}
	if !last.Timestamp.After(r.To) && !last.Timestamp.Equal(r.To) {
		t.Fatal("the read of the report fell inside the period it counts")
	}
}

func TestActivityReport_TheSamePeriodGivesTheSameDigest_AndAnEventMoreChangesIt(t *testing.T) {
	svc, _, c := reportService(t)
	emitAt(t, svc, c, 2, "session-broker", "session.create", "s1", nil, true)
	c.t = at(5)
	first, err := svc.PrivilegedActivityReport(context.Background(), at(1), at(4), "auditor")
	if err != nil {
		t.Fatal(err)
	}
	c.t = at(6)
	again, err := svc.PrivilegedActivityReport(context.Background(), at(1), at(4), "other-auditor")
	if err != nil {
		t.Fatal(err)
	}
	if first.ReportDigest != again.ReportDigest || first.ServedEventID == again.ServedEventID {
		t.Fatalf("same period, digests %s and %s", first.ReportDigest, again.ReportDigest)
	}
	// A clock set back writes an event inside the period: the digest says so.
	emitAt(t, svc, c, 3, "session-broker", "session.create", "s2", nil, true)
	c.t = at(7)
	changed, err := svc.PrivilegedActivityReport(context.Background(), at(1), at(4), "auditor")
	if err != nil {
		t.Fatal(err)
	}
	if changed.ReportDigest == first.ReportDigest {
		t.Fatal("an event added to the period left the digest unchanged")
	}
}

func TestActivityReport_RefusesAPeriodThatIsNotClosedPastAndBounded(t *testing.T) {
	svc, store, c := reportService(t)
	c.t = at(12)
	before, _ := store.All(context.Background())
	for name, p := range map[string][2]time.Time{
		"inverted":       {at(5), at(4)},
		"empty":          {at(4), at(4)},
		"future":         {at(4), at(13)},
		"zero":           {{}, at(4)},
		"over 92 days":   {at(11).Add(-MaxActivityReportPeriod - time.Second), at(11)},
		"zero end":       {at(4), {}},
		"ends after now": {at(1), at(12).Add(time.Microsecond)},
	} {
		if _, err := svc.PrivilegedActivityReport(context.Background(), p[0], p[1], "auditor"); !errors.Is(err, ErrInvalidActivityReportPeriod) {
			t.Fatalf("%s: err %v, want ErrInvalidActivityReportPeriod", name, err)
		}
	}
	if _, err := svc.PrivilegedActivityReport(context.Background(), at(11).Add(-MaxActivityReportPeriod), at(11), "auditor"); err != nil {
		t.Fatalf("exactly 92 days: %v", err)
	}
	// A period ending inside the current microsecond is not closed: an event appended next would
	// be stamped at its start, inside the period (CI caught a test that asked for one).
	c.t = at(12).Add(500 * time.Nanosecond)
	if _, err := svc.PrivilegedActivityReport(context.Background(), at(1), c.t, "auditor"); !errors.Is(err, ErrInvalidActivityReportPeriod) {
		t.Fatalf("a period ending within the current microsecond: %v", err)
	}
	if _, err := svc.PrivilegedActivityReport(context.Background(), at(1), at(12), "auditor"); err != nil {
		t.Fatalf("a period ending at the current microsecond: %v", err)
	}
	c.t = at(12)
	for _, actor := range []string{"", "bad\nactor"} {
		if _, err := svc.PrivilegedActivityReport(context.Background(), at(1), at(2), actor); !errors.Is(err, ErrInvalidActivityReportActor) {
			t.Fatalf("actor %q: err %v", actor, err)
		}
	}
	after, _ := store.All(context.Background())
	if len(after) != len(before)+2 {
		t.Fatalf("refused reports wrote %d events, want only the two served", len(after)-len(before))
	}
}

func TestActivityReport_RefusesMoreEventsThanTheBound(t *testing.T) {
	svc, _, c := reportService(t)
	emitAt(t, svc, c, 1, "session-broker", "session.create", "s1", nil, true)
	emitAt(t, svc, c, 1, "session-broker", "session.create", "s2", nil, true)
	emitAt(t, svc, c, 2, "session-broker", "session.create", "s3", nil, true) // read, and not of the period
	if _, _, err := svc.countActivity(context.Background(), at(0), at(2), 1); !errors.Is(err, ErrActivityReportTooLarge) {
		t.Fatalf("err %v, want ErrActivityReportTooLarge", err)
	}
	if _, _, err := svc.countActivity(context.Background(), at(0), at(2), 2); err != nil {
		t.Fatal(err)
	}
}

func TestActivityReport_ATamperedChainGivesNoReport_AndWritesNothing(t *testing.T) {
	svc, store, c := reportService(t)
	emitAt(t, svc, c, 2, "session-broker", "session.create", "s1", nil, true)
	c.t = at(5)
	all, _ := store.All(context.Background())
	all[0].Action = "session.terminate"
	if _, err := svc.PrivilegedActivityReport(context.Background(), at(1), at(4), "auditor"); err == nil {
		t.Fatal("a report was computed on a tampered chain")
	}
	after, _ := store.All(context.Background())
	for _, e := range after[1:] {
		if e.Action != ActionChainUnverified {
			t.Fatalf("a refused report wrote %s", e.Action)
		}
	}
}

// appendFails refuses every append: the read of a report cannot be written.
type appendFails struct{ *infrastructure.InMemoryStore }

func (appendFails) Append(context.Context, *domain.Event) error {
	return errors.New("the database went away")
}

func TestActivityReport_NotServedWhenItsReadCannotBeWritten(t *testing.T) {
	store := appendFails{infrastructure.NewInMemoryStore()}
	svc := NewAuditService(store)
	svc.now = (&clock{t: at(5)}).now
	if got, err := svc.PrivilegedActivityReport(context.Background(), at(1), at(4), "auditor"); err == nil || got != nil {
		t.Fatalf("served %+v although its read could not be written", got)
	}
}

func TestActivityReport_CountsArchivedMonths_WithTheSameDigest_AndRefusesAChangedArchive(t *testing.T) {
	svc, _, _, arch, _ := archivingService(t)
	ctx := context.Background()
	from, to := day(2025, time.January, 1).Add(-time.Hour), day(2025, time.April, 1)
	before, err := svc.PrivilegedActivityReport(ctx, from, to, "auditor")
	if err != nil {
		t.Fatal(err)
	}
	if before.Report.EventsInPeriod != 7 || before.Coverage != "retained_audit_chain" {
		t.Fatalf("before archiving: %+v", before)
	}
	if _, err := svc.ArchiveDue(ctx); err != nil {
		t.Fatal(err)
	}
	after, err := svc.PrivilegedActivityReport(ctx, from, to, "auditor")
	if err != nil {
		t.Fatal(err)
	}
	if after.ReportDigest != before.ReportDigest || after.Coverage != "verified_archives_and_retained_chain" || after.ArchivedEvents != 5 {
		t.Fatalf("after archiving: %+v, digest before %s", after, before.ReportDigest)
	}
	// An archive changed out of the database: no report, not a shorter one.
	arch.files["audit-2025-01.jsonl"] = append(arch.files["audit-2025-01.jsonl"], '\n')
	if _, err := svc.PrivilegedActivityReport(ctx, from, to, "auditor"); err == nil {
		t.Fatal("a report was computed over a changed archive")
	}
}

// heldRead holds every read of the chain until released: reports in flight, for as long as the
// test wants.
type heldRead struct {
	*infrastructure.InMemoryStore
	entered chan struct{}
	release chan struct{}
}

func (h heldRead) Snapshot(ctx context.Context, read func(domain.ChainReader) error) error {
	h.entered <- struct{}{}
	<-h.release
	return h.InMemoryStore.Snapshot(ctx, read)
}

func TestActivityReport_AtMostTheBoundAtOnce_OneMoreIsRefusedNotQueued(t *testing.T) {
	inner := infrastructure.NewInMemoryStore()
	svc := NewAuditService(inner)
	c := &clock{t: at(0)}
	svc.now = c.now
	emitAt(t, svc, c, 2, "session-broker", "session.create", "s1", nil, true)
	c.t = at(5)

	if _, err := svc.CheckWholeChain(context.Background()); err != nil { // one for all, and not held below
		t.Fatal(err)
	}
	held := heldRead{inner, make(chan struct{}), make(chan struct{})}
	svc.store = held
	errs := make(chan error, MaxConcurrentActivityReports)
	for range MaxConcurrentActivityReports {
		go func() {
			_, err := svc.PrivilegedActivityReport(context.Background(), at(1), at(4), "auditor")
			errs <- err
		}()
		<-held.entered
	}
	before, _ := inner.All(context.Background())
	if _, err := svc.PrivilegedActivityReport(context.Background(), at(1), at(4), "auditor"); !errors.Is(err, ErrActivityReportBusy) {
		t.Fatalf("one report over the bound: %v, want ErrActivityReportBusy", err)
	}
	if after, _ := inner.All(context.Background()); len(after) != len(before) {
		t.Fatal("a refused report wrote its read")
	}
	close(held.release)
	for range MaxConcurrentActivityReports {
		if err := <-errs; err != nil {
			t.Fatalf("a report within the bound: %v", err)
		}
	}
	// The slots are given back: by a report served, and by one refused.
	svc.store = inner
	if _, err := svc.PrivilegedActivityReport(context.Background(), at(1), at(4), "auditor"); err != nil {
		t.Fatalf("after the others ended: %v", err)
	}
	all, _ := inner.All(context.Background())
	all[0].Action = "session.terminate"
	if _, err := svc.PrivilegedActivityReport(context.Background(), at(1), at(4), "auditor"); err == nil {
		t.Fatal("a report on a tampered chain")
	}
	if n := svc.activityReports.Load(); n != 0 {
		t.Fatalf("%d slot(s) still taken after the reports ended", n)
	}
}
