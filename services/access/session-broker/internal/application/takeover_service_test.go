package application_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

type takeoverRepositoryStub struct {
	domain.TakeoverRepository
	request   *domain.TakeoverRequest
	started   bool
	ended     bool
	startErr  error
	endErr    error
	due       []*domain.TakeoverRequest
	owedAudit // what the journal is owed, in the same transaction
}

func (r *takeoverRepositoryStub) GetTakeoverRequest(_ context.Context, sessionID, requestID string) (*domain.TakeoverRequest, error) {
	if r.request == nil || r.request.SessionID != sessionID || r.request.ID != requestID {
		return nil, domain.ErrNotFound
	}
	copy := *r.request
	return &copy, nil
}
func (r *takeoverRepositoryStub) CurrentTakeoverRequest(_ context.Context, sessionID string) (*domain.TakeoverRequest, error) {
	if r.request == nil || r.request.SessionID != sessionID {
		return nil, domain.ErrNotFound
	}
	copy := *r.request
	return &copy, nil
}
func (r *takeoverRepositoryStub) MarkTakeoverNotificationDelivered(_ context.Context, _, _ string, at time.Time) (bool, error) {
	if r.request == nil {
		return false, domain.ErrNotFound
	}
	if err := r.request.NotificationDelivered(at); err != nil {
		return false, err
	}
	r.owed = append(r.owed, r.request.AnsweredEvent("session.takeover_notification_acknowledged", nil))
	return true, nil
}
func (r *takeoverRepositoryStub) StartTakeover(_ context.Context, _, _, leaseID string, deadline, at time.Time) (bool, error) {
	if r.startErr != nil {
		return false, r.startErr
	}
	if r.request == nil {
		return false, domain.ErrNotFound
	}
	if err := r.request.Start(at, r.request.ExpiresAt, r.request.DurationMinutes*60, leaseID, deadline); err != nil {
		return false, err
	}
	r.started = true
	return true, nil
}
func (r *takeoverRepositoryStub) EndTakeover(_ context.Context, _, _ string, end domain.TakeoverEnd) (domain.TakeoverEndResult, bool, error) {
	if r.endErr != nil {
		return domain.TakeoverEndResult{}, false, r.endErr
	}
	if r.request == nil {
		return domain.TakeoverEndResult{}, false, domain.ErrNotFound
	}
	if err := r.request.End(end.Status, end.ReasonCode, domain.TakeoverEndResult{}, end.At); err != nil {
		return domain.TakeoverEndResult{}, false, err
	}
	r.ended = true
	r.owed = append(r.owed, r.request.EndedEvent(end))
	return domain.TakeoverEndResult{}, true, nil
}

func (r *takeoverRepositoryStub) CreateTakeoverRequest(_ context.Context, request *domain.TakeoverRequest) error {
	r.request = request
	return nil
}

func (r *takeoverRepositoryStub) ListDueTakeovers(_ context.Context, _ time.Time, limit int) ([]*domain.TakeoverRequest, error) {
	if len(r.due) > limit {
		return r.due[:limit], nil
	}
	return r.due, nil
}

type takeoverProxyStub struct {
	audit       *fakeAudit
	prepared    bool
	activated   bool
	revoked     bool
	deadline    time.Time
	confirm     bool
	expires     time.Time
	prepareErr  error
	activateErr error
	revokeErr   error
}

func (p *takeoverProxyStub) PrepareTakeover(_ context.Context, _, _, _, _, _, _, _ string, _ time.Duration, deadline time.Time) (string, string, time.Time, error) {
	if p.prepareErr != nil {
		return "", "", time.Time{}, p.prepareErr
	}
	p.prepared, p.deadline = true, deadline
	return "one-shot-admin-ticket", "rdp-vnc-proxy:8090", p.expires, nil
}
func (p *takeoverProxyStub) ActivateTakeover(context.Context, string, string, string) error {
	if p.audit == nil || len(p.audit.events) == 0 || p.audit.events[len(p.audit.events)-1] != "session.takeover_started" {
		return errors.New("proxy activated before start audit acknowledgement")
	}
	if p.activateErr != nil {
		return p.activateErr
	}
	p.activated = true
	return nil
}
func (p *takeoverProxyStub) RevokeTakeover(context.Context, string, string, string, string) (bool, error) {
	if p.revokeErr != nil {
		return false, p.revokeErr
	}
	p.revoked = true
	return p.confirm, nil
}

func approvedTakeover(now time.Time) *domain.TakeoverRequest {
	decided := now.Add(-time.Second)
	return &domain.TakeoverRequest{
		ID: "tak_0123456789abcdef0123456789abcdef", SessionID: "sess-takeover",
		AdminUserID: "admin", RequesterUserID: "requester", AccountID: "account-1", Protocol: "rdp",
		Mode: domain.TakeoverModeShared, Status: domain.TakeoverApproved, ConsentMode: domain.TakeoverConsentExplicit,
		Justification: "Assist with incident INC-42", TicketReference: "INC-42", DurationMinutes: 5,
		RequestedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour), DecidedAt: &decided, Revision: 2,
	}
}

func takeoverServiceFixture(t *testing.T, now time.Time, audit *fakeAudit, proxy *takeoverProxyStub, repo *takeoverRepositoryStub) *application.TakeoverService {
	t.Helper()
	sessions := infrastructure.NewInMemoryStore()
	if err := sessions.Save(context.Background(), &domain.Session{ID: "sess-takeover", Status: domain.StatusActive, Protocol: "rdp", RequesterID: "requester", PrivilegedAccountID: "account-1", CreatedAt: now.Add(-time.Minute), ExpiresAt: now.Add(30 * time.Minute)}); err != nil {
		t.Fatalf("start error: %v prepared=%v activated=%v audit=%v", err, proxy.prepared, proxy.activated, audit.events)
	}
	proxy.audit = audit
	proxy.expires = now.Add(application.TakeoverProxyTicketTTL)
	return takeoverServiceUnder(sessions, now, audit, proxy, repo, 15)
}

func takeoverServiceUnder(sessions domain.SessionRepository, now time.Time, audit *fakeAudit, proxy *takeoverProxyStub, repo *takeoverRepositoryStub, maxMinutes int) *application.TakeoverService {
	policy := domain.ShadowPolicy{Enabled: true, ConsentRequired: true, DefaultDurationMinutes: 5, TakeoverMaxMinutes: maxMinutes}
	return application.NewTakeoverService(sessions, repo, shadowPolicyStub{policy: policy}, &fakeAuthz{allowed: true}, &fakeMFAActionClient{grant: application.MFAActionGrant{Grant: "grant"}}, audit).WithProxy(proxy).WithClock(func() time.Time { return now })
}

func TestTakeoverService_StartAuditsBeforeProxyActivationAndBoundsDeadline(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	audit := &fakeAudit{}
	repo := &takeoverRepositoryStub{request: approvedTakeover(now)}
	proxy := &takeoverProxyStub{}
	svc := takeoverServiceFixture(t, now, audit, proxy, repo)
	capability, err := svc.StartTakeover(context.Background(), "admin", []string{"operator"}, "sess-takeover", repo.request.ID)
	if err != nil {
		t.Fatalf("start error: %v prepared=%v activated=%v audit=%v", err, proxy.prepared, proxy.activated, audit.events)
	}
	if !proxy.prepared || !proxy.activated || !repo.started {
		t.Fatalf("incomplete start: proxy=%+v repo=%+v", proxy, repo)
	}
	if capability.ProxyTicket != "one-shot-admin-ticket" || capability.ProxyEndpoint != "rdp-vnc-proxy:8090" || capability.RequestID != repo.request.ID {
		t.Fatalf("bad capability: %+v", capability)
	}
	if repo.request.TakeoverExpiresAt == nil || repo.request.TakeoverExpiresAt.After(now.Add(5*time.Minute)) {
		t.Fatalf("deadline not bounded: %+v", repo.request.TakeoverExpiresAt)
	}
	if len(audit.events) != 1 || audit.events[0] != "session.takeover_started" {
		t.Fatalf("unexpected audit order: %v", audit.events)
	}
}

func TestTakeoverService_StartFailsClosedWhenAuditUnavailable(t *testing.T) {
	now := time.Now().UTC()
	audit := &fakeAudit{failing: true}
	repo := &takeoverRepositoryStub{request: approvedTakeover(now)}
	proxy := &takeoverProxyStub{}
	svc := takeoverServiceFixture(t, now, audit, proxy, repo)
	if _, err := svc.StartTakeover(context.Background(), "admin", []string{"operator"}, "sess-takeover", repo.request.ID); err == nil {
		t.Fatal("start succeeded without audit acknowledgement")
	}
	if !proxy.prepared || proxy.activated || !proxy.revoked || repo.started {
		t.Fatalf("audit failure did not fail closed: proxy=%+v repo=%+v", proxy, repo)
	}
}

func TestTakeoverService_RestoreRequiresProxyConfirmation(t *testing.T) {
	now := time.Now().UTC()
	request := approvedTakeover(now)
	lease := "lease_" + strings.Repeat("a", 64)
	request.Status = domain.TakeoverActive
	request.LeaseID = lease
	deadline := now.Add(4 * time.Minute)
	request.TakeoverExpiresAt = &deadline
	repo := &takeoverRepositoryStub{request: request}
	audit := &fakeAudit{}
	proxy := &takeoverProxyStub{confirm: false}
	svc := takeoverServiceFixture(t, now, audit, proxy, repo)
	if _, err := svc.Restore(context.Background(), "requester", "sess-takeover", request.ID); err == nil {
		t.Fatal("restore succeeded without proxy confirmation")
	}
	if repo.ended || len(repo.owed) != 0 || len(audit.events) != 0 {
		t.Fatalf("unconfirmed restoration was committed: repo=%+v audit=%v", repo, audit.events)
	}
	proxy.confirm = true
	changed, err := svc.Restore(context.Background(), "requester", "sess-takeover", request.ID)
	if err != nil || !changed || !repo.ended || !proxy.revoked {
		t.Fatalf("confirmed restoration failed: changed=%v err=%v repo=%+v", changed, err, repo)
	}
	if len(repo.owed) != 1 || repo.owed[0].ActorID != "requester" || repo.owed[0].Details["reason_code"] != "requester_restore" || repo.owed[0].Details["proxy_confirmed"] != "true" {
		t.Fatalf("the journal is owed %+v", repo.owed)
	}
}

func activeTakeover(now time.Time) *domain.TakeoverRequest {
	request := approvedTakeover(now)
	request.Status = domain.TakeoverActive
	request.LeaseID = "lease_" + strings.Repeat("a", 64)
	deadline := now.Add(-time.Second)
	request.TakeoverExpiresAt = &deadline
	return request
}

func TestTakeoverService_EndFromProxyRequiresMatchingActiveLease(t *testing.T) {
	now := time.Now().UTC()
	audit := &fakeAudit{}
	repo := &takeoverRepositoryStub{request: activeTakeover(now)}
	proxy := &takeoverProxyStub{confirm: true}
	svc := takeoverServiceFixture(t, now, audit, proxy, repo)
	if _, err := svc.EndFromProxy(context.Background(), "sess-takeover", repo.request.ID, "lease_wrong", "admin_disconnected"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("wrong lease callback = %v", err)
	}
	changed, err := svc.EndFromProxy(context.Background(), "sess-takeover", repo.request.ID, repo.request.LeaseID, "admin_disconnected")
	if err != nil || !changed || repo.request.Status != domain.TakeoverRevoked || !repo.ended {
		t.Fatalf("changed=%v err=%v status=%s repo=%+v", changed, err, repo.request.Status, repo)
	}
	if len(audit.events) != 0 || len(repo.owed) != 1 || repo.owed[0].Action != "session.takeover_ended" || repo.owed[0].ActorID != "system:rdp-vnc-proxy" {
		t.Fatalf("written=%v owed=%+v", audit.events, repo.owed)
	}
}

func TestTakeoverService_ExpiryRequiresProxyRevokeBeforeTerminalAudit(t *testing.T) {
	now := time.Now().UTC()
	audit := &fakeAudit{}
	repo := &takeoverRepositoryStub{request: activeTakeover(now)}
	repo.due = []*domain.TakeoverRequest{repo.request}
	proxy := &takeoverProxyStub{confirm: false}
	svc := takeoverServiceFixture(t, now, audit, proxy, repo)
	if count, err := svc.ExpireDueTakeovers(context.Background(), 10); err != nil || count != 0 {
		t.Fatalf("count=%d err=%v", count, err)
	}
	if repo.ended || len(audit.events) != 0 {
		t.Fatalf("expired without proxy confirmation: repo=%+v audit=%v", repo, audit.events)
	}
	proxy.confirm = true
	count, err := svc.ExpireDueTakeovers(context.Background(), 10)
	if err != nil || count != 1 || !repo.ended || repo.request.Status != domain.TakeoverExpired {
		t.Fatalf("count=%d err=%v repo=%+v", count, err, repo)
	}
}

// The proxy that held the lease may never answer again: it died, or the session ended there. Its lease
// dies with it, and a takeover must not be said active for ever (ADR-0206, `proxy_lost`).
func TestTakeoverService_ALostProxyDoesNotLeaveATakeoverActive(t *testing.T) {
	now := time.Now().UTC()
	for name, c := range map[string]struct {
		late time.Duration
		want string
	}{"just past the end, the proxy is still asked": {application.TakeoverProxyLostGrace - time.Second, domain.TakeoverActive},
		"past the grace": {application.TakeoverProxyLostGrace + time.Second, domain.TakeoverRevoked}} {
		t.Run(name, func(t *testing.T) {
			audit := &fakeAudit{}
			request := activeTakeover(now)
			deadline := now.Add(-c.late)
			request.TakeoverExpiresAt = &deadline
			repo := &takeoverRepositoryStub{request: request, due: []*domain.TakeoverRequest{request}}
			svc := takeoverServiceFixture(t, now, audit, &takeoverProxyStub{audit: audit, revokeErr: errors.New("connection refused")}, repo)
			if _, err := svc.ExpireDueTakeovers(context.Background(), 10); err != nil {
				t.Fatal(err)
			}
			if repo.request.Status != c.want {
				t.Fatalf("status %q, want %q", repo.request.Status, c.want)
			}
			if c.want == domain.TakeoverActive {
				return
			}
			if repo.request.EndReasonCode != "proxy_lost" || len(repo.owed) != 1 {
				t.Fatalf("reason %q, owed %+v", repo.request.EndReasonCode, repo.owed)
			}
			if got := repo.owed[0].Details["proxy_confirmed"]; got != "false" {
				t.Fatalf("the audit says the proxy confirmed: %q", got)
			}
		})
	}
}

type hungAudit struct{ *fakeAudit }

func (h hungAudit) EmitEventWithDetails(ctx context.Context, _, _, _, _ string, _ map[string]string, _ bool) error {
	<-ctx.Done()
	return ctx.Err()
}

// liveRevokeProxy refuses to revoke on a context already over, as a real call does.
type liveRevokeProxy struct{ *takeoverProxyStub }

func (p liveRevokeProxy) RevokeTakeover(ctx context.Context, a, b, c, d string) (bool, error) {
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	return p.takeoverProxyStub.RevokeTakeover(ctx, a, b, c, d)
}

// An audit that hangs, or an administrator who leaves while the takeover opens, must not leave the
// lease on the proxy: the requester would be held back by a takeover nobody has.
func TestTakeoverService_AnInterruptedStartGivesTheLeaseBack(t *testing.T) {
	now := time.Now().UTC()
	proxy := &takeoverProxyStub{audit: &fakeAudit{}, confirm: true, expires: now.Add(application.TakeoverProxyTicketTTL)}
	repo := &takeoverRepositoryStub{request: approvedTakeover(now)}
	svc := application.NewTakeoverService(takeoverSessions(t, now), repo, shadowPolicyStub{policy: domain.ShadowPolicy{Enabled: true, ConsentRequired: true, DefaultDurationMinutes: 5, TakeoverMaxMinutes: 15}}, &fakeAuthz{allowed: true}, &fakeMFAActionClient{}, hungAudit{&fakeAudit{}}).
		WithProxy(liveRevokeProxy{proxy}).WithClock(func() time.Time { return now })
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := svc.StartTakeover(ctx, "admin", nil, "sess-takeover", repo.request.ID)
	if !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("start: %v", err)
	}
	if !proxy.revoked || proxy.activated || repo.started {
		t.Fatalf("%v: prepared %v, revoked %v, activated %v, started %v", err, proxy.prepared, proxy.revoked, proxy.activated, repo.started)
	}
}

// takeover_started is written before the row: when the row cannot be, the journal says it did not start.
func TestTakeoverService_AStartThatIsNotPersistedIsSaidFailed(t *testing.T) {
	now := time.Now().UTC()
	audit := &fakeAudit{}
	proxy := &takeoverProxyStub{audit: audit, confirm: true, expires: now.Add(application.TakeoverProxyTicketTTL)}
	repo := &takeoverRepositoryStub{request: approvedTakeover(now), startErr: errors.New("database down")}
	if _, err := takeoverServiceFixture(t, now, audit, proxy, repo).StartTakeover(context.Background(), "admin", nil, "sess-takeover", repo.request.ID); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("start: %v", err)
	}
	if got := audit.details["session.takeover_start_failed"]["reason_code"]; got != "persistence_failed" || !proxy.revoked {
		t.Fatalf("reason %q, revoked %v, events %v", got, proxy.revoked, audit.events)
	}
}

// deadlineProxy remembers how long each call was given.
type deadlineProxy struct {
	*takeoverProxyStub
	prepare, revoke time.Duration
}

func given(ctx context.Context) time.Duration {
	if deadline, ok := ctx.Deadline(); ok {
		return time.Until(deadline)
	}
	return 0
}

func (p *deadlineProxy) PrepareTakeover(ctx context.Context, a, b, c, d, e, f, g string, ttl time.Duration, deadline time.Time) (string, string, time.Time, error) {
	p.prepare = given(ctx)
	return p.takeoverProxyStub.PrepareTakeover(ctx, a, b, c, d, e, f, g, ttl, deadline)
}

func (p *deadlineProxy) RevokeTakeover(ctx context.Context, a, b, c, d string) (bool, error) {
	p.revoke = given(ctx)
	return p.takeoverProxyStub.RevokeTakeover(ctx, a, b, c, d)
}

// A dependency that hangs must not hold an opening or a restitution for ever: both are bounded, even
// for a caller who sets no limit.
func TestTakeoverService_ADependencyThatHangsIsBounded(t *testing.T) {
	now := time.Now().UTC()
	audit := &fakeAudit{}
	proxy := &deadlineProxy{takeoverProxyStub: &takeoverProxyStub{audit: audit, confirm: true, expires: now.Add(application.TakeoverProxyTicketTTL)}}
	repo := &takeoverRepositoryStub{request: approvedTakeover(now)}
	svc := takeoverServiceFixture(t, now, audit, proxy.takeoverProxyStub, repo).WithProxy(proxy)
	if _, err := svc.StartTakeover(context.Background(), "admin", nil, "sess-takeover", repo.request.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Restore(context.Background(), "requester", "sess-takeover", repo.request.ID); err != nil {
		t.Fatal(err)
	}
	for what, limit := range map[string]time.Duration{"opening": proxy.prepare, "restitution": proxy.revoke} {
		if limit <= 0 || limit > 15*time.Second {
			t.Errorf("the %s is given %s", what, limit)
		}
	}
}

// dueTakeovers holds several takeovers at their end, one of which cannot be written.
type dueTakeovers struct {
	domain.TakeoverRepository
	requests []*domain.TakeoverRequest
	broken   string
	listErr  error
	ended    []domain.TakeoverEnd
}

func (r *dueTakeovers) ListDueTakeovers(context.Context, time.Time, int) ([]*domain.TakeoverRequest, error) {
	return r.requests, r.listErr
}

func (r *dueTakeovers) GetTakeoverRequest(_ context.Context, _, requestID string) (*domain.TakeoverRequest, error) {
	for _, request := range r.requests {
		if request.ID == requestID {
			return request, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (r *dueTakeovers) EndTakeover(_ context.Context, _, requestID string, end domain.TakeoverEnd) (domain.TakeoverEndResult, bool, error) {
	if requestID == r.broken {
		return domain.TakeoverEndResult{}, false, errors.New("row locked")
	}
	r.ended = append(r.ended, end)
	return domain.TakeoverEndResult{}, true, nil
}

func TestTakeoverService_OneFailureKeepsNoOtherTakeoverOpen(t *testing.T) {
	now := time.Now().UTC()
	repo := &dueTakeovers{listErr: errors.New("a forged row")}
	for i := 0; i < 3; i++ {
		request := activeTakeover(now)
		request.ID = "tak_" + strings.Repeat(strconv.Itoa(i), 32)
		request.TakeoverExpiresAt = &now
		repo.requests = append(repo.requests, request)
	}
	repo.broken = repo.requests[0].ID
	audit := &fakeAudit{}
	svc := application.NewTakeoverService(takeoverSessions(t, now), repo, shadowPolicyStub{}, &fakeAuthz{allowed: true}, &fakeMFAActionClient{}, audit).
		WithProxy(&takeoverProxyStub{audit: audit, confirm: true}).WithClock(func() time.Time { return now })
	ended, err := svc.ExpireDueTakeovers(context.Background(), 10)
	if ended != 2 || len(repo.ended) != 2 {
		t.Fatalf("%d ended, %v", ended, repo.ended)
	}
	for _, want := range []string{"a forged row", "row locked"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not say %q: %v", want, err)
		}
	}
	for _, end := range repo.ended {
		if !end.ProxyConfirmed {
			t.Errorf("a takeover the proxy confirmed is ended as if it had not: %+v", end)
		}
	}
}

func takeoverSessions(t *testing.T, now time.Time) domain.SessionRepository {
	t.Helper()
	sessions := infrastructure.NewInMemoryStore()
	if err := sessions.Save(context.Background(), &domain.Session{ID: "sess-takeover", Status: domain.StatusActive, Protocol: "rdp", RequesterID: "requester", PrivilegedAccountID: "account-1", CreatedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	return sessions
}

// ADR-0206: the account's policy bounds a request; saying nothing asks for what it allows.
func TestTakeoverService_RequestIsBoundedByTheAccountPolicy(t *testing.T) {
	now := time.Now().UTC()
	for name, c := range map[string]struct {
		max, asked, want int
		err              error
	}{
		"nothing asked":              {5, 0, 5, nil},
		"nothing asked, no policy":   {15, 0, 15, nil},
		"under the maximum":          {5, 4, 4, nil},
		"the maximum":                {5, 5, 5, nil},
		"over the maximum":           {5, 6, 0, domain.ErrTakeoverTooLong},
		"over the ceiling":           {15, 16, 0, domain.ErrTakeoverTooLong},
		"negative":                   {5, -1, 0, domain.ErrInvalidTakeoverRequest},
		"a Vault that says no bound": {0, 1, 0, domain.ErrUnavailable},
		"a bound over the ceiling":   {16, 1, 0, domain.ErrUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			audit, repo := &fakeAudit{}, &takeoverRepositoryStub{}
			svc := takeoverServiceUnder(takeoverSessions(t, now), now, audit, &takeoverProxyStub{}, repo, c.max)
			request, err := svc.Request(context.Background(), application.TakeoverRequestInput{ActorID: "admin", ActorRoles: []string{"operator"}, SessionID: "sess-takeover",
				Mode: domain.TakeoverModeShared, Justification: "Assist with incident", TicketReference: "INC-42", DurationMinutes: c.asked})
			if c.err != nil {
				if !errors.Is(err, c.err) || repo.request != nil || len(audit.events) != 0 {
					t.Fatalf("err=%v stored=%+v audit=%v, want %v and nothing written", err, repo.request, audit.events, c.err)
				}
				return
			}
			if err != nil || request.DurationMinutes != c.want || repo.request != request {
				t.Fatalf("%+v, %v, want %d minutes", request, err, c.want)
			}
			if got := audit.details["session.takeover_requested"]["duration_minutes"]; got != strconv.Itoa(c.want) {
				t.Fatalf("audited duration %q", got)
			}
		})
	}
}

// A maximum lowered between the request and its start applies; a raised one gives no more than asked.
func TestTakeoverService_StartFollowsThePolicyOfNow(t *testing.T) {
	now := time.Now().UTC()
	for max, want := range map[int]time.Duration{2: 2 * time.Minute, 5: 5 * time.Minute, 15: 5 * time.Minute} {
		repo, proxy, audit := &takeoverRepositoryStub{request: approvedTakeover(now)}, &takeoverProxyStub{}, &fakeAudit{}
		proxy.audit, proxy.expires = audit, now.Add(application.TakeoverProxyTicketTTL)
		svc := takeoverServiceUnder(takeoverSessions(t, now), now, audit, proxy, repo, max)
		if _, err := svc.StartTakeover(context.Background(), "admin", []string{"operator"}, "sess-takeover", repo.request.ID); err != nil {
			t.Fatal(err)
		}
		if got := proxy.deadline.Sub(now); got != want || !repo.request.TakeoverExpiresAt.Equal(proxy.deadline) {
			t.Errorf("maximum %d: the proxy holds %v, the Broker %v, want %v", max, got, repo.request.TakeoverExpiresAt.Sub(now), want)
		}
	}
	repo, proxy := &takeoverRepositoryStub{request: approvedTakeover(now)}, &takeoverProxyStub{}
	svc := takeoverServiceUnder(takeoverSessions(t, now), now, &fakeAudit{}, proxy, repo, 0)
	if _, err := svc.StartTakeover(context.Background(), "admin", []string{"operator"}, "sess-takeover", repo.request.ID); !errors.Is(err, domain.ErrUnavailable) || proxy.prepared {
		t.Fatalf("a start without a bound: %v, prepared=%v", err, proxy.prepared)
	}
}

func TestTakeoverService_StepUpSaysWhatTheAccountAllows(t *testing.T) {
	now := time.Now().UTC()
	svc := takeoverServiceUnder(takeoverSessions(t, now), now, &fakeAudit{}, &takeoverProxyStub{}, &takeoverRepositoryStub{}, 5)
	challenge, minutes, err := svc.StartStepUp(context.Background(), "admin", []string{"operator"}, "sess-takeover")
	if err != nil || challenge.Challenge != "challenge" || minutes != 5 {
		t.Fatalf("%+v, %d, %v", challenge, minutes, err)
	}
}
