package application_test

// ADR-0193 §4: the review of a break-glass ("breakglass-review:account:{id}") joins the resources
// an allow grants only by naming them (ADR-0191). Neither the requesters' nor the approvers' policy
// reviews, and no broad allow does.

import (
	"context"
	"errors"
	"testing"

	"github.com/openbastion/openbastion/pkg/accesscontext"
	"github.com/openbastion/openbastion/services/access/authorization/internal/application"
	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
)

func TestCheckAccess_TheReviewOfABreakGlassIsGrantedOnlyByName(t *testing.T) {
	ctx := context.Background()
	const resource, action = "breakglass-review:account:acc_1", "session:review"
	for _, pattern := range []string{"*", "b*", "breakglass*", "breakglass-*", "breakglass-r*", "breakglass-review*",
		"breakglass:*", "breakglass-approve:*"} {
		svc := storedPolicies(t, allow("other", "ops", pattern, "*"))
		if d, err := svc.CheckAccess(ctx, []string{"ops"}, resource, action); err != nil || d.Allowed {
			t.Errorf("an allow on %q grants the review (err %v)", pattern, err)
		}
	}
	for _, pattern := range []string{"breakglass-review:*", "breakglass-review:account:*", "breakglass-review:account:acc_1"} {
		svc := storedPolicies(t, allow("reviewers", "ops", pattern, action))
		if d, _ := svc.CheckAccess(ctx, []string{"ops"}, resource, action); !d.Allowed {
			t.Errorf("an allow on %q does not grant the review: %s", pattern, d.Reason)
		}
	}
	// The reviewers' policy neither asks for nor approves an emergency.
	svc := storedPolicies(t, allow("reviewers", "ops", "breakglass-review:*", "*"))
	for _, q := range []struct{ resource, action string }{
		{"breakglass:account:acc_1", "session:breakglass"},
		{"breakglass-approve:account:acc_1", "session:approve"},
	} {
		if d, _ := svc.CheckAccess(ctx, []string{"ops"}, q.resource, q.action); d.Allowed {
			t.Errorf("breakglass-review:* grants %s on %s", q.action, q.resource)
		}
	}
}

func TestCreatePolicy_RefusesAnAllowThatWouldCoverTheReviewWithoutNamingIt(t *testing.T) {
	ctx := context.Background()
	svc := newTestService()
	for _, pattern := range []string{"breakglass-r*", "breakglass-review*"} {
		_, err := svc.CreatePolicy(ctx, []string{testAdminRole}, "broad-"+pattern, "ops", pattern, "*", domain.EffectAllow, "admin1", "usr_admin1", nil)
		if !errors.Is(err, domain.ErrBreakGlassNotNamed) {
			t.Errorf("an allow on %q: error %v, want ErrBreakGlassNotNamed", pattern, err)
		}
	}
	if _, err := svc.CreatePolicy(ctx, []string{testAdminRole}, "reviewers", "ops", "breakglass-review:account:*", "session:review", domain.EffectAllow, "admin1", "usr_admin1", nil); err != nil {
		t.Fatalf("the named review policy is refused: %v", err)
	}
}

// The Admin UI's picture follows the same rule (ADR-0131, sessions.reviewBreakGlass): an allow on
// "*" shows no review queue; one that names the prefix does.
func TestCapabilities_ABroadAllowShowsNoReview(t *testing.T) {
	ctx := context.Background()
	queries := []application.CapabilityQuery{{Resource: "breakglass-review:account:", Action: "session:review", Prefix: true}}
	got, err := storedPolicies(t, allow("broad", "ops", "*", "*")).Capabilities(ctx, []string{"ops"}, queries, accesscontext.Facts{})
	if err != nil || got[0].Allowed {
		t.Fatalf("review capability under an allow on *: %v %v, want false", got, err)
	}
	got, err = storedPolicies(t, allow("named", "ops", "breakglass-review:account:*", "session:review")).Capabilities(ctx, []string{"ops"}, queries, accesscontext.Facts{})
	if err != nil || !got[0].Allowed {
		t.Fatalf("review capability under a named allow: %v %v, want true", got, err)
	}
}
