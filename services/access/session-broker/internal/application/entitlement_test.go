package application_test

// The right that opened a session is asked for again (ADR-0223): at connect, at the approval of a
// request that waits, and by the sweep.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

// directory is Authentication: one answer for every user, and how often it was asked.
type directory struct {
	mu    sync.Mutex
	user  domain.UserAuthorization
	err   error
	asked int
}

func (d *directory) GetUserAuthorization(context.Context, string) (domain.UserAuthorization, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.asked++
	return d.user, d.err
}

func (d *directory) set(user domain.UserAuthorization, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.user, d.err = user, err
}

type reevaluationFixture struct {
	broker   *application.SessionBrokerService
	store    *infrastructure.InMemoryStore
	authz    *resourceAuthz
	accounts *fakeAccountLookup
	users    *directory
	audit    *journalAudit
	proxy    *fakeProxyClient
	workflow *fakeWorkflowClient
	clock    *fakeClock
}

const reevaluationInterval, reevaluationGrace = time.Minute, 5 * time.Minute

var activeSRE = domain.UserAuthorization{Exists: true, Active: true, Roles: []string{"sre"}}

func newReevaluationFixture() *reevaluationFixture {
	f := &reevaluationFixture{
		store: infrastructure.NewInMemoryStore(), authz: &resourceAuthz{allow: map[string]bool{sessionRes: true}},
		accounts: &fakeAccountLookup{}, users: &directory{user: activeSRE}, audit: &journalAudit{}, proxy: &fakeProxyClient{},
		workflow: newFakeWorkflowClient(), clock: &fakeClock{t: time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)},
	}
	f.workflow.now = f.clock.Now
	f.broker = application.NewSessionBrokerService(f.store, f.authz, &fakeVaultAuthorizer{}, f.audit, f.accounts, f.proxy, f.users).
		WithBreakGlass(30).WithClock(f.clock.Now).WithRDP(true).WithWorkflowApprovalClient(f.workflow).
		WithReevaluation(f.store, reevaluationInterval, reevaluationGrace)
	return f
}

// save stores an active session of requester, as change makes it.
func (f *reevaluationFixture) save(t *testing.T, id string, change func(*domain.Session)) {
	t.Helper()
	now := f.clock.Now()
	s := &domain.Session{ID: id, Status: domain.StatusActive, Protocol: "ssh", RequesterID: requester, PrivilegedAccountID: acct,
		Justification: "j", CreatedAt: now, ExpiresAt: now.Add(2 * time.Hour), DurationMinutes: 120}
	if change != nil {
		change(s)
	}
	if err := f.store.Save(context.Background(), s); err != nil {
		t.Fatal(err)
	}
}

func (f *reevaluationFixture) status(t *testing.T, id string) domain.SessionStatus {
	t.Helper()
	s, err := f.store.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return s.Status
}

func (f *reevaluationFixture) sweep(t *testing.T) {
	t.Helper()
	if err := f.broker.ReevaluateDue(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// details of the only event of that action.
func (f *reevaluationFixture) details(t *testing.T, action string) map[string]string {
	t.Helper()
	if n := f.audit.count(action); n != 1 {
		t.Fatalf("%d %s events, want one: %+v", n, action, f.audit.events)
	}
	for i, e := range f.audit.events {
		if e.action == action {
			for key := range f.audit.details[i] {
				if strings.Trim(key, "abcdefghijklmnopqrstuvwxyz0123456789_.") != "" {
					t.Fatalf("the Audit Service refuses an event whose detail is named %q", key)
				}
			}
			return f.audit.details[i]
		}
	}
	return nil
}

// lostRights are the ways a right goes, each with what the session held.
var lostRights = []struct {
	name, cause string
	session     func(*domain.Session)
	allow       []string
	lose        func(*reevaluationFixture)
}{
	{"the user is disabled", "user_inactive", nil, nil, func(f *reevaluationFixture) { f.users.user = domain.UserAuthorization{Exists: true, Roles: []string{}} }},
	{"the user is gone", "user_inactive", nil, nil, func(f *reevaluationFixture) { f.users.user = domain.UserAuthorization{} }},
	{"the account is disabled", "account_disabled", nil, nil, func(f *reevaluationFixture) { f.accounts.checkErr = domain.ErrAccountNotFound }},
	{"the policy is gone", "policy", nil, nil, func(f *reevaluationFixture) { delete(f.authz.allow, sessionRes) }},
	{"the break-glass policy is gone", "policy", func(s *domain.Session) { s.BreakGlass = true }, []string{breakGlassRes},
		func(f *reevaluationFixture) { delete(f.authz.allow, breakGlassRes) }},
	{"the tunnel is gone", "capability", func(s *domain.Session) { s.SSHTunnelAllowed = true }, []string{application.SSHTunnelResourcePrefix + acct},
		func(f *reevaluationFixture) { delete(f.authz.allow, application.SSHTunnelResourcePrefix+acct) }},
	{"pasting is gone", "capability", func(s *domain.Session) { s.Protocol, s.ClipboardToTarget = "rdp", true }, []string{application.ClipboardToTargetResourcePrefix + acct},
		func(f *reevaluationFixture) { delete(f.authz.allow, application.ClipboardToTargetResourcePrefix+acct) }},
	{"copying is gone", "capability", func(s *domain.Session) { s.Protocol, s.ClipboardFromTarget = "rdp", true }, []string{application.ClipboardFromTargetResourcePrefix + acct},
		func(f *reevaluationFixture) {
			delete(f.authz.allow, application.ClipboardFromTargetResourcePrefix+acct)
		}},
}

func TestConnect_IsRefusedWhenTheRightIsGone(t *testing.T) {
	for _, c := range lostRights {
		t.Run(c.name, func(t *testing.T) {
			f := newReevaluationFixture()
			for _, r := range c.allow {
				f.authz.allow[r] = true
			}
			f.save(t, "s", c.session)
			if _, _, _, err := f.broker.Connect(context.Background(), "s", requester); err != nil {
				t.Fatalf("with the right: %v", err)
			}
			established := f.proxy.calls
			c.lose(f)
			_, ticket, _, err := f.broker.Connect(context.Background(), "s", requester)
			if !errors.Is(err, domain.ErrForbidden) || !errors.Is(err, domain.ErrAccessRevoked) || ticket != "" {
				t.Fatalf("without it: %q %v, want a refusal", ticket, err)
			}
			if strings.Contains(err.Error(), acct) || !strings.Contains(err.Error(), "access_revoked") {
				t.Fatalf("the operator reads %q", err)
			}
			if f.proxy.calls != established {
				t.Fatal("the proxy was asked to open the session all the same")
			}
			last := len(f.audit.events) - 1
			if e := f.audit.events[last]; e.action != "session.connect" || e.success || e.actor != requester || f.audit.details[last]["cause"] != c.cause {
				t.Fatalf("the refusal in the audit: %+v %v", e, f.audit.details[last])
			}
		})
	}
}

// The rights a session was not granted are not asked for: losing what it never had changes nothing.
func TestConnect_AsksOnlyForWhatTheSessionHolds_WithTheRolesOfTheMoment(t *testing.T) {
	f := newReevaluationFixture()
	f.save(t, "s", nil)
	f.users.user.Roles = []string{"z-role", "a-role"}
	if _, _, _, err := f.broker.Connect(context.Background(), "s", requester); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.authz.asked, []string{sessionRes}) || !slices.Equal(f.authz.askedRoles[0], []string{"a-role", "z-role"}) {
		t.Fatalf("asked %v as %v", f.authz.asked, f.authz.askedRoles)
	}
}

func TestConnect_IsRefusedWithoutGraceWhenNobodyCanSay(t *testing.T) {
	down := errors.New("dial tcp 10.0.0.1:8086: refused")
	for name, fail := range map[string]func(*reevaluationFixture){
		"authentication": func(f *reevaluationFixture) { f.users.err = down },
		"vault":          func(f *reevaluationFixture) { f.accounts.checkErr = down },
		"authorization":  func(f *reevaluationFixture) { f.authz.failOn = sessionRes },
	} {
		t.Run(name, func(t *testing.T) {
			f := newReevaluationFixture()
			f.save(t, "s", nil)
			fail(f)
			_, ticket, _, err := f.broker.Connect(context.Background(), "s", requester)
			if !errors.Is(err, domain.ErrUnavailable) || errors.Is(err, domain.ErrForbidden) || ticket != "" || f.proxy.calls != 0 {
				t.Fatalf("%q %v after %d calls of the proxy, want unavailable and none", ticket, err, f.proxy.calls)
			}
		})
	}
}

func TestConnect_BrowserSFTP_SaysNothingOfTheAccountOnceTheRightIsGone(t *testing.T) {
	f := newReevaluationFixture()
	f.save(t, "s", nil)
	delete(f.authz.allow, sessionRes)
	// The account has no browser transfer: the answer must not be that one.
	_, _, _, _, _, _, err := f.broker.ConnectDetailsWithBrowserSFTP(context.Background(), "s", requester, domain.ScreenChoice{})
	if !errors.Is(err, domain.ErrAccessRevoked) {
		t.Fatalf("%v, want access_revoked", err)
	}
}

func TestApproval_IsRefusedWhenTheRequestersRightIsGone(t *testing.T) {
	ctx := context.Background()
	for _, ordinary := range []bool{false, true} {
		t.Run(fmt.Sprintf("ordinary=%v", ordinary), func(t *testing.T) {
			f := newReevaluationFixture()
			f.accounts.approvalRequired = ordinary
			f.authz.allow[breakGlassRes], f.authz.allow[application.BreakGlassApproveResourcePrefix+acct] = true, true
			action := "session.breakglass_approved"
			ask := func() (*domain.Session, error) {
				return f.broker.CreateBreakGlassSession(ctx, requester, []string{"sre"}, acct, "ssh", "the database is down", 20)
			}
			if ordinary {
				action = "session.approval_approved"
				ask = func() (*domain.Session, error) {
					return f.broker.CreateSession(ctx, requester, []string{"sre"}, acct, "ssh", "patch", goodTicket, 45)
				}
			}
			sess, err := ask()
			if err != nil {
				t.Fatal(err)
			}
			if err := f.broker.DispatchWorkflowOutbox(ctx); err != nil {
				t.Fatal(err)
			}

			f.users.err = errors.New("down")
			if _, err := f.broker.ApproveBreakGlass(ctx, sess.ID, approver, []string{"lead"}); !errors.Is(err, domain.ErrUnavailable) {
				t.Fatalf("nobody can say: %v, want unavailable", err)
			}
			f.users.err = nil
			delete(f.authz.allow, sessionRes)
			if _, err := f.broker.ApproveBreakGlass(ctx, sess.ID, approver, []string{"lead"}); !errors.Is(err, domain.ErrForbidden) || !errors.Is(err, domain.ErrAccessRevoked) {
				t.Fatalf("the right is gone: %v, want a refusal", err)
			}
			if f.status(t, sess.ID) != domain.StatusPendingApproval || !f.audit.has(action, false) || f.audit.has(action, true) {
				t.Fatalf("%s, %+v", f.status(t, sess.ID), f.audit.events)
			}
			if ordinary {
				// Somebody who may not decide is refused by Workflow, and learns nothing of the requester.
				if _, err := f.broker.ApproveBreakGlass(ctx, sess.ID, "stranger", nil); !errors.Is(err, domain.ErrForbidden) || errors.Is(err, domain.ErrAccessRevoked) {
					t.Fatalf("a stranger reads %v", err)
				}
			}
			// The request can still be rejected.
			if got, err := f.broker.RejectBreakGlass(ctx, sess.ID, approver, []string{"lead"}); err != nil || got.Status != domain.StatusDenied {
				t.Fatalf("rejecting: %+v %v", got, err)
			}
		})
	}
}

// An account that lost its pin, or that now only makes others (ADR-0240), exists: the Vault refuses the
// scope and says why, which a failure of the question would hide.
func TestConnect_AnAccountNoSessionOpensWithIsTheVaultsToRefuse(t *testing.T) {
	for _, state := range []error{domain.ErrAccountNotPinned, domain.ErrAccountTLSNotPinned, domain.ErrAccountCreator} {
		f := newReevaluationFixture()
		f.save(t, "s", nil)
		f.accounts.checkErr = state
		if _, _, _, err := f.broker.Connect(context.Background(), "s", requester); err != nil {
			t.Errorf("%v: %v", state, err)
		}
	}
}
