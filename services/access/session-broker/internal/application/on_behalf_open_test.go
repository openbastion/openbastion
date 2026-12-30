package application_test

// Opening a session for somebody else (ADR-0207, increment b): two rights, one refusal for whoever is
// not eligible, the audit before the session, and both identities in every event.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/accesscontext"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

const onBehalfRes = application.SessionOnBehalfResourcePrefix + acct

// roleAuthz answers by role, so that a test says whose roles were asked about.
type roleAuthz struct {
	mu     sync.Mutex
	allow  map[string]bool // "role action resource"
	failOn string          // an action nobody answers about
	asked  []string

	under func(accesscontext.Facts) application.AccessDecision // the answer about session:create, if set (ADR-0236)
}

func (a *roleAuthz) CheckAccess(_ context.Context, roles []string, resource, action string) (bool, string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.asked = append(a.asked, action)
	if action == a.failOn {
		return true, "", errors.New("authorization service unreachable")
	}
	for _, role := range roles {
		if a.allow[role+" "+action+" "+resource] {
			return true, "", nil
		}
	}
	return false, "no policy", nil
}

func (a *roleAuthz) set(rule string, allowed bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.allow[rule] = allowed
}

type launchFixture struct {
	broker   *application.SessionBrokerService
	store    *infrastructure.InMemoryStore
	authz    *roleAuthz
	people   *people
	accounts *fakeAccountLookup
	audit    *journalAudit
	workflow *fakeWorkflowClient
	notifier *recordingNotifier
	clock    *fakeClock
}

const (
	mayLaunch = "ops session:create-on-behalf " + onBehalfRes
	mayOpen   = "sre session:create " + sessionRes
)

func newLaunchFixture() *launchFixture {
	f := &launchFixture{
		store: infrastructure.NewInMemoryStore(), accounts: &fakeAccountLookup{}, audit: &journalAudit{},
		authz: &roleAuthz{allow: map[string]bool{mayLaunch: true, mayOpen: true}},
		people: &people{users: map[string]domain.UserAuthorization{
			launcher:    {Exists: true, Active: true, Roles: []string{"ops"}},
			beneficiary: activeSRE,
			"u_off":     {Exists: true, Roles: []string{"sre"}},
			"u_noright": {Exists: true, Active: true, Roles: []string{"intern"}},
		}},
		workflow: newFakeWorkflowClient(), notifier: &recordingNotifier{}, clock: &fakeClock{t: time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)},
	}
	f.workflow.now = f.clock.Now
	f.workflow.managers = map[string]string{beneficiary: approver}
	f.broker = application.NewSessionBrokerService(f.store, f.authz, &fakeVaultAuthorizer{}, f.audit, f.accounts, &fakeProxyClient{}, f.people).
		WithBreakGlass(30).WithClock(f.clock.Now).WithRDP(true).WithWorkflowApprovalClient(f.workflow).WithApprovalNotifier(f.notifier).
		WithReevaluation(f.store, reevaluationInterval, reevaluationGrace)
	return f
}

func launch(change func(*application.OnBehalfInput)) application.OnBehalfInput {
	in := application.OnBehalfInput{RequestedBy: launcher, ActorRoles: []string{"ops"}, OnBehalfOf: beneficiary, AccountID: acct,
		Protocol: "ssh", Justification: "vendor visit on site", Ticket: goodTicket, DurationMinutes: 45}
	if change != nil {
		change(&in)
	}
	return in
}

// last is the last event, with its details.
func (f *launchFixture) last(t *testing.T) (auditRecord, map[string]string) {
	t.Helper()
	if len(f.audit.events) == 0 {
		t.Fatal("no event")
	}
	i := len(f.audit.events) - 1
	return f.audit.events[i], f.audit.details[i]
}

// everyEventNamesBoth checks every event written so far.
func everyEventNamesBoth(t *testing.T, audit *journalAudit, requestedBy, onBehalfOf string) {
	t.Helper()
	if len(audit.events) == 0 {
		t.Fatal("no event at all")
	}
	for i, e := range audit.events {
		if d := audit.details[i]; d["requested_by"] != requestedBy || d["on_behalf_of"] != onBehalfOf {
			t.Errorf("%s (success %v) names %q and %q, want %q and %q", e.action, e.success, d["requested_by"], d["on_behalf_of"], requestedBy, onBehalfOf)
		}
	}
}

func (f *launchFixture) nothingOpened(t *testing.T) {
	t.Helper()
	for _, who := range []string{launcher, beneficiary} {
		if r, err := f.broker.MySessions(context.Background(), who, application.MySessionsRequest{}); err != nil || len(r.Sessions) != 0 {
			t.Fatalf("%s has %d sessions (%v), want none", who, len(r.Sessions), err)
		}
	}
	if n, err := f.store.CountPending(context.Background(), launcher, f.clock.Now()); err != nil || n != 0 {
		t.Fatalf("%d requests wait (%v)", n, err)
	}
}

func TestCreateOnBehalf_TheSessionIsTheBeneficiarys(t *testing.T) {
	f := newLaunchFixture()
	sess, err := f.broker.CreateOnBehalf(context.Background(), launch(nil))
	if err != nil {
		t.Fatal(err)
	}
	stored, err := f.store.Get(context.Background(), sess.ID)
	if err != nil || stored.Status != domain.StatusActive || stored.RequesterID != launcher || stored.OnBehalfOf != beneficiary ||
		stored.Ticket != goodTicket || stored.BreakGlass || !stored.ExpiresAt.Equal(f.clock.Now().Add(45*time.Minute)) {
		t.Fatalf("stored %+v, %v", stored, err)
	}
	var actions []string
	for _, e := range f.audit.events {
		if e.actor != launcher || e.resource != sess.ID || !e.success {
			t.Errorf("event %+v", e)
		}
		actions = append(actions, e.action)
	}
	if !slices.Equal(actions, []string{application.AuditActionAdminLaunch, "session.create"}) {
		t.Fatalf("events %v", actions)
	}
	if d := f.audit.details[0]; d["account_id"] != acct || d["ticket"] != goodTicket || d["reason_code"] != "" {
		t.Errorf("the launch says %v", d)
	}
	everyEventNamesBoth(t, f.audit, launcher, beneficiary)
}

func TestCreateOnBehalf_CapabilitiesAreTheBeneficiarys(t *testing.T) {
	f := newLaunchFixture()
	rights := []string{" session:tunnel:open " + application.SSHTunnelResourcePrefix + acct,
		" session:clipboard " + application.ClipboardToTargetResourcePrefix + acct, " session:clipboard " + application.ClipboardFromTargetResourcePrefix + acct}
	for _, who := range []struct {
		role string
		want bool
	}{{"ops", false}, {"sre", true}} {
		for _, right := range rights {
			f.authz.set(who.role+right, true)
		}
		for _, protocol := range []string{"ssh", "rdp"} {
			f.accounts.protocol = protocol
			s, err := f.broker.CreateOnBehalf(context.Background(), launch(func(in *application.OnBehalfInput) { in.Protocol = protocol }))
			if err != nil {
				t.Fatal(err)
			}
			if s.SSHTunnelAllowed != (who.want && protocol == "ssh") || s.ClipboardToTarget != (who.want && protocol == "rdp") || s.ClipboardFromTarget != (who.want && protocol == "rdp") {
				t.Errorf("%s, once %s holds them: tunnel %v, clipboard %v %v", protocol, who.role, s.SSHTunnelAllowed, s.ClipboardToTarget, s.ClipboardFromTarget)
			}
		}
	}
}

func TestCreateOnBehalf_AMalformedRequestIsRefusedBeforeAnything(t *testing.T) {
	for name, change := range map[string]func(*application.OnBehalfInput){
		"for oneself":              func(in *application.OnBehalfInput) { in.OnBehalfOf = launcher },
		"for nobody":               func(in *application.OnBehalfInput) { in.OnBehalfOf = "" },
		"for a text":               func(in *application.OnBehalfInput) { in.OnBehalfOf = "u_holder\nu_admin" },
		"no account":               func(in *application.OnBehalfInput) { in.AccountID = "" },
		"every account":            func(in *application.OnBehalfInput) { in.AccountID = "*" },
		"a short justification":    func(in *application.OnBehalfInput) { in.Justification = "  too short   " },
		"a long justification":     func(in *application.OnBehalfInput) { in.Justification = "a" + strings.Repeat("é", 128) },
		"a broken justification":   func(in *application.OnBehalfInput) { in.Justification = "vendor visit \xff" },
		"a justification's escape": func(in *application.OnBehalfInput) { in.Justification = "vendor visit\x1b[2J" },
		"no ticket":                func(in *application.OnBehalfInput) { in.Ticket = "" },
		"a ticket out of format":   func(in *application.OnBehalfInput) { in.Ticket = "CHG 1; x" },
		"no time":                  func(in *application.OnBehalfInput) { in.DurationMinutes = 0 },
		"too long":                 func(in *application.OnBehalfInput) { in.DurationMinutes = 481 },
	} {
		t.Run(name, func(t *testing.T) {
			f := newLaunchFixture()
			if _, err := f.broker.CreateOnBehalf(context.Background(), launch(change)); !errors.Is(err, application.ErrInvalidOnBehalf) {
				t.Fatalf("%v, want ErrInvalidOnBehalf", err)
			}
			if len(f.authz.asked) != 0 || len(f.audit.events) != 0 {
				t.Fatalf("asked %v, wrote %v", f.authz.asked, f.audit.events)
			}
			f.nothingOpened(t)
		})
	}
	f := newLaunchFixture()
	if _, err := f.broker.CreateOnBehalf(context.Background(), launch(func(in *application.OnBehalfInput) { in.RequestedBy = "" })); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("nobody opens a session: %v", err)
	}
	if _, err := f.broker.CreateOnBehalf(context.Background(), launch(func(in *application.OnBehalfInput) { in.Protocol = "telnet" })); !errors.Is(err, domain.ErrUnsupportedProtocol) {
		t.Fatalf("telnet: %v", err)
	}
	for _, justification := range []string{strings.Repeat("a", 10), strings.Repeat("é", 128)} {
		if _, err := f.broker.CreateOnBehalf(context.Background(), launch(func(in *application.OnBehalfInput) { in.Justification = justification })); err != nil {
			t.Fatalf("%d bytes: %v", len(justification), err)
		}
	}
}

func TestCreateOnBehalf_Refusals(t *testing.T) {
	for _, tc := range []struct {
		name    string
		arrange func(*launchFixture)
		change  func(*application.OnBehalfInput)
		want    error
		reason  string
	}{
		{"the right to open for oneself is not the right to open for others", func(f *launchFixture) {
			f.authz.set(mayLaunch, false)
			f.authz.set("ops session:create "+sessionRes, true)
		}, nil, application.ErrOnBehalfForbidden, "not_allowed"},
		{"unknown", nil, func(in *application.OnBehalfInput) { in.OnBehalfOf = "u_ghost" }, application.ErrBeneficiaryNotEligible, "beneficiary_unknown"},
		{"disabled", nil, func(in *application.OnBehalfInput) { in.OnBehalfOf = "u_off" }, application.ErrBeneficiaryNotEligible, "beneficiary_inactive"},
		{"without the right", func(f *launchFixture) { f.authz.set("ops session:create "+sessionRes, true) },
			func(in *application.OnBehalfInput) { in.OnBehalfOf = "u_noright" }, application.ErrBeneficiaryNotEligible, "beneficiary_no_right"},
		{"no such account", func(f *launchFixture) { f.accounts.checkErr = domain.ErrAccountNotFound }, nil, domain.ErrAccountNotFound, "account_refused"},
		{"not pinned", func(f *launchFixture) { f.accounts.checkErr = domain.ErrAccountNotPinned }, nil, domain.ErrAccountNotPinned, "account_refused"},
		{"a creator", func(f *launchFixture) { f.accounts.checkErr = domain.ErrAccountCreator }, nil, domain.ErrAccountCreator, "account_refused"},
		{"no certificate", func(f *launchFixture) { f.accounts.checkErr = domain.ErrAccountTLSNotPinned }, nil, domain.ErrAccountTLSNotPinned, "account_refused"},
		{"another protocol", func(f *launchFixture) { f.accounts.protocol = "vnc" }, nil, domain.ErrProtocolMismatch, "protocol_mismatch"},
		{"the administrator would approve", func(f *launchFixture) {
			f.accounts.approvalRequired = true
			f.workflow.managers[beneficiary] = launcher
		}, nil, application.ErrApproverIsInitiator, "approver_is_initiator"},
		{"nobody would approve", func(f *launchFixture) {
			f.accounts.approvalRequired = true
			delete(f.workflow.managers, beneficiary)
		}, nil, application.ErrNoApprover, "no_approver"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLaunchFixture()
			if tc.arrange != nil {
				tc.arrange(f)
			}
			in := launch(tc.change)
			if _, err := f.broker.CreateOnBehalf(context.Background(), in); !errors.Is(err, tc.want) {
				t.Fatalf("%v, want %v", err, tc.want)
			}
			e, d := f.last(t)
			if len(f.audit.events) != 1 || e.action != application.AuditActionAdminLaunch || e.success || e.actor != launcher || d["reason_code"] != tc.reason {
				t.Fatalf("written %+v %v, want reason %s", f.audit.events, d, tc.reason)
			}
			everyEventNamesBoth(t, f.audit, launcher, in.OnBehalfOf)
			f.nothingOpened(t)

			// A refusal nobody could write is not told as one.
			f.audit.failOn = application.AuditActionAdminLaunch
			if _, err := f.broker.CreateOnBehalf(context.Background(), in); !errors.Is(err, domain.ErrUnavailable) {
				t.Fatalf("without the audit: %v, want ErrUnavailable", err)
			}
		})
	}
}

// Whoever is not eligible, the caller is told the same thing, and the same questions are asked.
func TestCreateOnBehalf_TheThreeCausesOfIneligibilityLookTheSame(t *testing.T) {
	seen := map[string]bool{}
	for _, who := range []string{"u_ghost", "u_off", "u_noright"} {
		f := newLaunchFixture()
		_, err := f.broker.CreateOnBehalf(context.Background(), launch(func(in *application.OnBehalfInput) { in.OnBehalfOf = who }))
		seen[fmt.Sprint(err, f.authz.asked)] = true
	}
	if len(seen) != 1 {
		t.Fatalf("they can be told apart: %v", seen)
	}
}

func TestCreateOnBehalf_ADependencyThatDoesNotAnswerOpensNothing(t *testing.T) {
	for name, arrange := range map[string]func(*launchFixture){
		"the administrator's right": func(f *launchFixture) { f.authz.failOn = "session:create-on-behalf" },
		"the beneficiary's right":   func(f *launchFixture) { f.authz.failOn = "session:create" },
		"the vault":                 func(f *launchFixture) { f.accounts.checkErr = errors.New("connection refused") },
		"the approver": func(f *launchFixture) {
			f.accounts.approvalRequired = true
			f.workflow.approverErr = errors.New("connection refused")
		},
		"the launch's event": func(f *launchFixture) { f.audit.failOn = application.AuditActionAdminLaunch },
		"the grant's event":  func(f *launchFixture) { f.audit.failOn = "session.create" },
		"the request's event": func(f *launchFixture) {
			f.accounts.approvalRequired = true
			f.audit.failOn = "session.approval_requested"
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLaunchFixture()
			arrange(f)
			if s, err := f.broker.CreateOnBehalf(context.Background(), launch(nil)); s != nil || !errors.Is(err, domain.ErrUnavailable) {
				t.Fatalf("%+v, %v, want ErrUnavailable", s, err)
			}
			f.nothingOpened(t)
		})
	}
	t.Run("the directory", func(t *testing.T) {
		f := newLaunchFixture()
		broker := application.NewSessionBrokerService(f.store, f.authz, &fakeVaultAuthorizer{}, f.audit, f.accounts, &fakeProxyClient{},
			&directory{err: errors.New("connection refused")}).WithClock(f.clock.Now)
		if s, err := broker.CreateOnBehalf(context.Background(), launch(nil)); s != nil || !errors.Is(err, domain.ErrUnavailable) {
			t.Fatalf("%+v, %v", s, err)
		}
	})
	t.Run("no Workflow Service", func(t *testing.T) {
		f := newLaunchFixture()
		f.accounts.approvalRequired = true
		broker := application.NewSessionBrokerService(f.store, f.authz, &fakeVaultAuthorizer{}, f.audit, f.accounts, &fakeProxyClient{}, f.people).WithClock(f.clock.Now)
		if s, err := broker.CreateOnBehalf(context.Background(), launch(nil)); s != nil || !errors.Is(err, domain.ErrUnavailable) {
			t.Fatalf("%+v, %v", s, err)
		}
		f.nothingOpened(t)
	})
}

// requested asks for a session on an account that requires approval, and has it assigned.
func (f *launchFixture) requested(t *testing.T) *domain.Session {
	t.Helper()
	f.accounts.approvalRequired = true
	s, err := f.broker.CreateOnBehalf(context.Background(), launch(nil))
	if err != nil || s.Status != domain.StatusPendingApproval {
		t.Fatalf("%+v, %v", s, err)
	}
	if err := f.broker.DispatchWorkflowOutbox(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s
}

func (f *launchFixture) approve(id string) error {
	_, err := f.broker.ApproveBreakGlass(context.Background(), id, approver, []string{"lead"})
	return err
}

func TestCreateOnBehalf_AnApprovalIsTheBeneficiarysManagers(t *testing.T) {
	f := newLaunchFixture()
	s := f.requested(t)
	if c := f.workflow.creates; len(c) != 1 || c[0].RequesterUserID != beneficiary || c[0].InitiatorUserID != launcher {
		t.Fatalf("Workflow was asked %+v", c)
	}
	if n := f.notifier.got; len(n) != 1 || n[0].RequestedBy != launcher || n[0].OnBehalfOf != beneficiary {
		t.Fatalf("the approver is told %+v", n)
	}
	if err := f.approve(s.ID); err != nil {
		t.Fatal(err)
	}
	if n := f.notifier.got[len(f.notifier.got)-1]; n.Event != domain.NotifyApprovalApproved || n.OnBehalfOf != beneficiary {
		t.Fatalf("then %+v", n)
	}
	if _, err := f.broker.TerminateSession(context.Background(), s.ID, beneficiary, nil); err != nil {
		t.Fatalf("the beneficiary ends it: %v", err)
	}
	everyEventNamesBoth(t, f.audit, launcher, beneficiary)
	if !f.audit.has("session.approval_requested", true) || !f.audit.has("session.approval_approved", true) || !f.audit.has("session.terminate", true) {
		t.Fatalf("events %v", f.audit.events)
	}
}

// Until it is approved, the request depends on both; once active, on the beneficiary alone.
func TestCreateOnBehalf_TheAdministratorsRightIsAskedAgainAtTheApproval(t *testing.T) {
	for name, tc := range map[string]struct {
		lose  func(*launchFixture)
		cause string
	}{
		"disabled":      {func(f *launchFixture) { f.people.disable(launcher) }, "initiator_inactive"},
		"without right": {func(f *launchFixture) { f.authz.set(mayLaunch, false) }, "initiator_policy"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLaunchFixture()
			s := f.requested(t)
			tc.lose(f)
			if err := f.approve(s.ID); !errors.Is(err, domain.ErrAccessRevoked) {
				t.Fatalf("approved without them: %v", err)
			}
			if e, d := f.last(t); e.actor != approver || e.success || d["cause"] != tc.cause {
				t.Fatalf("written %+v %v", e, d)
			}

			f = newLaunchFixture()
			s = f.requested(t)
			if err := f.approve(s.ID); err != nil {
				t.Fatal(err)
			}
			tc.lose(f)
			if err := f.broker.ReevaluateDue(context.Background()); err != nil {
				t.Fatal(err)
			}
			if stored, _ := f.store.Get(context.Background(), s.ID); stored.Status != domain.StatusActive {
				t.Fatalf("the beneficiary's session is %s once the administrator is gone", stored.Status)
			}
			if _, _, _, err := f.broker.Connect(context.Background(), s.ID, beneficiary); err != nil {
				t.Fatalf("the beneficiary connects: %v", err)
			}
			f.people.disable(beneficiary)
			if _, _, _, err := f.broker.Connect(context.Background(), s.ID, beneficiary); !errors.Is(err, domain.ErrAccessRevoked) {
				t.Fatalf("once disabled, the beneficiary connects: %v", err)
			}
		})
	}
	t.Run("nobody answers", func(t *testing.T) {
		f := newLaunchFixture()
		s := f.requested(t)
		f.authz.failOn = "session:create-on-behalf"
		if err := f.approve(s.ID); !errors.Is(err, domain.ErrUnavailable) {
			t.Fatalf("%v, want ErrUnavailable", err)
		}
		f.authz.failOn, f.people.silent = "", launcher
		if err := f.approve(s.ID); !errors.Is(err, domain.ErrUnavailable) {
			t.Fatalf("about the administrator's account: %v, want ErrUnavailable", err)
		}
	})
}

// The requests waiting are counted against whoever asks, not against whoever they ask for.
func TestCreateOnBehalf_TheLimitIsTheAdministrators(t *testing.T) {
	f := newLaunchFixture()
	f.accounts.approvalRequired = true
	f.broker.WithMaxPendingPerRequester(1)
	if _, err := f.broker.CreateOnBehalf(context.Background(), launch(nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.broker.CreateOnBehalf(context.Background(), launch(nil)); !errors.Is(err, domain.ErrTooManyPending) {
		t.Fatalf("a second one: %v", err)
	}
	if e, d := f.last(t); e.action != application.AuditActionAdminLaunch || e.success || d["reason_code"] != "too_many_pending" {
		t.Fatalf("written %+v %v", e, d)
	}
	if _, err := f.broker.CreateSession(context.Background(), beneficiary, []string{"sre"}, acct, "ssh", "my own work", goodTicket, 30); err != nil {
		t.Fatalf("the beneficiary's own request: %v", err)
	}
}

func TestWorkflowThatForgetsTheInitiator_IsNotBelieved(t *testing.T) {
	f := newLaunchFixture()
	s := f.requested(t)
	r := f.workflow.requests[s.ID]
	r.InitiatorUserID = ""
	f.workflow.requests[s.ID] = r
	if err := f.approve(s.ID); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("%v, want ErrUnavailable", err)
	}
	// Seen before anything is decided there, and in the answer to the decision too.
	if got := f.workflow.requests[s.ID].Status; got != domain.WorkflowApprovalPending {
		t.Fatalf("the Workflow Service has it %s", got)
	}
	r.InitiatorUserID = launcher
	f.workflow.requests[s.ID] = r
	f.workflow.forgets = true
	if err := f.approve(s.ID); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("a decision without its initiator: %v, want ErrUnavailable", err)
	}
}

// AuditWithParties is where every event of the Broker gets its two names.
func TestAuditWithParties(t *testing.T) {
	ctx := context.Background()
	store, audit := infrastructure.NewInMemoryStore(), &journalAudit{}
	now := time.Now()
	for _, s := range []*domain.Session{
		{ID: "theirs", Status: domain.StatusActive, RequesterID: launcher, OnBehalfOf: beneficiary, CreatedAt: now, ExpiresAt: now.Add(time.Hour)},
		{ID: "own", Status: domain.StatusActive, RequesterID: launcher, CreatedAt: now, ExpiresAt: now.Add(time.Hour)},
	} {
		if err := store.Save(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	emitter := application.AuditWithParties(store, audit)
	given := map[string]string{"k": "v", "requested_by": "u_forged"}
	for _, e := range []struct{ resourceType, id, want string }{
		{"session", "theirs", "map[k:v on_behalf_of:u_holder requested_by:u_admin]"},
		{"session", "own", "map[k:v requested_by:u_forged]"},
		{"session", "unknown", "map[k:v requested_by:u_forged]"},
		{"batch", "theirs", "map[k:v requested_by:u_forged]"},
	} {
		if err := emitter.EmitEventWithDetails(ctx, "x", "session.read", e.resourceType, e.id, given, true); err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprint(audit.details[len(audit.details)-1]); got != e.want {
			t.Errorf("%s %s: %s, want %s", e.resourceType, e.id, got, e.want)
		}
	}
	if len(given) != 2 {
		t.Errorf("the caller's own details were changed: %v", given)
	}
	if err := emitter.EmitEvent(ctx, "x", "session.read", "session", "theirs", true); err != nil || audit.details[len(audit.details)-1]["on_behalf_of"] != beneficiary {
		t.Errorf("an event without details: %v, %v", err, audit.details[len(audit.details)-1])
	}
	n := len(audit.events)
	emitter = application.AuditWithParties(partiesDown{store}, audit)
	if err := emitter.EmitEvent(ctx, "x", "session.read", "session", "theirs", true); err == nil || len(audit.events) != n {
		t.Errorf("an event whose parties could not be read: %v, %d events", err, len(audit.events)-n)
	}
}

type partiesDown struct{ domain.SessionRepository }

func (partiesDown) SessionParties(context.Context, string) (string, string, error) {
	return "", "", errors.New("connection refused")
}

func (a *roleAuthz) CheckAccessUnder(ctx context.Context, known accesscontext.Facts, roles []string, resource, action string) (application.AccessDecision, error) {
	if a.under != nil && action == "session:create" {
		return a.under(known), nil
	}
	allowed, reason, err := a.CheckAccess(ctx, roles, resource, action)
	return application.AccessDecision{Allowed: allowed, Reason: reason}, err
}
