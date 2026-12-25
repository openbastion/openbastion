package infrastructure_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

func uniqueShadowLeaseID(t *testing.T) string {
	t.Helper()
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		t.Fatalf("generate test Shadow lease id: %v", err)
	}
	return "lease_" + hex.EncodeToString(raw[:])
}

func createShadowFixture(t *testing.T, store *infrastructure.PostgresStore) (*domain.Session, *domain.ShadowRequest) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	session := &domain.Session{
		ID: uniqueID("shadow-session"), Status: domain.StatusActive, Protocol: domain.ShadowProtocolRDP,
		RequesterID: uniqueID("requester"), PrivilegedAccountID: uniqueID("account"),
		Justification: "incident INC-205", CreatedAt: now, ExpiresAt: now.Add(2 * time.Hour),
	}
	if err := store.Save(ctx, session); err != nil {
		t.Fatalf("save target session: %v", err)
	}
	request := &domain.ShadowRequest{
		ID: fmt.Sprintf("shd_%032x", time.Now().UnixNano()), SessionID: session.ID,
		ObserverUserID: uniqueID("observer"), RequesterUserID: session.RequesterID,
		AccountID: session.PrivilegedAccountID, Protocol: session.Protocol,
		Status: domain.ShadowPendingConsent, ConsentMode: domain.ShadowConsentExplicit,
		Justification: "Investigate incident INC-205", TicketReference: "INC-205",
		DurationMinutes: 30, RequestedAt: now, ExpiresAt: session.ExpiresAt, Revision: 1,
	}
	return session, request
}

func TestPostgresShadowStore_LifecycleAndCumulativeBudgetAreBoundToSessionMAC(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db, testMetadataKey)
	ctx := context.Background()
	session, request := createShadowFixture(t, store)
	if err := store.CreateShadowRequest(ctx, request); err != nil {
		t.Fatalf("create Shadow request: %v", err)
	}

	got, budget, err := store.CurrentShadowRequest(ctx, session.ID)
	if err != nil {
		t.Fatalf("read pending request: %v", err)
	}
	if got.Status != domain.ShadowPendingConsent || budget.ConsumedSeconds != 0 || got.ID != request.ID {
		t.Fatalf("unexpected initial Shadow state: request=%+v budget=%+v", got, budget)
	}

	decidedAt := request.RequestedAt.Add(time.Second)
	if changed, err := store.DecideShadowRequest(ctx, session.ID, request.ID, request.RequesterUserID, domain.ShadowDecisionApprove, decidedAt); err != nil || !changed {
		t.Fatalf("approve request: changed=%v err=%v", changed, err)
	}
	if _, err := store.ReserveShadowBudget(ctx, session.ID, request.ID, 1800, decidedAt.Add(time.Second)); err != nil {
		t.Fatalf("reserve 30 minutes: %v", err)
	}
	startedAt := decidedAt.Add(2 * time.Second)
	leaseID := uniqueShadowLeaseID(t)
	if changed, err := store.StartShadowObservation(ctx, session.ID, request.ID, leaseID, startedAt.Add(30*time.Minute), startedAt); err != nil || !changed {
		t.Fatalf("start observation: changed=%v err=%v", changed, err)
	}
	// Recreate the store adapter to model a Broker process restart; the active lease
	// must be rediscovered from PostgreSQL, not from process-local memory.
	restartedStore := infrastructure.NewPostgresStore(db, testMetadataKey)
	got, budget, err = restartedStore.GetShadowRequest(ctx, session.ID, request.ID)
	if err != nil {
		t.Fatalf("read active request after Broker restart: %v", err)
	}
	if got.Status != domain.ShadowActive || got.ObservationExpiresAt == nil || !got.ObservationExpiresAt.Equal(startedAt.Add(30*time.Minute)) || budget.ActiveRequestID != request.ID {
		t.Fatalf("observation deadline or active budget missing: request=%+v budget=%+v", got, budget)
	}
	if got.LeaseID != leaseID {
		t.Fatalf("active lease id was not persisted: %q", got.LeaseID)
	}
	activeLeases, err := restartedStore.ListActiveShadowLeases(ctx, "", "", 10)
	if err != nil || len(activeLeases) != 1 || activeLeases[0].SessionID != session.ID || activeLeases[0].RequestID != request.ID {
		t.Fatalf("active lease discovery: refs=%+v err=%v", activeLeases, err)
	}

	endedAt := startedAt.Add(20 * time.Minute)
	endResult, changed, err := store.EndShadowObservation(ctx, session.ID, request.ID, domain.ShadowEnded, "observer_closed", endedAt)
	if err != nil || !changed {
		t.Fatalf("end observation: changed=%v result=%+v err=%v", changed, endResult, err)
	}
	if endResult.ConsumedSeconds != 1200 || endResult.OverrunSeconds != 0 {
		t.Fatalf("server-measured end result: %+v", endResult)
	}
	retryResult, changed, err := store.EndShadowObservation(ctx, session.ID, request.ID, domain.ShadowEnded, "observer_closed", endedAt.Add(time.Second))
	if err != nil || changed || retryResult != endResult {
		t.Fatalf("idempotent close retry: changed=%v result=%+v err=%v", changed, retryResult, err)
	}
	got, budget, err = store.CurrentShadowRequest(ctx, session.ID)
	if err != nil {
		t.Fatalf("read ended request: %v", err)
	}
	if got.Status != domain.ShadowEnded || got.ConsumedSeconds != 1200 || got.OverrunSeconds != 0 || got.EndReasonCode != "observer_closed" || budget.ConsumedSeconds != 1200 || budget.ReservedSeconds != 0 || budget.ActiveRequestID != "" || budget.RemainingSeconds() != 2400 {
		t.Fatalf("cumulative budget not committed: request=%+v budget=%+v", got, budget)
	}

	// A second request on the same target session inherits the already-consumed 20 minutes.
	second := *request
	second.ID = fmt.Sprintf("shd_%032x", time.Now().UnixNano()+2)
	second.ObserverUserID = uniqueID("observer-second")
	second.Status, second.DurationMinutes = domain.ShadowPendingConsent, 60
	second.RequestedAt, second.ExpiresAt = endedAt.Add(time.Second), session.ExpiresAt
	second.DecidedAt, second.EndedAt, second.ObservationExpiresAt = nil, nil, nil
	second.ConsumedSeconds, second.OverrunSeconds, second.EndReasonCode = 0, 0, ""
	second.Revision = 1
	if err := store.CreateShadowRequest(ctx, &second); err != nil {
		t.Fatalf("create second request: %v", err)
	}
	if changed, err := store.DecideShadowRequest(ctx, session.ID, second.ID, second.RequesterUserID, domain.ShadowDecisionApprove, second.RequestedAt.Add(time.Second)); err != nil || !changed {
		t.Fatalf("approve second request: changed=%v err=%v", changed, err)
	}
	if _, err := store.ReserveShadowBudget(ctx, session.ID, second.ID, 2401, second.RequestedAt.Add(2*time.Second)); !errors.Is(err, domain.ErrShadowBudgetExceeded) {
		t.Fatalf("second request exceeded the aggregate one-hour cap: %v", err)
	}
	reserved, err := store.ReserveShadowBudget(ctx, session.ID, second.ID, 2400, second.RequestedAt.Add(2*time.Second))
	if err != nil || reserved.RemainingSeconds() != 0 {
		t.Fatalf("reserve only the remaining aggregate budget: budget=%+v err=%v", reserved, err)
	}
}

// halfMicrosecond returns t on an even microsecond plus exactly 500ns: Go's Round goes up
// there, PostgreSQL rounds half to even (down). Hosts whose wall clock ticks in 100ns steps,
// such as Hyper-V guests, produce such instants on every tenth reading.
func halfMicrosecond(t time.Time) time.Time {
	t = t.UTC().Truncate(2 * time.Microsecond)
	return t.Add(500 * time.Nanosecond)
}

func TestPostgresShadowStore_LifecycleSurvivesTimestampsBetweenTwoMicroseconds(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db, testMetadataKey)
	ctx := context.Background()
	session, request := createShadowFixture(t, store)
	request.RequestedAt = halfMicrosecond(request.RequestedAt)
	if err := store.CreateShadowRequest(ctx, request); err != nil {
		t.Fatalf("create Shadow request: %v", err)
	}
	if _, _, err := store.CurrentShadowRequest(ctx, session.ID); err != nil {
		t.Fatalf("read request created at a half microsecond: %v", err)
	}
	decidedAt := halfMicrosecond(request.RequestedAt.Add(time.Second))
	if changed, err := store.DecideShadowRequest(ctx, session.ID, request.ID, request.RequesterUserID, domain.ShadowDecisionApprove, decidedAt); err != nil || !changed {
		t.Fatalf("approve request at a half microsecond: changed=%v err=%v", changed, err)
	}
	if _, err := store.ReserveShadowBudget(ctx, session.ID, request.ID, 600, halfMicrosecond(decidedAt.Add(time.Second))); err != nil {
		t.Fatalf("reserve after a half-microsecond decision: %v", err)
	}
	startedAt := halfMicrosecond(decidedAt.Add(2 * time.Second))
	if changed, err := store.StartShadowObservation(ctx, session.ID, request.ID, uniqueShadowLeaseID(t), halfMicrosecond(startedAt.Add(10*time.Minute)), startedAt); err != nil || !changed {
		t.Fatalf("start observation at a half microsecond: changed=%v err=%v", changed, err)
	}
	if _, _, err := store.GetShadowRequest(ctx, session.ID, request.ID); err != nil {
		t.Fatalf("read active request started at a half microsecond: %v", err)
	}
	if _, changed, err := store.EndShadowObservation(ctx, session.ID, request.ID, domain.ShadowRevoked, "requester_revoked", halfMicrosecond(startedAt.Add(time.Minute))); err != nil || !changed {
		t.Fatalf("revoke observation at a half microsecond: changed=%v err=%v", changed, err)
	}
	got, _, err := store.CurrentShadowRequest(ctx, session.ID)
	if err != nil {
		t.Fatalf("read request revoked at a half microsecond: %v", err)
	}
	if got.Status != domain.ShadowRevoked {
		t.Fatalf("status = %q, want %q", got.Status, domain.ShadowRevoked)
	}
}

func TestPostgresShadowStore_TamperedProjectionFailsClosed(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db, testMetadataKey)
	ctx := context.Background()
	session, request := createShadowFixture(t, store)
	if err := store.CreateShadowRequest(ctx, request); err != nil {
		t.Fatalf("create Shadow request: %v", err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE session_shadow_requests SET justification=$1 WHERE id=$2`, "Tampered but still valid justification", request.ID); err != nil {
		t.Fatalf("tamper request projection: %v", err)
	}
	if _, _, err := store.CurrentShadowRequest(ctx, session.ID); !errors.Is(err, domain.ErrMetadataIntegrity) {
		t.Fatalf("tampered request projection error = %v, want ErrMetadataIntegrity", err)
	}
}

func TestPostgresShadowStore_TamperedBudgetFailsClosed(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db, testMetadataKey)
	ctx := context.Background()
	session, request := createShadowFixture(t, store)
	if err := store.CreateShadowRequest(ctx, request); err != nil {
		t.Fatalf("create Shadow request: %v", err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE session_shadow_budgets SET consumed_seconds=1 WHERE session_id=$1`, session.ID); err != nil {
		t.Fatalf("tamper budget projection: %v", err)
	}
	if _, _, err := store.CurrentShadowRequest(ctx, session.ID); !errors.Is(err, domain.ErrMetadataIntegrity) {
		t.Fatalf("tampered budget projection error = %v, want ErrMetadataIntegrity", err)
	}
}

func TestPostgresShadowStore_ConcurrentRequestsAndReservationsAreSerialized(t *testing.T) {
	db := testDB(t)
	first := infrastructure.NewPostgresStore(db, testMetadataKey)
	second := infrastructure.NewPostgresStore(db, testMetadataKey)
	ctx := context.Background()
	session, request := createShadowFixture(t, first)

	other := *request
	other.ID = fmt.Sprintf("shd_%032x", time.Now().UnixNano()+1)
	other.ObserverUserID = uniqueID("observer-racer")
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, candidate := range []*domain.ShadowRequest{request, &other} {
		store := first
		if candidate == &other {
			store = second
		}
		wg.Add(1)
		go func(store *infrastructure.PostgresStore, candidate *domain.ShadowRequest) {
			defer wg.Done()
			results <- store.CreateShadowRequest(ctx, candidate)
		}(store, candidate)
	}
	wg.Wait()
	close(results)
	successes, conflicts := 0, 0
	for err := range results {
		if err == nil {
			successes++
			continue
		}
		if errors.Is(err, domain.ErrConflict) {
			conflicts++
			continue
		}
		t.Fatalf("concurrent create: %v", err)
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("concurrent create successes=%d conflicts=%d", successes, conflicts)
	}
	current, _, err := first.CurrentShadowRequest(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if changed, err := first.DecideShadowRequest(ctx, session.ID, current.ID, current.RequesterUserID, domain.ShadowDecisionApprove, current.RequestedAt.Add(time.Second)); err != nil || !changed {
		t.Fatalf("approve current: changed=%v err=%v", changed, err)
	}
	var reserveWG sync.WaitGroup
	reserveResults := make(chan error, 2)
	for _, store := range []*infrastructure.PostgresStore{first, second} {
		reserveWG.Add(1)
		go func(store *infrastructure.PostgresStore) {
			defer reserveWG.Done()
			_, err := store.ReserveShadowBudget(ctx, session.ID, current.ID, 1800, current.RequestedAt.Add(2*time.Second))
			reserveResults <- err
		}(store)
	}
	reserveWG.Wait()
	close(reserveResults)
	successes, conflicts = 0, 0
	for err := range reserveResults {
		if err == nil {
			successes++
			continue
		}
		if errors.Is(err, domain.ErrShadowConflict) || errors.Is(err, domain.ErrConflict) {
			conflicts++
			continue
		}
		t.Fatalf("concurrent reservation: %v", err)
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("concurrent reservation successes=%d conflicts=%d", successes, conflicts)
	}
}

// nothingOwed empties the outbox: what comes next is all it holds.
func nothingOwed(t *testing.T, db *sql.DB) {
	t.Helper()
	if _, err := db.Exec(`DELETE FROM session_shadow_audit_outbox`); err != nil {
		t.Fatal(err)
	}
}

func TestPostgresShadowAuditOutbox_EndAndAuditObligationCommitAtomically(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db, testMetadataKey)
	ctx := context.Background()
	session, request := createShadowFixture(t, store)
	if err := store.CreateShadowRequest(ctx, request); err != nil {
		t.Fatal(err)
	}
	decidedAt := request.RequestedAt.Add(time.Second)
	if changed, err := store.DecideShadowRequest(ctx, session.ID, request.ID, request.RequesterUserID, domain.ShadowDecisionApprove, decidedAt); err != nil || !changed {
		t.Fatalf("approve: %v %v", changed, err)
	}
	if _, err := store.ReserveShadowBudget(ctx, session.ID, request.ID, 1800, decidedAt.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	startedAt := decidedAt.Add(2 * time.Second)
	if changed, err := store.StartShadowObservation(ctx, session.ID, request.ID, uniqueShadowLeaseID(t), startedAt.Add(30*time.Minute), startedAt); err != nil || !changed {
		t.Fatalf("start: %v %v", changed, err)
	}
	nothingOwed(t, db)
	endedAt := startedAt.Add(17 * time.Minute)
	eventID := uniqueID("shadow-audit-event")
	result, changed, err := store.EndShadowObservationWithAudit(ctx, session.ID, request.ID, request.RequesterUserID, domain.ShadowRevoked, "requester_revoked", endedAt, eventID)
	if err != nil || !changed || result.ConsumedSeconds != 1020 {
		t.Fatalf("end with outbox: result=%+v changed=%v err=%v", result, changed, err)
	}
	var action, actor, resource string
	var details []byte
	if err := db.QueryRowContext(ctx, `SELECT action,actor_id,resource_id,details FROM session_shadow_audit_outbox WHERE event_id=$1`, eventID).Scan(&action, &actor, &resource, &details); err != nil {
		t.Fatalf("outbox row missing after end: %v", err)
	}
	if action != "session.shadow_ended" || actor != request.RequesterUserID || resource != session.ID || !strings.Contains(string(details), "1020") {
		t.Fatalf("wrong durable audit event: %s %s %s %s", action, actor, resource, details)
	}

	now := time.Now().UTC()
	claimed, err := store.ClaimShadowAuditEvents(ctx, now, 30*time.Second, 10)
	if err != nil || len(claimed) != 1 || claimed[0].LeaseToken == "" || claimed[0].Attempts != 1 {
		t.Fatalf("claim: %+v %v", claimed, err)
	}
	retryAt := now.Add(time.Minute)
	if err := store.RetryShadowAuditEvent(ctx, claimed[0].ID, claimed[0].LeaseToken, retryAt); err != nil {
		t.Fatal(err)
	}
	if pending, err := store.ClaimShadowAuditEvents(ctx, now, 30*time.Second, 10); err != nil || len(pending) != 0 {
		t.Fatalf("retried event was claimed before due time: %+v %v", pending, err)
	}
	reclaimed, err := store.ClaimShadowAuditEvents(ctx, retryAt.Add(time.Second), 30*time.Second, 10)
	if err != nil || len(reclaimed) != 1 || reclaimed[0].Attempts != 2 || reclaimed[0].LeaseToken == claimed[0].LeaseToken {
		t.Fatalf("reclaim after backoff: %+v %v", reclaimed, err)
	}
	if err := store.CompleteShadowAuditEvent(ctx, reclaimed[0].ID, reclaimed[0].LeaseToken); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM session_shadow_audit_outbox WHERE event_id=$1`, eventID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("completed outbox rows=%d err=%v", count, err)
	}

	// A duplicate event ID makes the whole end transaction fail; state cannot commit without
	// its durable audit obligation.
	duplicateEventID := uniqueID("shadow-audit-duplicate")
	if _, err := db.ExecContext(ctx, `INSERT INTO session_shadow_audit_outbox (event_id,actor_id,action,resource_type,resource_id,details,success,due_at) VALUES ($1,$2,$3,$4,$5,'{}'::jsonb,TRUE,now() + interval '1 day')`, duplicateEventID, "observer", "session.shadow_ended", "session", "retained-event"); err != nil {
		t.Fatal(err)
	}
	session2, request2 := createShadowFixture(t, store)
	if err := store.CreateShadowRequest(ctx, request2); err != nil {
		t.Fatal(err)
	}
	if changed, err := store.DecideShadowRequest(ctx, session2.ID, request2.ID, request2.RequesterUserID, domain.ShadowDecisionApprove, request2.RequestedAt.Add(time.Second)); err != nil || !changed {
		t.Fatalf("approve second: %v %v", changed, err)
	}
	if _, err := store.ReserveShadowBudget(ctx, session2.ID, request2.ID, 1800, request2.RequestedAt.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if changed, err := store.StartShadowObservation(ctx, session2.ID, request2.ID, uniqueShadowLeaseID(t), request2.RequestedAt.Add(3*time.Second+time.Minute), request2.RequestedAt.Add(3*time.Second)); err != nil || !changed {
		t.Fatalf("start second: %v %v", changed, err)
	}
	if _, _, err := store.EndShadowObservationWithAudit(ctx, session2.ID, request2.ID, request2.ObserverUserID, domain.ShadowEnded, "observer_closed", request2.RequestedAt.Add(4*time.Second), duplicateEventID); err == nil {
		t.Fatal("duplicate outbox id unexpectedly committed")
	}
	current, _, err := store.GetShadowRequest(ctx, session2.ID, request2.ID)
	if err != nil || current.Status != domain.ShadowActive {
		t.Fatalf("end state committed without outbox: request=%+v err=%v", current, err)
	}
}

func TestPostgresShadowStore_ListsOnlyActiveObservationsPastTheirBrokerDeadline(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db, testMetadataKey)
	ctx := context.Background()
	session, request := createShadowFixture(t, store)
	if err := store.CreateShadowRequest(ctx, request); err != nil {
		t.Fatal(err)
	}
	decided := request.RequestedAt.Add(time.Second)
	if changed, err := store.DecideShadowRequest(ctx, session.ID, request.ID, request.RequesterUserID, domain.ShadowDecisionApprove, decided); err != nil || !changed {
		t.Fatalf("approve: %v %v", changed, err)
	}
	if _, err := store.ReserveShadowBudget(ctx, session.ID, request.ID, 60, decided.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	started := decided.Add(2 * time.Second)
	if changed, err := store.StartShadowObservation(ctx, session.ID, request.ID, uniqueShadowLeaseID(t), started.Add(time.Minute), started); err != nil || !changed {
		t.Fatalf("start: %v %v", changed, err)
	}
	deadline := started.Add(time.Minute)
	want := domain.ShadowObservationRef{SessionID: session.ID, RequestID: request.ID}
	containsWant := func(refs []domain.ShadowObservationRef) bool {
		for _, ref := range refs {
			if ref == want {
				return true
			}
		}
		return false
	}
	due, err := store.ListDueShadowObservations(ctx, deadline.Add(-time.Millisecond), 50)
	if err != nil || containsWant(due) {
		t.Fatalf("observation expired early: %+v %v", due, err)
	}
	due, err = store.ListDueShadowObservations(ctx, deadline, 50)
	if err != nil || !containsWant(due) {
		t.Fatalf("due observation missing: %+v %v", due, err)
	}
}

func TestPostgresShadowStore_NotificationOnlyRequiresPersistedBannerAcknowledgement(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db, testMetadataKey)
	ctx := context.Background()
	session, request := createShadowFixture(t, store)
	request.Status, request.ConsentMode = domain.ShadowNotificationRequired, domain.ShadowConsentNotificationOnly
	if err := store.CreateShadowRequest(ctx, request); err != nil {
		t.Fatal(err)
	}
	ackAt := request.RequestedAt.Add(time.Second)
	changed, err := store.MarkShadowNotificationDelivered(ctx, session.ID, request.ID, ackAt)
	if err != nil || !changed {
		t.Fatalf("mark banner acknowledgement changed=%v err=%v", changed, err)
	}
	got, _, err := store.GetShadowRequest(ctx, session.ID, request.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != domain.ShadowApproved || got.DecidedAt == nil || !got.DecidedAt.Equal(ackAt) {
		t.Fatalf("notification acknowledgement not persisted: %+v", got)
	}
	if changed, err := store.MarkShadowNotificationDelivered(ctx, session.ID, request.ID, ackAt.Add(time.Second)); err != nil || changed {
		t.Fatalf("duplicate banner acknowledgement changed=%v err=%v", changed, err)
	}
}

// A Broker may stop after claiming an audit obligation but before the Audit Service
// accepts it. The next process must reclaim the same durable event after the lease,
// rather than losing it or acknowledging the Shadow transition twice.
func TestPostgresShadowAuditOutbox_ClaimedEventIsRecoveredAfterBrokerRestart(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db, testMetadataKey)
	ctx := context.Background()
	session, request := createShadowFixture(t, store)
	if err := store.CreateShadowRequest(ctx, request); err != nil {
		t.Fatal(err)
	}
	decidedAt := request.RequestedAt.Add(time.Second)
	if changed, err := store.DecideShadowRequest(ctx, session.ID, request.ID, request.RequesterUserID, domain.ShadowDecisionApprove, decidedAt); err != nil || !changed {
		t.Fatalf("approve: changed=%v err=%v", changed, err)
	}
	if _, err := store.ReserveShadowBudget(ctx, session.ID, request.ID, 1800, decidedAt.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	startedAt := decidedAt.Add(2 * time.Second)
	if changed, err := store.StartShadowObservation(ctx, session.ID, request.ID, uniqueShadowLeaseID(t), startedAt.Add(30*time.Minute), startedAt); err != nil || !changed {
		t.Fatalf("start: changed=%v err=%v", changed, err)
	}
	nothingOwed(t, db)
	eventID := uniqueID("shadow-audit-restart")
	if _, changed, err := store.EndShadowObservationWithAudit(ctx, session.ID, request.ID, request.RequesterUserID, domain.ShadowRevoked, "requester_revoked", startedAt.Add(time.Minute), eventID); err != nil || !changed {
		t.Fatalf("end with durable audit obligation: changed=%v err=%v", changed, err)
	}

	claimedAt := time.Now().UTC()
	firstClaim, err := store.ClaimShadowAuditEvents(ctx, claimedAt, 2*time.Second, 10)
	if err != nil || len(firstClaim) != 1 || firstClaim[0].ID != eventID || firstClaim[0].LeaseToken == "" {
		t.Fatalf("first Broker claim: events=%+v err=%v", firstClaim, err)
	}
	// Deliberately do not complete or retry: this models process termination after
	// the remote call's outcome became unknown. A new Store adapter represents restart.
	restartedStore := infrastructure.NewPostgresStore(db, testMetadataKey)
	recovered, err := restartedStore.ClaimShadowAuditEvents(ctx, claimedAt.Add(3*time.Second), 2*time.Second, 10)
	if err != nil || len(recovered) != 1 {
		t.Fatalf("restarted Broker did not recover expired claim: events=%+v err=%v", recovered, err)
	}
	if recovered[0].ID != eventID || recovered[0].LeaseToken == firstClaim[0].LeaseToken || recovered[0].Attempts != firstClaim[0].Attempts+1 {
		t.Fatalf("recovered event lost identity or fencing: first=%+v recovered=%+v", firstClaim[0], recovered[0])
	}
	if err := store.CompleteShadowAuditEvent(ctx, firstClaim[0].ID, firstClaim[0].LeaseToken); err != nil {
		t.Fatalf("stale Broker completion should be a harmless no-op: %v", err)
	}
	var stillPending int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM session_shadow_audit_outbox WHERE event_id=$1`, eventID).Scan(&stillPending); err != nil || stillPending != 1 {
		t.Fatalf("stale fencing token removed recovered obligation: count=%d err=%v", stillPending, err)
	}
	if err := restartedStore.CompleteShadowAuditEvent(ctx, recovered[0].ID, recovered[0].LeaseToken); err != nil {
		t.Fatalf("complete recovered event: %v", err)
	}
	var remaining int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM session_shadow_audit_outbox WHERE event_id=$1`, eventID).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("recovered event remains pending: count=%d err=%v", remaining, err)
	}
}
