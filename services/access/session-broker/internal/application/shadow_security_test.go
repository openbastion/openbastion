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

type shadowPolicyStub struct {
	policy domain.ShadowPolicy
	err    error
}

func (s shadowPolicyStub) GetShadowPolicy(context.Context, string) (domain.ShadowPolicy, error) {
	return s.policy, s.err
}

type shadowRepositoryStub struct {
	domain.ShadowRepository
	created   *domain.ShadowRequest
	current   *domain.ShadowRequest
	createErr error
	decided   bool
}

func (s *shadowRepositoryStub) CreateShadowRequest(_ context.Context, request *domain.ShadowRequest) error {
	if s.createErr != nil {
		return s.createErr
	}
	cp := *request
	s.created = &cp
	s.current = &cp
	return nil
}
func (s *shadowRepositoryStub) GetShadowRequest(context.Context, string, string) (*domain.ShadowRequest, *domain.ShadowBudget, error) {
	if s.current == nil {
		return nil, nil, domain.ErrNotFound
	}
	cp := *s.current
	return &cp, &domain.ShadowBudget{SessionID: cp.SessionID, Revision: 1}, nil
}
func (s *shadowRepositoryStub) CurrentShadowRequest(_ context.Context, _ string) (*domain.ShadowRequest, *domain.ShadowBudget, error) {
	if s.current == nil {
		return nil, nil, domain.ErrNotFound
	}
	cp := *s.current
	return &cp, &domain.ShadowBudget{SessionID: cp.SessionID, Revision: 1}, nil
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

func TestShadowService_RequestBindsMFAAndPersistsOnlyRDPVNCObservation(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	store := infrastructure.NewInMemoryStore()
	if err := store.Save(ctx, &domain.Session{ID: "sess-1", Status: domain.StatusActive, Protocol: "rdp", RequestedBy: "requester", PrivilegedAccountID: "account-1", CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)}); err != nil {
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
		{ID: "self", Status: domain.StatusActive, Protocol: "rdp", RequestedBy: "observer", PrivilegedAccountID: "a", CreatedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour)},
		{ID: "disabled", Status: domain.StatusActive, Protocol: "rdp", RequestedBy: "requester", PrivilegedAccountID: "a", CreatedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour)},
		{ID: "ssh", Status: domain.StatusActive, Protocol: "ssh", RequestedBy: "requester", PrivilegedAccountID: "a", CreatedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour)},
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
	if err := store.Save(ctx, &domain.Session{ID: "sess", Status: domain.StatusActive, Protocol: "vnc", RequestedBy: "requester", PrivilegedAccountID: "a", CreatedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour)}); err != nil {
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
