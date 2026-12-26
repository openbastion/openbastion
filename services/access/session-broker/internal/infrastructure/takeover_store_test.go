package infrastructure_test

// ADR-0206 against a real PostgreSQL: the takeover's row and its projection signed in the session
// (ADR-0116), shared by two Brokers. Skipped without TEST_DATABASE_URL.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

var takeoverIDs atomic.Uint64

func uniqueTakeoverID() string {
	return fmt.Sprintf("tak_%016x%016x", time.Now().UnixNano(), takeoverIDs.Add(1))
}

// takeoverFixture is an open session and a request of its takeover, at now.
func takeoverFixture(t *testing.T, store *infrastructure.PostgresStore, now time.Time) *domain.TakeoverRequest {
	t.Helper()
	sess := attestedSession(t, store, domain.StatusActive)
	request := &domain.TakeoverRequest{
		ID: uniqueTakeoverID(), SessionID: sess.ID, AdminUserID: "admin", RequesterUserID: sess.Holder(), AccountID: sess.PrivilegedAccountID,
		Protocol: "rdp", Mode: domain.TakeoverModeShared, Status: domain.TakeoverPendingConsent, ConsentMode: domain.TakeoverConsentExplicit,
		Justification: "helping the holder", TicketReference: "INC-206", DurationMinutes: 5, RequestedAt: now, ExpiresAt: sess.ExpiresAt, Revision: 1,
	}
	if err := store.CreateTakeoverRequest(context.Background(), request); err != nil {
		t.Fatalf("create: %v", err)
	}
	return request
}

// PostgreSQL rounds to the microsecond and the signed projection cuts to it: a time in the upper
// half of a microsecond must not make a takeover nobody touched look forged.
func TestPostgresTakeoverStore_LifecycleSurvivesTimestampsBetweenTwoMicroseconds(t *testing.T) {
	store := infrastructure.NewPostgresStore(testDB(t), testMetadataKey)
	ctx := context.Background()
	for _, past := range []time.Duration{500 * time.Nanosecond, 700 * time.Nanosecond} {
		t.Run(past.String(), func(t *testing.T) {
			at := time.Now().UTC().Truncate(2 * time.Microsecond).Add(past)
			request := takeoverFixture(t, store, at)
			readable := func(after string) {
				t.Helper()
				if _, err := store.GetTakeoverRequest(ctx, request.SessionID, request.ID); err != nil {
					t.Fatalf("after the %s: %v", after, err)
				}
			}
			readable("request")
			if ok, err := store.DecideTakeoverRequest(ctx, request.SessionID, request.ID, request.RequesterUserID, domain.TakeoverDecisionApprove, at.Add(time.Millisecond)); !ok || err != nil {
				t.Fatalf("decide: %v %v", ok, err)
			}
			readable("consent")
			if ok, err := store.StartTakeover(ctx, request.SessionID, request.ID, uniqueShadowLeaseID(t), at.Add(time.Minute), at.Add(2*time.Millisecond)); !ok || err != nil {
				t.Fatalf("start: %v %v", ok, err)
			}
			readable("start")
			if _, ok, err := store.EndTakeover(ctx, request.SessionID, request.ID, domain.TakeoverEnd{Status: domain.TakeoverRevoked, ReasonCode: "admin_disconnected", ActorID: "system:rdp-vnc-proxy", At: at.Add(3 * time.Millisecond)}); !ok || err != nil {
				t.Fatalf("end: %v %v", ok, err)
			}
			readable("end")
		})
	}
}

// Two Brokers, one database: of two requests, two starts, two ends, one counts.
func TestPostgresTakeoverStore_TwoBrokersDoEachStepOnce(t *testing.T) {
	db := testDB(t)
	brokers := []*infrastructure.PostgresStore{infrastructure.NewPostgresStore(db, testMetadataKey), infrastructure.NewPostgresStore(db, testMetadataKey)}
	ctx := context.Background()
	now := time.Now().UTC()
	once := func(step string, do func(store *infrastructure.PostgresStore, i int) (bool, error)) {
		t.Helper()
		var wg sync.WaitGroup
		var mu sync.Mutex
		won := 0
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ok, err := do(brokers[i%2], i)
				if err != nil && !errors.Is(err, domain.ErrConflict) && !errors.Is(err, domain.ErrTakeoverConflict) {
					t.Errorf("%s: %v", step, err)
				}
				if ok && err == nil {
					mu.Lock()
					won++
					mu.Unlock()
				}
			}()
		}
		wg.Wait()
		if won != 1 {
			t.Fatalf("%s: %d done, want 1", step, won)
		}
	}
	request := takeoverFixture(t, brokers[0], now)
	second := *request
	second.ID = uniqueTakeoverID()
	if err := brokers[1].CreateTakeoverRequest(ctx, &second); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a second request of the same session: %v", err)
	}
	once("consent", func(s *infrastructure.PostgresStore, _ int) (bool, error) {
		return s.DecideTakeoverRequest(ctx, request.SessionID, request.ID, request.RequesterUserID, domain.TakeoverDecisionApprove, now.Add(time.Millisecond))
	})
	leases := make([]string, 8)
	for i := range leases {
		leases[i] = uniqueShadowLeaseID(t)
	}
	once("start", func(s *infrastructure.PostgresStore, i int) (bool, error) {
		return s.StartTakeover(ctx, request.SessionID, request.ID, leases[i], now.Add(time.Minute), now.Add(2*time.Millisecond))
	})
	once("end", func(s *infrastructure.PostgresStore, _ int) (bool, error) {
		_, changed, err := s.EndTakeover(ctx, request.SessionID, request.ID, domain.TakeoverEnd{Status: domain.TakeoverExpired, ReasonCode: "lease_expired", ActorID: "system:rdp-vnc-proxy", At: now.Add(3 * time.Millisecond)})
		return changed, err
	})
}

// What a role that may write the table changes in a takeover makes it unusable (ADR-0116).
func TestPostgresTakeoverStore_ASQLWriteToATakeoverIsSeen(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db, testMetadataKey)
	ctx := context.Background()
	for name, set := range map[string]string{
		"consent": "status = 'approved', decided_at = requested_at", "administrator": "admin_user_id = 'mallory'",
		"mode": "mode = 'exclusive'", "duration": "duration_minutes = 15", "justification": "justification = 'nothing to see here'",
		"ticket": "ticket_reference = 'INC-666'", "expiry": "expires_at = expires_at + interval '1 minute'", "revision": "revision = revision + 1",
	} {
		t.Run(name, func(t *testing.T) {
			request := takeoverFixture(t, store, time.Now().UTC())
			if _, err := db.ExecContext(ctx, `UPDATE session_takeover_requests SET `+set+` WHERE id = $1`, request.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := store.GetTakeoverRequest(ctx, request.SessionID, request.ID); !errors.Is(err, domain.ErrMetadataIntegrity) {
				t.Errorf("read: %v", err)
			}
			if _, err := store.StartTakeover(ctx, request.SessionID, request.ID, uniqueShadowLeaseID(t), time.Now().Add(time.Minute), time.Now()); !errors.Is(err, domain.ErrMetadataIntegrity) {
				t.Errorf("start: %v", err)
			}
		})
	}
}

// A Broker that starts finds the takeovers another left past their end, and a forged one does not
// hide the others.
func TestPostgresTakeoverStore_ARestartedBrokerFindsWhatIsDue(t *testing.T) {
	db, _ := isolatedDB(t)
	store := infrastructure.NewPostgresStore(db, testMetadataKey)
	ctx := context.Background()
	now := time.Now().UTC()
	start := func(deadline time.Duration) *domain.TakeoverRequest {
		request := takeoverFixture(t, store, now)
		if _, err := store.DecideTakeoverRequest(ctx, request.SessionID, request.ID, request.RequesterUserID, domain.TakeoverDecisionApprove, now.Add(time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		if _, err := store.StartTakeover(ctx, request.SessionID, request.ID, uniqueShadowLeaseID(t), now.Add(deadline), now.Add(2*time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		return request
	}
	forged, due, open := start(30*time.Second), start(40*time.Second), start(4*time.Minute)
	if _, err := db.ExecContext(ctx, `UPDATE session_takeover_requests SET admin_user_id = 'mallory' WHERE id = $1`, forged.ID); err != nil {
		t.Fatal(err)
	}
	restarted := infrastructure.NewPostgresStore(db, testMetadataKey)
	found, err := restarted.ListDueTakeovers(ctx, now.Add(time.Minute), 100)
	if len(found) != 1 || found[0].ID != due.ID {
		t.Fatalf("due: %+v (%v), want %s alone, not %s nor %s", found, err, due.ID, forged.ID, open.ID)
	}
	if err == nil || !strings.Contains(err.Error(), forged.ID) {
		t.Fatalf("the unreadable takeover is not said: %v", err)
	}
}
