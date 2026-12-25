package infrastructure_test

// domain.ReevaluationRepository (ADR-0223), one contract for both stores, and what only PostgreSQL
// has: replicas that race, and rows somebody else wrote.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

type reevaluationStore interface {
	domain.SessionRepository
	domain.ReevaluationRepository
}

const everySession = `TRUNCATE session_metadata_unattested, session_reevaluations, session_reevaluation_requests, session_takeover_requests, session_shadow_requests, session_shadow_budgets, session_workflow_outbox, sessions`

// emptySessions gives a PostgreSQL store on empty tables: a claim reads all of them.
func emptySessions(t *testing.T) (*sql.DB, *infrastructure.PostgresStore) {
	t.Helper()
	db := testDB(t)
	if _, err := db.Exec(everySession); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec(everySession) })
	return db, infrastructure.NewPostgresStore(db, testMetadataKey)
}

func saveSession(t *testing.T, store domain.SessionRepository, id string, status domain.SessionStatus, now, end time.Time) {
	t.Helper()
	if err := store.Save(context.Background(), &domain.Session{ID: id, Status: status, Protocol: "ssh", RequesterID: "u",
		PrivilegedAccountID: "acc", Justification: "j", CreatedAt: now, ExpiresAt: end}); err != nil {
		t.Fatal(err)
	}
}

func reevaluationContract(t *testing.T, store reevaluationStore) {
	ctx := context.Background()
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	const interval, lease = time.Minute, 90 * time.Second
	end := now.Add(time.Hour)
	for id, s := range map[string]domain.SessionStatus{"a": domain.StatusActive, "b": domain.StatusActive, "pending": domain.StatusPendingApproval,
		"over": domain.StatusTerminated} {
		saveSession(t, store, id, s, now, end)
	}
	saveSession(t, store, "past", domain.StatusActive, now, now.Add(-time.Second)) // the expiry's, not ours
	claim := func(at time.Time, limit int) (ids []string, failed []time.Time) {
		t.Helper()
		due, err := store.ClaimReevaluations(ctx, at, interval, lease, limit)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range due {
			ids, failed = append(ids, d.Session.ID), append(failed, d.FirstFailedAt)
		}
		return ids, failed
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(at time.Time, ids ...string) {
		t.Helper()
		if got, _ := claim(at, 10); !slices.Equal(got, ids) {
			t.Fatalf("due at +%s: %v, want %v", at.Sub(now), got, ids)
		}
	}

	// Never reevaluated: due at once, one at a time, and leased.
	if got, _ := claim(now, 1); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("first: %v", got)
	}
	want(now, "b")
	want(now.Add(lease - time.Second))
	want(now.Add(lease), "a", "b") // the replica that had them died

	must(store.ReevaluationAnswered(ctx, "a", "", now, now.Add(interval)))
	must(store.PostponeReevaluation(ctx, "b", now.Add(10*time.Second)))
	want(now.Add(9 * time.Second))
	want(now.Add(10*time.Second), "b")
	want(now.Add(interval), "a")

	// A first failure: its date is kept, one alert for the outage, and an answer forgets it.
	at := now.Add(2 * time.Minute)
	alert, err := store.ReevaluationUnanswered(ctx, "a", at, at.Add(10*time.Second), at.Add(30*time.Second))
	if err != nil || !alert {
		t.Fatalf("the first failure: %v %v, want the alert", alert, err)
	}
	if alert, _ = store.ReevaluationUnanswered(ctx, "b", at.Add(time.Second), at.Add(11*time.Second), at); alert {
		t.Fatal("a second alert for one outage")
	}
	if alert, _ = store.ReevaluationUnanswered(ctx, "a", at.Add(5*time.Second), at.Add(10*time.Second), at); alert {
		t.Fatal("a second alert for one session")
	}
	if ids, failed := claim(at.Add(10*time.Second), 1); !slices.Equal(ids, []string{"a"}) || !failed[0].Equal(at) {
		t.Fatalf("%v first failed at %v, want a at %v", ids, failed, at)
	}
	if oldest, n, err := store.ReevaluationBacklog(ctx); err != nil || n != 2 || !oldest.Equal(at.Add(10*time.Second)) {
		t.Fatalf("backlog: %v %d %v", oldest, n, err)
	}
	if owed, _ := store.ClaimReevaluationAlerts(ctx, at.Add(29*time.Second), at, 10); len(owed) != 0 {
		t.Fatalf("alerts taken over from the replica that writes them: %v", owed)
	}
	if owed, _ := store.ClaimReevaluationAlerts(ctx, at.Add(30*time.Second), at.Add(time.Minute), 10); !slices.Equal(owed, []string{"a"}) {
		t.Fatalf("alerts owed: %v", owed)
	}
	if owed, _ := store.ClaimReevaluationAlerts(ctx, at.Add(31*time.Second), at, 10); len(owed) != 0 {
		t.Fatalf("an alert claimed twice: %v", owed)
	}
	must(store.MarkReevaluationAlerted(ctx, "a"))
	if owed, _ := store.ClaimReevaluationAlerts(ctx, at.Add(time.Hour), at, 10); len(owed) != 0 {
		t.Fatalf("a written alert is owed: %v", owed)
	}
	must(store.ReevaluationAnswered(ctx, "a", "", at, at.Add(interval)))
	if ids, failed := claim(at.Add(interval), 10); !slices.Contains(ids, "a") || !failed[slices.Index(ids, "a")].IsZero() {
		t.Fatalf("%v %v: an answer did not end the grace", ids, failed)
	}

	// The end, its debts, and its event.
	cut := at.Add(2 * time.Minute)
	ended, err := store.TerminateReevaluated(ctx, "a", domain.EndAccessRevoked, domain.CausePolicy, "policy:chg_1", cut, cut.Add(30*time.Second))
	if err != nil || ended == nil || ended.Status != domain.StatusTerminated || !ended.AfterUseOwed || ended.TerminatedAt == nil {
		t.Fatalf("terminating: %+v %v", ended, err)
	}
	if again, err := store.TerminateReevaluated(ctx, "a", domain.EndAccessRevoked, domain.CausePolicy, "", cut, cut); err != nil || again != nil {
		t.Fatalf("terminated twice: %+v %v", again, err)
	}
	for _, id := range []string{"over", "pending", "unknown"} {
		if got, err := store.TerminateReevaluated(ctx, id, domain.EndAccessRevoked, domain.CausePolicy, "", cut, cut); err != nil || got != nil {
			t.Fatalf("%s terminated: %+v %v", id, got, err)
		}
	}
	if s, _ := store.Get(ctx, "a"); s.Status != domain.StatusTerminated || !s.AfterUseOwed {
		t.Fatalf("stored: %+v", s)
	}
	must(store.PostponeReevaluation(ctx, "b", cut))
	want(cut, "b") // and the claim's housekeeping keeps the debt of a
	if owed, _ := store.ClaimOwedTerminations(ctx, cut.Add(29*time.Second), cut, 10); len(owed) != 0 {
		t.Fatalf("events taken over from the replica that writes them: %v", owed)
	}
	owed, err := store.ClaimOwedTerminations(ctx, cut.Add(30*time.Second), cut.Add(time.Minute), 10)
	if err != nil || !slices.Equal(owed, []domain.OwedTermination{{SessionID: "a", Protocol: "ssh", Reason: "access_revoked", Cause: "policy", Change: "policy:chg_1"}}) {
		t.Fatalf("owed: %+v %v", owed, err)
	}
	if again, _ := store.ClaimOwedTerminations(ctx, cut.Add(31*time.Second), cut, 10); len(again) != 0 {
		t.Fatalf("an event claimed twice: %v", again)
	}
	must(store.MarkTerminationAudited(ctx, "a"))
	if again, _ := store.ClaimOwedTerminations(ctx, cut.Add(time.Hour), cut, 10); len(again) != 0 {
		t.Fatalf("a written event is owed: %v", again)
	}
}

func TestInMemoryStore_ReevaluationContract(t *testing.T) {
	reevaluationContract(t, infrastructure.NewInMemoryStore())
}

// A change another service reports (ADR-0223 §4), one contract for both stores.
func changeContract(t *testing.T, store reevaluationStore) {
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	const interval, lease = time.Minute, 90 * time.Second
	for id, who := range map[string][2]string{"a": {"alice", "acc_1"}, "b": {"bob", "acc_1"}, "c": {"alice", "acc_2"}} {
		if err := store.Save(ctx, &domain.Session{ID: id, Status: domain.StatusActive, Protocol: "ssh", RequesterID: who[0],
			PrivilegedAccountID: who[1], Justification: "j", CreatedAt: now, ExpiresAt: now.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	saveSession(t, store, "over", domain.StatusTerminated, now, now.Add(time.Hour))
	claim := func(at time.Time) map[string]string {
		t.Helper()
		due, err := store.ClaimReevaluations(ctx, at, interval, lease, 10)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, d := range due {
			out[d.Session.ID] = d.Change
		}
		return out
	}
	answer := func(id, change string, next time.Time) {
		t.Helper()
		if err := store.ReevaluationAnswered(ctx, id, change, next.Add(-interval), next); err != nil {
			t.Fatal(err)
		}
	}
	report := func(at time.Time, kind, subject, id string, want bool) {
		t.Helper()
		if got, err := store.RequestReevaluation(ctx, at, domain.AccessChange{Kind: kind, Subject: subject, EventID: id}); err != nil || got != want {
			t.Fatalf("%s %s %s: recorded %v %v, want %v", kind, subject, id, got, err, want)
		}
	}
	want := func(got, want map[string]string) {
		t.Helper()
		if !maps.Equal(got, want) {
			t.Fatalf("due %v, want %v", got, want)
		}
	}
	rest := func(ids ...string) {
		for _, id := range ids {
			answer(id, "", now.Add(interval))
		}
	}
	want(claim(now), map[string]string{"a": "", "b": "", "c": ""})
	rest("a", "b", "c")
	want(claim(now), map[string]string{})

	// Whom each kind concerns.
	report(now, "account", "acc_1", "e1", true)
	want(claim(now), map[string]string{"a": "account:e1", "b": "account:e1"})
	answer("a", "account:e1", now.Add(interval))
	answer("b", "account:e1", now.Add(interval))
	report(now, "user", "alice", "e1", true) // the id is the emitter's: another one may have the same
	want(claim(now), map[string]string{"a": "user:e1", "c": "user:e1"})
	answer("a", "user:e1", now.Add(interval))
	answer("c", "user:e1", now.Add(interval))
	report(now, "policy", "policy_1", "e1", true)
	want(claim(now), map[string]string{"a": "policy:e1", "b": "policy:e1", "c": "policy:e1"})
	for _, id := range []string{"a", "b", "c"} {
		answer(id, "policy:e1", now.Add(interval))
	}
	report(now, "user", "nobody", "e2", true)
	want(claim(now), map[string]string{})

	// The same change again does nothing, whatever subject it names now.
	report(now, "policy", "policy_1", "e1", false)
	report(now, "account", "acc_2", "e1", false)
	want(claim(now), map[string]string{})
	// And an answered change is not the change of the next reevaluation.
	want(claim(now.Add(interval)), map[string]string{"a": "", "b": "", "c": ""})

	// Reported while a replica is asking: its answer may be from before. Still leased, then due.
	at := now.Add(interval)
	report(at, "user", "bob", "e3", true)
	want(claim(at), map[string]string{})
	answer("b", "", at.Add(interval))
	want(claim(at), map[string]string{"b": "user:e3"})
	report(at, "user", "bob", "e3b", true) // the same kind again
	answer("b", "user:e3", at.Add(interval))
	want(claim(at), map[string]string{"b": "user:e3b"})
	report(at, "account", "acc_1", "e4", true) // another
	answer("b", "user:e3b", at.Add(interval))
	want(claim(at), map[string]string{"b": "account:e4"})
	// One to be tried again later is not one that waits: a change has it asked about now.
	if err := store.PostponeReevaluation(ctx, "b", at.Add(10*time.Second)); err != nil {
		t.Fatal(err)
	}
	report(at, "account", "acc_1", "e4b", true)
	want(claim(at), map[string]string{"b": "account:e4b"})

	// It never puts a session off, and leaves alone one that is over.
	if err := store.PostponeReevaluation(ctx, "b", at.Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	report(at.Add(time.Second), "policy", "p", "e5", true)
	want(claim(at), map[string]string{"b": "policy:e5"})
	if _, err := store.TerminateReevaluated(ctx, "b", domain.EndAccessRevoked, domain.CausePolicy, "policy:e5", at, at); err != nil {
		t.Fatal(err)
	}
	report(at, "account", "acc_1", "e6", true)
	owed, err := store.ClaimOwedTerminations(ctx, at, at.Add(time.Minute), 10)
	if err != nil || len(owed) != 1 || owed[0].Change != "policy:e5" {
		t.Fatalf("the change of an end was replaced: %+v %v", owed, err)
	}
}

// Changes that never stop put no session off (ADR-0223 §4): an emitter may cost questions, not keep the
// sweep on the same sessions while another one should be cut.
func floodContract(t *testing.T, store reevaluationStore) {
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	const sessions, batch = 40, 10
	for i := range sessions {
		saveSession(t, store, fmt.Sprintf("s_%02d", i), domain.StatusActive, now, now.Add(time.Hour))
	}
	asked := map[string]bool{}
	for round := range sessions / batch {
		now = now.Add(100 * time.Millisecond)
		due, err := store.ClaimReevaluations(ctx, now, time.Minute, 90*time.Second, batch)
		if err != nil || len(due) != batch {
			t.Fatalf("round %d: %d claimed %v", round, len(due), err)
		}
		if _, err := store.RequestReevaluation(ctx, now, domain.AccessChange{Kind: "policy", Subject: "p", EventID: fmt.Sprint(round)}); err != nil {
			t.Fatal(err)
		}
		now = now.Add(10 * time.Millisecond) // the questions
		for _, d := range due {
			asked[d.Session.ID] = true
			if err := store.ReevaluationAnswered(ctx, d.Session.ID, d.Change, now, now.Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(asked) != sessions {
		t.Fatalf("%d sessions asked about in %d rounds of %d, want all %d", len(asked), sessions/batch, batch, sessions)
	}
}

func TestInMemoryStore_FloodOfChanges(t *testing.T) {
	floodContract(t, infrastructure.NewInMemoryStore())
}

func TestPostgresStore_FloodOfChanges(t *testing.T) {
	db, store := emptySessions(t)
	floodContract(t, store)
	// Nor does it hold the rows that wait already: the sweep skips what is locked.
	now := time.Now().UTC().Add(time.Minute)
	report := func(id string) {
		t.Helper()
		if ok, err := store.RequestReevaluation(context.Background(), now, domain.AccessChange{Kind: "policy", Subject: "p", EventID: id}); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
	report("first")
	versions := func() (s string) {
		t.Helper()
		if err := db.QueryRow(`SELECT string_agg(xmin::text, ' ' ORDER BY session_id) FROM session_reevaluations`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := versions()
	report("second")
	if versions() != before {
		t.Fatal("sessions that wait to be asked about were written again")
	}
}

func TestInMemoryStore_ChangeContract(t *testing.T) {
	changeContract(t, infrastructure.NewInMemoryStore())
}

func TestPostgresStore_ChangeContract(t *testing.T) {
	db, store := emptySessions(t)
	changeContract(t, store)
	ctx := context.Background()
	if _, err := store.RequestReevaluation(ctx, time.Now(), domain.AccessChange{Kind: "group", EventID: "e"}); err == nil {
		t.Fatal("an unknown kind was taken")
	}
	// What was reported long ago is forgotten, what was a month ago less a day is not.
	now := time.Now().UTC()
	if _, err := db.Exec(`UPDATE session_reevaluation_requests SET received_at = CASE WHEN cause_event_id = 'e5' THEN $1::timestamptz ELSE $2::timestamptz END`,
		now.Add(-31*24*time.Hour), now.Add(-29*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RequestReevaluation(ctx, now, domain.AccessChange{Kind: "user", Subject: "u", EventID: "late"}); err != nil {
		t.Fatal(err)
	}
	var old, kept int
	if err := db.QueryRow(`SELECT count(*) FILTER (WHERE cause_event_id = 'e5'), count(*) FROM session_reevaluation_requests`).Scan(&old, &kept); err != nil || old != 0 || kept < 5 {
		t.Fatalf("%d old requests kept, %d in all (%v)", old, kept, err)
	}
}

// The same change reaches several replicas at once, with others: each is recorded once, and none waits
// for another for ever.
func TestPostgresStore_Changes_ReportedTogetherAreRecordedOnce(t *testing.T) {
	_, store := emptySessions(t)
	ctx := context.Background()
	now := time.Now().UTC()
	for i := range 60 {
		saveSession(t, store, fmt.Sprintf("many_%02d", i), domain.StatusActive, now, now.Add(time.Hour))
	}
	if _, err := store.ClaimReevaluations(ctx, now, time.Minute, time.Minute, 1); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var recorded atomic.Int64
	for w := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 10 {
				kind, subject := "policy", "p"
				if (i+w)%2 == 0 {
					kind, subject = "account", "acc"
				}
				ok, err := store.RequestReevaluation(ctx, now, domain.AccessChange{Kind: kind, Subject: subject, EventID: fmt.Sprint(i)})
				if err != nil {
					t.Errorf("%s %d: %v", kind, i, err)
				}
				if ok {
					recorded.Add(1)
				}
			}
		}()
	}
	wg.Wait()
	if n := recorded.Load(); n != 20 {
		t.Fatalf("%d changes recorded, want 20", n)
	}
}

func TestPostgresStore_ReevaluationContract(t *testing.T) {
	db, store := emptySessions(t)
	reevaluationContract(t, store)
	// What is over and owes nothing leaves no row.
	if _, err := store.ClaimReevaluations(context.Background(), time.Now(), time.Minute, time.Minute, 1); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM session_reevaluations WHERE session_id = 'a'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d rows left for a session that is over (%v)", n, err)
	}
}

// Replicas racing on the same rows: each session leased to one, ended by one, one alert.
func TestPostgresStore_Reevaluation_ReplicasShareTheSessions(t *testing.T) {
	_, store := emptySessions(t)
	ctx := context.Background()
	now := time.Now().UTC()
	const n = 120
	for i := range n {
		saveSession(t, store, fmt.Sprintf("race_%03d", i), domain.StatusActive, now, now.Add(time.Hour))
	}
	other, err := infrastructure.OpenPostgres(ctx, testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	replicas := []*infrastructure.PostgresStore{store, infrastructure.NewPostgresStore(other, testMetadataKey)}
	var mu sync.Mutex
	leased, ended, alerts := map[string]int{}, map[string]int{}, 0
	run := func(work func(r *infrastructure.PostgresStore) (more bool, err error)) {
		var wg sync.WaitGroup
		for w := range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for more := true; more; {
					var err error
					if more, err = work(replicas[w%2]); err != nil {
						t.Error(err)
						return
					}
				}
			}()
		}
		wg.Wait()
	}
	run(func(r *infrastructure.PostgresStore) (bool, error) {
		due, err := r.ClaimReevaluations(ctx, now, time.Minute, time.Minute, 7)
		for _, d := range due {
			alert, err := r.ReevaluationUnanswered(ctx, d.Session.ID, now, now.Add(10*time.Second), now)
			if err != nil {
				return false, err
			}
			mu.Lock()
			leased[d.Session.ID]++
			if alert {
				alerts++
			}
			mu.Unlock()
		}
		return len(due) > 0, err
	})
	var wg sync.WaitGroup // every worker tries to end the same sessions
	for w := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range n {
				id := fmt.Sprintf("race_%03d", i)
				s, err := replicas[w%2].TerminateReevaluated(ctx, id, domain.EndAccessRevoked, domain.CausePolicy, "", now, now)
				if err != nil {
					t.Error(err)
					return
				}
				if s != nil {
					mu.Lock()
					ended[id]++
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()
	if len(leased) != n || len(ended) != n || alerts != 1 {
		t.Fatalf("%d leased, %d ended, %d alerts; want %d, %d and 1", len(leased), len(ended), alerts, n, n)
	}
	for id, c := range leased {
		if c != 1 || ended[id] != 1 {
			t.Fatalf("%s leased %d times, ended %d times", id, c, ended[id])
		}
	}
	events := map[string]int{}
	run(func(r *infrastructure.PostgresStore) (bool, error) {
		owed, err := r.ClaimOwedTerminations(ctx, now, now.Add(time.Minute), 7)
		mu.Lock()
		defer mu.Unlock()
		for _, o := range owed {
			events[o.SessionID]++
		}
		return len(owed) > 0, err
	})
	for id, c := range events {
		if c != 1 {
			t.Fatalf("the event of %s claimed %d times", id, c)
		}
	}
	if len(events) != n {
		t.Fatalf("%d events owed, want %d", len(events), n)
	}
}

// The first failures of an outage arrive together, on every replica: one of them raises the alert.
func TestPostgresStore_Reevaluation_FirstFailuresTogetherRaiseOneAlert(t *testing.T) {
	_, store := emptySessions(t)
	ctx := context.Background()
	now := time.Now().UTC()
	const n = 8
	id := func(i int) string { return fmt.Sprintf("s%d", i) }
	for i := range n {
		saveSession(t, store, id(i), domain.StatusActive, now, now.Add(time.Hour))
	}
	if due, err := store.ClaimReevaluations(ctx, now, time.Minute, time.Minute, n); err != nil || len(due) != n {
		t.Fatalf("%d claimed, %v", len(due), err)
	}
	for outage := range 25 {
		var alerts atomic.Int32
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				alert, err := store.ReevaluationUnanswered(ctx, id(i), now, now, now)
				if err != nil {
					t.Error(err)
				}
				if alert {
					alerts.Add(1)
				}
			}()
		}
		close(start)
		wg.Wait()
		if alerts.Load() != 1 {
			t.Fatalf("outage %d raised %d alerts, want one", outage, alerts.Load())
		}
		for i := range n {
			if err := store.ReevaluationAnswered(ctx, id(i), "", now, now); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// These rows are not signed: whoever can write them must not buy a session more than an interval.
func TestPostgresStore_Reevaluation_DatesTooFarAwayAreNotBelieved(t *testing.T) {
	db, store := emptySessions(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	saveSession(t, store, "s", domain.StatusActive, now, now.Add(time.Hour))
	claimed := func(at time.Time) []domain.DueReevaluation {
		t.Helper()
		due, err := store.ClaimReevaluations(ctx, at, time.Minute, time.Minute, 10)
		if err != nil {
			t.Fatal(err)
		}
		return due
	}
	claimed(now)
	if _, err := db.Exec(`UPDATE session_reevaluations SET due_at = now() + interval '1 year', lease_until = now() + interval '1 year', first_failed_at = now() + interval '1 year'`); err != nil {
		t.Fatal(err)
	}
	if len(claimed(now)) != 1 {
		t.Fatal("a session was put off for a year")
	}
	if _, err := store.ReevaluationUnanswered(ctx, "s", now, now, now); err != nil {
		t.Fatal(err)
	}
	if due := claimed(now); len(due) != 1 || !due[0].FirstFailedAt.Equal(now) {
		t.Fatalf("a grace that starts next year: %+v", due)
	}
}

// A session row that was altered decides nothing, and does not hold up the others.
func TestPostgresStore_Reevaluation_AnAlteredRowIsLeftAside(t *testing.T) {
	db, store := emptySessions(t)
	ctx := context.Background()
	now := time.Now().UTC()
	saveSession(t, store, "a_altered", domain.StatusActive, now, now.Add(time.Hour))
	saveSession(t, store, "b_sound", domain.StatusActive, now, now.Add(time.Hour))
	if _, err := db.Exec(`UPDATE sessions SET requested_by = 'somebody_permitted' WHERE id = 'a_altered'`); err != nil {
		t.Fatal(err)
	}
	for _, want := range []int{0, 1} { // first in the queue, then out of its way
		due, err := store.ClaimReevaluations(ctx, now, time.Minute, time.Minute, 1)
		if err != nil || len(due) != want {
			t.Fatalf("%d claimed (%v), want %d", len(due), err, want)
		}
	}
	if _, err := store.TerminateReevaluated(ctx, "a_altered", domain.EndAccessRevoked, domain.CausePolicy, "", now, now); !errors.Is(err, domain.ErrMetadataIntegrity) {
		t.Fatalf("an altered row was signed again: %v", err)
	}
}

type deadAttestor struct{}

func (deadAttestor) AttestMetadata(context.Context, string, uint64, [32]byte, string) error {
	return errors.New("audit down")
}

// The Audit Service down does not undo nor hide the end of a session (ADR-0223 §6).
func TestPostgresStore_Reevaluation_ACutWithoutTheAuditIsACut(t *testing.T) {
	_, store := emptySessions(t)
	now := time.Now().UTC()
	saveSession(t, store, "s", domain.StatusActive, now, now.Add(time.Hour))
	ended, err := store.WithAttestor(deadAttestor{}).TerminateReevaluated(context.Background(), "s", domain.EndAccessRevoked, domain.CausePolicy, "", now, now)
	if err != nil || ended == nil || ended.Status != domain.StatusTerminated {
		t.Fatalf("%+v %v", ended, err)
	}
}
