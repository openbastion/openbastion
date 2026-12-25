package application

// The audit journal (ADR-0212): pages of the verified history, an allowlist of fields, and no
// page the chain does not name its reader for.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
)

func journalQuery(from, to time.Time) JournalQuery {
	return JournalQuery{ReaderID: "u-auditor", From: from, To: to, Page: 1, PageSize: 20}
}

func resources(p *JournalPage) string {
	var ids []string
	for _, e := range p.Events {
		ids = append(ids, e.ResourceID)
	}
	return strings.Join(ids, " ")
}

func TestJournal_TheEventsOfTheWindow_NewestFirst_ByTheFieldsOfTheAllowlistAlone(t *testing.T) {
	svc, _, c := reportService(t)
	emitAs(t, svc, c, 1, "session-broker", "u-alice", "session.create", "session", "before", nil, true)
	emitAs(t, svc, c, 2, "session-broker", "u-alice", "session.create", "session", "s1", map[string]string{"ticket": "CHG-SECRET", "protocol": "ssh"}, true)
	emitAs(t, svc, c, 3, "ssh-proxy", "", "session.target_refused", "session", "s1", map[string]string{"address": "203.0.113.9"}, false)
	emitAs(t, svc, c, 10, "session-broker", "u-alice", "session.create", "session", "at-the-end", nil, true)
	c.t = at(11)

	got, err := svc.Journal(context.Background(), journalQuery(at(2), at(10)))
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != JournalVersion || got.Total != 2 || len(got.Events) != 2 || !got.From.Equal(at(2)) || !got.To.Equal(at(10)) || !got.AsOf.Equal(at(11)) || got.Page != 1 || got.PageSize != 20 {
		t.Fatalf("page %+v", got)
	}
	want := []JournalEvent{
		{ID: got.Events[0].ID, At: at(3), Action: "session.target_refused", Result: "failure", ResourceType: "session", ResourceID: "s1", Emitter: "ssh-proxy"},
		{ID: got.Events[1].ID, At: at(2), ActorID: "u-alice", Action: "session.create", Result: "success", ResourceType: "session", ResourceID: "s1", Emitter: "session-broker"},
	}
	for i := range want {
		if got.Events[i] != want[i] || got.Events[i].ID == "" {
			t.Fatalf("event %d: %+v, want %+v", i, got.Events[i], want[i])
		}
	}
	raw, _ := json.Marshal(got)
	for _, never := range []string{"CHG-SECRET", "203.0.113.9", "ticket", "details", "signature"} {
		if strings.Contains(string(raw), never) {
			t.Fatalf("the page holds %q: %s", never, raw)
		}
	}
}

// What is typed in the login field may be a password: neither the list nor the detail serves it.
func TestJournal_WhatWasTypedInTheLoginFieldIsWithheld(t *testing.T) {
	svc, store, c := reportService(t)
	emitAs(t, svc, c, 2, "authentication", "", "auth.login_refused", "login", "MyPassw0rd!", nil, false)
	emitAs(t, svc, c, 3, "authentication", "", "auth.identifier_locked", "login", "local:MyPassw0rd!", nil, false)
	c.t = at(4)
	page, err := svc.Journal(context.Background(), journalQuery(at(1), at(4)))
	if err != nil || len(page.Events) != 2 {
		t.Fatalf("%v %+v", err, page)
	}
	events, _ := store.All(context.Background())
	detail, err := svc.JournalEventByID(context.Background(), "u-auditor", events[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range append(page.Events, detail.Event) {
		if e.ResourceID != "" || !e.ResourceWithheld {
			t.Fatalf("typed name served: %+v", e)
		}
	}
}

// The reason of a grouped termination (ADR-0224 §8): in the detail of that event, and nowhere else.
func TestJournal_TheReasonOfAGroupedTerminationIsInItsDetailAlone(t *testing.T) {
	svc, store, c := reportService(t)
	grouped := map[string]string{"protocol": "ssh", "reason": "incident 42", "batch_id": "batch_1"}
	emitAs(t, svc, c, 1, "session-broker", "u", "session.terminate", "session", "grouped", grouped, true)
	emitAs(t, svc, c, 2, "session-broker", "", "session.terminate", "session", "reevaluated", map[string]string{"reason": "access_revoked", "cause": "policy"}, true)
	emitAs(t, svc, c, 3, "session-broker", "u", "session.create", "session", "another", grouped, true)
	c.t = at(6)
	events, _ := store.All(context.Background())
	for i, want := range []string{"incident 42/batch_1", "/", "/"} {
		got, err := svc.JournalEventByID(context.Background(), "u-auditor", events[i].ID)
		if err != nil || got.TerminationReason+"/"+got.TerminationBatchID != want {
			t.Errorf("%s: %+v, %v", events[i].ResourceID, got, err)
		}
	}
	page, err := svc.Journal(context.Background(), journalQuery(at(0), at(5)))
	raw, _ := json.Marshal(page)
	if err != nil || len(page.Events) != 3 || strings.Contains(string(raw), "incident") || strings.Contains(string(raw), "batch_1") {
		t.Fatalf("%v %s", err, raw)
	}
}

// The two identities of a session opened for somebody else (ADR-0207 §11): in the detail of its events,
// both or neither, and not of an event that is about something else.
func TestJournal_TheTwoIdentitiesAreInTheDetailAlone(t *testing.T) {
	svc, store, c := reportService(t)
	both := map[string]string{"requested_by": "u-admin", "on_behalf_of": "u-dylan", "ticket": "CHG-1"}
	for i, e := range []struct {
		action  string
		details map[string]string
	}{
		{"session.connect", both}, {"workflow.approval_requested", both},
		{"session.breakglass_review_overdue", map[string]string{"requested_by": "u-admin"}},
		{"session.connect", map[string]string{"on_behalf_of": "u-dylan"}},
		{"vault.account_onboarded", both},
	} {
		emitAs(t, svc, c, i+1, "session-broker", "u-dylan", e.action, "session", "s"+e.action, e.details, true)
	}
	c.t = at(8)
	events, _ := store.All(context.Background())
	for i, want := range []string{"u-admin/u-dylan", "u-admin/u-dylan", "/", "/", "/"} {
		got, err := svc.JournalEventByID(context.Background(), "u-auditor", events[i].ID)
		if err != nil || got.Version != 3 || got.RequestedBy+"/"+got.OnBehalfOf != want {
			t.Errorf("%d %s: %+v, %v", i, events[i].Action, got, err)
		}
	}
	page, err := svc.Journal(context.Background(), journalQuery(at(0), at(7)))
	raw, _ := json.Marshal(page)
	if err != nil || len(page.Events) != 5 || strings.Contains(string(raw), "u-admin") || strings.Contains(string(raw), "CHG-1") {
		t.Fatalf("%v %s", err, raw)
	}
}

func TestJournal_FiltersMatchExactly(t *testing.T) {
	svc, _, c := reportService(t)
	emitAs(t, svc, c, 2, "session-broker", "u-alice", "session.create", "session", "a", nil, true)
	emitAs(t, svc, c, 3, "session-broker", "u-alice", "session.connect", "session", "b", nil, true)
	emitAs(t, svc, c, 4, "session-broker", "u-alice2", "session.create", "session", "c", nil, true)
	emitAs(t, svc, c, 5, "session-broker", "", "session.create", "session", "d", nil, true)
	c.t = at(6)
	for name, tc := range map[string]struct{ actor, action, want string }{
		"nothing":    {"", "", "d c b a"},
		"the actor":  {"u-alice", "", "b a"},
		"the action": {"", "session.create", "d c a"},
		"both":       {"u-alice", "session.create", "a"},
		"a prefix":   {"u-ali", "", ""},
	} {
		q := journalQuery(at(1), at(6))
		q.Actor, q.Action = tc.actor, tc.action
		got, err := svc.Journal(context.Background(), q)
		if err != nil || resources(got) != tc.want || got.Total != len(strings.Fields(tc.want)) {
			t.Fatalf("%s: %v %q (total %d), want %q", name, err, resources(got), got.Total, tc.want)
		}
	}
}

// Each read appends an event. Paging with the window the first page gave reads the same events.
func TestJournal_PagesOfOneWindowNeitherRepeatNorSkip_ThoughEachReadIsWritten(t *testing.T) {
	svc, _, c := reportService(t)
	for i := range 5 {
		emitAs(t, svc, c, 2, "session-broker", "u", "session.create", "session", fmt.Sprintf("s%d", i), nil, true)
	}
	c.t = at(3)
	q := JournalQuery{ReaderID: "u-auditor", Page: 1, PageSize: 2}
	first, err := svc.Journal(context.Background(), q)
	if err != nil || !first.To.Equal(at(3)) || !first.From.Equal(at(3).Add(-MaxJournalPeriod)) {
		t.Fatalf("the default window: %v %+v", err, first)
	}
	seen := resources(first)
	c.t = at(4)
	for page := 2; page <= 4; page++ {
		q.Page, q.From, q.To = page, first.From, first.To
		next, err := svc.Journal(context.Background(), q)
		if err != nil || next.Total != 5 || next.Events == nil {
			t.Fatalf("page %d: %v %+v", page, err, next)
		}
		seen += " " + resources(next)
	}
	if strings.TrimSpace(seen) != "s4 s3 s2 s1 s0" {
		t.Fatalf("pages gave %q", seen)
	}
}

func TestJournal_TheReadIsWritten_WithItsReaderAndItsQuestion(t *testing.T) {
	svc, store, c := reportService(t)
	emitAs(t, svc, c, 2, "session-broker", "u-alice", "session.create", "session", "s1", nil, true)
	c.t = at(3)
	q := journalQuery(at(1), at(3))
	q.Actor, q.Action = "u-alice", "session.create"
	if _, err := svc.Journal(context.Background(), q); err != nil {
		t.Fatal(err)
	}
	events, _ := store.All(context.Background())
	if _, err := svc.JournalEventByID(context.Background(), "u-auditor", events[0].ID); err != nil {
		t.Fatal(err)
	}
	events, _ = store.All(context.Background())
	if len(events) != 3 {
		t.Fatalf("%d events, want the one read and two reads", len(events))
	}
	list, detail := events[1], events[2]
	want := map[string]string{"from": at(1).Format(time.RFC3339Nano), "to": at(3).Format(time.RFC3339Nano), "page": "1", "page_size": "20",
		"events_served": "1", "events_total": "1", "filter_actor": "u-alice", "filter_action": "session.create"}
	if list.Action != JournalServedAction || list.ActorID != "u-auditor" || list.Emitter != "audit-service" || !list.Success || fmt.Sprint(list.Details) != fmt.Sprint(want) {
		t.Fatalf("the read of the page: %+v", list)
	}
	if detail.Action != JournalEventServedAction || detail.ActorID != "u-auditor" || detail.ResourceID != events[0].ID || detail.Emitter != "audit-service" {
		t.Fatalf("the read of the event: %+v", detail)
	}
}

func TestJournal_RefusesWhatIsOutOfBounds_AndWritesNothing(t *testing.T) {
	svc, store, c := reportService(t)
	c.t = at(2000)
	good := journalQuery(at(1000), at(1001))
	for name, tc := range map[string]struct {
		change func(*JournalQuery)
		want   error
	}{
		"no reader":                 {func(q *JournalQuery) { q.ReaderID = "" }, ErrInvalidJournalQuery},
		"page 0":                    {func(q *JournalQuery) { q.Page = 0 }, ErrInvalidJournalQuery},
		"a page past the bound":     {func(q *JournalQuery) { q.Page = MaxJournalPage + 1 }, ErrInvalidJournalQuery},
		"an empty page size":        {func(q *JournalQuery) { q.PageSize = 0 }, ErrInvalidJournalQuery},
		"101 events":                {func(q *JournalQuery) { q.PageSize = 101 }, ErrInvalidJournalQuery},
		"an actor over its bound":   {func(q *JournalQuery) { q.Actor = strings.Repeat("a", 257) }, ErrInvalidJournalQuery},
		"an actor with a newline":   {func(q *JournalQuery) { q.Actor = "a\nb" }, ErrInvalidJournalQuery},
		"an action with a wildcard": {func(q *JournalQuery) { q.Action = "session.*" }, ErrInvalidJournalQuery},
		"an inverted window":        {func(q *JournalQuery) { q.From, q.To = q.To, q.From }, ErrInvalidJournalPeriod},
		"an empty window":           {func(q *JournalQuery) { q.To = q.From }, ErrInvalidJournalPeriod},
		"the future":                {func(q *JournalQuery) { q.From, q.To = at(1999), at(2000).Add(time.Microsecond) }, ErrInvalidJournalPeriod},
		"over 31 days":              {func(q *JournalQuery) { q.From = q.To.Add(-MaxJournalPeriod - time.Nanosecond) }, ErrInvalidJournalPeriod},
		"from alone, too old":       {func(q *JournalQuery) { q.From, q.To = at(2000).Add(-MaxJournalPeriod-time.Hour), time.Time{} }, ErrInvalidJournalPeriod},
	} {
		q := good
		tc.change(&q)
		if got, err := svc.Journal(context.Background(), q); !errors.Is(err, tc.want) || got != nil {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	if _, err := svc.JournalEventByID(context.Background(), "u", "a\nb"); !errors.Is(err, ErrInvalidJournalQuery) {
		t.Errorf("an event id with a newline: %v", err)
	}
	if _, err := svc.JournalEventByID(context.Background(), "", "evt_1"); !errors.Is(err, ErrInvalidJournalQuery) {
		t.Errorf("an event without a reader: %v", err)
	}
	if _, err := svc.JournalEventByID(context.Background(), "u", "evt_1"); !errors.Is(err, ErrJournalEventNotFound) {
		t.Errorf("an unknown event: %v", err)
	}
	if events, _ := store.All(context.Background()); len(events) != 0 {
		t.Fatalf("refused reads wrote %d events", len(events))
	}
	good.PageSize, good.Page = MaxJournalPageSize, MaxJournalPage
	good.From = good.To.Add(-MaxJournalPeriod)
	if got, err := svc.Journal(context.Background(), good); err != nil || len(got.Events) != 0 {
		t.Fatalf("at the bounds: %v %+v", err, got)
	}
}

func TestJournal_ATamperedChainServesNeitherAPageNorAnEvent(t *testing.T) {
	svc, store, c := reportService(t)
	emitAs(t, svc, c, 1, "session-broker", "u", "session.create", "session", "old", nil, true)
	emitAs(t, svc, c, 5, "session-broker", "u", "session.create", "session", "new", nil, true)
	c.t = at(6)
	events, _ := store.All(context.Background())
	id := events[1].ID
	events[0].ResourceID = "changed" // outside the window asked: the whole history must verify
	if got, err := svc.Journal(context.Background(), journalQuery(at(4), at(6))); err == nil || got != nil {
		t.Fatalf("a page of a tampered chain: %+v", got)
	}
	if got, err := svc.JournalEventByID(context.Background(), "u-auditor", id); err == nil || errors.Is(err, ErrJournalEventNotFound) || got != nil {
		t.Fatalf("an event of a tampered chain: %+v %v", got, err)
	}
}

// readOnlyStore refuses every append once closed.
type readOnlyStore struct {
	*infrastructure.InMemoryStore
	closed bool
}

func (r *readOnlyStore) Append(ctx context.Context, e *domain.Event) error {
	if r.closed {
		return errors.New("disk full")
	}
	return r.InMemoryStore.Append(ctx, e)
}

func TestJournal_AReadThatCannotBeWrittenIsNotServed(t *testing.T) {
	store := &readOnlyStore{InMemoryStore: infrastructure.NewInMemoryStore()}
	svc := NewAuditService(store)
	c := &clock{t: at(1)}
	svc.now = c.now
	e, err := svc.EmitEventAs(context.Background(), "session-broker", "u", "session.create", "session", "s1", true)
	if err != nil {
		t.Fatal(err)
	}
	c.t, store.closed = at(2), true
	if got, err := svc.Journal(context.Background(), journalQuery(at(0), at(2))); err == nil || got != nil {
		t.Fatalf("an unwritten read was served: %+v", got)
	}
	if got, err := svc.JournalEventByID(context.Background(), "u-auditor", e.ID); err == nil || got != nil {
		t.Fatalf("an unwritten read of an event was served: %+v", got)
	}
	if n := svc.journalReads.Load(); n != 0 {
		t.Fatalf("%d slots still taken after the refusals", n)
	}
}

func TestJournalEvent_GivesTheSignatureOfTheChain(t *testing.T) {
	svc, store, c := reportService(t)
	emitAs(t, svc, c, 1, "session-broker", "u", "session.create", "session", "s1", map[string]string{"ticket": "CHG-1"}, true)
	c.t = at(100 * 24) // older than any page may reach
	events, _ := store.All(context.Background())
	got, err := svc.JournalEventByID(context.Background(), "u-auditor", events[0].ID)
	if err != nil || !bytes.Equal(got.Signature, events[0].Hash) || got.Event.ResourceID != "s1" || got.Version != JournalVersion {
		t.Fatalf("%v %+v", err, got)
	}
	if raw, _ := json.Marshal(got); strings.Contains(string(raw), "CHG-1") {
		t.Fatalf("the event holds its details: %s", raw)
	}
}
