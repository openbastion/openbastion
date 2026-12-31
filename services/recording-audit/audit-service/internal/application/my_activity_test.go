package application

// A user's own activity (ADR-0163).

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
)

// emitAs writes one event at the hour given, under the actor given.
func emitAs(t *testing.T, svc *AuditService, c *clock, hour int, emitter, actor, action, resourceType, resource string, details map[string]string, success bool) {
	t.Helper()
	c.t = at(hour)
	if _, err := svc.EmitEventAsWithDetails(context.Background(), emitter, actor, action, resourceType, resource, details, success); err != nil {
		t.Fatalf("emit %s: %v", action, err)
	}
}

func TestMyActivity_TheCallersEventsAndTheRefusalsUnderTheirName_NewestFirst_WithoutDetails(t *testing.T) {
	svc, _, c := reportService(t)
	// Before the period.
	emitAs(t, svc, c, 1, "authentication", "u-alice", "auth.login", "account", "alice", nil, true)
	// The period is [2h, 10h).
	emitAs(t, svc, c, 2, "authentication", "u-alice", "auth.login_mfa", "account", "alice", map[string]string{"source": "local"}, true)
	emitAs(t, svc, c, 3, "authentication", "", "auth.login_refused", "login", "alice", map[string]string{"reason": "password", "address": "203.0.113.9"}, false)
	emitAs(t, svc, c, 4, "session-broker", "u-alice", "session.create", "session", "s1", map[string]string{"protocol": "ssh", "ticket": "CHG-1"}, true)
	// An approver's decision on alice's request is the approver's activity, not alice's.
	emitAs(t, svc, c, 5, "session-broker", "u-bob", "session.approval_approved", "session", "s1", map[string]string{"ticket": "CHG-1"}, true)
	// Refusals under another name, under a name that only contains alice's, under alice's name
	// with another case, and one with an actor: none is alice's.
	emitAs(t, svc, c, 6, "authentication", "", "auth.login_refused", "login", "bob", nil, false)
	emitAs(t, svc, c, 6, "authentication", "", "auth.login_refused", "login", "alice2", nil, false)
	emitAs(t, svc, c, 6, "authentication", "", "auth.login_refused", "login", "Alice", nil, false)
	emitAs(t, svc, c, 6, "authentication", "u-bob", "auth.login_refused", "login", "alice", nil, false)
	// Another resource type named alice, and another action on the login alice.
	emitAs(t, svc, c, 7, "authentication", "", "auth.login_refused", "account", "alice", nil, false)
	emitAs(t, svc, c, 7, "authentication", "", "auth.mfa_action_refused", "login", "alice", nil, false)
	emitAs(t, svc, c, 8, "session-broker", "u-alice", "session.terminate", "session", "s1", nil, false)
	// At the end of the period: out.
	emitAs(t, svc, c, 10, "session-broker", "u-alice", "session.connect", "session", "s1", nil, true)
	c.t = at(11)

	got, err := svc.MyActivity(context.Background(), "u-alice", "alice", at(2), at(10))
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		hour                       int
		action, result, rtype, rid string
	}{
		{8, "session.terminate", "failure", "session", "s1"},
		{4, "session.create", "success", "session", "s1"},
		{3, "auth.login_refused", "failure", "login", "alice"},
		{2, "auth.login_mfa", "success", "account", "alice"},
	}
	if len(got.Events) != len(want) || got.Truncated {
		t.Fatalf("got %d events (truncated %v): %+v", len(got.Events), got.Truncated, got.Events)
	}
	for i, w := range want {
		e := got.Events[i]
		if !e.At.Equal(at(w.hour)) || e.Action != w.action || e.Result != w.result || e.ResourceType != w.rtype || e.ResourceID != w.rid || e.ID == "" {
			t.Fatalf("event %d: %+v, want %+v", i, e, w)
		}
	}
	if !got.From.Equal(at(2)) || !got.To.Equal(at(10)) || !got.AsOf.Equal(at(11)) {
		t.Fatalf("period %+v", got)
	}

	// Without a login name, only the events whose actor is the caller.
	got, err = svc.MyActivity(context.Background(), "u-alice", "", at(2), at(10))
	if err != nil || len(got.Events) != 3 {
		t.Fatalf("without a login name: %v %+v", err, got)
	}
	for _, e := range got.Events {
		if e.Action == "auth.login_refused" {
			t.Fatal("a refusal was matched without a login name")
		}
	}

	// The approver reads their decision.
	got, err = svc.MyActivity(context.Background(), "u-bob", "bob", at(2), at(10))
	if err != nil || len(got.Events) != 3 || got.Events[2].Action != "session.approval_approved" {
		t.Fatalf("the approver's activity: %v %+v", err, got)
	}
}

// The projection has six fields: nothing of an event's details can be read in it.
func TestMyActivity_NoDetailIsInTheAnswer(t *testing.T) {
	svc, _, c := reportService(t)
	emitAs(t, svc, c, 2, "authentication", "", "auth.login_refused", "login", "alice", map[string]string{"address": "203.0.113.9"}, false)
	emitAs(t, svc, c, 3, "session-broker", "u-alice", "session.create", "session", "s1", map[string]string{"ticket": "CHG-secret-ref"}, true)
	c.t = at(5)
	got, err := svc.MyActivity(context.Background(), "u-alice", "alice", at(1), at(4))
	if err != nil || len(got.Events) != 2 {
		t.Fatalf("%v %+v", err, got)
	}
	encoded := strings.ToLower(strings.Join([]string{got.Events[0].ID, got.Events[0].Action, got.Events[0].ResourceID, got.Events[1].ResourceID}, " "))
	for _, leak := range []string{"203.0.113.9", "chg-secret-ref"} {
		if strings.Contains(encoded, leak) {
			t.Fatalf("a detail leaked: %s", leak)
		}
	}
}

func TestMyActivity_AtMostTheBound_NewestKept_AndSaysItIsTruncated(t *testing.T) {
	svc, _, c := reportService(t)
	c.t = at(2)
	for i := 0; i < MaxMyActivityEvents+1; i++ {
		c.t = at(2).Add(time.Duration(i) * time.Second)
		if _, err := svc.EmitEventAs(context.Background(), "session-broker", "u-alice", "session.create", "session", "s", true); err != nil {
			t.Fatal(err)
		}
	}
	c.t = at(5)
	got, err := svc.MyActivity(context.Background(), "u-alice", "", at(1), at(4))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Events) != MaxMyActivityEvents || !got.Truncated {
		t.Fatalf("%d events, truncated %v", len(got.Events), got.Truncated)
	}
	// The oldest one is the one left out.
	if !got.Events[0].At.Equal(at(2).Add(MaxMyActivityEvents*time.Second)) || !got.Events[MaxMyActivityEvents-1].At.Equal(at(2).Add(time.Second)) {
		t.Fatalf("kept %s … %s", got.Events[0].At, got.Events[MaxMyActivityEvents-1].At)
	}
	// Exactly the bound: not truncated.
	got, err = svc.MyActivity(context.Background(), "u-alice", "", at(2).Add(time.Second), at(4))
	if err != nil || len(got.Events) != MaxMyActivityEvents || got.Truncated {
		t.Fatalf("exactly the bound: %v %d %v", err, len(got.Events), got.Truncated)
	}
}

func TestMyActivity_RefusesAPeriodThatIsNotClosedPastAndBounded_AndAReaderOutOfShape(t *testing.T) {
	svc, _, c := reportService(t)
	c.t = at(0).Add(40 * 24 * time.Hour)
	now := c.t
	for name, p := range map[string][2]time.Time{
		"empty":         {now.Add(-time.Hour), now.Add(-time.Hour)},
		"reversed":      {now.Add(-time.Hour), now.Add(-2 * time.Hour)},
		"in the future": {now.Add(-time.Hour), now.Add(time.Microsecond)},
		"too long":      {now.Add(-MaxMyActivityPeriod - time.Microsecond), now},
		"zero from":     {{}, now},
	} {
		if _, err := svc.MyActivity(context.Background(), "u-alice", "alice", p[0], p[1]); !errors.Is(err, ErrInvalidMyActivityPeriod) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := svc.MyActivity(context.Background(), "u-alice", "alice", now.Add(-MaxMyActivityPeriod), now); err != nil {
		t.Fatalf("exactly the longest period: %v", err)
	}
	for name, reader := range map[string][2]string{
		"no actor":         {"", "alice"},
		"actor with a tab": {"u\talice", "alice"},
		"actor too long":   {strings.Repeat("u", MaxIDBytes+1), "alice"},
		"name with a NUL":  {"u-alice", "ali\x00ce"},
		"name with DEL":    {"u-alice", "ali\x7fce"},
		"name too long":    {"u-alice", strings.Repeat("a", 257)},
		"name not UTF-8":   {"u-alice", "ali\xffce"},
	} {
		if _, err := svc.MyActivity(context.Background(), reader[0], reader[1], now.Add(-time.Hour), now); !errors.Is(err, ErrInvalidMyActivityReader) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := svc.MyActivity(context.Background(), "u-alice", strings.Repeat("a", 256)+"", now.Add(-time.Hour), now); err != nil {
		t.Fatalf("the longest name: %v", err)
	}
}

func TestMyActivity_ATamperedChainGivesNothing_AndWritesNothing(t *testing.T) {
	svc, store, c := reportService(t)
	emitAs(t, svc, c, 2, "session-broker", "u-alice", "session.create", "session", "s1", nil, true)
	c.t = at(5)
	all, _ := store.All(context.Background())
	all[0].ActorID = "u-mallory"
	if got, err := svc.MyActivity(context.Background(), "u-alice", "alice", at(1), at(4)); err == nil || got != nil {
		t.Fatalf("read on a tampered chain: %+v", got)
	}
	for _, action := range actions(t, store)[1:] {
		if !strings.HasPrefix(action, ActionChainUnverified) {
			t.Fatalf("the read wrote %s", action)
		}
	}
}

// Read before and after its months are archived, the same activity; a changed archive, none.
func TestMyActivity_ReadsArchivedMonths_AndRefusesAChangedArchive(t *testing.T) {
	svc, _, _, arch, _ := archivingService(t)
	ctx := context.Background()
	// January's three events are u_1's (emitN); the period is 30 days.
	from, to, actor := day(2025, time.January, 1), day(2025, time.January, 31), "u_1"
	before, err := svc.MyActivity(ctx, actor, "", from, to)
	if err != nil || len(before.Events) != 3 {
		t.Fatalf("before archiving: %v %+v", err, before)
	}
	if _, err := svc.ArchiveDue(ctx); err != nil {
		t.Fatal(err)
	}
	after, err := svc.MyActivity(ctx, actor, "", from, to)
	if err != nil || len(after.Events) != len(before.Events) {
		t.Fatalf("after archiving: %v %+v, before %d", err, after, len(before.Events))
	}
	for i := range before.Events {
		if before.Events[i].ID != after.Events[i].ID {
			t.Fatalf("event %d changed with archiving", i)
		}
	}
	arch.files["audit-2025-01.jsonl"] = append(arch.files["audit-2025-01.jsonl"], '\n')
	if _, err := svc.MyActivity(ctx, actor, "", from, to); err == nil {
		t.Fatal("read over a changed archive")
	}
}

func TestMyActivity_AtMostTheBoundAtOnce_OneMoreIsRefusedNotQueued_AndReportsHaveTheirOwnSlots(t *testing.T) {
	inner := infrastructure.NewInMemoryStore()
	svc := NewAuditService(inner)
	c := &clock{t: at(0)}
	svc.now = c.now
	emitAs(t, svc, c, 2, "session-broker", "u-alice", "session.create", "session", "s1", nil, true)
	c.t = at(5)
	// The first read waits for a full check, which the others would share.
	if _, err := svc.CheckWholeChain(context.Background()); err != nil {
		t.Fatal(err)
	}

	held := heldRead{inner, make(chan struct{}), make(chan struct{})}
	svc.store = held
	errs := make(chan error, MaxConcurrentMyActivities)
	for range MaxConcurrentMyActivities {
		go func() {
			_, err := svc.MyActivity(context.Background(), "u-alice", "", at(1), at(4))
			errs <- err
		}()
		<-held.entered
	}
	if _, err := svc.MyActivity(context.Background(), "u-alice", "", at(1), at(4)); !errors.Is(err, ErrMyActivityBusy) {
		t.Fatalf("one read over the bound: %v, want ErrMyActivityBusy", err)
	}
	// A report is not kept waiting by the users' reads: it takes its own slot.
	reportDone := make(chan error, 1)
	go func() {
		_, err := svc.PrivilegedActivityReport(context.Background(), at(1), at(4), "auditor")
		reportDone <- err
	}()
	// Bounded: a report kept out of its own slot would leave this test waiting.
	select {
	case <-held.entered:
	case err := <-reportDone:
		t.Fatalf("the report did not start beside the reads: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("the report did not start beside the reads")
	}
	close(held.release)
	for range MaxConcurrentMyActivities {
		if err := <-errs; err != nil {
			t.Fatalf("a read within the bound: %v", err)
		}
	}
	if err := <-reportDone; err != nil {
		t.Fatalf("the report beside the reads: %v", err)
	}
	// The slots are given back.
	svc.store = inner
	if _, err := svc.MyActivity(context.Background(), "u-alice", "", at(1), at(4)); err != nil {
		t.Fatalf("after the reads: %v", err)
	}
}
