package application_test

// A session an administrator opened for somebody else keeps both identities (ADR-0207): the holder is
// the only one who uses it, the administrator may read it and end it, and neither decides on it.
// These sessions are stored as the Broker stores them; opening one is in on_behalf_open_test.go.

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

const (
	launcher    = "u_admin"
	beneficiary = "u_holder"
	stranger    = "u_stranger"
)

func onBehalf(s *domain.Session) { s.RequesterID, s.OnBehalfOf = launcher, beneficiary }

// people is an Authentication Service that answers for each person apart.
type people struct {
	mu     sync.Mutex
	users  map[string]domain.UserAuthorization
	askedA []string
	silent string // a person nobody answers about
}

func (p *people) GetUserAuthorization(_ context.Context, id string) (domain.UserAuthorization, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.askedA = append(p.askedA, id)
	if id == p.silent {
		return domain.UserAuthorization{}, errors.New("authentication service unreachable")
	}
	return p.users[id], nil
}

func (p *people) disable(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.users[id] = domain.UserAuthorization{Exists: true, Roles: []string{}}
}

func onBehalfFixture() (*reevaluationFixture, *people) {
	f := newReevaluationFixture()
	p := &people{users: map[string]domain.UserAuthorization{launcher: activeSRE, beneficiary: activeSRE, stranger: activeSRE}}
	f.broker = application.NewSessionBrokerService(f.store, f.authz, &fakeVaultAuthorizer{}, f.audit, f.accounts, f.proxy, p).
		WithBreakGlass(30).WithClock(f.clock.Now).WithRDP(true).WithWorkflowApprovalClient(f.workflow).
		WithReevaluation(f.store, reevaluationInterval, reevaluationGrace).WithMFAActionClient(&fakeMFAActionClient{})
	return f, p
}

func TestOnBehalf_OnlyTheHolderConnects(t *testing.T) {
	ctx := context.Background()
	connections := map[string]func(*application.SessionBrokerService, string) (string, error){
		"connect": func(b *application.SessionBrokerService, who string) (string, error) {
			_, ticket, _, err := b.Connect(ctx, "s", who)
			return ticket, err
		},
		"terminal": func(b *application.SessionBrokerService, who string) (string, error) {
			_, ticket, _, _, control, err := b.ConnectDetailsWithProxyControl(ctx, "s", who, domain.ScreenChoice{})
			if err == nil && control != "ssh-proxy:9000" {
				return ticket, errors.New("the holder was given no control endpoint")
			}
			return ticket, err
		},
		"files": func(b *application.SessionBrokerService, who string) (string, error) {
			_, ticket, _, _, _, _, err := b.ConnectDetailsWithBrowserSFTP(ctx, "s", who, domain.ScreenChoice{})
			return ticket, err
		},
	}
	for name, connect := range connections {
		t.Run(name, func(t *testing.T) {
			f, _ := onBehalfFixture()
			f.accounts.browserSFTPPolicy = domain.BrowserSFTPPolicy{UploadEnabled: true}
			f.proxy.proxyControlEndpoint = "ssh-proxy:9000"
			f.save(t, "s", onBehalf)
			for _, who := range []string{launcher, stranger, ""} {
				if ticket, err := connect(f.broker, who); !errors.Is(err, domain.ErrForbidden) || ticket != "" {
					t.Fatalf("%q: ticket %q, %v; want a refusal", who, ticket, err)
				}
			}
			if f.proxy.calls != 0 || f.audit.count("session.connect") != 0 {
				t.Fatalf("a refused connection reached the proxy: %d, %+v", f.proxy.calls, f.audit.events)
			}
			if ticket, err := connect(f.broker, beneficiary); err != nil || ticket == "" {
				t.Fatalf("the holder: %q, %v", ticket, err)
			}
			if f.proxy.sshTunnelActorID != beneficiary {
				t.Fatalf("the proxy was told the session is %q's", f.proxy.sshTunnelActorID)
			}
			if e := f.audit.events[len(f.audit.events)-1]; e.action != "session.connect" || e.actor != beneficiary || !e.success {
				t.Fatalf("the connection is written as %+v", e)
			}
		})
	}
}

func TestOnBehalf_TheScreenProxyIsToldTheHolder(t *testing.T) {
	f, _ := onBehalfFixture()
	f.save(t, "s", func(s *domain.Session) { onBehalf(s); s.Protocol = "rdp" })
	if _, _, _, err := f.broker.Connect(context.Background(), "s", launcher); !errors.Is(err, domain.ErrForbidden) || f.proxy.calls != 0 {
		t.Fatalf("the administrator: %v, %d calls to the proxy", err, f.proxy.calls)
	}
	if _, _, _, err := f.broker.Connect(context.Background(), "s", beneficiary); err != nil || f.proxy.lastScreenRequesterID != beneficiary {
		t.Fatalf("the holder: %v, the proxy was told %q", err, f.proxy.lastScreenRequesterID)
	}
}

func TestOnBehalf_OnlyTheHolderTypesASecret(t *testing.T) {
	f, _ := onBehalfFixture()
	f.save(t, "s", onBehalf)
	for _, action := range []string{"secret:inject", "secret:paste"} {
		for _, r := range []string{application.SecretInjectResourcePrefix, application.SecretPasteResourcePrefix} {
			f.authz.allow[r+acct] = true
		}
		if _, err := f.broker.StartSecretActionStepUp(context.Background(), launcher, []string{"sre"}, "s", action); !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("%s by the administrator: %v", action, err)
		}
		if _, err := f.broker.StartSecretActionStepUp(context.Background(), beneficiary, []string{"sre"}, "s", action); err != nil {
			t.Fatalf("%s by the holder: %v", action, err)
		}
	}
}

func TestOnBehalf_TheRightsAskedAgainAreTheHolders(t *testing.T) {
	f, p := onBehalfFixture()
	f.save(t, "s", onBehalf)
	p.disable(launcher)
	f.sweep(t)
	if f.status(t, "s") != domain.StatusActive || !slices.Equal(p.askedA, []string{beneficiary}) {
		t.Fatalf("the administrator is disabled: session %s, asked about %v; want it open, and only the holder asked", f.status(t, "s"), p.askedA)
	}
	if _, _, _, err := f.broker.Connect(context.Background(), "s", beneficiary); err != nil {
		t.Fatalf("the holder still connects: %v", err)
	}
	p.disable(beneficiary)
	if _, _, _, err := f.broker.Connect(context.Background(), "s", beneficiary); !errors.Is(err, domain.ErrAccessRevoked) {
		t.Fatalf("a disabled holder connects: %v", err)
	}
	f.clock.advance(reevaluationInterval)
	f.sweep(t)
	if f.status(t, "s") != domain.StatusTerminated {
		t.Fatalf("the holder is disabled: session %s, want it cut", f.status(t, "s"))
	}
	if d := f.details(t, "session.terminate"); d["cause"] != "user_inactive" {
		t.Fatalf("cause %v", d)
	}
}

func TestOnBehalf_BothReadAndEndIt_AStrangerNeither(t *testing.T) {
	ctx := context.Background()
	for _, who := range []string{launcher, beneficiary} {
		f, _ := onBehalfFixture()
		f.save(t, "s", onBehalf)
		if s, err := f.broker.GetSession(ctx, "s", who, nil); err != nil || s.RequesterID != launcher || s.OnBehalfOf != beneficiary {
			t.Fatalf("%s reads %+v, %v", who, s, err)
		}
		if _, err := f.broker.GetSession(ctx, "s", stranger, nil); !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("a stranger reads it: %v", err)
		}
		if _, err := f.broker.TerminateSession(ctx, "s", stranger, nil); !errors.Is(err, domain.ErrForbidden) || f.proxy.revokeCalls != 0 {
			t.Fatalf("a stranger ends it: %v", err)
		}
		if _, err := f.broker.TerminateSession(ctx, "s", who, nil); err != nil || f.status(t, "s") != domain.StatusTerminated {
			t.Fatalf("%s ends it: %v, %s", who, err, f.status(t, "s"))
		}
		if e := f.audit.events[len(f.audit.events)-1]; e.action != "session.terminate" || e.actor != who || !e.success {
			t.Fatalf("the end is written as %+v, want %s's", e, who)
		}
	}
}

// pendingOnBehalf is a request of launcher for beneficiary, waiting for the approver Workflow assigned.
func pendingOnBehalf(t *testing.T, from string) *approvalFixture {
	t.Helper()
	f, _ := newGatedFixture(t, sessionRes, sessionApproveRes, onBehalfRes)
	now := f.clock.Now()
	s := &domain.Session{ID: "s", Status: domain.StatusPendingApproval, Protocol: "ssh", RequesterID: from, OnBehalfOf: beneficiary,
		PrivilegedAccountID: acct, Justification: "vendor visit", ApprovalRequired: true, Ticket: goodTicket, DurationMinutes: 45,
		CreatedAt: now, ExpiresAt: now.Add(10 * time.Minute)}
	if ok, err := f.store.SavePendingWithWorkflowOutbox(context.Background(), s, 5, now); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err := f.broker.DispatchWorkflowOutbox(context.Background()); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestOnBehalf_NeitherOfTheTwoDecides(t *testing.T) {
	f := pendingOnBehalf(t, launcher)
	if got := f.workflow.creates; len(got) != 1 || got[0].RequesterUserID != beneficiary || got[0].InitiatorUserID != launcher {
		t.Fatalf("Workflow was asked for the approver of %+v, want the holder's", got)
	}
	items, total, _, err := f.broker.ListPendingApprovals(context.Background(), approver, []string{"lead"}, 1, 20)
	if err != nil || total != 1 || items[0].RequesterID != launcher || items[0].OnBehalfOf != beneficiary {
		t.Fatalf("the approver's queue: %v, %d, %v", items, total, err)
	}
	for _, who := range []string{launcher, beneficiary} {
		if _, err := f.approve("s", who); !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("%s approves: %v", who, err)
		}
		if e := f.audit.events[len(f.audit.events)-1]; e.actor != who || e.action != "session.approval_approved" || e.success {
			t.Fatalf("the refusal is written as %+v", e)
		}
		if _, err := f.broker.RejectBreakGlass(context.Background(), "s", who, []string{"lead"}); !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("%s rejects: %v", who, err)
		}
	}
	if s, err := f.approve("s", approver); err != nil || s.Status != domain.StatusActive || s.OnBehalfOf != beneficiary {
		t.Fatalf("the approver: %+v, %v", s, err)
	}
}

// The administrator may well be the approver of the person they open a session for: whoever decides
// then, the assignment itself is not one the Broker takes.
func TestOnBehalf_AnAdministratorAssignedAsApproverIsNotTaken(t *testing.T) {
	f := pendingOnBehalf(t, approver)
	if _, err := f.approve("s", approver); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("the administrator approves their own request: %v", err)
	}
	if _, err := f.approve("s", stranger); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("an assignment to the administrator: %v, want ErrUnavailable", err)
	}
	if s, _ := f.store.Get(context.Background(), "s"); s.Status != domain.StatusPendingApproval {
		t.Fatalf("status %s", s.Status)
	}
}

// Nor is one to the holder, who is refused as a party before Workflow is asked anything.
func TestOnBehalf_AHolderAssignedAsApproverIsNotTaken(t *testing.T) {
	f := pendingOnBehalf(t, launcher)
	for id, r := range f.workflow.requests {
		r.ApproverUserID = beneficiary
		f.workflow.requests[id] = r
	}
	if _, err := f.approve("s", beneficiary); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("the holder approves the session opened for them: %v, want ErrForbidden", err)
	}
	if _, err := f.approve("s", stranger); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("an assignment to the holder: %v, want ErrUnavailable", err)
	}
}

// Break-glass is refused on behalf of somebody else (ADR-0207 § 8). A row that would carry both is still
// decided and reviewed by neither of the two.
func TestOnBehalf_NeitherOfTheTwoDecidesOrReviewsABreakGlass(t *testing.T) {
	ctx := context.Background()
	f, _ := onBehalfFixture()
	f.authz.allow[breakGlassRes], f.authz.allow[onBehalfRes] = true, true // asked again at the approval
	f.authz.allow[application.BreakGlassApproveResourcePrefix+acct] = true
	f.authz.allow[application.BreakGlassReviewResourcePrefix+acct] = true
	f.save(t, "pending", func(s *domain.Session) {
		onBehalf(s)
		s.Status, s.BreakGlass, s.DurationMinutes = domain.StatusPendingApproval, true, 15
	})
	f.save(t, "ended", func(s *domain.Session) {
		onBehalf(s)
		s.Status, s.BreakGlass, s.ReviewOwed = domain.StatusTerminated, true, true
	})
	for _, who := range []string{launcher, beneficiary} {
		if _, err := f.broker.ApproveBreakGlass(ctx, "pending", who, []string{"lead"}); !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("%s approves: %v", who, err)
		}
		if _, n, _, err := f.broker.ListPendingApprovals(ctx, who, []string{"lead"}, 1, 20); err != nil || n != 0 {
			t.Fatalf("%s is shown %d requests to decide (%v)", who, n, err)
		}
		if _, err := f.broker.ReviewBreakGlass(ctx, "ended", who, []string{"lead"}, "justified", "seen with the vendor"); !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("%s reviews: %v", who, err)
		}
		if _, n, _, err := f.broker.ListReviewsDue(ctx, who, []string{"lead"}, 1, 20); err != nil || n != 0 {
			t.Fatalf("%s is shown %d reviews (%v)", who, n, err)
		}
	}
	if _, n, _, err := f.broker.ListPendingApprovals(ctx, stranger, []string{"lead"}, 1, 20); err != nil || n != 1 {
		t.Fatalf("a third person is shown %d requests (%v), want one", n, err)
	}
	if _, n, _, err := f.broker.ListReviewsDue(ctx, stranger, []string{"lead"}, 1, 20); err != nil || n != 1 {
		t.Fatalf("a third person is shown %d reviews (%v), want one", n, err)
	}
	if _, err := f.broker.ReviewBreakGlass(ctx, "ended", stranger, []string{"lead"}, "justified", "seen with the vendor"); err != nil {
		t.Fatalf("a third person reviews: %v", err)
	}
	if _, err := f.broker.ApproveBreakGlass(ctx, "pending", stranger, []string{"lead"}); err != nil {
		t.Fatalf("a third person approves: %v", err)
	}
}

func TestOnBehalf_ItIsAmongTheHoldersSessions_NotTheAdministrators(t *testing.T) {
	f, store := mineFixture(t)
	f.save(t, domain.Session{ID: "for_alice", RequesterID: "u_bob", OnBehalfOf: "u_alice", PrivilegedAccountID: "acct-db", CreatedAt: f.now.Add(-time.Minute)})
	if r, err := f.broker.MySessions(context.Background(), "u_alice", application.MySessionsRequest{}); err != nil ||
		statuses(r) != "[for_alice:terminated a_live:active a_lapsed:expired a_old:terminated]" {
		t.Fatalf("the holder's: %s, %v", statuses(r), err)
	}
	if r, err := f.broker.MySessions(context.Background(), "u_bob", application.MySessionsRequest{}); err != nil || statuses(r) != "[b_other:terminated]" {
		t.Fatalf("the administrator's: %s, %v", statuses(r), err)
	}
	// A store that gave the administrator the holder's session is not believed.
	store.foreign, store.foreignOnBehalfOf = true, "u_alice"
	if r, err := f.broker.MySessions(context.Background(), "u_bob", application.MySessionsRequest{}); err == nil || len(r.Sessions) != 0 {
		t.Fatalf("a row that is not theirs: %s, %v", statuses(r), err)
	}
}

func TestOnBehalf_TheSearchFindsEitherName_AndEitherSeesItWithoutAPolicy(t *testing.T) {
	f := newSearchFixture()
	f.save(t, domain.Session{ID: "s", RequesterID: launcher, OnBehalfOf: beneficiary, PrivilegedAccountID: "acct-db", CreatedAt: f.now.Add(-time.Hour)})
	for _, who := range []string{launcher, beneficiary} {
		for _, text := range []string{launcher, "HOLDER"} {
			if r, err := f.search(who, text); err != nil || !slices.Equal(foundIDs(r), []string{"s"}) {
				t.Fatalf("%s looks for %q: %v, %v", who, text, foundIDs(r), err)
			}
		}
	}
	if r, err := f.search(stranger, launcher); err != nil || len(r.Sessions) != 0 {
		t.Fatalf("a stranger finds %v, %v", foundIDs(r), err)
	}
}

func onBehalfScreen(t *testing.T, now time.Time) *infrastructure.InMemoryStore {
	t.Helper()
	store := infrastructure.NewInMemoryStore()
	if err := store.Save(context.Background(), &domain.Session{ID: "s", Status: domain.StatusActive, Protocol: "rdp", RequesterID: launcher, OnBehalfOf: beneficiary,
		PrivilegedAccountID: "a", CreatedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	return store
}

// The person observed is the holder: they are asked for their consent and cannot observe themselves;
// the administrator observes like anybody else with the right.
func TestOnBehalf_TheHolderIsTheOneObserved(t *testing.T) {
	ctx, now := context.Background(), time.Now().UTC()
	proof := application.MFAActionProof{Challenge: "c", Factor: "totp", TOTPCode: "123456"}
	journal := &journalAudit{}
	base := &shadowRepositoryStub{}
	repo := &shadowEndRepositoryStub{shadowRepositoryStub: base}
	proxy := &shadowProxyStub{ticket: "t", endpoint: "p:1", expires: now.Add(application.ShadowProxyTicketTTL)}
	svc := application.NewShadowService(onBehalfScreen(t, now), repo, shadowPolicyStub{policy: domain.ShadowPolicy{Enabled: true, DefaultDurationMinutes: 30}},
		&fakeAuthz{allowed: true}, &fakeMFAActionClient{grant: application.MFAActionGrant{Grant: "g"}}, journal).
		WithProxy(proxy).WithClock(func() time.Time { return now })
	in := application.ShadowRequestInput{ActorID: beneficiary, ActorRoles: []string{"auditor"}, SessionID: "s", Justification: "Investigate incident", TicketReference: "INC-1", MFAProof: proof}
	if _, err := svc.Request(ctx, in); !errors.Is(err, domain.ErrForbidden) || base.created != nil {
		t.Fatalf("the holder observes themselves: %v", err)
	}
	if ok, err := svc.Availability(ctx, beneficiary, []string{"auditor"}, "s"); ok || err != nil {
		t.Fatalf("offered to the holder: %v, %v", ok, err)
	}
	if ok, err := svc.Availability(ctx, launcher, []string{"auditor"}, "s"); !ok || err != nil {
		t.Fatalf("offered to the administrator: %v, %v", ok, err)
	}
	in.ActorID = launcher
	request, err := svc.Request(ctx, in)
	if err != nil || request.RequesterUserID != beneficiary || request.ObserverUserID != launcher {
		t.Fatalf("the request: %+v, %v", request, err)
	}
	if r, err := svc.Current(ctx, beneficiary, "s"); err != nil || r == nil {
		t.Fatalf("the holder is not shown who asks: %+v, %v", r, err)
	}
	if ok, err := svc.AcknowledgeNotification(ctx, launcher, "s", request.ID); ok || !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("the administrator answers for the holder: %v, %v", ok, err)
	}
	if ok, err := svc.AcknowledgeNotification(ctx, beneficiary, "s", request.ID); !ok || err != nil {
		t.Fatalf("the holder's banner: %v, %v", ok, err)
	}
	if _, err := svc.StartObservation(ctx, launcher, []string{"auditor"}, "s"); err != nil {
		t.Fatalf("the observation starts: %v", err)
	}
	if ok, err := svc.EndByActor(ctx, beneficiary, nil, "s", request.ID); !ok || err != nil || repo.reasonCode != "requester_revoked" {
		t.Fatalf("the holder ends it: %v, %v, %q", ok, err, repo.reasonCode)
	}
	everyEventNamesBoth(t, journal, launcher, beneficiary)
}

func TestOnBehalf_TheHolderIsTheOneTakenOver(t *testing.T) {
	ctx, now := context.Background(), time.Now().UTC()
	repo, proxy := &takeoverRepositoryStub{}, &takeoverProxyStub{expires: now.Add(application.TakeoverProxyTicketTTL)}
	audit := &fakeAudit{}
	proxy.audit = audit
	svc := application.NewTakeoverService(onBehalfScreen(t, now), repo, shadowPolicyStub{policy: domain.ShadowPolicy{Enabled: true, DefaultDurationMinutes: 5, TakeoverMaxMinutes: 15}},
		&fakeAuthz{allowed: true}, &fakeMFAActionClient{grant: application.MFAActionGrant{Grant: "g"}}, audit).
		WithProxy(proxy).WithClock(func() time.Time { return now })
	in := application.TakeoverRequestInput{ActorID: beneficiary, ActorRoles: []string{"operator"}, SessionID: "s", Mode: domain.TakeoverModeShared,
		Justification: "Assist with incident", TicketReference: "INC-42", DurationMinutes: 5}
	if _, err := svc.Request(ctx, in); !errors.Is(err, domain.ErrForbidden) || repo.request != nil {
		t.Fatalf("the holder takes over their own session: %v", err)
	}
	in.ActorID = launcher
	request, err := svc.Request(ctx, in)
	if err != nil || request.RequesterUserID != beneficiary || request.AdminUserID != launcher {
		t.Fatalf("the request: %+v, %v", request, err)
	}
	if ok, err := svc.AcknowledgeNotification(ctx, launcher, "s", request.ID); ok || !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("the administrator answers for the holder: %v, %v", ok, err)
	}
	if ok, err := svc.AcknowledgeNotification(ctx, beneficiary, "s", request.ID); !ok || err != nil {
		t.Fatalf("the holder's banner: %v, %v", ok, err)
	}
	if _, err := svc.StartTakeover(ctx, launcher, []string{"operator"}, "s", request.ID); err != nil || !repo.started {
		t.Fatalf("the takeover starts: %v", err)
	}
	for action, d := range audit.details {
		if d["requested_by"] != launcher || d["on_behalf_of"] != beneficiary {
			t.Errorf("%s names %v", action, d)
		}
	}
	if len(audit.details) < 3 {
		t.Errorf("events with details: %v", audit.details)
	}
}
