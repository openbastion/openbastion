package application_test

import (
	"context"
	"errors"
	"slices"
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
func (s *shadowAuditOutboxStub) ClaimSessionAuditEvents(ctx context.Context, _ string, now time.Time, lease time.Duration) ([]domain.ShadowAuditOutboxEvent, int, error) {
	out, err := s.ClaimShadowAuditEvents(ctx, now, lease, len(s.events))
	return out, 0, err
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

// owedAudit is the outbox of the repository stubs: what is owed stays until it is written.
type owedAudit struct {
	domain.ShadowAuditOutboxRepository
	owed      []domain.ShadowAuditOutboxEvent
	elsewhere int // how many more another Broker is writing
	claimErr  error
}

func (o *owedAudit) ClaimSessionAuditEvents(context.Context, string, time.Time, time.Duration) ([]domain.ShadowAuditOutboxEvent, int, error) {
	return append([]domain.ShadowAuditOutboxEvent(nil), o.owed...), o.elsewhere, o.claimErr
}
func (o *owedAudit) CompleteShadowAuditEvent(ctx context.Context, id, _ string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	o.owed = slices.DeleteFunc(o.owed, func(e domain.ShadowAuditOutboxEvent) bool { return e.ID == id })
	return nil
}
func (o *owedAudit) RetryShadowAuditEvent(ctx context.Context, _, _ string, _ time.Time) error {
	return ctx.Err()
}

// leavingAudit writes the event, then whoever waited for it is gone.
type leavingAudit struct {
	*fakeAudit
	leave context.CancelFunc
}

func (l leavingAudit) EmitEventWithDetails(ctx context.Context, actor, action, kind, id string, details map[string]string, ok bool) error {
	defer l.leave()
	return l.fakeAudit.EmitEventWithDetails(ctx, actor, action, kind, id, details, ok)
}

// An administrator who leaves while the approval is being written does not have it written twice.
func TestTakeoverService_AnApprovalWrittenForSomebodyWhoLeavesIsNotOwedAnyMore(t *testing.T) {
	now := time.Now().UTC()
	repo := &takeoverRepositoryStub{request: approvedTakeover(now)}
	repo.owed = []domain.ShadowAuditOutboxEvent{repo.request.AnsweredEvent("session.takeover_decided", nil)}
	ctx, leave := context.WithCancel(context.Background())
	audit := leavingAudit{&fakeAudit{}, leave}
	svc := application.NewTakeoverService(takeoverSessions(t, now), repo, shadowPolicyStub{policy: domain.ShadowPolicy{Enabled: true, ConsentRequired: true, DefaultDurationMinutes: 5, TakeoverMaxMinutes: 15}}, &fakeAuthz{allowed: true}, &fakeMFAActionClient{}, audit).
		WithProxy(&takeoverProxyStub{prepareErr: errors.New("gone")}).WithClock(func() time.Time { return now })
	_, _ = svc.StartTakeover(ctx, "admin", nil, "sess-takeover", repo.request.ID)
	if len(audit.events) != 1 || len(repo.owed) != 0 {
		t.Fatalf("written %v, still owed %+v", audit.events, repo.owed)
	}
}

// What the journal does not hold yet opens nothing: neither the proxy nor the budget is touched.
func TestStart_WaitsForTheJournalToHoldWhatItIsOwed(t *testing.T) {
	now := time.Now().UTC()
	for name, c := range map[string]struct {
		owes      bool
		elsewhere int
		claimErr  error
		failing   bool
		opens     bool
	}{
		"owed, then written":                      {owes: true, opens: true},
		"the journal does not answer":             {owes: true, failing: true},
		"another Broker is writing it, and hangs": {elsewhere: 1},
		"what is owed cannot be read":             {claimErr: errors.New("database down")},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			policy := shadowPolicyStub{policy: domain.ShadowPolicy{Enabled: true, ConsentRequired: true, DefaultDurationMinutes: 30, TakeoverMaxMinutes: 15}}
			sessions, clock := takeoverSessions(t, now), func() time.Time { return now }
			check := func(kind string, err error, armed bool, events []string, answered string) {
				t.Helper()
				if !c.opens {
					if !errors.Is(err, domain.ErrUnavailable) || armed || len(events) != 0 {
						t.Errorf("%s: %v, proxy armed %v, written %v", kind, err, armed, events)
					}
					return
				}
				if err != nil || len(events) != 2 || events[0] != answered {
					t.Errorf("%s: %v, written %v, want %s first", kind, err, events, answered)
				}
			}

			request := approvedTakeover(now)
			audit := &fakeAudit{failing: c.failing}
			takeovers := &takeoverRepositoryStub{request: request}
			takeovers.elsewhere, takeovers.claimErr = c.elsewhere, c.claimErr
			if c.owes {
				takeovers.owed = []domain.ShadowAuditOutboxEvent{request.AnsweredEvent("session.takeover_decided", nil)}
			}
			lease := &takeoverProxyStub{audit: audit, expires: now.Add(application.TakeoverProxyTicketTTL)}
			_, err := application.NewTakeoverService(sessions, takeovers, policy, &fakeAuthz{allowed: true}, &fakeMFAActionClient{}, audit).
				WithProxy(lease).WithClock(clock).StartTakeover(ctx, "admin", nil, "sess-takeover", request.ID)
			check("takeover", err, lease.prepared, audit.events, "session.takeover_decided")

			seen := &domain.ShadowRequest{ID: "shd_0123456789abcdef0123456789abcdef", SessionID: "sess-takeover", ObserverUserID: "observer", RequesterUserID: "requester",
				AccountID: "account-1", Protocol: "rdp", Status: domain.ShadowApproved, ConsentMode: domain.ShadowConsentExplicit, Justification: "Investigate INC-42",
				TicketReference: "INC-42", DurationMinutes: 5, RequestedAt: now.Add(-time.Minute), ExpiresAt: now.Add(30 * time.Minute), Revision: 2}
			audit = &fakeAudit{failing: c.failing}
			shadows := &shadowRepositoryStub{current: seen}
			shadows.elsewhere, shadows.claimErr = c.elsewhere, c.claimErr
			if c.owes {
				shadows.owed = []domain.ShadowAuditOutboxEvent{seen.AnsweredEvent("session.shadow_decision", nil)}
			}
			ctx2, cancel2 := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel2()
			screen := &shadowProxyStub{ticket: "ticket", endpoint: "rdp-vnc-proxy:8090", expires: now.Add(application.ShadowProxyTicketTTL)}
			_, err = application.NewShadowService(sessions, shadows, policy, &fakeAuthz{allowed: true}, &fakeMFAActionClient{}, audit).
				WithProxy(screen).WithClock(clock).StartObservation(ctx2, "observer", []string{"auditor"}, "sess-takeover")
			check("observation", err, screen.establishCalls != 0 || shadows.budget != nil && !c.opens, audit.events, "session.shadow_decision")
		})
	}
}
