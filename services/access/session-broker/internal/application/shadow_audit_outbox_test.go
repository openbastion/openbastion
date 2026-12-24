package application_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

type shadowAuditOutboxStub struct {
	events    []domain.ShadowAuditOutboxEvent
	completed []string
	retried   []time.Time
	claimErr  error
}

func (s *shadowAuditOutboxStub) EndShadowObservationWithAudit(context.Context, string, string, string, string, string, time.Time, string) (domain.ShadowEndResult, bool, error) {
	return domain.ShadowEndResult{}, false, errors.New("not used")
}
func (s *shadowAuditOutboxStub) ListDueShadowObservations(context.Context, time.Time, int) ([]domain.ShadowObservationRef, error) {
	return nil, nil
}
func (s *shadowAuditOutboxStub) ClaimShadowAuditEvents(_ context.Context, now time.Time, lease time.Duration, limit int) ([]domain.ShadowAuditOutboxEvent, error) {
	if s.claimErr != nil {
		return nil, s.claimErr
	}
	out := append([]domain.ShadowAuditOutboxEvent(nil), s.events...)
	for i := range out {
		until := now.Add(lease)
		out[i].LeaseUntil = &until
		out[i].LeaseToken = "lease-token"
		out[i].Attempts++
	}
	return out, nil
}
func (s *shadowAuditOutboxStub) CompleteShadowAuditEvent(_ context.Context, id, token string) error {
	s.completed = append(s.completed, id)
	return nil
}
func (s *shadowAuditOutboxStub) RetryShadowAuditEvent(_ context.Context, id, token string, due time.Time) error {
	s.retried = append(s.retried, due)
	return nil
}

func TestShadowAuditOutboxDispatcher_DeliversAndCompletesWithCorrelation(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	store := &shadowAuditOutboxStub{events: []domain.ShadowAuditOutboxEvent{{ID: "shadow-event-1", ActorID: "observer", Action: "session.shadow_ended", ResourceType: "session", ResourceID: "session-1", Details: map[string]string{"reason_code": "observer_closed"}, Success: true}}}
	audit := &fakeAudit{}
	d := application.NewShadowAuditOutboxDispatcher(store, infrastructure.NewInMemoryStore(), audit).WithClock(func() time.Time { return now })
	if err := d.Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(audit.events) != 1 || audit.events[0] != "session.shadow_ended" || len(store.completed) != 1 || store.completed[0] != "shadow-event-1" {
		t.Fatalf("delivery not completed: audit=%v completed=%v", audit.events, store.completed)
	}
	if audit.details["session.shadow_ended"]["outbox_event_id"] != "shadow-event-1" {
		t.Fatalf("missing idempotency correlation: %+v", audit.details)
	}
}

func TestShadowAuditOutboxDispatcher_RetriesAuditFailureWithBackoff(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	store := &shadowAuditOutboxStub{events: []domain.ShadowAuditOutboxEvent{{ID: "shadow-event-2", ActorID: "observer", Action: "session.shadow_ended", ResourceType: "session", ResourceID: "session-2", Success: true}}}
	audit := &fakeAudit{failing: true}
	d := application.NewShadowAuditOutboxDispatcher(store, infrastructure.NewInMemoryStore(), audit).WithClock(func() time.Time { return now })
	if err := d.Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(store.retried) != 1 || !store.retried[0].Equal(now.Add(2*time.Second)) || len(store.completed) != 0 {
		t.Fatalf("audit failure was not retried: %+v", store)
	}
}

// The end of an observation is written from the outbox, away from the services that name both
// identities of a session opened for somebody else (ADR-0207 §11).
func TestShadowAuditOutboxDispatcher_NamesBothIdentities(t *testing.T) {
	ctx, now := context.Background(), time.Now()
	sessions, audit := infrastructure.NewInMemoryStore(), &fakeAudit{}
	if err := sessions.Save(ctx, &domain.Session{ID: "session-3", Status: domain.StatusActive, RequesterID: launcher, OnBehalfOf: beneficiary, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	store := &shadowAuditOutboxStub{events: []domain.ShadowAuditOutboxEvent{{ID: "shadow-event-3", ActorID: "observer", Action: "session.shadow_ended", ResourceType: "session", ResourceID: "session-3", Success: true}}}
	if err := application.NewShadowAuditOutboxDispatcher(store, sessions, audit).Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if d := audit.details["session.shadow_ended"]; d["requested_by"] != launcher || d["on_behalf_of"] != beneficiary {
		t.Fatalf("the event names %v", d)
	}
}
