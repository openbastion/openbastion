package application

// The export of the chain to a SIEM (ADR-0227).

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
)

// collector is a receiver: it keeps each body, and answers what the test wants.
type collector struct {
	where  string
	answer func(body []byte) (int, error) // nil: 200
	bodies [][]byte                       // acknowledged
	tried  [][]byte                       // all of them
}

func (c *collector) Where() string { return c.where }

func (c *collector) Send(_ context.Context, body []byte) (int, error) {
	body = bytes.Clone(body)
	c.tried = append(c.tried, body)
	if c.answer != nil {
		if status, err := c.answer(body); err != nil || status != 200 {
			return status, err
		}
	}
	c.bodies = append(c.bodies, body)
	return 200, nil
}

func (c *collector) lines(t *testing.T) (events []ExportLine, beats []ExportBeat) {
	t.Helper()
	for _, body := range c.bodies {
		sc := bufio.NewScanner(bytes.NewReader(body))
		for sc.Scan() {
			d := json.NewDecoder(bytes.NewReader(sc.Bytes()))
			d.DisallowUnknownFields()
			if strings.Contains(sc.Text(), `"kind":"heartbeat"`) {
				var b ExportBeat
				if err := d.Decode(&b); err != nil {
					t.Fatal(err)
				}
				beats = append(beats, b)
				continue
			}
			var e ExportLine
			if err := d.Decode(&e); err != nil {
				t.Fatalf("%v: %s", err, sc.Text())
			}
			events = append(events, e)
		}
	}
	return events, beats
}

// mustFollow: numbers without a gap from 1, each hash linked to the one before.
func mustFollow(t *testing.T, events []ExportLine) {
	t.Helper()
	for i, e := range events {
		if e.Sequence != uint64(i+1) || i > 0 && e.PreviousHash != events[i-1].Hash {
			t.Fatalf("line %d does not follow: %+v", i+1, e)
		}
	}
}

func isEvents(body []byte) bool { return bytes.Contains(body, []byte(`"kind":"event"`)) }

type exportBench struct {
	svc    *AuditService
	store  *infrastructure.InMemoryStore
	sink   *collector
	clock  *clock
	alerts *alertPushes
}

type alertPushes struct{ got []domain.Event }

func (a *alertPushes) Notify(_ context.Context, e domain.Event) { a.got = append(a.got, e) }

func newExportBench(t *testing.T) *exportBench {
	b := &exportBench{store: infrastructure.NewInMemoryStore(), sink: &collector{where: "https://siem.test"}, clock: &clock{t: at(8)}, alerts: &alertPushes{}}
	b.restart(t)
	return b
}

// restart is a new process on the same store.
func (b *exportBench) restart(t *testing.T) {
	b.svc = NewAuditService(b.store).WithChainKeys(mustKeys(t, keyA, "")).WithAlertNotifier(b.alerts, false)
	b.svc.now = b.clock.now
}

func (b *exportBench) start(t *testing.T, name string, oldest bool) {
	t.Helper()
	if err := b.svc.StartExport(context.Background(), b.sink, name, oldest); err != nil {
		t.Fatal(err)
	}
}

func (b *exportBench) due(t *testing.T) {
	t.Helper()
	if err := b.svc.ExportDue(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// fails wants the pass to fail.
func (b *exportBench) fails(t *testing.T) error {
	t.Helper()
	err := b.svc.ExportDue(context.Background())
	if err == nil {
		t.Fatal("the pass succeeded")
	}
	return err
}

func (b *exportBench) chain(t *testing.T) (all []*domain.Event) {
	t.Helper()
	all, err := b.store.All(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return all
}

// about lists the events the export wrote about itself: action and its one detail.
func (b *exportBench) about(t *testing.T) (out []string) {
	for _, e := range b.chain(t) {
		if e.ResourceType == exportResourceType {
			s := strings.TrimPrefix(e.Action, "audit.export_") + " " + e.ResourceID
			for _, v := range e.Details {
				s += " " + v
			}
			out = append(out, s)
		}
	}
	return out
}

func (b *exportBench) cursor(t *testing.T) domain.ExportCursor {
	t.Helper()
	all, err := b.store.ExportCursors(context.Background())
	if err != nil || len(all) != 1 {
		t.Fatalf("%d cursors, %v", len(all), err)
	}
	return all[0]
}

func TestExport_StartsNowOrAtTheOldest_AndEachLineCarriesItsPlaceInTheChain(t *testing.T) {
	for _, c := range []struct {
		oldest bool
		want   int
	}{{false, 3}, {true, 5}} {
		b := newExportBench(t)
		emitN(t, b.svc, 2)
		b.start(t, "siem", c.oldest)
		emitN(t, b.svc, 2)
		b.due(t)
		events, beats := b.sink.lines(t)
		if len(events) != c.want || len(beats) != 1 {
			t.Fatalf("oldest %v: %d events and %d heartbeats, want %d and 1", c.oldest, len(events), len(beats), c.want)
		}
		mustFollow(t, events)
		chain := b.chain(t)
		chain = chain[len(chain)-c.want:]
		for i, e := range chain {
			got := events[i]
			if got.ID != e.ID || got.Hash != hexOf(e.Hash) || got.PreviousHash != hexOf(e.PrevHash) || got.Export != "siem" || got.SchemaVersion != 1 || got.Kind != "event" {
				t.Fatalf("line %d: %+v", i, got)
			}
		}
		last := chain[len(chain)-1]
		if beats[0].LastSequence != uint64(c.want) || beats[0].LastHash != hexOf(last.Hash) || beats[0].Pending != 0 || beats[0].Export != "siem" || beats[0].At == "" {
			t.Fatalf("heartbeat %+v", beats[0])
		}
		b.due(t)
		if len(b.sink.tried) != 2 {
			t.Fatalf("%d requests with nothing new, want 2", len(b.sink.tried))
		}
	}
	// An empty chain has no first event to start from.
	b := newExportBench(t)
	b.start(t, "siem", true)
	b.due(t)
	if events, _ := b.sink.lines(t); len(events) != 1 || events[0].Action != ActionExportStarted {
		t.Fatalf("%+v", events)
	}
}

func TestExport_NothingTypedAndNoDetailLeaves(t *testing.T) {
	b := newExportBench(t)
	b.start(t, "siem", false)
	ctx := context.Background()
	if _, err := b.svc.EmitEventAsWithDetails(ctx, "authentication", "", "auth.login_refused", loginRefusedResourceType, "hunter2-typed-as-a-name", map[string]string{"source_address": "203.0.113.9"}, false); err != nil {
		t.Fatal(err)
	}
	b.due(t)
	all := string(bytes.Join(b.sink.tried, nil))
	if strings.Contains(all, "hunter2") || strings.Contains(all, "203.0.113.9") || strings.Contains(all, "source_address") || strings.Contains(all, "siem.test") {
		t.Fatalf("exported: %s", all)
	}
	events, _ := b.sink.lines(t)
	if last := events[len(events)-1]; last.Action != "auth.login_refused" || !last.ResourceWithheld || last.ResourceID != "" || last.Result != "failure" {
		t.Fatalf("%+v", last)
	}
}

func TestExport_WhatIsNotAcknowledgedIsSentAgainAsItWas_AndNothingPassesIt(t *testing.T) {
	for name, answer := range map[string]func([]byte) (int, error){
		"no answer": func([]byte) (int, error) { return 0, errors.New("connection refused") },
		"redirect":  func([]byte) (int, error) { return 302, nil },
		"400":       func([]byte) (int, error) { return 400, nil },
		"401":       func([]byte) (int, error) { return 401, nil },
		"500":       func([]byte) (int, error) { return 500, nil },
		"199":       func([]byte) (int, error) { return 199, nil },
	} {
		b := newExportBench(t)
		b.start(t, "siem", false)
		emitN(t, b.svc, 3)
		b.sink.answer = answer
		b.fails(t)
		if s := b.svc.ExportStatus(); s.Pending != 4 || !s.Failing || !s.OldestPending.Equal(at(8)) {
			t.Fatalf("%s: status %+v", name, s)
		}
		first := b.sink.tried[0]
		// A new process, which knows only what is in the database.
		b.restart(t)
		b.start(t, "siem", false)
		b.sink.tried = nil
		b.fails(t)
		if !bytes.Equal(b.sink.tried[0], first) {
			t.Fatalf("%s: sent again as\n%s\nwas\n%s", name, b.sink.tried[0], first)
		}
		emitN(t, b.svc, 1)
		b.sink.answer = nil
		b.due(t)
		events, _ := b.sink.lines(t)
		if len(events) != 5 {
			t.Fatalf("%s: %d events", name, len(events))
		}
		mustFollow(t, events)
		if s := b.svc.ExportStatus(); s.Pending != 0 || s.Failing || !s.OldestPending.IsZero() {
			t.Fatalf("%s: status %+v", name, s)
		}
	}
}

func TestExport_ABatchHoldsAtMost500EventsAndOneMiB(t *testing.T) {
	b := newExportBench(t)
	b.start(t, "siem", false)
	emitN(t, b.svc, 1100)
	b.due(t)
	var sizes []int
	for _, body := range b.sink.bodies {
		if isEvents(body) {
			sizes = append(sizes, bytes.Count(body, []byte("\n")))
		}
	}
	if !slices.Equal(sizes, []int{500, 500, 101}) {
		t.Fatalf("batches of %v", sizes)
	}
	events, _ := b.sink.lines(t)
	mustFollow(t, events)

	b = newExportBench(t)
	b.start(t, "siem", false)
	long := strings.Repeat("<", MaxIDBytes) // six bytes each in JSON
	for range 499 {
		if _, err := b.svc.EmitEvent(context.Background(), long, "a", "session", long, true); err != nil {
			t.Fatal(err)
		}
	}
	b.due(t)
	for _, body := range b.sink.bodies {
		if len(body) > MaxExportBatchBytes {
			t.Fatalf("a batch of %d bytes", len(body))
		}
	}
	events, _ = b.sink.lines(t)
	if len(events) != 500 || len(b.sink.bodies) < 3 {
		t.Fatalf("%d events", len(events))
	}
	mustFollow(t, events)
}

func TestExport_TooLargeIsCutInTwo_AndGrowsBack(t *testing.T) {
	b := newExportBench(t)
	b.start(t, "siem", false)
	emitN(t, b.svc, 599)
	limit := 100
	b.sink.answer = func(body []byte) (int, error) {
		if bytes.Count(body, []byte("\n")) > limit {
			return 413, nil
		}
		return 200, nil
	}
	b.due(t)
	events, _ := b.sink.lines(t)
	if len(events) != 600 {
		t.Fatalf("%d events", len(events))
	}
	mustFollow(t, events)
	// The receiver takes more again.
	limit = 1000
	emitN(t, b.svc, 1500)
	b.due(t)
	if biggest := slices.MaxFunc(b.sink.bodies, func(x, y []byte) int { return bytes.Count(x, []byte("\n")) - bytes.Count(y, []byte("\n")) }); bytes.Count(biggest, []byte("\n")) != 500 {
		t.Fatalf("the biggest batch has %d lines, want 500", bytes.Count(biggest, []byte("\n")))
	}
	// One event too large by itself is refused, not skipped, and not asked in a loop.
	b.sink.answer = func(body []byte) (int, error) { return 413, nil }
	b.sink.tried = nil
	emitN(t, b.svc, 1)
	b.fails(t)
	if len(b.sink.tried) != 1 {
		t.Fatalf("%d requests", len(b.sink.tried))
	}
	if s := b.svc.ExportStatus(); s.Pending != 1 {
		t.Fatalf("%+v", s)
	}
}

func TestExport_StopsBeforeAnEventThatDoesNotVerify(t *testing.T) {
	for name, tamper := range map[string]func(events []*domain.Event) []*domain.Event{
		"changed": func(ev []*domain.Event) []*domain.Event { ev[4].ActorID = "someone-else"; return ev },
		"removed": func(ev []*domain.Event) []*domain.Event { return slices.Delete(ev, 4, 5) },
		"inserted": func(ev []*domain.Event) []*domain.Event {
			forged := *ev[3]
			forged.ID = "evt_forged"
			forged.PrevHash = ev[3].Hash
			return slices.Insert(ev, 4, &forged)
		},
	} {
		b := newExportBench(t)
		b.start(t, "siem", false)
		emitN(t, b.svc, 7)
		tampered := infrastructure.NewInMemoryStore()
		cursors, _ := b.store.ExportCursors(context.Background())
		_ = tampered.OpenExport(context.Background(), cursors[0])
		for _, e := range tamper(b.chain(t)) {
			if err := tampered.Append(context.Background(), e); err != nil {
				t.Fatal(err)
			}
		}
		b.store = tampered
		b.restart(t)
		b.start(t, "siem", false)
		b.fails(t)
		b.fails(t)
		events, beats := b.sink.lines(t)
		if len(events) != 4 {
			t.Fatalf("%s: %d events left, want the 4 before it", name, len(events))
		}
		mustFollow(t, events)
		if len(beats) != 1 || beats[0].LastSequence != 4 || beats[0].Pending == 0 {
			t.Fatalf("%s: heartbeats %+v", name, beats)
		}
		// Said at once and once, and pushed.
		if got := b.about(t); !slices.Equal(got, []string{"started siem https://siem.test", "failing siem chain_mismatch"}) {
			t.Fatalf("%s: %q", name, got)
		}
		if len(b.alerts.got) != 1 || b.alerts.got[0].Action != ActionExportFailing {
			t.Fatalf("%s: alerts %+v", name, b.alerts.got)
		}
		// The heartbeat goes on: the receiver knows it is behind, not gone.
		b.clock.t = b.clock.t.Add(time.Minute)
		b.fails(t)
		if _, beats = b.sink.lines(t); len(beats) != 2 {
			t.Fatalf("%s: %d heartbeats", name, len(beats))
		}
	}
}

func TestExport_DoesNotStartAgainByItself_WhenTheEventIsPutBack(t *testing.T) {
	b := newExportBench(t)
	b.start(t, "siem", false)
	emitN(t, b.svc, 3)
	event := b.chain(t)[2]
	original := event.ActorID
	event.ActorID = "someone-else"
	b.fails(t)
	event.ActorID = original
	b.fails(t)
	if events, _ := b.sink.lines(t); len(events) != 2 {
		t.Fatalf("%d events left", len(events))
	}
	b.restart(t)
	b.start(t, "siem", false)
	b.due(t)
	events, _ := b.sink.lines(t)
	mustFollow(t, events)
	if got := b.about(t); got[len(got)-1] != "recovered siem" {
		t.Fatalf("%q", got)
	}
}

func TestExport_AFailureIsWrittenAfter15Minutes_OncePerEpisode_EvenAcrossARestart(t *testing.T) {
	b := newExportBench(t)
	b.start(t, "siem", false)
	down := func([]byte) (int, error) { return 0, errors.New("no route") }
	b.sink.answer = down
	b.fails(t)
	b.clock.t = b.clock.t.Add(ExportAlertAfter - time.Second)
	b.fails(t)
	b.restart(t) // does not start the wait again
	b.start(t, "siem", false)
	b.fails(t)
	if len(b.about(t)) != 1 {
		t.Fatalf("too early: %q", b.about(t))
	}
	b.clock.t = b.clock.t.Add(time.Second)
	b.fails(t)
	b.clock.t = b.clock.t.Add(time.Hour)
	b.fails(t)
	b.restart(t)
	b.start(t, "siem", false)
	b.fails(t)
	b.sink.answer = nil
	b.due(t)
	b.due(t)
	// A short failure is no episode.
	b.sink.answer = func([]byte) (int, error) { return 503, nil }
	emitN(t, b.svc, 1)
	b.fails(t)
	b.sink.answer = nil
	b.due(t)
	// A second episode.
	b.sink.answer = func([]byte) (int, error) { return 503, nil }
	emitN(t, b.svc, 1)
	b.fails(t)
	b.clock.t = b.clock.t.Add(ExportAlertAfter)
	b.fails(t)
	want := []string{"started siem https://siem.test", "failing siem unreachable", "recovered siem", "failing siem refused"}
	if got := b.about(t); !slices.Equal(got, want) {
		t.Fatalf("%q, want %q", got, want)
	}
	if len(b.alerts.got) != 2 {
		t.Fatalf("%d alerts pushed, want 2", len(b.alerts.got))
	}
}

func TestExport_AReceiverThatRefusesHeartbeatsStillGetsTheEvents_AndTheFailureIsSaid(t *testing.T) {
	b := newExportBench(t)
	b.start(t, "siem", false)
	emitN(t, b.svc, 1200)
	b.sink.answer = func(body []byte) (int, error) {
		if isEvents(body) {
			return 200, nil
		}
		return 400, nil
	}
	b.fails(t)
	if events, _ := b.sink.lines(t); len(events) != 1201 {
		t.Fatalf("%d events", len(events))
	}
	if beats := len(b.sink.tried) - 3; beats != 1 {
		t.Fatalf("%d heartbeats tried in one pass", beats)
	}
	b.clock.t = b.clock.t.Add(ExportAlertAfter)
	b.fails(t)
	if got := b.about(t); got[len(got)-1] != "failing siem refused" {
		t.Fatalf("%q", got)
	}
}

func TestExport_TheHeartbeatIsSentEachMinute_AlsoWhileCatchingUp(t *testing.T) {
	b := newExportBench(t)
	b.start(t, "siem", false)
	emitN(t, b.svc, 1500)
	b.sink.answer = func(body []byte) (int, error) { // a slow receiver
		if isEvents(body) {
			b.clock.t = b.clock.t.Add(59 * time.Second)
		}
		return 200, nil
	}
	b.due(t)
	_, beats := b.sink.lines(t)
	var got []string
	for _, h := range beats {
		got = append(got, fmt.Sprintf("%d+%d", h.LastSequence, h.Pending))
	}
	// After each batch, once a minute has gone by: not after the second (59 s).
	if !slices.Equal(got, []string{"500+1001", "1500+1"}) {
		t.Fatalf("heartbeats %q", got)
	}
}

func TestExport_OpeningDivertingAndEndingAreInTheChain(t *testing.T) {
	b := newExportBench(t)
	ctx := context.Background()
	if err := b.svc.EndExports(ctx); err != nil || len(b.chain(t)) != 0 {
		t.Fatalf("ending nothing: %v", err)
	}
	b.start(t, "siem", false)
	b.due(t)
	b.restart(t)
	b.start(t, "siem", false) // the same: nothing to say
	b.sink.where = "https://elsewhere.test"
	b.restart(t)
	b.start(t, "siem", false)
	b.restart(t)
	if err := errors.Join(b.svc.EndExports(ctx), b.svc.EndExports(ctx)); err != nil {
		t.Fatal(err)
	}
	b.restart(t)
	b.start(t, "siem", false) // resumed where it stopped
	b.due(t)
	want := []string{"started siem https://siem.test", "started siem https://elsewhere.test", "stopped siem https://elsewhere.test", "started siem https://elsewhere.test"}
	if got := b.about(t); !slices.Equal(got, want) {
		t.Fatalf("%q, want %q", got, want)
	}
	events, _ := b.sink.lines(t)
	if len(events) != 4 {
		t.Fatalf("%d events", len(events))
	}
	mustFollow(t, events)
	// Another name is another series, and ends the first.
	b.sink.bodies = nil
	b.restart(t)
	b.start(t, "other", false)
	b.due(t)
	if got := b.about(t); !slices.Equal(got[4:], []string{"stopped siem https://elsewhere.test", "started other https://elsewhere.test"}) {
		t.Fatalf("%q", got)
	}
	if events, _ = b.sink.lines(t); len(events) != 1 || events[0].Sequence != 1 || events[0].Export != "other" {
		t.Fatalf("%+v", events)
	}
}

// appendFailsOn refuses the events of one action.
type appendFailsOn struct {
	*infrastructure.InMemoryStore
	action string
}

func (s *appendFailsOn) Append(ctx context.Context, e *domain.Event) error {
	if e.Action == s.action {
		return errors.New("disk full")
	}
	return s.InMemoryStore.Append(ctx, e)
}

func TestExport_NothingIsSentWithoutItsTraceInTheChain(t *testing.T) {
	ctx := context.Background()
	store := &appendFailsOn{InMemoryStore: infrastructure.NewInMemoryStore(), action: ActionExportStarted}
	sink := &collector{where: "https://siem.test"}
	svc := NewAuditService(store).WithChainKeys(mustKeys(t, keyA, ""))
	if err := svc.StartExport(ctx, sink, "siem", false); err == nil {
		t.Fatal("started without a trace")
	}
	if err := svc.ExportDue(ctx); err != nil || len(sink.tried) != 0 {
		t.Fatalf("%v, %d requests", err, len(sink.tried))
	}
	// The next start still has it to say.
	store.action = ActionExportStopped
	if err := svc.StartExport(ctx, sink, "siem", false); err != nil {
		t.Fatal(err)
	}
	if e, _ := store.Last(ctx); e == nil || e.Action != ActionExportStarted {
		t.Fatalf("%+v", e)
	}
	if err := svc.EndExports(ctx); err == nil {
		t.Fatal("ended without a trace")
	}
	store.action = ""
	if err := svc.EndExports(ctx); err != nil {
		t.Fatal(err)
	}
	if e, _ := store.Last(ctx); e.Action != ActionExportStopped {
		t.Fatalf("%+v", e)
	}
	// Nor is a series resumed to the same address without saying so, even at the second try.
	store.action = ActionExportStarted
	if err := svc.StartExport(ctx, sink, "siem", false); err == nil {
		t.Fatal("resumed without a trace")
	}
	store.action = ""
	if err := svc.StartExport(ctx, sink, "siem", false); err != nil {
		t.Fatal(err)
	}
	if e, _ := store.Last(ctx); e.Action != ActionExportStarted {
		t.Fatalf("%+v", e)
	}
}

func TestExport_ACursorMovedByHandShowsAtTheReceiver(t *testing.T) {
	ctx := context.Background()
	b := newExportBench(t)
	b.start(t, "siem", false)
	emitN(t, b.svc, 1)
	b.due(t)
	emitN(t, b.svc, 5)
	// Forward, while the service runs: its own copy no longer matches.
	c, chain := b.cursor(t), b.chain(t)
	moved := c
	moved.Sequence, moved.EventID, moved.EventHash = 5, chain[4].ID, chain[4].Hash
	if err := b.store.SaveExport(ctx, moved, c.Sequence); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := b.fails(t); !errors.Is(err, domain.ErrExportCursorMoved) {
			t.Fatalf("%v", err)
		}
	}
	if got := b.about(t); !slices.Equal(got[1:], []string{"failing siem cursor_moved"}) || len(b.alerts.got) != 1 || !b.svc.ExportStatus().Failing {
		t.Fatalf("%q, %d alerts", got, len(b.alerts.got))
	}

	// While it is stopped, numbers kept as they were: the link of the hashes breaks.
	b = newExportBench(t)
	b.start(t, "siem", false)
	emitN(t, b.svc, 1)
	b.due(t)
	emitN(t, b.svc, 5)
	c, chain = b.cursor(t), b.chain(t)
	moved = c
	moved.EventID, moved.EventHash = chain[4].ID, chain[4].Hash
	if err := b.store.SaveExport(ctx, moved, c.Sequence); err != nil {
		t.Fatal(err)
	}
	b.restart(t)
	b.start(t, "siem", false)
	b.due(t)
	events, _ := b.sink.lines(t)
	if events[2].Sequence != 3 || events[2].PreviousHash == events[1].Hash {
		t.Fatalf("the hole does not show: %+v", events)
	}
	// Moved without its hash: refused here.
	moved = b.cursor(t)
	moved.EventID = chain[1].ID
	if err := b.store.SaveExport(ctx, moved, moved.Sequence); err != nil {
		t.Fatal(err)
	}
	b.restart(t)
	b.start(t, "siem", false)
	b.fails(t)
	if got := b.about(t); got[len(got)-1] != "failing siem chain_mismatch" {
		t.Fatalf("%q", got)
	}
}

func TestExport_AnEventThatDoesNotVerifyIsSaid_EvenAfterAnotherFailure(t *testing.T) {
	b := newExportBench(t)
	b.start(t, "siem", false)
	emitN(t, b.svc, 1)
	b.sink.answer = func([]byte) (int, error) { return 503, nil }
	b.fails(t)
	b.clock.t = b.clock.t.Add(ExportAlertAfter)
	b.fails(t)
	b.chain(t)[0].ActorID = "someone-else"
	b.fails(t)
	b.fails(t)
	if got := b.about(t); !slices.Equal(got[1:], []string{"failing siem refused", "failing siem chain_mismatch"}) {
		t.Fatalf("%q", got)
	}
	for _, e := range b.alerts.got {
		if e.Success {
			t.Fatalf("a failure written as a success: %+v", e)
		}
	}
}

func TestExport_ASeriesOpensOnAChainWhoseBeginningIsArchived(t *testing.T) {
	for _, oldest := range []bool{true, false} {
		b := newExportBench(t)
		emitN(t, b.svc, 5)
		if err := b.store.DeleteThrough(context.Background(), b.chain(t)[1].ID, 2); err != nil {
			t.Fatal(err)
		}
		last := b.chain(t)[2]
		b.start(t, "siem", oldest)
		if c := b.cursor(t); !oldest && c.EventVersion != last.HashVersion {
			t.Fatalf("the format of the event before is not kept: %+v", c)
		}
		b.due(t)
		events, _ := b.sink.lines(t)
		mustFollow(t, events)
		if want := map[bool]int{true: 4, false: 1}[oldest]; len(events) != want {
			t.Fatalf("%d events, want %d", len(events), want)
		}
	}
}

func TestExport_NoMonthLeavesTheDatabaseBeforeItIsDelivered(t *testing.T) {
	ctx := context.Background()
	svc, _, _, arch, _ := archivingService(t)
	c := &collector{where: "https://siem.test", answer: func([]byte) (int, error) { return 503, nil }}
	if err := svc.StartExport(ctx, c, "siem", true); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Anchor(ctx); err != nil {
		t.Fatal(err)
	}
	_ = svc.ExportDue(ctx)
	if names, err := svc.ArchiveDue(ctx); !errors.Is(err, domain.ErrArchiveRefused) || len(names) != 0 || len(arch.files) != 0 {
		t.Fatalf("archived %v, %v", names, err)
	}
	// January is delivered, not February.
	first := true
	c.answer = func(b []byte) (int, error) {
		if !isEvents(b) {
			return 200, nil
		}
		if bytes.Count(b, []byte("\n")) > 4 {
			return 413, nil
		}
		if first {
			first = false
			return 200, nil
		}
		return 503, nil
	}
	_ = svc.ExportDue(ctx) // 8 events: 4 pass
	names, err := svc.ArchiveDue(ctx)
	if !errors.Is(err, domain.ErrArchiveRefused) || !slices.Equal(names, []string{"audit-2025-01.jsonl"}) {
		t.Fatalf("archived %v, %v", names, err)
	}

	c.answer = nil
	if err := svc.ExportDue(ctx); err != nil {
		t.Fatal(err)
	}
	if names, err = svc.ArchiveDue(ctx); err != nil || !slices.Equal(names, []string{"audit-2025-02.jsonl"}) {
		t.Fatalf("archived %v, %v", names, err)
	}
	// The cursor's own event may leave: the export goes on from what follows.
	events, _ := c.lines(t)
	mustFollow(t, events)
	emitN(t, svc, 1)
	if err := svc.ExportDue(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestExport_AnInterruptedArchiveAlsoWaits(t *testing.T) {
	ctx := context.Background()
	svc, store, _, _, _ := archivingService(t)
	store.failDeletes = 1
	if _, err := svc.ArchiveDue(ctx); err == nil {
		t.Fatal("the deletion did not fail")
	}
	before := len(actions(t, store))
	c := &collector{where: "https://siem.test", answer: func([]byte) (int, error) { return 503, nil }}
	if err := svc.StartExport(ctx, c, "siem", true); err != nil {
		t.Fatal(err)
	}
	_ = svc.ExportDue(ctx)
	if _, err := svc.ArchiveDue(ctx); !errors.Is(err, domain.ErrArchiveRefused) || !strings.Contains(err.Error(), "not yet delivered") {
		t.Fatalf("%v", err)
	}
	if after := len(actions(t, store)); after != before+1 {
		t.Fatalf("%d events, had %d", after, before)
	}
	c.answer = nil
	if err := svc.ExportDue(ctx); err != nil {
		t.Fatal(err)
	}
	if names, err := svc.ArchiveDue(ctx); err != nil || len(names) != 2 {
		t.Fatalf("archived %v, %v", names, err)
	}
}
