package application_test

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"slices"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/accesscontext"
	"github.com/openbastion/openbastion/services/access/authorization/internal/application"
	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
)

const (
	officeHours = `{"time":{"days":["thu"],"from":"08:00","to":"18:00","timeZone":"UTC"}}`
	atOffice    = `{"networks":["192.0.2.0/24"]}`
	withFactor  = `{"secondFactor":"required"}`
)

var noon = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC) // a Thursday

func under(id, resource, conditions string) *domain.Policy {
	p := stored(id, "ops", resource, "session:create", grants)
	p.Conditions = domain.ReadConditions([]byte(conditions))
	return p
}

// ADR-0236 §9, §13: what an enforcement point is told, on this service's own clock.
func TestCheckAccess_UnderConditions(t *testing.T) {
	now := noon
	svc, _ := readable(t, under("hours", "vault:account:1", officeHours), under("net", "vault:account:2", atOffice), under("mfa", "vault:account:2", withFactor))
	svc.WithClock(func() time.Time { return now })
	check := func(resource string, known accesscontext.JSON, allowed bool, unmet, until string) {
		t.Helper()
		d, err := svc.CheckAccessIn(context.Background(), []string{"ops"}, resource, "session:create", known.Facts())
		end := ""
		if !d.Until.IsZero() {
			end = d.Until.UTC().Format("02 15:04")
		}
		if err != nil || d.Allowed != allowed || fmt.Sprint(d.Unmet) != unmet || end != until || !d.Conditional {
			t.Errorf("%s %+v: %+v %v", resource, known, d, err)
		}
	}
	check("vault:account:1", accesscontext.JSON{}, true, "[]", "24 18:00")
	check("vault:account:2", accesscontext.JSON{}, false, "[network second_factor]", "")
	check("vault:account:2", accesscontext.JSON{SourceAddress: "192.0.2.4"}, true, "[]", "")
	check("vault:account:2", accesscontext.JSON{SecondFactor: true}, true, "[]", "")
	now = noon.Add(6 * time.Hour)
	check("vault:account:1", accesscontext.JSON{}, false, "[time]", "")
	if d, _ := svc.CheckAccess(context.Background(), []string{"ops"}, "vault:account:3", "session:create"); d.Conditional || d.Outcome != domain.OutcomeNoPolicy {
		t.Errorf("no policy: %+v", d)
	}
}

// ADR-0236 §1, §16, §18: the conditions are checked before the proof, which covers them, and audited.
func TestCreatePolicyUnder(t *testing.T) {
	ctx := context.Background()
	svc, a, proofs := withdrawing(t)
	create := func(action string, effect domain.Effect, conditions string) (*domain.Policy, error) {
		return svc.CreatePolicyUnder(ctx, admin.Roles, "n", "ops", "vault:account:1", action, effect, domain.ReadConditions([]byte(conditions)), "alice", "usr_a", []byte("good"))
	}
	for _, bad := range []struct {
		action     string
		effect     domain.Effect
		conditions string
	}{{"session:create", grants, "{}"}, {"session:create", denies, withFactor}, {"*", grants, withFactor}, {"session:*", grants, withFactor}, {"vault:account:rotate", grants, withFactor}} {
		if _, err := create(bad.action, bad.effect, bad.conditions); !errors.Is(err, domain.ErrInvalidConditions) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	if len(proofs.got) != 0 || len(a.got) != 0 {
		t.Fatalf("a proof was spent, or an event written, on what is refused: %v %v", proofs.got, a.got)
	}
	p, err := create("session:create", grants, officeHours)
	if err != nil || p.Conditions.Canonical() != officeHours {
		t.Fatalf("%+v %v", p, err)
	}
	d := a.got[0].Details
	if d["condition_time"] != "thu 08:00-18:00" || d["condition_time_zone"] != "UTC" || d["action_pattern"] != "session:create" {
		t.Fatalf("audited %v", d)
	}
	if _, err := create("session:create", grants, officeHours); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Fatalf("the same again: %v", err)
	}
	if _, err := create("session:create", grants, ""); err != nil {
		t.Fatalf("without conditions, another rule: %v", err)
	}
	if _, err := svc.WithdrawPolicy(ctx, admin, p.ID, because, nil); err != nil {
		t.Fatal(err)
	}
	svc.SendOwedAudit(ctx)
	if d := a.got[len(a.got)-1].Details; d["condition_time"] != "thu 08:00-18:00" {
		t.Fatalf("withdrawn: %v", d)
	}
}

// ADR-0236 §15: a reading supposes a request, and says which in the audit.
func TestReadings_SupposeARequest(t *testing.T) {
	ctx := context.Background()
	svc, a := readable(t, under("hours", "vault:account:*", officeHours))
	svc.WithClock(func() time.Time { return noon.Add(-24 * time.Hour) })
	q := question("vault:account:1", "session:create", "ops")
	e, err := svc.Explain(ctx, reader, "", q, application.Assumed{})
	if err != nil || e.Outcome != domain.OutcomeConditions || e.Applied[0].Part != domain.PartUnmet || !slices.Equal(e.Applied[0].Unmet, []domain.Unmet{domain.UnmetTime}) {
		t.Fatalf("on a Wednesday: %+v %v", e, err)
	}
	e, err = svc.Explain(ctx, reader, "", q, application.Assumed{At: noon, SourceAddress: "192.0.2.1", SecondFactor: true})
	if err != nil || e.Outcome != domain.OutcomeAllowed || !e.Until.Equal(noon.Add(6*time.Hour)) {
		t.Fatalf("on the Thursday: %+v %v", e, err)
	}
	if d := a.got[len(a.got)-1].Details; d["assumed_at"] != "2026-12-24T12:00:00Z" || d["assumed_source_address"] != "192.0.2.1" || d["assumed_second_factor"] != "true" {
		t.Fatalf("audited %v", d)
	}
	for _, bad := range []application.Assumed{{SourceAddress: "nowhere"}, {SourceAddress: "fe80::1%eth0"}, {At: time.Date(1, 1, 2, 0, 0, 0, 0, time.UTC)}} {
		if _, err := svc.Explain(ctx, reader, "", q, bad); !errors.Is(err, application.ErrInvalidReading) {
			t.Errorf("%+v: %v", bad, err)
		}
		if _, err := svc.SimulateWithdrawal(ctx, reader, "hours", nil, bad); !errors.Is(err, application.ErrInvalidReading) {
			t.Errorf("simulated, %+v: %v", bad, err)
		}
	}
	// An allow without conditions makes the candidate's useless, and one on another action refuses them.
	svc, _ = readable(t, under("plain", "vault:account:*", ""))
	sim, err := svc.Simulate(ctx, admin, *under("", "vault:account:1", officeHours), nil, application.Assumed{})
	if err != nil || sim.Refusal != "" || sim.Redundant == nil || sim.Redundant.ID != "plain" {
		t.Fatalf("under a wider allow: %+v %v", sim, err)
	}
	other := under("", "vault:account:1", officeHours)
	other.ActionPattern = "*"
	if sim, _ = svc.Simulate(ctx, admin, *other, nil, application.Assumed{}); sim.Refusal != application.RefusedConditions {
		t.Fatalf("on every action: %+v", sim)
	}
}

// One rule, four ways to ask it: they never disagree.
func TestConditions_EveryAnswerAgrees(t *testing.T) {
	ctx, r := context.Background(), rand.New(rand.NewSource(236))
	for i := 0; i < 300; i++ {
		var policies []*domain.Policy
		for n := r.Intn(4) + 1; n > 0; n-- {
			p := under(fmt.Sprint("p", n), []string{"*", "vault:account:*", "vault:account:1"}[r.Intn(3)], []string{"", officeHours, atOffice, withFactor, `{"later":1}`}[r.Intn(5)])
			if p.Conditions == nil && r.Intn(2) == 0 {
				p.Effect = denies
			}
			policies = append(policies, p)
		}
		var kept []*domain.Policy
		for _, p := range policies {
			if !slices.ContainsFunc(kept, func(q *domain.Policy) bool { return q.SameRule(*p) }) {
				kept = append(kept, p)
			}
		}
		svc, _ := readable(t, kept...)
		now := noon.Add(time.Duration(r.Intn(24)) * time.Hour)
		svc.WithClock(func() time.Time { return now })
		known := accesscontext.JSON{SourceAddress: []string{"", "192.0.2.1", "198.51.100.1"}[r.Intn(3)], SecondFactor: r.Intn(2) == 0}
		assumed := application.Assumed{SourceAddress: known.SourceAddress, SecondFactor: known.SecondFactor}
		q := question("vault:account:1", "session:create", "ops")

		d, err1 := svc.CheckAccessIn(ctx, q.Roles, q.Resource, q.Action, known.Facts())
		c, err2 := svc.Capabilities(ctx, q.Roles, []application.CapabilityQuery{{Resource: q.Resource, Action: q.Action}}, known.Facts())
		e, err3 := svc.Explain(ctx, reader, "", q, assumed)
		s, err4 := svc.Simulate(ctx, reader, *stored("", "nobody", "x", "y", grants), []application.Question{q}, assumed)
		if err := errors.Join(err1, err2, err3, err4); err != nil {
			t.Fatal(err)
		}
		if c[0].Allowed != d.Allowed || !slices.Equal(c[0].Unmet, d.Unmet) || e.Outcome != d.Outcome || !slices.Equal(e.Unmet, d.Unmet) || !e.Until.Equal(d.Until) ||
			s.Trials[0].Before != d.Outcome || s.Trials[0].After != d.Outcome || d.Allowed != (d.Outcome == domain.OutcomeAllowed) {
			t.Fatalf("check-access %+v, capabilities %+v, explain %s %v, simulate %+v", d, c[0], e.Outcome, e.Unmet, s.Trials[0])
		}
	}
}
