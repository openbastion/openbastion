package application_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

type shadowPolicyStub struct {
	policy domain.ShadowPolicy
	err    error
}

func (s shadowPolicyStub) GetShadowPolicy(context.Context, string) (domain.ShadowPolicy, error) {
	return s.policy, s.err
}

type shadowRepositoryStub struct {
	domain.ShadowRepository
	created    *domain.ShadowRequest
	current    *domain.ShadowRequest
	createErr  error
	decided    bool
	budget     *domain.ShadowBudget
	released   bool
	activeRefs []domain.ShadowLeaseRef
	requests   map[string]*domain.ShadowRequest
	owedAudit
}

func (s *shadowRepositoryStub) CreateShadowRequest(_ context.Context, request *domain.ShadowRequest) error {
	if s.createErr != nil {
		return s.createErr
	}
	cp := *request
	s.created = &cp
	s.current = &cp
	s.budget = &domain.ShadowBudget{SessionID: request.SessionID, Revision: 1}
	return nil
}
func (s *shadowRepositoryStub) GetShadowRequest(_ context.Context, sessionID, requestID string) (*domain.ShadowRequest, *domain.ShadowBudget, error) {
	request := s.requests[requestID]
	if request == nil && s.current != nil && s.current.SessionID == sessionID && s.current.ID == requestID {
		request = s.current
	}
	if request == nil || request.SessionID != sessionID {
		return nil, nil, domain.ErrNotFound
	}
	cp := *request
	budget := domain.ShadowBudget{SessionID: cp.SessionID, Revision: 1}
	if s.budget != nil {
		budget = *s.budget
	}
	return &cp, &budget, nil
}
func (s *shadowRepositoryStub) CurrentShadowRequest(_ context.Context, _ string) (*domain.ShadowRequest, *domain.ShadowBudget, error) {
	if s.current == nil {
		return nil, nil, domain.ErrNotFound
	}
	cp := *s.current
	budget := domain.ShadowBudget{SessionID: cp.SessionID, Revision: 1}
	if s.budget != nil {
		budget = *s.budget
	}
	return &cp, &budget, nil
}
func (s *shadowRepositoryStub) MarkShadowNotificationDelivered(_ context.Context, sessionID, requestID string, at time.Time) (bool, error) {
	if s.current == nil || s.current.SessionID != sessionID || s.current.ID != requestID {
		return false, domain.ErrNotFound
	}
	if err := s.current.NotificationDelivered(at); err != nil {
		return false, err
	}
	s.owed = append(s.owed, s.current.AnsweredEvent("session.shadow_notification_acknowledged", nil))
	return true, nil
}

func (s *shadowRepositoryStub) ReserveShadowBudget(_ context.Context, sessionID, requestID string, seconds int, at time.Time) (*domain.ShadowBudget, error) {
	if s.budget == nil {
		s.budget = &domain.ShadowBudget{SessionID: sessionID, Revision: 1}
	}
	if err := s.budget.Reserve(requestID, seconds); err != nil {
		return nil, err
	}
	cp := *s.budget
	return &cp, nil
}
func (s *shadowRepositoryStub) StartShadowObservation(_ context.Context, sessionID, requestID, leaseID string, observationDeadline, at time.Time) (bool, error) {
	if s.current == nil || s.budget == nil {
		return false, domain.ErrNotFound
	}
	if err := s.current.Start(at, s.current.ExpiresAt, s.budget.ReservedSeconds, leaseID, observationDeadline); err != nil {
		return false, err
	}
	if err := s.budget.Start(requestID, at); err != nil {
		return false, err
	}
	return true, nil
}
func (s *shadowRepositoryStub) ListActiveShadowLeases(_ context.Context, afterSessionID, afterRequestID string, limit int) ([]domain.ShadowLeaseRef, error) {
	out := make([]domain.ShadowLeaseRef, 0, limit)
	for _, ref := range s.activeRefs {
		if afterSessionID != "" && (ref.SessionID < afterSessionID || (ref.SessionID == afterSessionID && ref.RequestID <= afterRequestID)) {
			continue
		}
		out = append(out, ref)
		if len(out) == limit {
			break
		}
	}
	return out, nil
}
func (s *shadowRepositoryStub) ReleaseShadowReservation(_ context.Context, sessionID, requestID string) (bool, error) {
	if s.budget == nil {
		return false, nil
	}
	if err := s.budget.ReleaseUnused(requestID); err != nil {
		return false, err
	}
	s.released = true
	return true, nil
}

func (s *shadowRepositoryStub) DecideShadowRequest(_ context.Context, _, _, _, decision string, at time.Time) (bool, error) {
	if s.current == nil {
		return false, domain.ErrNotFound
	}
	if err := s.current.Decide(s.current.RequesterUserID, decision, at); err != nil {
		return false, err
	}
	s.decided = true
	return true, nil
}

type shadowProxyStub struct {
	mu                                                          sync.Mutex
	ticket                                                      string
	expires                                                     time.Time
	establishErr                                                error
	revokeErr                                                   error
	onRevoke                                                    func()
	establishCalls                                              int
	revokeCalls                                                 int
	protocol, sessionID, requestID                              string
	endpoint                                                    string
	ttl                                                         time.Duration
	renewCalls                                                  int
	renewErr                                                    error
	renewProtocol, renewSessionID, renewRequestID, renewLeaseID string
	renewTTL                                                    time.Duration
	renewDeadline                                               time.Time
	leaseID                                                     string
	leaseTTL                                                    time.Duration
	observationDeadline                                         time.Time
}

func (s *shadowProxyStub) EstablishShadowAttachment(_ context.Context, protocol, sessionID, requestID, leaseID string, ttl, leaseTTL time.Duration, observationExpiresAt time.Time) (string, string, time.Time, error) {
	s.establishCalls++
	s.protocol, s.sessionID, s.requestID, s.ttl = protocol, sessionID, requestID, ttl
	s.leaseID, s.leaseTTL, s.observationDeadline = leaseID, leaseTTL, observationExpiresAt
	if s.establishErr != nil {
		return "", "", time.Time{}, s.establishErr
	}
	return s.ticket, s.endpoint, s.expires, nil
}
func (s *shadowProxyStub) RenewShadowAttachment(_ context.Context, protocol, sessionID, requestID, leaseID string, ttl time.Duration, deadline time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.renewCalls++
	s.renewProtocol, s.renewSessionID, s.renewRequestID, s.renewLeaseID = protocol, sessionID, requestID, leaseID
	s.renewTTL, s.renewDeadline = ttl, deadline
	return s.renewErr
}
func (s *shadowProxyStub) RevokeShadowAttachment(_ context.Context, protocol, sessionID, requestID string) error {
	s.revokeCalls++
	if s.onRevoke != nil {
		s.onRevoke()
	}
	return s.revokeErr
}

func TestShadowService_RenewsOnlyPersistedActiveLeaseAndKeepsBusinessDeadline(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	deadline := now.Add(20 * time.Minute)
	request := &domain.ShadowRequest{ID: "shd_0123456789abcdef0123456789abcdef", SessionID: "sess-renew", ObserverUserID: "observer", RequesterUserID: "requester", AccountID: "account-1", Protocol: domain.ShadowProtocolRDP, Status: domain.ShadowActive, ConsentMode: domain.ShadowConsentExplicit, Justification: "Investigate INC-44", TicketReference: "INC-44", DurationMinutes: 30, RequestedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour), ObservationExpiresAt: &deadline, LeaseID: "lease_" + strings.Repeat("a", 64), DecidedAt: func() *time.Time { v := now.Add(-30 * time.Second); return &v }(), Revision: 3}
	repo := &shadowRepositoryStub{current: request, activeRefs: []domain.ShadowLeaseRef{{SessionID: request.SessionID, RequestID: request.ID}}}
	proxy := &shadowProxyStub{}
	svc := application.NewShadowService(nil, repo, nil, nil, nil, nil).WithProxy(proxy).WithClock(func() time.Time { return now })
	n, err := svc.RenewActiveLeases(context.Background(), 20)
	if err != nil || n != 1 {
		t.Fatalf("renewed=%d err=%v", n, err)
	}
	if proxy.renewCalls != 1 || proxy.renewProtocol != domain.ShadowProtocolRDP || proxy.renewSessionID != request.SessionID || proxy.renewRequestID != request.ID || proxy.renewLeaseID != request.LeaseID || proxy.renewTTL != application.ShadowProxyLeaseTTL || !proxy.renewDeadline.Equal(deadline) {
		t.Fatalf("wrong Proxy lease renewal: %+v", proxy)
	}
	if !request.ObservationExpiresAt.Equal(deadline) || request.Status != domain.ShadowActive {
		t.Fatal("renewal changed the durable business deadline or request status")
	}
	// A second Broker replica, with the same durable repository projection and proxy pool,
	// must rediscover and renew the same lease rather than creating a second attachment.
	replicaB := application.NewShadowService(nil, repo, nil, nil, nil, nil).WithProxy(proxy).WithClock(func() time.Time { return now })
	if n, err := replicaB.RenewActiveLeases(context.Background(), 20); err != nil || n != 1 || proxy.renewCalls != 2 {
		t.Fatalf("second Broker replica renewal: renewed=%d calls=%d err=%v", n, proxy.renewCalls, err)
	}
}

func TestShadowService_RenewsAllActiveLeasesAcrossRepositoryPages(t *testing.T) {
	now := time.Now().UTC()
	deadline := now.Add(time.Hour)
	repo := &shadowRepositoryStub{requests: make(map[string]*domain.ShadowRequest)}
	for i := 0; i < 501; i++ {
		sessionID := fmt.Sprintf("session-%04d", i)
		requestID := fmt.Sprintf("shd_%032x", i+1)
		request := &domain.ShadowRequest{ID: requestID, SessionID: sessionID, ObserverUserID: "observer", RequesterUserID: "requester", AccountID: "account-1", Protocol: domain.ShadowProtocolRDP, Status: domain.ShadowActive, ConsentMode: domain.ShadowConsentExplicit, Justification: "Investigate INC-46", TicketReference: "INC-46", DurationMinutes: 30, RequestedAt: now.Add(-time.Minute), ExpiresAt: deadline, ObservationExpiresAt: &deadline, LeaseID: "lease_" + strings.Repeat("a", 64), Revision: 2}
		repo.requests[requestID] = request
		repo.activeRefs = append(repo.activeRefs, domain.ShadowLeaseRef{SessionID: sessionID, RequestID: requestID})
	}
	proxy := &shadowProxyStub{}
	svc := application.NewShadowService(nil, repo, nil, nil, nil, nil).WithProxy(proxy).WithClock(func() time.Time { return now })
	n, err := svc.RenewActiveLeases(context.Background(), 200)
	if err != nil || n != 501 || proxy.renewCalls != 501 {
		t.Fatalf("renewed=%d proxy calls=%d err=%v; want all 501 active leases", n, proxy.renewCalls, err)
	}
}

func TestShadowService_RenewalTransportFailureDoesNotBecomeSuccess(t *testing.T) {
	now := time.Now().UTC()
	deadline := now.Add(time.Minute)
	request := &domain.ShadowRequest{ID: "shd_1123456789abcdef0123456789abcdef", SessionID: "sess-renew-fail", ObserverUserID: "observer", RequesterUserID: "requester", AccountID: "account-1", Protocol: domain.ShadowProtocolVNC, Status: domain.ShadowActive, ConsentMode: domain.ShadowConsentExplicit, Justification: "Investigate INC-45", TicketReference: "INC-45", DurationMinutes: 1, RequestedAt: now.Add(-time.Second), ExpiresAt: deadline, ObservationExpiresAt: &deadline, LeaseID: "lease_" + strings.Repeat("b", 64), DecidedAt: &now, Revision: 3}
	repo := &shadowRepositoryStub{current: request, activeRefs: []domain.ShadowLeaseRef{{SessionID: request.SessionID, RequestID: request.ID}}}
	proxy := &shadowProxyStub{renewErr: errors.New("proxy partition")}
	svc := application.NewShadowService(nil, repo, nil, nil, nil, nil).WithProxy(proxy).WithClock(func() time.Time { return now })
	n, err := svc.RenewActiveLeases(context.Background(), 20)
	if err != nil || n != 0 || proxy.renewCalls != 1 {
		t.Fatalf("renewed=%d calls=%d err=%v", n, proxy.renewCalls, err)
	}
	if request.Status != domain.ShadowActive || !request.ObservationExpiresAt.Equal(deadline) {
		t.Fatal("failed renewal altered Broker authorization state")
	}
}

func TestShadowService_StartObservationArmsExistingProxyAndAuditsBeforeReturningCapability(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	store := infrastructure.NewInMemoryStore()
	if err := store.Save(ctx, &domain.Session{ID: "sess-start", Status: domain.StatusActive, Protocol: "rdp", RequesterID: "requester", PrivilegedAccountID: "account-1", CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	repo := &shadowRepositoryStub{current: &domain.ShadowRequest{ID: "shd_0123456789abcdef0123456789abcdef", SessionID: "sess-start", ObserverUserID: "observer", RequesterUserID: "requester", AccountID: "account-1", Protocol: "rdp", Status: domain.ShadowApproved, ConsentMode: domain.ShadowConsentExplicit, Justification: "Investigate INC-42", TicketReference: "INC-42", DurationMinutes: 30, RequestedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour), Revision: 2}, budget: &domain.ShadowBudget{SessionID: "sess-start", Revision: 1}}
	proxy := &shadowProxyStub{ticket: "proxy-only-ticket", endpoint: "rdp-vnc-proxy:8090", expires: now.Add(application.ShadowProxyTicketTTL)}
	audit := &fakeAudit{}
	svc := application.NewShadowService(store, repo, shadowPolicyStub{policy: domain.ShadowPolicy{Enabled: true, ConsentRequired: true, DefaultDurationMinutes: 30}}, &fakeAuthz{allowed: true}, &fakeMFAActionClient{}, audit).WithProxy(proxy).WithClock(func() time.Time { return now })
	capability, err := svc.StartObservation(ctx, "observer", []string{"auditor"}, "sess-start")
	if err != nil {
		t.Fatal(err)
	}
	if capability.ProxyTicket != "proxy-only-ticket" || capability.ProxyEndpoint != proxy.endpoint || capability.RequestID != repo.current.ID || !capability.ExpiresAt.Equal(proxy.expires) {
		t.Fatalf("capability=%+v", capability)
	}
	if proxy.establishCalls != 1 || proxy.protocol != "rdp" || proxy.sessionID != "sess-start" || proxy.requestID != repo.current.ID || proxy.ttl != application.ShadowProxyTicketTTL {
		t.Fatalf("proxy attachment: %+v", proxy)
	}
	if len(proxy.leaseID) != len("lease_")+64 || !strings.HasPrefix(proxy.leaseID, "lease_") || proxy.leaseTTL != application.ShadowProxyLeaseTTL || repo.current.LeaseID != proxy.leaseID || repo.current.ObservationExpiresAt == nil || !repo.current.ObservationExpiresAt.Equal(proxy.observationDeadline) {
		t.Fatalf("lease was not durably bound to the Proxy deadline: proxy=%+v request=%+v", proxy, repo.current)
	}
	if repo.budget.ActiveRequestID != repo.current.ID || repo.current.Status != domain.ShadowActive || repo.budget.ReservedSeconds != 1800 {
		t.Fatalf("budget/session not activated: request=%+v budget=%+v", repo.current, repo.budget)
	}
	if len(audit.events) != 1 || audit.events[0] != "session.shadow_started" {
		t.Fatalf("start audit: %v", audit.events)
	}
	if _, leaked := audit.details["session.shadow_started"]["proxy_ticket"]; leaked {
		t.Fatal("proxy capability leaked into audit details")
	}
}

func TestShadowService_StartObservationAuditFailureRevokesProxyAndReleasesBudget(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	store := infrastructure.NewInMemoryStore()
	if err := store.Save(ctx, &domain.Session{ID: "sess-start-fail", Status: domain.StatusActive, Protocol: "vnc", RequesterID: "requester", PrivilegedAccountID: "account-1", CreatedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	repo := &shadowRepositoryStub{current: &domain.ShadowRequest{ID: "shd_1123456789abcdef0123456789abcdef", SessionID: "sess-start-fail", ObserverUserID: "observer", RequesterUserID: "requester", AccountID: "account-1", Protocol: "vnc", Status: domain.ShadowApproved, ConsentMode: domain.ShadowConsentExplicit, Justification: "Investigate INC-43", TicketReference: "INC-43", DurationMinutes: 20, RequestedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour), Revision: 2}, budget: &domain.ShadowBudget{SessionID: "sess-start-fail", Revision: 1}}
	proxy := &shadowProxyStub{ticket: "proxy-ticket", endpoint: "rdp-vnc-proxy:8090", expires: now.Add(application.ShadowProxyTicketTTL)}
	audit := &fakeAudit{failing: true}
	svc := application.NewShadowService(store, repo, shadowPolicyStub{policy: domain.ShadowPolicy{Enabled: true, ConsentRequired: true, DefaultDurationMinutes: 30}}, &fakeAuthz{allowed: true}, &fakeMFAActionClient{}, audit).WithProxy(proxy).WithClock(func() time.Time { return now })
	if _, err := svc.StartObservation(ctx, "observer", []string{"auditor"}, "sess-start-fail"); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("audit outage: %v", err)
	}
	if proxy.establishCalls != 1 || proxy.revokeCalls != 1 || !repo.released || repo.current.Status != domain.ShadowApproved || repo.budget.ReservedSeconds != 0 {
		t.Fatalf("failed start left capability/budget active: proxy=%+v request=%+v budget=%+v released=%v", proxy, repo.current, repo.budget, repo.released)
	}
}

func TestShadowService_RequestBindsMFAAndPersistsOnlyRDPVNCObservation(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	store := infrastructure.NewInMemoryStore()
	if err := store.Save(ctx, &domain.Session{ID: "sess-1", Status: domain.StatusActive, Protocol: "rdp", RequesterID: "requester", PrivilegedAccountID: "account-1", CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	authz := &fakeAuthz{allowed: true}
	audit := &fakeAudit{}
	mfa := &fakeMFAActionClient{grant: application.MFAActionGrant{Grant: "one-use-grant"}}
	repo := &shadowRepositoryStub{}
	svc := application.NewShadowService(store, repo, shadowPolicyStub{policy: domain.ShadowPolicy{Enabled: true, ConsentRequired: true, DefaultDurationMinutes: 30}}, authz, mfa, audit).
		WithClock(func() time.Time { return now }).WithIDGenerator(func() (string, error) { return "shd_0123456789abcdef0123456789abcdef", nil })
	request, err := svc.Request(ctx, application.ShadowRequestInput{ActorID: "observer", ActorRoles: []string{"auditor"}, SessionID: "sess-1", Justification: "Investigate incident INC-42", TicketReference: "INC-42", MFAProof: application.MFAActionProof{Challenge: "challenge", Factor: "totp", TOTPCode: "123456"}})
	if err != nil {
		t.Fatal(err)
	}
	if request.Status != domain.ShadowPendingConsent || request.ConsentMode != domain.ShadowConsentExplicit || request.DurationMinutes != 30 || request.ObserverUserID != "observer" || request.RequesterUserID != "requester" {
		t.Fatalf("unexpected request: %+v", request)
	}
	if mfa.verifyBinding.Action != application.ShadowObserveAction || mfa.verifyBinding.SessionID != "sess-1" || mfa.verifyBinding.AccountID != "account-1" || mfa.verifyBinding.Protocol != "rdp" || mfa.consumedGrant != "one-use-grant" {
		t.Fatalf("MFA grant was not bound and consumed: %+v", mfa)
	}
	if len(authz.asked) != 1 || authz.asked[0] != "session:observe session-observe:account:account-1" {
		t.Fatalf("unexpected authorization check: %v", authz.asked)
	}
	if repo.created == nil || len(audit.events) != 1 || audit.events[0] != "session.shadow_requested" {
		t.Fatalf("request/audit not committed: request=%+v events=%v", repo.created, audit.events)
	}
}

func TestShadowService_RefusesSelfObserveDisabledAccountAndSSH(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	store := infrastructure.NewInMemoryStore()
	for _, sess := range []*domain.Session{
		{ID: "self", Status: domain.StatusActive, Protocol: "rdp", RequesterID: "observer", PrivilegedAccountID: "a", CreatedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour)},
		{ID: "disabled", Status: domain.StatusActive, Protocol: "rdp", RequesterID: "requester", PrivilegedAccountID: "a", CreatedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour)},
		{ID: "ssh", Status: domain.StatusActive, Protocol: "ssh", RequesterID: "requester", PrivilegedAccountID: "a", CreatedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour)},
	} {
		if err := store.Save(ctx, sess); err != nil {
			t.Fatal(err)
		}
	}
	mfa := &fakeMFAActionClient{grant: application.MFAActionGrant{Grant: "g"}}
	repo := &shadowRepositoryStub{}
	authz := &fakeAuthz{allowed: true}
	audit := &fakeAudit{}
	mk := func(policy domain.ShadowPolicy) *application.ShadowService {
		return application.NewShadowService(store, repo, shadowPolicyStub{policy: policy}, authz, mfa, audit).WithClock(func() time.Time { return now })
	}
	base := application.ShadowRequestInput{ActorID: "observer", ActorRoles: []string{"auditor"}, Justification: "Investigate incident", TicketReference: "INC-1", MFAProof: application.MFAActionProof{Challenge: "c", Factor: "totp", TOTPCode: "123456"}}
	in := base
	in.SessionID = "self"
	in.ActorID = "observer"
	if _, err := mk(domain.ShadowPolicy{Enabled: true, ConsentRequired: true, DefaultDurationMinutes: 30}).Request(ctx, in); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("self-observation: %v", err)
	}
	in = base
	in.SessionID = "disabled"
	if _, err := mk(domain.ShadowPolicy{Enabled: false, ConsentRequired: true, DefaultDurationMinutes: 30}).Request(ctx, in); !errors.Is(err, domain.ErrShadowDisabled) {
		t.Fatalf("disabled policy: %v", err)
	}
	in = base
	in.SessionID = "ssh"
	if _, err := mk(domain.ShadowPolicy{Enabled: true, ConsentRequired: true, DefaultDurationMinutes: 30}).Request(ctx, in); !errors.Is(err, domain.ErrUnsupportedProtocol) {
		t.Fatalf("SSH observation: %v", err)
	}
	if repo.created != nil || len(audit.events) != 0 {
		t.Fatalf("refusal caused side effects: request=%+v audit=%v", repo.created, audit.events)
	}
}

func TestShadowService_AuditFailureIsFailClosed(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	store := infrastructure.NewInMemoryStore()
	if err := store.Save(ctx, &domain.Session{ID: "sess", Status: domain.StatusActive, Protocol: "vnc", RequesterID: "requester", PrivilegedAccountID: "a", CreatedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	repo := &shadowRepositoryStub{}
	audit := &fakeAudit{failing: true}
	mfa := &fakeMFAActionClient{grant: application.MFAActionGrant{Grant: "g"}}
	svc := application.NewShadowService(store, repo, shadowPolicyStub{policy: domain.ShadowPolicy{Enabled: true, ConsentRequired: true, DefaultDurationMinutes: 30}}, &fakeAuthz{allowed: true}, mfa, audit)
	_, err := svc.Request(ctx, application.ShadowRequestInput{ActorID: "observer", ActorRoles: []string{"auditor"}, SessionID: "sess", Justification: "Investigate incident", TicketReference: "INC-2", MFAProof: application.MFAActionProof{Challenge: "c", Factor: "totp", TOTPCode: "123456"}})
	if !errors.Is(err, domain.ErrUnavailable) || repo.created != nil {
		t.Fatalf("audit outage was not fail-closed: err=%v persisted=%+v", err, repo.created)
	}
}

type shadowEndRepositoryStub struct {
	*shadowRepositoryStub
	actorID, terminalStatus, reasonCode string
}

func (s *shadowEndRepositoryStub) EndShadowObservationWithAudit(_ context.Context, sessionID, requestID, actorID, terminalStatus, reasonCode string, _ time.Time, eventID string) (domain.ShadowEndResult, bool, error) {
	s.actorID, s.terminalStatus, s.reasonCode = actorID, terminalStatus, reasonCode
	if sessionID != s.current.SessionID || requestID != s.current.ID || eventID == "" {
		return domain.ShadowEndResult{}, false, domain.ErrNotFound
	}
	return domain.ShadowEndResult{ConsumedSeconds: 30}, true, nil
}

func TestShadowService_EndByActorRevokesOnlyShadowAndAuditsTheInitiator(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 8, 0, 0, 0, time.UTC)
	store := infrastructure.NewInMemoryStore()
	if err := store.Save(ctx, &domain.Session{ID: "sess-revoke", Status: domain.StatusActive, Protocol: "vnc", RequesterID: "requester", PrivilegedAccountID: "account-1", CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	deadline := now.Add(20 * time.Minute)
	decided := now.Add(-time.Minute)
	base := &shadowRepositoryStub{current: &domain.ShadowRequest{ID: "shd_0123456789abcdef0123456789abcdef", SessionID: "sess-revoke", ObserverUserID: "observer", RequesterUserID: "requester", AccountID: "account-1", Protocol: "vnc", Status: domain.ShadowActive, ConsentMode: domain.ShadowConsentExplicit, Justification: "Investigate INC-42", TicketReference: "INC-42", DurationMinutes: 30, RequestedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour), ObservationExpiresAt: &deadline, DecidedAt: &decided, Revision: 3}}
	repo := &shadowEndRepositoryStub{shadowRepositoryStub: base}
	proxy := &shadowProxyStub{}
	audit := &fakeAudit{}
	authz := &fakeAuthz{allowed: true}
	svc := application.NewShadowService(store, repo, shadowPolicyStub{}, authz, &fakeMFAActionClient{}, audit).WithProxy(proxy).WithClock(func() time.Time { return now }).WithIDGenerator(func() (string, error) { return "event-revoke-1", nil })
	changed, err := svc.EndByActor(ctx, "requester", nil, "sess-revoke", base.current.ID)
	if err != nil || !changed {
		t.Fatalf("requester revoke: changed=%v err=%v", changed, err)
	}
	if proxy.revokeCalls != 1 || repo.actorID != "requester" || repo.terminalStatus != domain.ShadowRevoked || repo.reasonCode != "requester_revoked" {
		t.Fatalf("revocation state: proxy=%+v repo=%+v", proxy, repo)
	}
	if len(audit.events) != 1 || audit.events[0] != "session.shadow_end_requested" || audit.details[audit.events[0]]["shadow_request_id"] != base.current.ID {
		t.Fatalf("revocation audit: %+v", audit)
	}
}

func TestShadowService_ConcurrentProxyClosureMakesExplicitRevokeIdempotent(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 8, 0, 0, 0, time.UTC)
	store := infrastructure.NewInMemoryStore()
	if err := store.Save(ctx, &domain.Session{ID: "sess-revoke-race", Status: domain.StatusActive, Protocol: "vnc", RequesterID: "requester", PrivilegedAccountID: "account-1", CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	deadline, decided := now.Add(20*time.Minute), now.Add(-time.Minute)
	base := &shadowRepositoryStub{current: &domain.ShadowRequest{ID: "shd_3123456789abcdef0123456789abcdef", SessionID: "sess-revoke-race", ObserverUserID: "observer", RequesterUserID: "requester", AccountID: "account-1", Protocol: "vnc", Status: domain.ShadowActive, ConsentMode: domain.ShadowConsentExplicit, Justification: "Investigate INC-45", TicketReference: "INC-45", DurationMinutes: 30, RequestedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour), ObservationExpiresAt: &deadline, DecidedAt: &decided, Revision: 3}}
	repo := &shadowEndRepositoryStub{shadowRepositoryStub: base}
	proxy := &shadowProxyStub{revokeErr: errors.New("proxy revoke raced with observer close")}
	proxy.onRevoke = func() {
		endedAt := now
		base.current.Status = domain.ShadowEnded
		base.current.EndedAt = &endedAt
	}
	audit := &fakeAudit{}
	svc := application.NewShadowService(store, repo, shadowPolicyStub{}, &fakeAuthz{allowed: true}, &fakeMFAActionClient{}, audit).
		WithProxy(proxy).WithClock(func() time.Time { return now }).WithIDGenerator(func() (string, error) { return "event-revoke-race", nil })
	changed, err := svc.EndByActor(ctx, "requester", nil, "sess-revoke-race", base.current.ID)
	if err != nil || changed {
		t.Fatalf("concurrent Proxy closure should make requester revoke an idempotent no-op: changed=%v err=%v", changed, err)
	}
	if proxy.revokeCalls != 1 || repo.terminalStatus != "" {
		t.Fatalf("concurrent closure was incorrectly retried or overwritten: proxy=%+v repo=%+v", proxy, repo)
	}
	if len(audit.events) != 1 || audit.events[0] != "session.shadow_end_requested" {
		t.Fatalf("explicit revoke request was not audited exactly once: %+v", audit.events)
	}
}

func TestShadowService_RevocationDuringProxyPartitionRemainsPendingUntilRetry(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 8, 0, 0, 0, time.UTC)
	store := infrastructure.NewInMemoryStore()
	if err := store.Save(ctx, &domain.Session{ID: "sess-revoke-partition", Status: domain.StatusActive, Protocol: "rdp", RequesterID: "requester", PrivilegedAccountID: "account-1", CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	deadline, decided := now.Add(20*time.Minute), now.Add(-time.Minute)
	base := &shadowRepositoryStub{current: &domain.ShadowRequest{ID: "shd_2123456789abcdef0123456789abcdef", SessionID: "sess-revoke-partition", ObserverUserID: "observer", RequesterUserID: "requester", AccountID: "account-1", Protocol: "rdp", Status: domain.ShadowActive, ConsentMode: domain.ShadowConsentExplicit, Justification: "Investigate INC-44", TicketReference: "INC-44", DurationMinutes: 30, RequestedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour), ObservationExpiresAt: &deadline, DecidedAt: &decided, Revision: 3}}
	repo := &shadowEndRepositoryStub{shadowRepositoryStub: base}
	proxy := &shadowProxyStub{revokeErr: errors.New("deterministic proxy partition")}
	audit := &fakeAudit{}
	eventIDs := []string{"event-revoke-partition-1", "event-revoke-partition-2"}
	nextEventID := 0
	svc := application.NewShadowService(store, repo, shadowPolicyStub{}, &fakeAuthz{allowed: true}, &fakeMFAActionClient{}, audit).
		WithProxy(proxy).WithClock(func() time.Time { return now }).WithIDGenerator(func() (string, error) {
		id := eventIDs[nextEventID]
		nextEventID++
		return id, nil
	})

	changed, err := svc.EndByActor(ctx, "requester", nil, "sess-revoke-partition", base.current.ID)
	if changed || !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("partitioned revoke must remain unconfirmed: changed=%v err=%v", changed, err)
	}
	if repo.terminalStatus != "" || base.current.Status != domain.ShadowActive {
		t.Fatalf("Broker persisted a terminal state before Proxy confirmation: terminal=%q status=%q", repo.terminalStatus, base.current.Status)
	}
	if current, getErr := store.Get(ctx, "sess-revoke-partition"); getErr != nil || current.Status != domain.StatusActive {
		t.Fatalf("Proxy partition affected the requester's primary session: session=%+v err=%v", current, getErr)
	}
	if proxy.revokeCalls != 1 || len(audit.events) != 1 || audit.events[0] != "session.shadow_end_requested" {
		t.Fatalf("partition attempt was not recorded or routed once: proxy=%+v audit=%v", proxy, audit.events)
	}

	// Once the deterministic owner is reachable again, the same requester can retry. Only
	// this acknowledged attempt may commit the terminal state and its durable audit outbox.
	proxy.revokeErr = nil
	changed, err = svc.EndByActor(ctx, "requester", nil, "sess-revoke-partition", base.current.ID)
	if err != nil || !changed {
		t.Fatalf("revoke retry after proxy recovery: changed=%v err=%v", changed, err)
	}
	if repo.terminalStatus != domain.ShadowRevoked || repo.actorID != "requester" || repo.reasonCode != "requester_revoked" {
		t.Fatalf("confirmed retry did not persist requester revocation: %+v", repo)
	}
	if current, getErr := store.Get(ctx, "sess-revoke-partition"); getErr != nil || current.Status != domain.StatusActive {
		t.Fatalf("Shadow revocation closed the requester's primary session: session=%+v err=%v", current, getErr)
	}
	if proxy.revokeCalls != 2 || len(audit.events) != 2 || audit.events[1] != "session.shadow_end_requested" {
		t.Fatalf("retry was not independently audited and sent to the owner: proxy=%+v audit=%v", proxy, audit.events)
	}
}

func TestShadowService_EndByAuthorizedThirdPartyRequiresDedicatedPermission(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 8, 0, 0, 0, time.UTC)
	store := infrastructure.NewInMemoryStore()
	if err := store.Save(ctx, &domain.Session{ID: "sess-third-party", Status: domain.StatusActive, Protocol: "rdp", RequesterID: "requester", PrivilegedAccountID: "account-1", CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	deadline, decided := now.Add(10*time.Minute), now.Add(-time.Minute)
	base := &shadowRepositoryStub{current: &domain.ShadowRequest{ID: "shd_1123456789abcdef0123456789abcdef", SessionID: "sess-third-party", ObserverUserID: "observer", RequesterUserID: "requester", AccountID: "account-1", Protocol: "rdp", Status: domain.ShadowActive, ConsentMode: domain.ShadowConsentExplicit, Justification: "Investigate INC-43", TicketReference: "INC-43", DurationMinutes: 10, RequestedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour), ObservationExpiresAt: &deadline, DecidedAt: &decided, Revision: 3}}
	repo := &shadowEndRepositoryStub{shadowRepositoryStub: base}
	authz := &fakeAuthz{allowed: true}
	svc := application.NewShadowService(store, repo, shadowPolicyStub{}, authz, &fakeMFAActionClient{}, &fakeAudit{}).WithProxy(&shadowProxyStub{}).WithClock(func() time.Time { return now }).WithIDGenerator(func() (string, error) { return "event-revoke-2", nil })
	if changed, err := svc.EndByActor(ctx, "security-operator", []string{"security-operator"}, "sess-third-party", base.current.ID); err != nil || !changed {
		t.Fatalf("authorized third-party revoke: %v %v", changed, err)
	}
	if len(authz.asked) != 1 || authz.asked[0] != "session:observe:revoke session-observe:account:account-1" {
		t.Fatalf("dedicated permission not checked: %v", authz.asked)
	}
	if repo.actorID != "security-operator" || repo.reasonCode != "authorized_revoke" {
		t.Fatalf("third-party provenance lost: %+v", repo)
	}
}

func TestShadowService_AvailabilityRequiresServerPolicyAuthorizationAndFreeBudget(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 8, 0, 0, 0, time.UTC)
	store := infrastructure.NewInMemoryStore()
	if err := store.Save(ctx, &domain.Session{ID: "sess-available", Status: domain.StatusActive, Protocol: "vnc", RequesterID: "requester", PrivilegedAccountID: "account-1", CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	repo := &shadowRepositoryStub{}
	authz := &fakeAuthz{allowed: true}
	svc := application.NewShadowService(store, repo, shadowPolicyStub{policy: domain.ShadowPolicy{Enabled: true, ConsentRequired: true, DefaultDurationMinutes: 30}}, authz, &fakeMFAActionClient{}, &fakeAudit{}).WithClock(func() time.Time { return now })
	available, err := svc.Availability(ctx, "observer", []string{"auditor"}, "sess-available")
	if err != nil || !available {
		t.Fatalf("eligible session unavailable: %v %v", available, err)
	}
	if len(authz.asked) != 1 || authz.asked[0] != "session:observe session-observe:account:account-1" {
		t.Fatalf("availability skipped dedicated authorization: %v", authz.asked)
	}
	active := &domain.ShadowRequest{ID: "shd_0123456789abcdef0123456789abcdef", SessionID: "sess-available", ObserverUserID: "observer", RequesterUserID: "requester", AccountID: "account-1", Protocol: "vnc", Status: domain.ShadowActive, ConsentMode: domain.ShadowConsentExplicit, Justification: "Investigate INC-42", TicketReference: "INC-42", DurationMinutes: 30, RequestedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour), Revision: 2}
	repo.current = active
	available, err = svc.Availability(ctx, "observer", []string{"auditor"}, "sess-available")
	if err != nil || available {
		t.Fatalf("active request incorrectly available: %v %v", available, err)
	}
}

func TestShadowService_EndByActorFailsClosedOnAuditOrProxyPartition(t *testing.T) {
	for _, tc := range []struct {
		name           string
		auditFails     bool
		proxyFails     bool
		wantProxyCalls int
	}{
		{name: "audit unavailable", auditFails: true, wantProxyCalls: 0},
		{name: "proxy unavailable", proxyFails: true, wantProxyCalls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			now := time.Now().UTC()
			store := infrastructure.NewInMemoryStore()
			if err := store.Save(ctx, &domain.Session{ID: "sess-fail-close", Status: domain.StatusActive, Protocol: "vnc", RequesterID: "requester", PrivilegedAccountID: "account-1", CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)}); err != nil {
				t.Fatal(err)
			}
			deadline, decided := now.Add(10*time.Minute), now.Add(-time.Minute)
			base := &shadowRepositoryStub{current: &domain.ShadowRequest{ID: "shd_2123456789abcdef0123456789abcdef", SessionID: "sess-fail-close", ObserverUserID: "observer", RequesterUserID: "requester", AccountID: "account-1", Protocol: "vnc", Status: domain.ShadowActive, ConsentMode: domain.ShadowConsentExplicit, Justification: "Investigate INC-44", TicketReference: "INC-44", DurationMinutes: 10, RequestedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour), ObservationExpiresAt: &deadline, DecidedAt: &decided, Revision: 3}}
			repo := &shadowEndRepositoryStub{shadowRepositoryStub: base}
			proxy := &shadowProxyStub{}
			if tc.proxyFails {
				proxy.revokeErr = errors.New("proxy partition")
			}
			audit := &fakeAudit{failing: tc.auditFails}
			svc := application.NewShadowService(store, repo, shadowPolicyStub{}, &fakeAuthz{allowed: true}, &fakeMFAActionClient{}, audit).WithProxy(proxy).WithClock(func() time.Time { return now }).WithIDGenerator(func() (string, error) { return "event-revoke-failure", nil })
			if changed, err := svc.EndByActor(ctx, "requester", nil, "sess-fail-close", base.current.ID); !errors.Is(err, domain.ErrUnavailable) || changed {
				t.Fatalf("failure was reported as success: changed=%v err=%v", changed, err)
			}
			if proxy.revokeCalls != tc.wantProxyCalls || repo.actorID != "" {
				t.Fatalf("fail-closed ordering violated: proxy calls=%d repository actor=%q", proxy.revokeCalls, repo.actorID)
			}
		})
	}
}
