package infrastructure_test

// ADR-0206: the end of a takeover is in the journal once, whoever writes it, and is never missing
// from it. Two Brokers (two services, two stores) on one real PostgreSQL. Skipped without
// TEST_DATABASE_URL.

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

type endEvent struct {
	actor, action, session string
	details                map[string]string
}

// barrierAudit is the journal both Brokers write to. It holds the first event of an end until the
// other Broker is writing one too: whoever audits before knowing it won is then caught every time,
// not once in a while. A Broker alone is let go after patience.
type barrierAudit struct {
	mu       sync.Mutex
	events   []endEvent
	down     bool
	both     chan struct{}
	patience time.Duration
}

func newBarrierAudit() *barrierAudit {
	return &barrierAudit{both: make(chan struct{}), patience: 500 * time.Millisecond}
}

func (a *barrierAudit) EmitEvent(ctx context.Context, actorID, action, resourceType, resourceID string, success bool) error {
	return a.EmitEventWithDetails(ctx, actorID, action, resourceType, resourceID, nil, success)
}

func (a *barrierAudit) EmitEventWithDetails(_ context.Context, actorID, action, _, resourceID string, details map[string]string, _ bool) error {
	a.mu.Lock()
	if a.down {
		a.mu.Unlock()
		return errors.New("audit unreachable")
	}
	a.events = append(a.events, endEvent{actorID, action, resourceID, details})
	if len(a.events) == 2 {
		close(a.both)
	}
	a.mu.Unlock()
	select {
	case <-a.both:
	case <-time.After(a.patience):
	}
	return nil
}

func (a *barrierAudit) setDown(down bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.down = down
}

func (a *barrierAudit) written() []endEvent {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]endEvent(nil), a.events...)
}

// endingProxy confirms every revocation, or is dead.
type endingProxy struct {
	application.TakeoverProxyClient
	dead bool
}

func (p endingProxy) RevokeTakeover(context.Context, string, string, string, string) (bool, error) {
	if p.dead {
		return false, errors.New("connection refused")
	}
	return true, nil
}

// meeting holds two Brokers until both have come.
type meeting struct {
	mu   sync.Mutex
	n    int
	both chan struct{}
}

func (m *meeting) wait() {
	m.mu.Lock()
	if m.n++; m.n == 2 {
		close(m.both)
	}
	m.mu.Unlock()
	select {
	case <-m.both:
	case <-time.After(5 * time.Second):
	}
}

// meetingReads brings a Broker to the meeting after its last read of the takeover, so that both have
// seen it active before either ends it.
type meetingReads struct {
	domain.TakeoverRepository
	left int
	meet *meeting
}

func (r *meetingReads) read() {
	if r.left--; r.left == 0 {
		r.meet.wait()
	}
}

func (r *meetingReads) GetTakeoverRequest(ctx context.Context, sessionID, requestID string) (*domain.TakeoverRequest, error) {
	defer r.read()
	return r.TakeoverRepository.GetTakeoverRequest(ctx, sessionID, requestID)
}

func (r *meetingReads) ListDueTakeovers(ctx context.Context, at time.Time, limit int) ([]*domain.TakeoverRequest, error) {
	defer r.read()
	return r.TakeoverRepository.ListDueTakeovers(ctx, at, limit)
}

// endBroker is one replica: its own store, its own service, its own delivery of what is owed.
type endBroker struct {
	store    *infrastructure.PostgresStore
	takeover *application.TakeoverService
	owed     *application.ShadowAuditOutboxDispatcher
}

func newEndBroker(db *sql.DB, audit application.AuditEmitter, proxy application.TakeoverProxyClient, now func() time.Time) endBroker {
	store := infrastructure.NewPostgresStore(db, testMetadataKey)
	return endBrokerOn(store, store, audit, proxy, now)
}

func endBrokerOn(store *infrastructure.PostgresStore, takeovers domain.TakeoverRepository, audit application.AuditEmitter, proxy application.TakeoverProxyClient, now func() time.Time) endBroker {
	return endBroker{store,
		application.NewTakeoverService(store, takeovers, nil, nil, nil, audit).WithProxy(proxy).WithClock(now),
		application.NewShadowAuditOutboxDispatcher(store, store, audit).WithClock(now)}
}

// activeTakeover is a takeover of an open session, active until a minute after now. The journal holds its
// approval already, as it does when a service starts one.
func activeTakeover(t *testing.T, db *sql.DB, store *infrastructure.PostgresStore, now time.Time) *domain.TakeoverRequest {
	t.Helper()
	ctx := context.Background()
	request := takeoverFixture(t, store, now)
	if ok, err := store.DecideTakeoverRequest(ctx, request.SessionID, request.ID, request.RequesterUserID, domain.TakeoverDecisionApprove, now.Add(time.Millisecond)); !ok || err != nil {
		t.Fatalf("decide: %v %v", ok, err)
	}
	nothingOwed(t, db)
	if ok, err := store.StartTakeover(ctx, request.SessionID, request.ID, uniqueShadowLeaseID(t), now.Add(time.Minute), now.Add(2*time.Millisecond)); !ok || err != nil {
		t.Fatalf("start: %v %v", ok, err)
	}
	return readTakeover(t, store, request)
}

func readTakeover(t *testing.T, store *infrastructure.PostgresStore, request *domain.TakeoverRequest) *domain.TakeoverRequest {
	t.Helper()
	got, err := store.GetTakeoverRequest(context.Background(), request.SessionID, request.ID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// together runs both at once and returns their errors.
func together(a, b func() error) error {
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, do := range []func() error{a, b} {
		wg.Add(1)
		go func() { defer wg.Done(); errs[i] = do() }()
	}
	wg.Wait()
	return errors.Join(errs...)
}

// Two Brokers end the same takeover at the same moment: one end, one event, and the event says what
// the row says.
func TestPostgresTakeoverEnd_TwoBrokersAtOnceAuditOneEnd(t *testing.T) {
	expire := func(b endBroker, _ *domain.TakeoverRequest) error {
		_, err := b.takeover.ExpireDueTakeovers(context.Background(), 10)
		return err
	}
	restore := func(who func(*domain.TakeoverRequest) string) func(endBroker, *domain.TakeoverRequest) error {
		return func(b endBroker, r *domain.TakeoverRequest) error {
			_, err := b.takeover.Restore(context.Background(), who(r), r.SessionID, r.ID)
			return err
		}
	}
	requester := restore(func(r *domain.TakeoverRequest) string { return r.RequesterUserID })
	admin := restore(func(r *domain.TakeoverRequest) string { return r.AdminUserID })
	callback := func(b endBroker, r *domain.TakeoverRequest) error {
		_, err := b.takeover.EndFromProxy(context.Background(), r.SessionID, r.ID, r.LeaseID, "admin_disconnected")
		return err
	}
	// reads: how many times each reads the takeover before it ends it.
	type ending struct {
		reads int
		end   func(endBroker, *domain.TakeoverRequest) error
	}
	for name, c := range map[string]struct {
		later         time.Duration
		dead          bool
		first, second ending
	}{
		"the deadline, the proxy confirms":           {61 * time.Second, false, ending{2, expire}, ending{2, expire}},
		"the deadline, the proxy is dead":            {2 * time.Minute, true, ending{1, expire}, ending{1, expire}},
		"both people give the control back":          {time.Second, false, ending{1, requester}, ending{1, admin}},
		"a restitution and the proxy's own callback": {time.Second, false, ending{1, requester}, ending{1, callback}},
		"a restitution and the deadline":             {61 * time.Second, false, ending{1, admin}, ending{2, expire}},
	} {
		t.Run(name, func(t *testing.T) {
			db, _ := isolatedDB(t)
			start := time.Now().UTC()
			now := func() time.Time { return start.Add(c.later) }
			audit, proxy := newBarrierAudit(), endingProxy{dead: c.dead}
			meet := &meeting{both: make(chan struct{})}
			replica := func(e ending) endBroker {
				store := infrastructure.NewPostgresStore(db, testMetadataKey)
				return endBrokerOn(store, &meetingReads{TakeoverRepository: store, left: e.reads, meet: meet}, audit, proxy, now)
			}
			a, b := replica(c.first), replica(c.second)
			request := activeTakeover(t, db, a.store, start)
			if err := together(func() error { return c.first.end(a, request) }, func() error { return c.second.end(b, request) }); err != nil {
				t.Errorf("ending it: %v", err)
			}
			ended := readTakeover(t, a.store, request)
			if !domain.TakeoverStatusTerminal(ended.Status) {
				t.Fatalf("still %s", ended.Status)
			}
			if err := together(func() error { return a.owed.Drain(context.Background()) }, func() error { return b.owed.Drain(context.Background()) }); err != nil {
				t.Fatal(err)
			}
			events := audit.written()
			if len(events) != 1 {
				t.Fatalf("%d end(s) audited, want 1: %+v", len(events), events)
			}
			if e := events[0]; e.action != "session.takeover_ended" || e.session != request.SessionID ||
				e.details["takeover_request_id"] != request.ID || e.details["reason_code"] != ended.EndReasonCode {
				t.Errorf("audited %+v, the row says %s (%s)", e, ended.Status, ended.EndReasonCode)
			}
		})
	}
}

// A Broker that dies once the takeover is over, or a journal that does not answer: the end is still
// owed, and another Broker writes it.
func TestPostgresTakeoverEnd_ADeadBrokerOrJournalLosesNoEnd(t *testing.T) {
	db, _ := isolatedDB(t)
	ctx := context.Background()
	start := time.Now().UTC()
	at := start.Add(time.Second)
	now := func() time.Time { return at }
	audit := newBarrierAudit()
	audit.patience = 0
	audit.setDown(true)
	dead := newEndBroker(db, audit, endingProxy{}, now)
	request := activeTakeover(t, db, dead.store, start)
	if ok, err := dead.takeover.Restore(ctx, request.AdminUserID, request.SessionID, request.ID); !ok || err != nil {
		t.Fatalf("restore: %v %v", ok, err)
	}
	// Nothing more comes from that Broker. The other finds the journal down, then back.
	survivor := newEndBroker(db, audit, endingProxy{}, now)
	if err := survivor.owed.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if got := audit.written(); len(got) != 0 {
		t.Fatalf("written while the journal is down: %+v", got)
	}
	audit.setDown(false)
	at = at.Add(time.Minute)
	for range 2 { // the second finds nothing left to write
		if err := survivor.owed.Drain(ctx); err != nil {
			t.Fatal(err)
		}
	}
	events := audit.written()
	if len(events) != 1 {
		t.Fatalf("%d end(s) audited, want 1: %+v", len(events), events)
	}
	if e := events[0]; e.actor != request.AdminUserID || e.details["reason_code"] != "admin_restore" || e.details["proxy_confirmed"] != "true" ||
		e.details["lease_id"] != request.LeaseID || e.details["protocol"] != request.Protocol || e.details["outbox_event_id"] != "takeover-ended:"+request.ID {
		t.Errorf("audited %+v", e)
	}
}

// An end the journal cannot be owed does not happen: the takeover stays active, and the next pass asks
// again.
func TestPostgresTakeoverEnd_NoEndWithoutItsEvent(t *testing.T) {
	db, _ := isolatedDB(t)
	start := time.Now().UTC()
	broker := newEndBroker(db, newBarrierAudit(), endingProxy{}, func() time.Time { return start.Add(61 * time.Second) })
	request := activeTakeover(t, db, broker.store, start)
	if _, err := db.Exec(`ALTER TABLE session_shadow_audit_outbox RENAME TO outbox_away`); err != nil {
		t.Fatal(err)
	}
	if n, err := broker.takeover.ExpireDueTakeovers(context.Background(), 10); n != 0 || err == nil {
		t.Fatalf("%d ended (%v) with nowhere to owe the event", n, err)
	}
	if got := readTakeover(t, broker.store, request); got.Status != domain.TakeoverActive {
		t.Fatalf("status %s, want active", got.Status)
	}
	if _, err := db.Exec(`ALTER TABLE outbox_away RENAME TO session_shadow_audit_outbox`); err != nil {
		t.Fatal(err)
	}
	if n, err := broker.takeover.ExpireDueTakeovers(context.Background(), 10); n != 1 || err != nil {
		t.Fatalf("the next pass: %d ended, %v", n, err)
	}
	if _, _, err := broker.store.EndTakeover(context.Background(), request.SessionID, request.ID, domain.TakeoverEnd{Status: domain.TakeoverEnded, ReasonCode: "admin_restore", At: start}); !errors.Is(err, domain.ErrInvalidTakeoverRequest) {
		t.Fatalf("an end nobody signs: %v", err)
	}
}
