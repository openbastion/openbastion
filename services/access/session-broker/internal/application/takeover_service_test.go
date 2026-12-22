package application_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

type takeoverRepositoryStub struct {
	domain.TakeoverRepository
	request  *domain.TakeoverRequest
	started  bool
	ended    bool
	startErr error
	endErr   error
	due      []*domain.TakeoverRequest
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
func (r *takeoverRepositoryStub) EndTakeover(_ context.Context, _, _, status, reason string, at time.Time) (domain.TakeoverEndResult, bool, error) {
	if r.endErr != nil {
		return domain.TakeoverEndResult{}, false, r.endErr
	}
	if r.request == nil {
		return domain.TakeoverEndResult{}, false, domain.ErrNotFound
	}
	if err := r.request.End(status, reason, domain.TakeoverEndResult{}, at); err != nil {
		return domain.TakeoverEndResult{}, false, err
	}
	r.ended = true
	return domain.TakeoverEndResult{}, true, nil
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
	confirm     bool
	expires     time.Time
	prepareErr  error
	activateErr error
	revokeErr   error
}

func (p *takeoverProxyStub) PrepareTakeover(_ context.Context, _, _, _, _, _, _, _ string, _ time.Duration, _ time.Time) (string, string, time.Time, error) {
	if p.prepareErr != nil {
		return "", "", time.Time{}, p.prepareErr
	}
	p.prepared = true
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
	if err := sessions.Save(context.Background(), &domain.Session{ID: "sess-takeover", Status: domain.StatusActive, Protocol: "rdp", RequestedBy: "requester", PrivilegedAccountID: "account-1", CreatedAt: now.Add(-time.Minute), ExpiresAt: now.Add(30 * time.Minute)}); err != nil {
		t.Fatalf("start error: %v prepared=%v activated=%v audit=%v", err, proxy.prepared, proxy.activated, audit.events)
	}
	proxy.audit = audit
	proxy.expires = now.Add(application.TakeoverProxyTicketTTL)
	return application.NewTakeoverService(sessions, repo, shadowPolicyStub{policy: domain.ShadowPolicy{Enabled: true, ConsentRequired: true, DefaultDurationMinutes: 5}}, &fakeAuthz{allowed: true}, &fakeMFAActionClient{}, audit).WithProxy(proxy).WithClock(func() time.Time { return now })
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
	if repo.ended || len(audit.events) != 0 {
		t.Fatalf("unconfirmed restoration was committed: repo=%+v audit=%v", repo, audit.events)
	}
	proxy.confirm = true
	changed, err := svc.Restore(context.Background(), "requester", "sess-takeover", request.ID)
	if err != nil || !changed || !repo.ended || !proxy.revoked {
		t.Fatalf("confirmed restoration failed: changed=%v err=%v repo=%+v", changed, err, repo)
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
	if len(audit.events) != 1 || audit.events[0] != "session.takeover_ended" {
		t.Fatalf("audit events=%v", audit.events)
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
