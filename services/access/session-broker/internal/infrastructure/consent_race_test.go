package infrastructure_test

// ADR-0205, ADR-0206: what the requester answers is in the journal once, as the row holds it, and
// nothing starts before the journal holds it. Real PostgreSQL; skipped without TEST_DATABASE_URL.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/accesscontext"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

// notifyingPolicy opens a screen to somebody else on a banner alone, or on the requester's consent.
type notifyingPolicy struct{ consent bool }

func (p notifyingPolicy) GetShadowPolicy(context.Context, string) (domain.ShadowPolicy, error) {
	return domain.ShadowPolicy{Enabled: true, ConsentRequired: p.consent, DefaultDurationMinutes: 5, TakeoverMaxMinutes: 5}, nil
}

// meetingShadowReads is meetingReads for an observation.
type meetingShadowReads struct {
	domain.ShadowRepository
	meet *meeting
}

func (r *meetingShadowReads) GetShadowRequest(ctx context.Context, sessionID, requestID string) (*domain.ShadowRequest, *domain.ShadowBudget, error) {
	defer r.meet.wait()
	return r.ShadowRepository.GetShadowRequest(ctx, sessionID, requestID)
}

// asked is a request that waits for its requester, of either kind.
type asked struct{ session, id, requester, observer, protocol string }

func askTakeover(t *testing.T, store *infrastructure.PostgresStore, notify bool) asked {
	t.Helper()
	sess := attestedSession(t, store, domain.StatusActive)
	r := &domain.TakeoverRequest{
		ID: uniqueTakeoverID(), SessionID: sess.ID, AdminUserID: "admin", RequesterUserID: sess.Holder(), AccountID: sess.PrivilegedAccountID,
		Protocol: sess.Protocol, Mode: domain.TakeoverModeShared, Status: domain.TakeoverPendingConsent, ConsentMode: domain.TakeoverConsentExplicit,
		Justification: "helping the holder", TicketReference: "INC-206", DurationMinutes: 5, RequestedAt: time.Now().UTC(), ExpiresAt: sess.ExpiresAt, Revision: 1,
	}
	if notify {
		r.Status, r.ConsentMode = domain.TakeoverNotificationRequired, domain.TakeoverConsentNotificationOnly
	}
	if err := store.CreateTakeoverRequest(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	return asked{r.SessionID, r.ID, r.RequesterUserID, r.AdminUserID, r.Protocol}
}

func askShadow(t *testing.T, store *infrastructure.PostgresStore, notify bool) asked {
	t.Helper()
	_, r := createShadowFixture(t, store)
	if notify {
		r.Status, r.ConsentMode = domain.ShadowNotificationRequired, domain.ShadowConsentNotificationOnly
	}
	if err := store.CreateShadowRequest(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	return asked{r.SessionID, r.ID, r.RequesterUserID, r.ObserverUserID, r.Protocol}
}

// Two answers to the same request at the same moment, on two Brokers: one counts, one event, and it
// says what the row says.
func TestPostgresConsent_TwoAnswersAtOnceAuditOne(t *testing.T) {
	type answer func(store *infrastructure.PostgresStore, audit application.AuditEmitter, meet *meeting, r asked, second bool) (bool, error)
	decision := func(second bool) string {
		if second {
			return domain.TakeoverDecisionReject
		}
		return domain.TakeoverDecisionApprove
	}
	takeover := func(store *infrastructure.PostgresStore, audit application.AuditEmitter, meet *meeting) *application.TakeoverService {
		return application.NewTakeoverService(store, &meetingReads{TakeoverRepository: store, left: 1, meet: meet}, notifyingPolicy{}, nil, nil, audit)
	}
	shadow := func(store *infrastructure.PostgresStore, audit application.AuditEmitter, meet *meeting) *application.ShadowService {
		return application.NewShadowService(store, &meetingShadowReads{store, meet}, notifyingPolicy{}, nil, nil, audit)
	}
	takeoverStatus := func(t *testing.T, store *infrastructure.PostgresStore, r asked) string {
		got, err := store.GetTakeoverRequest(context.Background(), r.session, r.id)
		if err != nil {
			t.Fatal(err)
		}
		return got.Status
	}
	shadowStatus := func(t *testing.T, store *infrastructure.PostgresStore, r asked) string {
		got, _, err := store.GetShadowRequest(context.Background(), r.session, r.id)
		if err != nil {
			t.Fatal(err)
		}
		return got.Status
	}
	for name, c := range map[string]struct {
		ask            func(*testing.T, *infrastructure.PostgresStore, bool) asked
		notify         bool
		action, detail string
		status         func(*testing.T, *infrastructure.PostgresStore, asked) string
		answer         answer
	}{
		"a takeover, accepted and refused": {askTakeover, false, "session.takeover_decided", "takeover_request_id", takeoverStatus,
			func(s *infrastructure.PostgresStore, a application.AuditEmitter, m *meeting, r asked, second bool) (bool, error) {
				return takeover(s, a, m).Decide(context.Background(), r.requester, r.session, r.id, decision(second))
			}},
		"a takeover, its banner shown in two tabs": {askTakeover, true, "session.takeover_notification_acknowledged", "takeover_request_id", takeoverStatus,
			func(s *infrastructure.PostgresStore, a application.AuditEmitter, m *meeting, r asked, _ bool) (bool, error) {
				return takeover(s, a, m).AcknowledgeNotification(context.Background(), r.requester, r.session, r.id)
			}},
		"an observation, accepted and refused": {askShadow, false, "session.shadow_decision", "shadow_request_id", shadowStatus,
			func(s *infrastructure.PostgresStore, a application.AuditEmitter, m *meeting, r asked, second bool) (bool, error) {
				return shadow(s, a, m).Decide(context.Background(), r.requester, r.session, r.id, decision(second))
			}},
		"an observation, its banner shown in two tabs": {askShadow, true, "session.shadow_notification_acknowledged", "shadow_request_id", shadowStatus,
			func(s *infrastructure.PostgresStore, a application.AuditEmitter, m *meeting, r asked, _ bool) (bool, error) {
				return shadow(s, a, m).AcknowledgeNotification(context.Background(), r.requester, r.session, r.id)
			}},
	} {
		t.Run(name, func(t *testing.T) {
			db, _ := isolatedDB(t)
			audit := newBarrierAudit()
			meet := &meeting{both: make(chan struct{})}
			stores := [2]*infrastructure.PostgresStore{infrastructure.NewPostgresStore(db, testMetadataKey), infrastructure.NewPostgresStore(db, testMetadataKey)}
			r := c.ask(t, stores[0], c.notify)
			var counted [2]bool
			var errs [2]error
			_ = together(func() error { counted[0], errs[0] = c.answer(stores[0], audit, meet, r, false); return nil },
				func() error { counted[1], errs[1] = c.answer(stores[1], audit, meet, r, true); return nil })
			if counted[0] == counted[1] {
				t.Fatalf("counted %v, errors %v: want one", counted, errs)
			}
			winner, loser := 0, 1
			if counted[1] {
				winner, loser = 1, 0
			}
			switch {
			case errs[winner] != nil:
				t.Errorf("the one that counted: %v", errs[winner])
			case c.notify && errs[loser] != nil:
				t.Errorf("a banner already shown is no error: %v", errs[loser])
			case !c.notify && !errors.Is(errs[loser], domain.ErrConflict) && !errors.Is(errs[loser], domain.ErrTakeoverConflict) && !errors.Is(errs[loser], domain.ErrShadowConflict):
				t.Errorf("the other: %v, want a conflict", errs[loser])
			}
			want := domain.TakeoverApproved
			if !c.notify && winner == 1 {
				want = domain.TakeoverRejected
			}
			if got := c.status(t, stores[0], r); got != want {
				t.Errorf("status %s, want %s", got, want)
			}
			owed := func(i int) func() error {
				return func() error {
					return application.NewShadowAuditOutboxDispatcher(stores[i], stores[i], audit).Drain(context.Background())
				}
			}
			if err := together(owed(0), owed(1)); err != nil {
				t.Fatal(err)
			}
			events := audit.written()
			if len(events) != 1 {
				t.Fatalf("%d event(s), want 1: %+v", len(events), events)
			}
			e := events[0]
			if e.action != c.action || e.actor != r.requester || e.session != r.session || e.details[c.detail] != r.id || e.details["protocol"] != r.protocol ||
				(!c.notify && e.details["decision"] != decision(winner == 1)) {
				t.Errorf("audited %+v for %+v", e, r)
			}
		})
	}
}

// startingProxy arms every start, and says whether it was asked to.
type startingProxy struct {
	endingProxy
	application.ShadowProxyClient
	armed bool
}

func (p *startingProxy) PrepareTakeover(context.Context, string, string, string, string, string, string, string, time.Duration, time.Time) (string, string, time.Time, error) {
	p.armed = true
	return "ticket", "proxy:1", time.Now().Add(application.TakeoverProxyTicketTTL), nil
}
func (p *startingProxy) ActivateTakeover(context.Context, string, string, string) error { return nil }
func (p *startingProxy) EstablishShadowAttachment(context.Context, string, string, string, string, time.Duration, time.Duration, time.Time) (string, string, time.Time, error) {
	p.armed = true
	return "ticket", "proxy:1", time.Now().Add(application.ShadowProxyTicketTTL), nil
}
func (p *startingProxy) RevokeShadowAttachment(context.Context, string, string, string) error {
	return nil
}

type everythingAllowed struct {
	application.AuthorizationClient
}

func (everythingAllowed) CheckAccess(context.Context, []string, string, string) (bool, string, error) {
	return true, "", nil
}

type noStepUp struct{ application.MFAActionClient }

// Somebody accepts, and the other starts at once on another Broker: the journal holds the approval, then
// the start. While it cannot hold the approval, nothing starts; and an answer that cannot be owed is not
// one.
func TestPostgresConsent_NothingStartsBeforeTheJournalHoldsTheApproval(t *testing.T) {
	ctx := context.Background()
	type side struct {
		ask               func(*testing.T, *infrastructure.PostgresStore, bool) asked
		approve, start    func(*infrastructure.PostgresStore, application.AuditEmitter, *startingProxy, asked) error
		approved, started string
	}
	takeover := func(s *infrastructure.PostgresStore, a application.AuditEmitter, p *startingProxy) *application.TakeoverService {
		return application.NewTakeoverService(s, s, notifyingPolicy{true}, everythingAllowed{}, noStepUp{}, a).WithProxy(p)
	}
	shadow := func(s *infrastructure.PostgresStore, a application.AuditEmitter, p *startingProxy) *application.ShadowService {
		return application.NewShadowService(s, s, notifyingPolicy{true}, everythingAllowed{}, noStepUp{}, a).WithProxy(p)
	}
	for name, c := range map[string]side{
		"a takeover": {askTakeover,
			func(s *infrastructure.PostgresStore, a application.AuditEmitter, p *startingProxy, r asked) error {
				_, err := takeover(s, a, p).Decide(ctx, r.requester, r.session, r.id, domain.TakeoverDecisionApprove)
				return err
			},
			func(s *infrastructure.PostgresStore, a application.AuditEmitter, p *startingProxy, r asked) error {
				_, err := takeover(s, a, p).StartTakeover(ctx, r.observer, nil, r.session, r.id)
				return err
			}, "session.takeover_decided", "session.takeover_started"},
		"an observation": {askShadow,
			func(s *infrastructure.PostgresStore, a application.AuditEmitter, p *startingProxy, r asked) error {
				_, err := shadow(s, a, p).Decide(ctx, r.requester, r.session, r.id, domain.ShadowDecisionApprove)
				return err
			},
			func(s *infrastructure.PostgresStore, a application.AuditEmitter, p *startingProxy, r asked) error {
				_, err := shadow(s, a, p).StartObservation(ctx, r.observer, nil, r.session)
				return err
			}, "session.shadow_decision", "session.shadow_started"},
	} {
		t.Run(name, func(t *testing.T) {
			db, _ := isolatedDB(t)
			one, other := infrastructure.NewPostgresStore(db, testMetadataKey), infrastructure.NewPostgresStore(db, testMetadataKey)
			audit, proxy := newBarrierAudit(), &startingProxy{}
			audit.patience = 0
			r := c.ask(t, one, false)

			if _, err := db.Exec(`ALTER TABLE session_shadow_audit_outbox RENAME TO outbox_away`); err != nil {
				t.Fatal(err)
			}
			if err := c.approve(one, audit, proxy, r); err == nil {
				t.Fatal("approved with nowhere to owe the event")
			}
			if _, err := db.Exec(`ALTER TABLE outbox_away RENAME TO session_shadow_audit_outbox`); err != nil {
				t.Fatal(err)
			}

			// The answer that was not one is asked again; the journal is down.
			audit.setDown(true)
			if err := c.approve(one, audit, proxy, r); err != nil {
				t.Fatalf("approve: %v", err)
			}
			if err := c.start(other, audit, proxy, r); !errors.Is(err, domain.ErrUnavailable) || proxy.armed {
				t.Fatalf("started without the approval in the journal: %v, proxy armed %v", err, proxy.armed)
			}

			// The journal is back, and a Broker froze while it was writing the approval.
			audit.setDown(false)
			frozen, _, err := one.ClaimSessionAuditEvents(ctx, r.session, time.Now(), 700*time.Millisecond)
			if err != nil || len(frozen) != 1 {
				t.Fatalf("owed %+v, %v", frozen, err)
			}
			before := time.Now()
			if err := c.start(other, audit, proxy, r); err != nil {
				t.Fatalf("start: %v", err)
			}
			if waited := time.Since(before); waited < 500*time.Millisecond {
				t.Errorf("started %v after another Broker took the approval to write it", waited)
			}
			events := audit.written()
			if len(events) != 2 || events[0].action != c.approved || events[0].actor != r.requester || events[1].action != c.started {
				t.Fatalf("written %+v", events)
			}
		})
	}
}

func (a everythingAllowed) CheckAccessUnder(ctx context.Context, _ accesscontext.Facts, roles []string, resource, action string) (application.AccessDecision, error) {
	allowed, reason, err := a.CheckAccess(ctx, roles, resource, action)
	return application.AccessDecision{Allowed: allowed, Reason: reason}, err
}
