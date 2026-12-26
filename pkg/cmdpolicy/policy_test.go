package cmdpolicy_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
)

func TestNormalized(t *testing.T) {
	got, err := cmdpolicy.Policy{Rules: []cmdpolicy.Rule{{Command: "  systemctl   stop ", Outcome: "deny"}, {Command: "[", Outcome: "alert"}}}.Normalized()
	if err != nil {
		t.Fatal(err)
	}
	if got.Rules[0].Command != "systemctl stop" || got.Rules[0].Program() != "systemctl" || got.Otherwise != cmdpolicy.Allow {
		t.Fatalf("normalized: %+v", got)
	}
	empty, err := cmdpolicy.Policy{}.Normalized()
	raw, _ := json.Marshal(empty)
	if err != nil || string(raw) != `{"rules":[],"otherwise":"allow"}` {
		t.Fatalf("empty policy: %s %v", raw, err)
	}
}

// A rule that could never match a command would protect nothing: it is refused, with the reason.
func TestNormalizedRefusesARuleThatProtectsNothing(t *testing.T) {
	many := make([]cmdpolicy.Rule, cmdpolicy.MaxRules+1)
	for i := range many {
		many[i] = cmdpolicy.Rule{Command: "c" + strings.Repeat("x", i), Outcome: "deny"}
	}
	rule := func(command string, outcome cmdpolicy.Outcome) cmdpolicy.Policy {
		return cmdpolicy.Policy{Rules: []cmdpolicy.Rule{{Command: command, Outcome: outcome}}}
	}
	for name, tc := range map[string]struct {
		policy cmdpolicy.Policy
		says   string
	}{
		"no program":       {rule(" ", "deny"), "names a program"},
		"path":             {rule("/sbin/reboot", "deny"), "path"},
		"quoted":           {rule("'reboot'", "deny"), "character of the shell"},
		"pattern":          {rule("re*", "deny"), "no patterns"},
		"pattern argument": {rule("systemctl st?p", "deny"), "no patterns"},
		"option":           {rule("systemctl --now", "deny"), "options are not compared"},
		"assignment":       {rule("A=b", "deny"), "assignment"},
		"control":          {rule("re\x00boot", "deny"), "control character"},
		"tab":              {rule("systemctl\tstop", "deny"), "ordinary spaces"},
		"no-break space":   {rule("systemctl\u00a0stop", "deny"), "ordinary spaces"},
		"not UTF-8":        {rule("re\xffboot", "deny"), "UTF-8"},
		"too long":         {rule(strings.Repeat("a", cmdpolicy.MaxRuleBytes+1), "deny"), "bytes"},
		"too many words":   {rule("a b c d e f g h i", "deny"), "words"},
		"unknown outcome":  {rule("reboot", "block"), "outcome"},
		"no outcome":       {rule("reboot", ""), "outcome"},
		"otherwise alert":  {cmdpolicy.Policy{Otherwise: "alert"}, "otherwise"},
		"otherwise review": {cmdpolicy.Policy{Otherwise: "review"}, "otherwise"},
		"twice":            {cmdpolicy.Policy{Rules: []cmdpolicy.Rule{{Command: "a  b", Outcome: "deny"}, {Command: "a b", Outcome: "allow"}}}, "rules 1 and 2"},
		"too many":         {cmdpolicy.Policy{Rules: many}, "at most 64"},
	} {
		_, err := tc.policy.Normalized()
		if !errors.Is(err, cmdpolicy.ErrInvalidPolicy) || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := (cmdpolicy.Policy{Rules: many[:cmdpolicy.MaxRules]}).Normalized(); err != nil {
		t.Errorf("%d rules: %v", cmdpolicy.MaxRules, err)
	}
}

func TestBlockingAndInert(t *testing.T) {
	for _, tc := range []struct {
		policy          cmdpolicy.Policy
		blocking, inert bool
	}{
		{cmdpolicy.Policy{}, false, true},
		{cmdpolicy.Policy{Rules: []cmdpolicy.Rule{{Command: "a", Outcome: "allow"}}, Otherwise: "allow"}, false, true},
		{cmdpolicy.Policy{Rules: []cmdpolicy.Rule{{Command: "a", Outcome: "alert"}}}, false, false},
		{cmdpolicy.Policy{Rules: []cmdpolicy.Rule{{Command: "a", Outcome: "alert"}, {Command: "b", Outcome: "deny"}}}, true, false},
		{cmdpolicy.Policy{Rules: []cmdpolicy.Rule{{Command: "a", Outcome: "review"}}}, true, false},
		{cmdpolicy.Policy{Otherwise: "deny"}, true, false},
	} {
		if reviews := len(tc.policy.Rules) == 1 && tc.policy.Rules[0].Outcome == "review"; tc.policy.Reviews() != reviews {
			t.Errorf("%+v: reviews %v", tc.policy, !reviews)
		}
		if tc.policy.Blocking() != tc.blocking || tc.policy.Inert() != tc.inert {
			t.Errorf("%+v: blocking %v, inert %v", tc.policy, tc.policy.Blocking(), tc.policy.Inert())
		}
	}
}

func TestDigestCoversEveryRuleAndTheirOrder(t *testing.T) {
	a, b := cmdpolicy.Rule{Command: "a", Outcome: "deny"}, cmdpolicy.Rule{Command: "b", Outcome: "deny"}
	seen := map[string]int{}
	for i, p := range []cmdpolicy.Policy{{}, {Otherwise: "deny"}, {Rules: []cmdpolicy.Rule{{Command: "a", Outcome: "review"}, b}}, {Rules: []cmdpolicy.Rule{a, b}}, {Rules: []cmdpolicy.Rule{b, a}},
		{Rules: []cmdpolicy.Rule{{Command: "a", Outcome: "alert"}, b}}} {
		d, err := p.Digest()
		if err != nil || len(d) != 64 {
			t.Fatalf("%d: %q %v", i, d, err)
		}
		if other, dup := seen[d]; dup {
			t.Fatalf("policies %d and %d have the same digest", other, i)
		}
		seen[d] = i
	}
	if d, _ := (cmdpolicy.Policy{Otherwise: "allow"}).Digest(); seen[d] != 0 {
		t.Fatal("the empty policy and its canonical form differ")
	}
	p := cmdpolicy.Policy{Rules: []cmdpolicy.Rule{a}}
	p.Clone().Rules[0].Command = "changed"
	if p.Rules[0].Command != "a" {
		t.Fatal("a clone shares the rules")
	}
}
