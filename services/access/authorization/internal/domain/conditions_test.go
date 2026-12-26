package domain_test

import (
	"errors"
	"fmt"
	"math/rand"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/accesscontext"
	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
)

func at(text string) time.Time {
	t, err := time.Parse(time.RFC3339, text)
	if err != nil {
		panic(err)
	}
	return t
}

func conditional(id, conditions string) *domain.Policy {
	return &domain.Policy{ID: id, Name: id, Role: "ops", ResourcePattern: "vault:account:*", ActionPattern: "session:create",
		Effect: domain.EffectAllow, Conditions: domain.ReadConditions([]byte(conditions))}
}

func ask(f domain.Facts, policies ...*domain.Policy) domain.Evaluation {
	return domain.Evaluate(policies, "vault:account:1", "session:create", f)
}

func timed(days, from, to, zone string) string {
	return fmt.Sprintf(`{"time":{"days":["%s"],"from":%q,"to":%q,"timeZone":%q}}`, strings.ReplaceAll(days, ",", `","`), from, to, zone)
}

// ADR-0236 §2, §3: what a condition may be, and on what.
func TestConditions_WhatIsRefused(t *testing.T) {
	for _, bad := range []string{
		`{}`, `[]`, `"x"`, `{"time":null}`, `{"other":1}`, `{"secondFactor":"required","other":1}`, `{"secondFactor":"required"} {}`,
		`{"secondFactor":"optional"}`, `{"secondFactor":true}`,
		`{"networks":[]}`, `{"networks":["0.0.0.0/0"]}`, `{"networks":["::/0"]}`, `{"networks":["10.0.0.1/8"]}`, `{"networks":["::ffff:0:0/96"]}`,
		`{"networks":["fe80::1%eth0"]}`, `{"networks":["a.example"]}`, `{"networks":[` + strings.Repeat(`"10.0.0.1",`, 16) + `"10.0.0.1"]}`,
		timed("", "08:00", "18:00", "UTC"), timed("monday", "08:00", "18:00", "UTC"), timed("mon,mon", "08:00", "18:00", "UTC"),
		timed("mon", "08:00", "08:00", "UTC"), timed("mon", "8:00", "18:00", "UTC"), timed("mon", "08:00", "24:01", "UTC"),
		timed("mon", "24:00", "08:00", "UTC"), timed("mon", "", "08:00", "UTC"), timed("mon", "08:00", "18:00", ""),
		timed("mon", "08:00", "18:00", "Local"), timed("mon", "08:00", "18:00", "Mars/Olympus"), timed("mon", "08:00", "18:00", "../../etc/passwd"),
	} {
		p := conditional("p", bad)
		if err := p.CheckConditions(); !errors.Is(err, domain.ErrInvalidConditions) {
			t.Errorf("%s: %v", bad, err)
		}
		// Were it stored all the same, it would give nothing.
		if e := ask(domain.Facts{Now: time.Now()}, p); e.Outcome != domain.OutcomeConditions || !slices.Equal(e.Unmet, []domain.Unmet{domain.UnmetUnknown}) {
			t.Errorf("%s grants: %+v", bad, e)
		}
	}
	const factor = `{"secondFactor":"required"}`
	for action, ok := range map[string]bool{"session:create": true, "session:breakglass": true, "session:*": false, "*": false, "authz:policy:create": false} {
		p := conditional("p", factor)
		p.ActionPattern = action
		if err := p.CheckConditions(); (err == nil) != ok {
			t.Errorf("on %s: %v", action, err)
		}
		p.Effect = domain.EffectDeny
		if err := p.CheckConditions(); err == nil {
			t.Errorf("a deny on %s takes conditions", action)
		}
	}
	if domain.ReadConditions(nil) != nil || domain.ReadConditions([]byte("null")) != nil {
		t.Error("no condition is one")
	}
}

// Two ways of writing the same conditions are one rule.
func TestConditions_AreCanonical(t *testing.T) {
	a := conditional("a", `{"networks":["2001:db8::/32","10.0.0.7","10.0.0.7/32","::ffff:192.0.2.0/120"],"time":{"timeZone":"UTC","days":["fri","mon"],"to":"18:00","from":"08:00"}}`)
	b := conditional("b", ` {"time":{"days":["mon","fri"],"from":"08:00","to":"18:00","timeZone":"UTC"},"networks":["10.0.0.7","192.0.2.0/24","2001:db8::/32"]}`)
	const want = `{"time":{"days":["mon","fri"],"from":"08:00","to":"18:00","timeZone":"UTC"},"networks":["10.0.0.7/32","192.0.2.0/24","2001:db8::/32"]}`
	if a.Conditions.Canonical() != want || b.Conditions.Canonical() != want || !a.SameRule(*b) {
		t.Fatalf("%s\n%s", a.Conditions.Canonical(), b.Conditions.Canonical())
	}
	if again := domain.ReadConditions([]byte(want)); again.Check() != nil || again.Canonical() != want {
		t.Fatalf("read again: %s", again.Canonical())
	}
	plain := conditional("c", "")
	if a.SameRule(*plain) || !plain.Covers(*a) || a.Covers(*plain) || !a.Covers(*b) || a.Covers(*conditional("d", `{"secondFactor":"required"}`)) {
		t.Fatal("who covers whom")
	}
}

func TestConditions_TheScheduleAndItsEnd(t *testing.T) {
	const paris = "Europe/Paris"
	for name, tc := range map[string]struct{ conditions, now, until string }{
		"in":                        {timed("thu", "08:00", "18:00", paris), "2026-12-24T07:00:00Z", "2026-12-24T17:00:00Z"},
		"a second before":           {timed("thu", "08:00", "18:00", paris), "2026-12-24T06:59:59Z", ""},
		"at its end":                {timed("thu", "08:00", "18:00", paris), "2026-12-24T17:00:00Z", ""},
		"another day":               {timed("fri", "08:00", "18:00", paris), "2026-12-24T10:00:00Z", ""},
		"the day of the zone":       {timed("fri", "08:00", "18:00", "Asia/Tokyo"), "2026-12-24T23:30:00Z", "2026-12-25T09:00:00Z"},
		"past midnight":             {timed("thu", "22:00", "06:00", paris), "2026-12-25T02:00:00Z", "2026-12-25T05:00:00Z"},
		"past midnight, not begun":  {timed("thu", "22:00", "06:00", paris), "2026-12-24T02:00:00Z", ""},
		"to the end of the day":     {timed("thu", "08:00", "24:00", "UTC"), "2026-12-24T23:59:59Z", "2026-12-25T00:00:00Z"},
		"two days that touch":       {timed("thu,fri", "00:00", "24:00", "UTC"), "2026-12-24T12:00:00Z", "2026-12-26T00:00:00Z"},
		"the clock goes forward":    {timed("sat", "22:00", "06:00", paris), "2026-03-29T00:30:00Z", "2026-03-29T04:00:00Z"},
		"the clock goes back":       {timed("sat", "22:00", "06:00", paris), "2026-10-25T00:30:00Z", "2026-10-25T05:00:00Z"},
		"the hour that comes twice": {timed("sun", "00:00", "03:00", paris), "2026-10-25T01:30:00Z", "2026-10-25T02:00:00Z"},
	} {
		e := ask(domain.Facts{Now: at(tc.now)}, conditional("p", tc.conditions))
		if tc.until == "" {
			if e.Outcome != domain.OutcomeConditions || !slices.Equal(e.Unmet, []domain.Unmet{domain.UnmetTime}) || !e.Until.IsZero() {
				t.Errorf("%s: %+v", name, e)
			}
		} else if e.Outcome != domain.OutcomeAllowed || !e.Until.Equal(at(tc.until)) || !e.Conditional {
			t.Errorf("%s: %s until %s, want %s", name, e.Outcome, e.Until, tc.until)
		}
	}
	always := ask(domain.Facts{Now: at("2026-12-24T12:00:00Z")}, conditional("p", timed("mon,tue,wed,thu,fri,sat,sun", "00:00", "24:00", "UTC")))
	if always.Outcome != domain.OutcomeAllowed || always.Until.Before(at("2026-12-31T12:00:00Z")) {
		t.Errorf("every day, all day: %+v", always)
	}
}

func from(address string, factor bool) domain.Facts {
	return domain.Facts{Now: at("2026-12-24T12:00:00Z"), Facts: accesscontext.JSON{SourceAddress: address, SecondFactor: factor}.Facts()}
}

func TestConditions_TheFactsOfTheRequest(t *testing.T) {
	both := conditional("p", `{"networks":["192.0.2.0/24","2001:db8::/32"],"secondFactor":"required"}`)
	for _, tc := range []struct {
		address string
		factor  bool
		want    string
	}{
		{"192.0.2.9", true, ""}, {"::ffff:192.0.2.9", true, ""}, {"2001:db8::9", true, ""},
		{"192.0.3.9", true, "[network]"}, {"", true, "[network]"}, {"192.0.2.9", false, "[second_factor]"}, {"", false, "[network second_factor]"},
	} {
		e := ask(from(tc.address, tc.factor), both)
		got := ""
		if e.Outcome != domain.OutcomeAllowed {
			got = fmt.Sprint(e.Unmet)
		}
		if got != tc.want || !e.Until.IsZero() {
			t.Errorf("%q %v: %q %+v", tc.address, tc.factor, got, e)
		}
	}
}

// ADR-0236 §1: conditions only take away; a deny stays absolute; between policies, one is enough.
func TestConditions_BetweenPolicies(t *testing.T) {
	f := from("", false)
	closed := conditional("closed", `{"secondFactor":"required"}`)
	short := conditional("short", timed("thu", "08:00", "13:00", "UTC"))
	long := conditional("long", timed("thu", "08:00", "15:00", "UTC"))
	plain := conditional("plain", "")
	deny := conditional("deny", "")
	deny.Effect = domain.EffectDeny
	check := func(name string, e domain.Evaluation, outcome domain.Outcome, conditional bool, until string) {
		t.Helper()
		got := ""
		if !e.Until.IsZero() {
			got = e.Until.UTC().Format("15:04")
		}
		if e.Outcome != outcome || e.Conditional != conditional || got != until {
			t.Errorf("%s: %s %v %q", name, e.Outcome, e.Conditional, got)
		}
	}
	check("closed", ask(f, closed), domain.OutcomeConditions, true, "")
	check("one is met", ask(f, closed, short), domain.OutcomeAllowed, true, "13:00")
	check("the last to end", ask(f, long, short), domain.OutcomeAllowed, true, "15:00")
	check("one without an end", ask(f, short, plain, long), domain.OutcomeAllowed, false, "")
	check("a deny", ask(f, short, deny, plain), domain.OutcomeDenied, false, "")
	check("a deny and unmet", ask(f, closed, deny), domain.OutcomeDenied, false, "")
	e := ask(f, closed, deny, short)
	for _, a := range e.Applied {
		want := map[string]domain.Part{"closed": domain.PartUnmet, "deny": domain.PartDecides, "short": domain.PartOverridden}[a.Policy.ID]
		if a.Part != want {
			t.Errorf("%s: %s, want %s", a.Policy.ID, a.Part, want)
		}
	}
	if len(e.Unmet) != 0 {
		t.Errorf("a deny tells of conditions: %v", e.Unmet)
	}
	// A broad allow gives no break-glass, met or not (ADR-0191); one that names it does.
	broad, named := conditional("broad", timed("thu", "08:00", "15:00", "UTC")), conditional("named", `{"secondFactor":"required"}`)
	broad.ResourcePattern, broad.ActionPattern = "*", "session:breakglass"
	named.ResourcePattern, named.ActionPattern = "breakglass:account:*", "session:breakglass"
	if e := domain.Evaluate([]*domain.Policy{broad}, "breakglass:account:1", "session:breakglass", f); e.Outcome != domain.OutcomeNoPolicy {
		t.Errorf("a broad allow: %s", e.Outcome)
	}
	if e := domain.Evaluate([]*domain.Policy{broad, named}, "breakglass:account:1", "session:breakglass", f); e.Outcome != domain.OutcomeConditions {
		t.Errorf("a named one: %s", e.Outcome)
	}
	if !domain.AllowsSomeUnder([]*domain.Policy{closed}, "vault:account:", "session:create") {
		t.Error("what may be allowed later is not shown")
	}
}

// The property the whole decision rests on: adding conditions to an allow never gives more.
func TestConditions_OnlyEverTakeAway(t *testing.T) {
	r := rand.New(rand.NewSource(236))
	all := []string{`{"secondFactor":"required"}`, `{"networks":["192.0.2.0/24"]}`, timed("thu", "08:00", "13:00", "UTC"), `{"broken`, timed("fri", "08:00", "13:00", "UTC")}
	for i := 0; i < 2000; i++ {
		var with, without []*domain.Policy
		for n := r.Intn(4) + 1; n > 0; n-- {
			p := conditional(fmt.Sprint(n), "")
			if r.Intn(5) == 0 {
				p.Effect = domain.EffectDeny
			}
			p.ResourcePattern = []string{"*", "vault:account:*", "vault:account:1", "vault:account:2"}[r.Intn(4)]
			q := *p
			if p.Effect == domain.EffectAllow && r.Intn(3) > 0 {
				q.Conditions = domain.ReadConditions([]byte(all[r.Intn(len(all))]))
			}
			without, with = append(without, p), append(with, &q)
		}
		f := from([]string{"", "192.0.2.1", "198.51.100.1"}[r.Intn(3)], r.Intn(2) == 0)
		a, b := ask(f, with...), ask(f, without...)
		if a.Outcome == domain.OutcomeAllowed && b.Outcome != domain.OutcomeAllowed || a.Outcome == domain.OutcomeConditions && b.Outcome != domain.OutcomeAllowed ||
			(a.Outcome == domain.OutcomeDenied) != (b.Outcome == domain.OutcomeDenied) {
			t.Fatalf("with conditions %s, without %s", a.Outcome, b.Outcome)
		}
	}
}

func TestConditions_InTheAudit(t *testing.T) {
	var networks []string
	for i := 0; i < 16; i++ {
		networks = append(networks, fmt.Sprintf(`"2001:db8:ffff:ffff:ffff:ffff:ffff:%x"`, 0xfff0+i))
	}
	details := conditional("p", `{"networks":[`+strings.Join(networks, ",")+`],"secondFactor":"required","time":{"days":["mon"],"from":"08:00","to":"18:00","timeZone":"UTC"}}`).Conditions.Details()
	count := 0
	for name, value := range details {
		if len(value) > domain.MaxTextBytes {
			t.Errorf("%s is too long for the audit", name)
		}
		if strings.HasPrefix(name, "condition_networks") {
			for _, n := range strings.Split(value, ",") {
				if _, err := netip.ParsePrefix(n); err != nil {
					t.Errorf("%s: %v", name, err)
				}
				count++
			}
		}
	}
	if count != 16 || details["condition_time"] != "mon 08:00-18:00" || details["condition_time_zone"] != "UTC" || details["condition_second_factor"] != "required" {
		t.Errorf("%d networks, %v", count, details)
	}
}
