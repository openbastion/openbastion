package infrastructure_test

// The outbox of the changes of access (ADR-0223 §4): written with the change, delivered at least once.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/accesschange"
	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
	"github.com/openbastion/openbastion/services/access/authorization/internal/infrastructure"
)

// toldBroker is the Session Broker: what it was told, and what it answers.
type toldBroker struct {
	*httptest.Server
	mu     sync.Mutex
	got    []accesschange.Request
	status int
}

func newToldBroker(t *testing.T) *toldBroker {
	b := &toldBroker{status: http.StatusAccepted}
	b.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		defer b.mu.Unlock()
		var req accesschange.Request
		if r.Method != http.MethodPost || r.URL.Path != "/internal/v1/reevaluate-sessions" || r.Header.Get("Content-Type") != "application/json" ||
			json.NewDecoder(r.Body).Decode(&req) != nil {
			t.Errorf("%s %s", r.Method, r.URL)
		}
		b.got = append(b.got, req)
		w.WriteHeader(b.status)
	}))
	t.Cleanup(b.Close)
	return b
}

func (b *toldBroker) answer(status int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.status, b.got = status, nil
}

func (b *toldBroker) subjects() (out []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, r := range b.got {
		out = append(out, r.Subject)
	}
	return out
}

func TestPostgresStore_ADenyIsToldToTheBroker_AndAnAllowIsNot(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	if _, err := db.Exec(`TRUNCATE authorization_access_changes`); err != nil {
		t.Fatal(err)
	}
	store := infrastructure.NewPostgresStore(db)
	broker := newToldBroker(t)
	deliver := func() (int, error) { return infrastructure.Changes.Deliver(ctx, db, broker.Client(), broker.URL+"/") }
	waiting := func() (n int) {
		t.Helper()
		if err := db.QueryRow(`SELECT count(*) FROM authorization_access_changes`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	due := func() {
		t.Helper()
		if _, err := db.Exec(`UPDATE authorization_access_changes SET next_attempt_at = now()`); err != nil {
			t.Fatal(err)
		}
	}
	policy := func(effect domain.Effect) *domain.Policy {
		id := uniqueID("policy")
		return &domain.Policy{ID: id, Name: "n", Role: id, ResourcePattern: "r", ActionPattern: "a", Effect: effect, CreatedBy: "c"}
	}
	deny := policy(domain.EffectDeny)
	for _, p := range []*domain.Policy{policy(domain.EffectAllow), deny} {
		if err := store.Create(ctx, p, recorded); err != nil {
			t.Fatal(err)
		}
	}
	twin := *deny
	twin.ID = uniqueID("policy")
	if err := store.Create(ctx, &twin, recorded); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Fatalf("a duplicate: %v", err)
	}
	if n := waiting(); n != 1 {
		t.Fatalf("%d events for one deny, one allow and one refused, want one", n)
	}

	// Refused, or nobody there: kept, and not hammered.
	for _, status := range []int{http.StatusForbidden, http.StatusServiceUnavailable, http.StatusOK} {
		broker.answer(status)
		due()
		if told, err := deliver(); err == nil || told != 0 {
			t.Fatalf("a %d: %d told, %v", status, told, err)
		}
		if told, err := deliver(); err != nil || told != 0 || len(broker.subjects()) != 1 {
			t.Fatalf("again at once after a %d: %v %v", status, broker.subjects(), err)
		}
	}
	first := broker.got[0]
	if first.Kind != "policy" || first.Subject != deny.ID || len(first.CauseEventID) < 32 {
		t.Fatalf("told %+v", first)
	}
	broker.answer(http.StatusAccepted)
	due()
	if told, err := deliver(); err != nil || told != 1 || waiting() != 0 || broker.got[0] != first {
		t.Fatalf("%d told %v, %d waiting, %+v: want the same event, once", told, err, waiting(), broker.got)
	}

	// More than a batch goes at once, the oldest first; one that is too old is not offered.
	broker.answer(http.StatusAccepted)
	if _, err := db.Exec(`INSERT INTO authorization_access_changes (id, subject, created_at)
		SELECT 'chg_t' || i, 's' || i, now() - make_interval(secs => 100 - i) FROM generate_series(1, 70) i`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO authorization_access_changes (id, subject, created_at) VALUES ('chg_old', 'old', now() - interval '61 minutes'), ('chg_z', 'late', now() - interval '59 minutes')`); err != nil {
		t.Fatal(err)
	}
	if told, err := deliver(); err != nil || told != 71 || waiting() != 0 {
		t.Fatalf("%d told %v, %d waiting", told, err, waiting())
	}
	if got := broker.subjects(); slices.Contains(got, "old") || !slices.Contains(got[:32], "late") || slices.Contains(got[:32], "s70") {
		t.Fatalf("told %v", got)
	}
}

// The event is in the transaction of the change: without one, not the other.
func TestPostgresStore_NoEventNoDeny(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	store := infrastructure.NewPostgresStore(db)
	if _, err := db.Exec(`ALTER TABLE authorization_access_changes RENAME TO authorization_access_changes_away`); err != nil {
		t.Fatal(err)
	}
	restored := false
	restore := func() {
		if !restored {
			restored = true
			if _, err := db.Exec(`ALTER TABLE authorization_access_changes_away RENAME TO authorization_access_changes`); err != nil {
				t.Error(err)
			}
		}
	}
	t.Cleanup(restore)
	id := uniqueID("policy")
	if err := store.Create(ctx, &domain.Policy{ID: id, Name: "n", Role: id, ResourcePattern: "r", ActionPattern: "a", Effect: domain.EffectDeny}, recorded); err == nil {
		t.Fatal("written without its event")
	}
	restore()
	if got, _ := store.ForRoles(ctx, []string{id}); len(got) != 0 {
		t.Fatalf("the policy is there without its event: %+v", got[0])
	}
}

// Replicas share the events; Run delivers by itself and comes back after an outage.
func TestAccessChanges_RunFromTwoReplicas(t *testing.T) {
	db, other := testDB(t), testDB(t)
	if _, err := db.Exec(`TRUNCATE authorization_access_changes`); err != nil {
		t.Fatal(err)
	}
	broker := newToldBroker(t)
	broker.answer(http.StatusServiceUnavailable)
	if _, err := db.Exec(`INSERT INTO authorization_access_changes (id, subject) SELECT 'chg_r' || i, 's' || i FROM generate_series(1, 20) i`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	for _, replica := range []*sql.DB{db, other} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			infrastructure.Changes.Run(ctx, replica, broker.Client(), broker.URL)
		}()
	}
	until := func(what string, cond func() bool) {
		t.Helper()
		// Not a measure: the retry alone takes 5 s, and a loaded machine writes slowly.
		for deadline := time.Now().Add(45 * time.Second); !cond(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%s: not in 45 seconds; told %v", what, broker.subjects())
			}
		}
	}
	until("a first refusal", func() bool { return len(broker.subjects()) > 0 })
	broker.answer(http.StatusAccepted)
	until("an event told again", func() bool { return len(broker.subjects()) > 0 })
	start := time.Now()
	until("every event", func() bool {
		got := broker.subjects()
		slices.Sort(got)
		return len(slices.Compact(got)) == 20
	})
	until("nothing left", func() bool {
		var n int
		return db.QueryRow(`SELECT count(*) FROM authorization_access_changes`).Scan(&n) == nil && n == 0
	})
	// A replica holds what it took for 5 s: past that, the other may offer it too, which is one
	// request for the Broker.
	if got, took := broker.subjects(), time.Since(start); len(got) != 20 && took < 4*time.Second {
		t.Errorf("%d calls for 20 events of two replicas, in %v", len(got), took)
	}
}
