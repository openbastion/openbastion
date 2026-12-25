package application_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/services/access/authorization/internal/application"
	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
	"github.com/openbastion/openbastion/services/access/authorization/internal/infrastructure"
)

// fakeAudit keeps what it takes, "+" for a success and "-" for a refusal; down, it takes nothing.
type fakeAudit struct {
	down  bool
	got   []domain.AuditEvent
	signs string
}

func (a *fakeAudit) Emit(_ context.Context, e domain.AuditEvent, success bool) error {
	if a.down {
		return errors.New("audit down")
	}
	a.got = append(a.got, e)
	a.signs += map[bool]string{true: "+", false: "-"}[success]
	return nil
}

// noFactor is an installation without a second factor.
type noFactor struct{}

func (noFactor) Prove(context.Context, domain.Withdrawal, []byte) error {
	return &application.ProofRefusedError{Word: application.NoSecondFactorHere}
}
func (noFactor) ProveCreation(context.Context, string, domain.Policy, []byte) error {
	return &application.ProofRefusedError{Word: application.NoSecondFactorHere}
}

func auditedService(t *testing.T) (*application.AuthorizationService, *fakeAudit) {
	t.Helper()
	a := &fakeAudit{}
	svc := application.NewAuthorizationService(infrastructure.NewInMemoryStore(), a).WithProofs(noFactor{})
	if _, err := svc.BootstrapAdminPolicy(context.Background(), testAdminRole, "boot"); err != nil {
		t.Fatal(err)
	}
	return svc, a
}

func allowed(t *testing.T, svc *application.AuthorizationService, role, resource, action string) bool {
	t.Helper()
	d, err := svc.CheckAccess(context.Background(), []string{role}, resource, action)
	if err != nil {
		t.Fatal(err)
	}
	return d.Allowed
}

// ADR-0225 §9: an allow is written to the audit before it exists; a deny exists without the audit, and
// its event is owed until it is taken.
func TestCreatePolicy_IsAudited_AnAllowBefore_ADenyOwed(t *testing.T) {
	ctx, admin := context.Background(), []string{testAdminRole}
	svc, a := auditedService(t)
	a.down = true

	if _, err := svc.CreatePolicy(ctx, admin, "n", "ops", "vault:account:*", "session:create", domain.EffectAllow, "alice", "usr_1", nil); !errors.Is(err, application.ErrAuditUnavailable) {
		t.Fatalf("an allow without the audit: %v", err)
	}
	if allowed(t, svc, "ops", "vault:account:x", "session:create") {
		t.Fatal("the allow exists though the audit did not take it")
	}
	deny, err := svc.CreatePolicy(ctx, admin, "freeze", "ops", "vault:*", "*", domain.EffectDeny, "alice", "usr_1", nil)
	if err != nil {
		t.Fatalf("a deny waits for the audit: %v", err)
	}
	if n, err := svc.SendOwedAudit(ctx); err == nil || n != 0 {
		t.Fatalf("sent %d to an audit that is down, %v", n, err)
	}

	// The bootstrap policy and the deny were tried or waiting; both are taken once, each when due.
	a.down = false
	if n, err := svc.SendOwedAudit(ctx); err != nil || n != 1 {
		t.Fatalf("sent %d, %v: the deny is due, the one that failed waits its turn", n, err)
	}
	if n, _ := svc.SendOwedAudit(ctx); n != 0 {
		t.Fatalf("sent %d again", n)
	}
	e := a.got[0]
	if e.ActorID != "usr_1" || e.Action != "authz.policy_created" || e.ResourceType != "policy" || e.ResourceID != deny.ID || a.signs != "+" ||
		len(e.Details) != 5 || e.Details["name"] != "freeze" || e.Details["role"] != "ops" || e.Details["effect"] != "deny" ||
		e.Details["resource_pattern"] != "vault:*" || e.Details["action_pattern"] != "*" {
		t.Fatalf("audited %+v %s", e, a.signs)
	}

	allow, err := svc.CreatePolicy(ctx, admin, "ok", "dba", "vault:account:*", "session:create", domain.EffectAllow, "alice", "usr_1", nil)
	if err != nil || len(a.got) != 2 || a.got[1].ResourceID != allow.ID || a.signs != "++" {
		t.Fatalf("an allow: %v, audited %+v %s", err, a.got, a.signs)
	}
}

// sentStore counts the owed events that are dropped.
type sentStore struct {
	*infrastructure.InMemoryStore
	dropped []int64
}

func (s *sentStore) OwedAuditSent(ctx context.Context, seq int64) error {
	s.dropped = append(s.dropped, seq)
	return s.InMemoryStore.OwedAuditSent(ctx, seq)
}

// What the audit took is dropped, or it would be sent again after its lease; what it did not take is not.
func TestSendOwedAudit_DropsOnlyWhatWasTaken(t *testing.T) {
	s, a := &sentStore{InMemoryStore: infrastructure.NewInMemoryStore()}, &fakeAudit{down: true}
	svc := application.NewAuthorizationService(s, a).WithProofs(noFactor{})
	for _, id := range []string{"a", "b"} {
		if err := s.CreateOwing(context.Background(), &domain.Policy{ID: id}, domain.AuditEvent{ResourceID: id}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := svc.SendOwedAudit(context.Background()); n != 0 || err == nil || len(s.dropped) != 0 {
		t.Fatalf("down: %d %v, dropped %v", n, err, s.dropped)
	}
	a.down = false
	if n, err := svc.SendOwedAudit(context.Background()); n != 1 || err != nil || len(s.dropped) != 1 || s.dropped[0] != a.got[0].Seq || a.got[0].ResourceID != "b" {
		t.Fatalf("back: %d %v, dropped %v, sent %+v", n, err, s.dropped, a.got)
	}
}

func TestBootstrapAdminPolicy_DoesNotWaitForTheAudit_AndIsOwedToIt(t *testing.T) {
	a := &fakeAudit{down: true}
	svc := application.NewAuthorizationService(infrastructure.NewInMemoryStore(), a).WithProofs(noFactor{})
	if created, err := svc.BootstrapAdminPolicy(context.Background(), "boss", "boot"); !created || err != nil {
		t.Fatalf("%v %v", created, err)
	}
	a.down = false
	if n, err := svc.SendOwedAudit(context.Background()); n != 1 || err != nil || a.got[0].ActorID != "" || a.got[0].Details["role"] != "boss" {
		t.Fatalf("%d %v %+v", n, err, a.got)
	}
}

func TestCreatePolicy_ARefusedRightIsAudited_AndStaysARefusalWithoutTheAudit(t *testing.T) {
	svc, a := auditedService(t)
	for _, down := range []bool{false, true} {
		a.down = down
		if _, err := svc.CreatePolicy(context.Background(), []string{"ops"}, "mine", "ops", "vault:*", "*", domain.EffectAllow, "eve", "usr_9", nil); !errors.Is(err, application.ErrAccessDenied) {
			t.Fatalf("down=%v: %v", down, err)
		}
	}
	if len(a.got) != 1 || a.signs != "-" || a.got[0].ActorID != "usr_9" || a.got[0].ResourceID != application.PolicyAdminResource || a.got[0].Details["role"] != "ops" {
		t.Fatalf("audited %+v %s", a.got, a.signs)
	}
	// A store that fails is not a refusal of anybody.
	b := &fakeAudit{}
	if _, err := application.NewAuthorizationService(erroringPolicyRepository{}, b).WithProofs(noFactor{}).CreatePolicy(context.Background(), []string{"ops"}, "n", "r", "a", "b", domain.EffectAllow, "x", "x", nil); err == nil || len(b.got) != 0 {
		t.Fatalf("%v, audited %+v", err, b.got)
	}
}

// ADR-0225 §10: a deny wins over whatever is added later, and nothing removes it.
func TestCreatePolicy_ADenyThatLocksItsAuthorOutIsRefused(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name, role, resource, action string
		effect                       domain.Effect
		refused                      bool
	}{
		{"everything", testAdminRole, "*", "*", domain.EffectDeny, true},
		{"exactly that right", testAdminRole, "authz:policy-admin", "authz:policy:create", domain.EffectDeny, true},
		{"another role of the author", "ops", "authz:*", "authz:policy:*", domain.EffectDeny, true},
		{"a role the author does not hold", "dba", "*", "*", domain.EffectDeny, false},
		{"another action", testAdminRole, "*", "session:create", domain.EffectDeny, false},
		{"another resource", testAdminRole, "vault:*", "*", domain.EffectDeny, false},
		{"an allow", testAdminRole, "authz:*", "*", domain.EffectAllow, false},
	} {
		svc, _ := auditedService(t)
		actor := []string{testAdminRole, "ops"}
		_, err := svc.CreatePolicy(ctx, actor, "n", tc.role, tc.resource, tc.action, tc.effect, "x", "x", nil)
		if errors.Is(err, application.ErrLocksAuthorOut) != tc.refused || !tc.refused && err != nil {
			t.Errorf("%s: %v", tc.name, err)
		}
		if _, err := svc.CreatePolicy(ctx, actor, "after", "z", "r", "a", domain.EffectAllow, "x", "x", nil); err != nil {
			t.Errorf("%s: the author cannot create any more: %v", tc.name, err)
		}
	}
	// Without the right, one is told that, not what the deny would do.
	svc, _ := auditedService(t)
	if _, err := svc.CreatePolicy(ctx, []string{"ops"}, "n", "ops", "*", "*", domain.EffectDeny, "x", "x", nil); !errors.Is(err, application.ErrAccessDenied) {
		t.Errorf("without the right: %v", err)
	}
}

func TestCreatePolicy_RefusesAnUnknownEffectAndWhatTheAuditCouldNotTake(t *testing.T) {
	svc, a := auditedService(t)
	create := func(name, role, resource, action string, effect domain.Effect) error {
		_, err := svc.CreatePolicy(context.Background(), []string{testAdminRole}, name, role, resource, action, effect, "x", "x", nil)
		return err
	}
	for _, effect := range []domain.Effect{"", "Allow", "DENY", "none"} {
		if err := create("n", "r", "a", "b", effect); !errors.Is(err, domain.ErrInvalidEffect) {
			t.Errorf("effect %q: %v", effect, err)
		}
	}
	for _, bad := range []string{"", strings.Repeat("x", 257), "a\nb", "a\x00", "\xff"} {
		for i := range 4 {
			f := []string{"n", "r", "a", "b"}
			f[i] = bad
			if err := create(f[0], f[1], f[2], f[3], domain.EffectDeny); !errors.Is(err, domain.ErrInvalidPolicyText) {
				t.Errorf("field %d %q: %v", i, bad, err)
			}
		}
	}
	if len(a.got) != 0 {
		t.Errorf("audited %+v", a.got)
	}
	if err := create(strings.Repeat("é", 128), "r", "a", "b", domain.EffectAllow); err != nil {
		t.Errorf("256 bytes: %v", err)
	}
}

// ADR-0225 §11: the reason goes to whoever is refused; it does not say which policy refuses.
func TestCheckAccess_ARefusalDoesNotNameThePolicy(t *testing.T) {
	svc, _ := auditedService(t)
	if _, err := svc.CreatePolicy(context.Background(), []string{testAdminRole}, "incident 42", "ops", "vault:secret-place", "*", domain.EffectDeny, "x", "x", nil); err != nil {
		t.Fatal(err)
	}
	d, err := svc.CheckAccess(context.Background(), []string{"ops"}, "vault:secret-place", "a")
	if err != nil || d.Allowed || d.Reason != "an explicit policy denies this access" {
		t.Fatalf("%+v %v", d, err)
	}
}
