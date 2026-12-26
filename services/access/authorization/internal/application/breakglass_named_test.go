package application_test

// ADR-0191: an allow policy grants a break-glass session, or its approval, only by naming it —
// its resource pattern starts with breakglass: or breakglass-approve: (ADR-0009's "breakglass:*"
// still grants). A broader wildcard ("*", "b*", "breakglass*", "breakglass-*") grants everything else it matches, never those; a deny still
// denies them. Policy creation refuses such an allow pattern; one already stored is inert for them.

import (
	"context"
	"errors"
	"testing"

	"github.com/openbastion/openbastion/pkg/accesscontext"
	"github.com/openbastion/openbastion/services/access/authorization/internal/application"
	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
	"github.com/openbastion/openbastion/services/access/authorization/internal/infrastructure"
)

// storedPolicies writes policies straight into the store, as an older version (or a direct write)
// would have left them: the evaluation must hold even for what creation now refuses.
func storedPolicies(t *testing.T, policies ...domain.Policy) *application.AuthorizationService {
	t.Helper()
	store := infrastructure.NewInMemoryStore()
	for i := range policies {
		p := policies[i]
		if err := store.Create(context.Background(), &p, func() error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	return application.NewAuthorizationService(store, &fakeAudit{}).WithProofs(noFactor{})
}

func allow(name, role, resource, action string) domain.Policy {
	return domain.Policy{ID: name, Name: name, Role: role, ResourcePattern: resource, ActionPattern: action, Effect: domain.EffectAllow}
}

func TestCheckAccess_ABroadAllowGrantsNoBreakGlass_ANamedOneDoes(t *testing.T) {
	ctx := context.Background()
	for _, pattern := range []string{"*", "b*", "breakglass*", "breakglass-*", "breakglass-approve*"} {
		svc := storedPolicies(t, allow("broad", "ops", pattern, "*"))
		for _, q := range []struct{ resource, action string }{
			{"breakglass:account:acc_1", "session:breakglass"},
			{"breakglass-approve:account:acc_1", "session:approve"},
		} {
			d, err := svc.CheckAccess(ctx, []string{"ops"}, q.resource, q.action)
			if err != nil {
				t.Fatal(err)
			}
			if d.Allowed {
				t.Errorf("an allow on %q grants %s on %s", pattern, q.action, q.resource)
			}
		}
	}
	// The same broad allow still grants what is not break-glass.
	svc := storedPolicies(t, allow("broad", "ops", "*", "*"))
	if d, _ := svc.CheckAccess(ctx, []string{"ops"}, "vault:account:acc_1", "session:create"); !d.Allowed {
		t.Fatalf("an allow on * no longer grants an ordinary resource: %s", d.Reason)
	}
	// Named: granted.
	for _, q := range []struct{ pattern, resource, action string }{
		{"breakglass:*", "breakglass:account:acc_1", "session:breakglass"}, // ADR-0009's convention
		{"breakglass:account:*", "breakglass:account:acc_1", "session:breakglass"},
		{"breakglass:acc*", "breakglass:account:acc_1", "session:breakglass"},
		{"breakglass:account:acc_1", "breakglass:account:acc_1", "session:breakglass"},
		{"breakglass:account:prod-*", "breakglass:account:prod-1", "session:breakglass"},
		{"breakglass-approve:account:*", "breakglass-approve:account:acc_1", "session:approve"},
		{"breakglass-approve:*", "breakglass-approve:account:acc_1", "session:approve"},
	} {
		svc := storedPolicies(t, allow("named", "ops", q.pattern, q.action))
		if d, _ := svc.CheckAccess(ctx, []string{"ops"}, q.resource, q.action); !d.Allowed {
			t.Errorf("an allow on %q does not grant %s: %s", q.pattern, q.resource, d.Reason)
		}
	}
	// Naming one does not name the other: the requesters' policy does not approve (ADR-0011).
	svc = storedPolicies(t, allow("requesters", "ops", "breakglass:*", "*"))
	if d, _ := svc.CheckAccess(ctx, []string{"ops"}, "breakglass-approve:account:acc_1", "session:approve"); d.Allowed {
		t.Fatal("breakglass:* grants an approval")
	}
	// A broad deny still denies break-glass, whatever names it.
	deny := allow("deny-all", "ops", "*", "*")
	deny.Effect = domain.EffectDeny
	svc = storedPolicies(t, allow("named", "ops", "breakglass:account:*", "session:breakglass"), deny)
	if d, _ := svc.CheckAccess(ctx, []string{"ops"}, "breakglass:account:acc_1", "session:breakglass"); d.Allowed {
		t.Fatal("a deny on * no longer denies break-glass")
	}
}

func TestCapabilities_ABroadAllowShowsNoBreakGlass(t *testing.T) {
	ctx := context.Background()
	queries := []application.CapabilityQuery{
		{Resource: "breakglass:account:", Action: "session:breakglass", Prefix: true},
		{Resource: "breakglass:account:acc_1", Action: "session:breakglass"},
		{Resource: "vault:account:", Action: "session:create", Prefix: true},
	}
	got, err := storedPolicies(t, allow("broad", "ops", "*", "*")).Capabilities(ctx, []string{"ops"}, queries, accesscontext.Facts{})
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Allowed || got[1].Allowed || !got[2].Allowed {
		t.Fatalf("capabilities under an allow on *: %v, want [false false true]", got)
	}
	got, err = storedPolicies(t, allow("named", "ops", "breakglass:account:*", "session:breakglass")).Capabilities(ctx, []string{"ops"}, queries, accesscontext.Facts{})
	if err != nil {
		t.Fatal(err)
	}
	if !got[0].Allowed || !got[1].Allowed || got[2].Allowed {
		t.Fatalf("capabilities under a named break-glass allow: %v, want [true true false]", got)
	}
}

func TestCreatePolicy_RefusesAnAllowThatWouldCoverBreakGlassWithoutNamingIt(t *testing.T) {
	ctx := context.Background()
	svc := newTestService()
	for _, pattern := range []string{"*", "b*", "breakglass*", "breakglass-*", "breakglass-a*", "breakglass-approve*"} {
		_, err := svc.CreatePolicy(ctx, []string{testAdminRole}, "broad", "ops", pattern, "*", domain.EffectAllow, "admin1", "usr_admin1", nil)
		if !errors.Is(err, domain.ErrBreakGlassNotNamed) {
			t.Errorf("an allow on %q: error %v, want ErrBreakGlassNotNamed", pattern, err)
		}
	}
	for _, ok := range []struct {
		pattern string
		effect  domain.Effect
	}{
		{"breakglass:*", domain.EffectAllow}, // ADR-0009's convention for the requesters
		{"breakglass:account:*", domain.EffectAllow},
		{"breakglass-approve:account:acc_1", domain.EffectAllow},
		{"breakglass-approve:*", domain.EffectAllow},
		{"vault:account:*", domain.EffectAllow},
		{"*", domain.EffectDeny},           // a broad deny takes nothing away from the rule
		{"breakglass", domain.EffectAllow}, // exact, no wildcard: it covers only the resource "breakglass"
	} {
		if _, err := svc.CreatePolicy(ctx, []string{testAdminRole}, "ok-"+ok.pattern, "ops", ok.pattern, "*", ok.effect, "admin1", "usr_admin1", nil); err != nil {
			t.Errorf("%s on %q refused: %v", ok.effect, ok.pattern, err)
		}
	}
}

// An allow already stored that the rule makes inert for break-glass is found, so that startup can
// say so; nothing else is: not a named one, not a deny, not an allow on another prefix.
func TestInertBreakGlassAllows_FindsExactlyTheStoredAllowsTheRuleMakesInert(t *testing.T) {
	deny := allow("deny-all", "ops", "*", "*")
	deny.Effect = domain.EffectDeny
	svc := storedPolicies(t,
		allow("everything", "ops", "*", "*"),
		allow("both-sides", "dba", "breakglass*", "*"),
		allow("requesters", "oncall", "breakglass:*", "session:breakglass"),
		allow("approvers", "lead", "breakglass-approve:account:*", "session:approve"),
		allow("vault", "ops", "vault:account:*", "*"),
		allow("exact", "ops", "breakglass", "*"),
		deny,
	)
	got, err := svc.InertBreakGlassAllows(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range got {
		names = append(names, p.Name)
	}
	if len(names) != 2 || names[0] != "everything" || names[1] != "both-sides" {
		t.Fatalf("inert allows: %v, want [everything both-sides]", names)
	}
	if _, err := application.NewAuthorizationService(erroringPolicyRepository{}, &fakeAudit{}).WithProofs(noFactor{}).InertBreakGlassAllows(context.Background()); err == nil {
		t.Fatal("an unreachable store reported no inert allow instead of an error")
	}
}
