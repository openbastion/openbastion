package infrastructure_test

// What both stores do with a session opened for somebody else (ADR-0207): the holder's list and the
// changes that concern the holder, the administrator's quota, and one row neither can alter.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

type onBehalfStore interface {
	domain.SessionRepository
	domain.ReevaluationRepository
}

func onBehalfContract(t *testing.T, store onBehalfStore) {
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	admin, holder := uniqueID("u_admin"), uniqueID("u_holder")
	session := func(id string, status domain.SessionStatus) *domain.Session {
		return &domain.Session{ID: uniqueID(id), Status: status, Protocol: "ssh", RequesterID: admin, OnBehalfOf: holder,
			PrivilegedAccountID: uniqueID("acc"), Justification: "vendor visit", CreatedAt: now, ExpiresAt: now.Add(time.Hour), DurationMinutes: 30}
	}
	launched := session("launched", domain.StatusActive)
	if err := store.Save(ctx, launched); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(ctx, launched.ID)
	if err != nil || got.RequesterID != admin || got.OnBehalfOf != holder || got.RequireAttested() != nil {
		t.Fatalf("read back: %+v, %v", got, err)
	}
	if by, of, err := store.SessionParties(ctx, launched.ID); err != nil || by != admin || of != holder {
		t.Fatalf("its parties: %q, %q, %v", by, of, err)
	}
	if by, of, err := store.SessionParties(ctx, uniqueID("nothing")); !errors.Is(err, domain.ErrNotFound) || by+of != "" {
		t.Fatalf("the parties of no session: %q, %q, %v", by, of, err)
	}

	search := func(q domain.SessionSearch) string {
		t.Helper()
		q.From, q.To = now.Add(-time.Hour), now.Add(time.Hour)
		found, err := store.SearchSessions(ctx, q, 10)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, s := range found {
			ids = append(ids, s.ID)
		}
		return strings.Join(ids, " ")
	}
	for name, c := range map[string]struct {
		q    domain.SessionSearch
		want string
	}{
		"the holder's":                   {domain.SessionSearch{Holder: holder}, launched.ID},
		"the administrator holds none":   {domain.SessionSearch{Holder: admin}, ""},
		"asked for by the administrator": {domain.SessionSearch{RequestedBy: admin}, launched.ID},
		"asked for by the holder":        {domain.SessionSearch{RequestedBy: holder}, ""},
		"the holder's name in the text":  {domain.SessionSearch{Text: strings.ToUpper(holder)}, launched.ID},
	} {
		if got := search(c.q); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}

	// A change of the administrator does not concern the session; one of the holder does.
	const interval, lease = 10 * time.Minute, time.Minute
	due := func(at time.Time) bool {
		t.Helper()
		claims, err := store.ClaimReevaluations(ctx, at, interval, lease, 1000)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, c := range claims {
			if c.Session.ID == launched.ID {
				found = true
			}
			if err := store.ReevaluationAnswered(ctx, c.Session.ID, c.Change, at, at.Add(interval)); err != nil {
				t.Fatal(err)
			}
		}
		return found
	}
	if !due(now) || due(now.Add(time.Second)) {
		t.Fatal("a new session is asked about once, then left for the interval")
	}
	for i, c := range []struct {
		who  string
		want bool
	}{{admin, false}, {holder, true}} {
		at := now.Add(time.Duration(i+2) * time.Second)
		if _, err := store.RequestReevaluation(ctx, at, domain.AccessChange{Kind: domain.ChangeUser, Subject: c.who, EventID: uniqueID("evt")}); err != nil {
			t.Fatal(err)
		}
		if got := due(at); got != c.want {
			t.Errorf("a change of %s: due %v, want %v", c.who, got, c.want)
		}
	}

	// The quota of waiting requests is the administrator's (ADR-0013).
	for i := range 2 {
		s := session(fmt.Sprintf("pending%d", i), domain.StatusPendingApproval)
		s.BreakGlass = true // the only kind CountPending has counted since ADR-0013
		if ok, err := store.SaveIfUnderPendingLimit(ctx, s, 2, now); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
	if n, err := store.CountPending(ctx, admin, now); err != nil || n != 2 {
		t.Fatalf("the administrator has %d waiting (%v), want 2", n, err)
	}
	if n, err := store.CountPending(ctx, holder, now); err != nil || n != 0 {
		t.Fatalf("the holder has %d waiting (%v), want none", n, err)
	}
	if ok, err := store.SaveIfUnderPendingLimit(ctx, session("over", domain.StatusPendingApproval), 2, now); err != nil || ok {
		t.Fatalf("a third request for the same person: stored %v (%v)", ok, err)
	}
	if ok, err := store.SavePendingWithWorkflowOutbox(ctx, session("over", domain.StatusPendingApproval), 2, now); err != nil || ok {
		t.Fatalf("a third request through the outbox: stored %v (%v)", ok, err)
	}
}

func TestInMemoryStore_OnBehalfContract(t *testing.T) {
	onBehalfContract(t, infrastructure.NewInMemoryStore())
}

func TestPostgresStore_OnBehalfContract(t *testing.T) {
	_, store := emptySessions(t)
	onBehalfContract(t, store)
}

func TestPostgresStore_OnBehalf_TheRowIsRefusedOnceItsBeneficiaryIsChanged(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db, testMetadataKey)
	ctx := context.Background()
	now := time.Now().UTC()
	for name, set := range map[string]string{
		"another person": `on_behalf_of = 'mallory'`,
		"nobody":         `on_behalf_of = ''`,
		"swapped":        `on_behalf_of = requested_by, requested_by = on_behalf_of`,
	} {
		s := &domain.Session{ID: uniqueID("launched"), Status: domain.StatusActive, Protocol: "ssh", RequesterID: "u_admin", OnBehalfOf: "u_holder",
			PrivilegedAccountID: "acc", Justification: "vendor visit", CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
		if err := store.Save(ctx, s); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, `UPDATE sessions SET `+set+` WHERE id = $1`, s.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Get(ctx, s.ID); !errors.Is(err, domain.ErrMetadataIntegrity) {
			t.Errorf("%s: %v, want ErrMetadataIntegrity", name, err)
		}
		if by, of, err := store.SessionParties(ctx, s.ID); !errors.Is(err, domain.ErrMetadataIntegrity) || by+of != "" {
			t.Errorf("%s: its events would name %q and %q (%v)", name, by, of, err)
		}
		_, _ = db.ExecContext(ctx, `DELETE FROM sessions WHERE id = $1`, s.ID)
	}
}

// Whatever a caller hands to Save, the two names of a stored session do not change; and nobody is
// their own beneficiary.
func TestPostgresStore_OnBehalf_TheTwoNamesAreFixedAtCreation(t *testing.T) {
	store := infrastructure.NewPostgresStore(testDB(t), testMetadataKey)
	ctx := context.Background()
	now := time.Now().UTC()
	s := &domain.Session{ID: uniqueID("launched"), Status: domain.StatusActive, Protocol: "ssh", RequesterID: "u_admin", OnBehalfOf: "u_holder",
		PrivilegedAccountID: "acc", Justification: "vendor visit", CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
	if err := store.Save(ctx, s); err != nil {
		t.Fatal(err)
	}
	changed := *s
	changed.RequesterID, changed.OnBehalfOf, changed.Status = "mallory", "mallory2", domain.StatusTerminated
	if err := store.Save(ctx, &changed); err != nil {
		t.Fatal(err)
	}
	if got, err := store.Get(ctx, s.ID); err != nil || got.RequesterID != "u_admin" || got.OnBehalfOf != "u_holder" || got.Status != domain.StatusTerminated {
		t.Fatalf("after a Save: %+v, %v", got, err)
	}
	own := *s
	own.ID, own.OnBehalfOf = uniqueID("own"), own.RequesterID
	if err := store.Save(ctx, &own); err == nil {
		t.Fatal("a session on behalf of its own requester was stored")
	}
}

// A database of before migration 020 is upgraded in place: its rows, signed without a beneficiary,
// verify and belong to their requester.
func TestPostgresStore_ADatabaseFromBeforeOnBehalfIsUpgradedInPlace(t *testing.T) {
	db, dsn := isolatedDB(t)
	ctx := context.Background()
	now := time.Now().UTC()
	old := &domain.Session{ID: uniqueID("old"), Status: domain.StatusActive, Protocol: "ssh", RequesterID: "u_alice",
		PrivilegedAccountID: "acc", Justification: "before ADR-0207", CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
	if err := infrastructure.NewPostgresStore(db, testMetadataKey).Save(ctx, old); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`ALTER TABLE sessions DROP COLUMN on_behalf_of`,
		`DELETE FROM schema_migrations WHERE component = 'session-broker' AND version = 20`} {
		if res, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		} else if n, _ := res.RowsAffected(); strings.HasPrefix(q, "DELETE") && n != 1 {
			t.Fatalf("%s: %d rows", q, n)
		}
	}
	db2, err := infrastructure.OpenPostgres(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	got, err := infrastructure.NewPostgresStore(db2, testMetadataKey).Get(ctx, old.ID)
	if err != nil || got.OnBehalfOf != "" || got.Holder() != "u_alice" || got.RequireAttested() != nil {
		t.Fatalf("a session of before: %+v, %v", got, err)
	}
	// The holder's list can be read from migration 020's index: its expression is the store's.
	conn, err := db2.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `SET enable_seqscan = off`); err != nil {
		t.Fatal(err)
	}
	var plan string
	if err := conn.QueryRowContext(ctx, `EXPLAIN (FORMAT JSON) SELECT id FROM sessions
		WHERE COALESCE(NULLIF(on_behalf_of, ''), requested_by) = 'u_alice' ORDER BY created_at DESC, id DESC LIMIT 50`).Scan(&plan); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan, "sessions_holder_created_idx") || strings.Contains(plan, `"Sort"`) {
		t.Fatalf("the holder's list is read by %s", plan)
	}
}

// An observation or a takeover names the holder as the person concerned: the store takes no request that
// names the administrator instead, nor a takeover of the holder by themselves.
func TestPostgresStore_OnBehalf_TheHolderIsWhoIsObservedOrTakenOver(t *testing.T) {
	store := infrastructure.NewPostgresStore(testDB(t), testMetadataKey)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	s := &domain.Session{ID: uniqueID("launched"), Status: domain.StatusActive, Protocol: "rdp", RequesterID: "u_admin", OnBehalfOf: "u_holder",
		PrivilegedAccountID: "acc", Justification: "vendor visit", CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
	if err := store.Save(ctx, s); err != nil {
		t.Fatal(err)
	}
	shadow := func(observer, observed string) error {
		return store.CreateShadowRequest(ctx, &domain.ShadowRequest{ID: fmt.Sprintf("shd_%032x", time.Now().UnixNano()), SessionID: s.ID,
			ObserverUserID: observer, RequesterUserID: observed, AccountID: "acc", Protocol: "rdp", Status: domain.ShadowPendingConsent,
			ConsentMode: domain.ShadowConsentExplicit, Justification: "Investigate incident", TicketReference: "INC-1", DurationMinutes: 30,
			RequestedAt: now, ExpiresAt: s.ExpiresAt, Revision: 1})
	}
	if err := shadow("u_auditor", "u_admin"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("an observation of the administrator: %v, want ErrConflict", err)
	}
	if err := shadow("u_admin", "u_holder"); err != nil {
		t.Fatalf("an observation of the holder, by the administrator: %v", err)
	}
	takeover := func(admin, taken string) error {
		return store.CreateTakeoverRequest(ctx, &domain.TakeoverRequest{ID: fmt.Sprintf("tak_%032x", time.Now().UnixNano()), SessionID: s.ID,
			AdminUserID: admin, RequesterUserID: taken, AccountID: "acc", Protocol: "rdp", Mode: domain.TakeoverModeShared,
			Status: domain.TakeoverPendingConsent, ConsentMode: domain.TakeoverConsentExplicit, Justification: "Assist with incident",
			TicketReference: "INC-1", DurationMinutes: 5, RequestedAt: now, ExpiresAt: s.ExpiresAt, Revision: 1})
	}
	if err := takeover("u_other", "u_admin"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a takeover of the administrator: %v, want ErrConflict", err)
	}
	if err := takeover("u_admin", "u_holder"); err != nil {
		t.Fatalf("a takeover of the holder, by the administrator: %v", err)
	}
}

// Requests one administrator makes at once for different people share one quota: they wait for one
// another under the administrator's name, not under each beneficiary's.
func TestPostgresStore_OnBehalf_ConcurrentRequestsShareTheAdministratorsQuota(t *testing.T) {
	db, _ := isolatedDB(t) // the dispatches it leaves are not another test's to claim
	store := infrastructure.NewPostgresStore(db, testMetadataKey)
	ctx := context.Background()
	const limit, requests = 2, 12
	for name, save := range map[string]func(context.Context, *domain.Session, int, time.Time) (bool, error){
		"without Workflow": store.SaveIfUnderPendingLimit, "with Workflow": store.SavePendingWithWorkflowOutbox,
	} {
		now := time.Now().UTC().Truncate(time.Microsecond)
		admin := uniqueID("u_admin")
		start, results := make(chan struct{}), make(chan error, requests)
		var saved atomic.Int32
		for i := range requests {
			s := &domain.Session{ID: fmt.Sprintf("%s_%d", admin, i), Status: domain.StatusPendingApproval, Protocol: "ssh", RequesterID: admin,
				OnBehalfOf: fmt.Sprintf("u_holder_%d", i), PrivilegedAccountID: "acc", Justification: "vendor visit", Ticket: "CHG-1",
				ApprovalRequired: true, CreatedAt: now, ExpiresAt: now.Add(10 * time.Minute), DurationMinutes: 30}
			go func() {
				<-start
				ok, err := save(ctx, s, limit, now)
				if ok {
					saved.Add(1)
				}
				results <- err
			}()
		}
		close(start)
		for range requests {
			if err := <-results; err != nil {
				t.Error(err)
			}
		}
		if got := saved.Load(); got != limit {
			t.Errorf("%s: %d requests kept, want %d", name, got, limit)
		}
	}
}
