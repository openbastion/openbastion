package commandpolicy

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestNormalized_RefusesWhatCannotBeEnforced(t *testing.T) {
	rule := func(program string, outcome Outcome, words ...string) Policy {
		return Policy{Rules: []Rule{{Program: program, Words: words, Outcome: outcome}}}
	}
	tooMany := Policy{}
	for i := 0; i <= MaxRules; i++ {
		tooMany.Rules = append(tooMany.Rules, Rule{Program: "p" + strings.Repeat("x", i%60) + string(rune('a'+i%26)), Outcome: Deny})
	}
	for name, p := range map[string]Policy{
		"review, not enforced yet": rule("rm", Review),
		"review by default":        {Default: Review},
		"alert by default":         {Default: Alert},
		"an unknown default":       {Default: "refuse"},
		"no outcome":               rule("rm", ""),
		"an unknown outcome":       rule("rm", "block"),
		"no program":               rule("", Deny),
		"a path":                   rule("/bin/rm", Deny),
		"a quoted name":            rule("'rm'", Deny),
		"a program and its words":  rule("rm -rf", Deny),
		"an option as program":     rule("-rf", Deny),
		"an option as word":        rule("rm", Deny, "-rf"),
		"an empty word":            rule("systemctl", Deny, ""),
		"a word with a space":      rule("systemctl", Deny, "stop nginx"),
		"a control character":      rule("rm\n", Deny),
		"not ASCII":                rule("rém", Deny),
		"a program too long":       rule(strings.Repeat("a", MaxWordBytes+1), Deny),
		"too many words":           rule("a", Deny, strings.Fields(strings.Repeat("b ", MaxWords+1))...),
		"too many rules":           tooMany,
		"the same command twice":   {Rules: []Rule{{Program: "rm", Outcome: Deny}, {Program: "rm", Outcome: Allow}}},
	} {
		if _, err := p.Normalized(); !errors.Is(err, ErrInvalidPolicy) {
			t.Errorf("%s: err=%v", name, err)
		}
		if _, err := p.Digest(); !errors.Is(err, ErrInvalidPolicy) {
			t.Errorf("%s: an invalid policy has a digest", name)
		}
	}
}

func TestNormalized_KeepsTheRulesInOrder(t *testing.T) {
	in := Policy{Rules: []Rule{{Program: "systemctl", Words: []string{"stop"}, Outcome: Deny}, {Program: "[", Outcome: Allow}, {Program: "mkfs.ext4", Outcome: Alert}}}
	out, err := in.Normalized()
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(out)
	const want = `{"default":"allow","rules":[{"program":"systemctl","words":["stop"],"outcome":"deny"},{"program":"[","words":[],"outcome":"allow"},{"program":"mkfs.ext4","words":[],"outcome":"alert"}]}`
	if string(raw) != want {
		t.Fatalf("got  %s\nwant %s", raw, want)
	}
	out.Rules[0].Words[0] = "start"
	if in.Rules[0].Words[0] != "stop" {
		t.Fatal("the normalized policy shares its words with the original")
	}
}

func TestEmptyAndBlocking(t *testing.T) {
	for _, tc := range []struct {
		name            string
		policy          Policy
		empty, blocking bool
	}{
		{"zero", Policy{}, true, false},
		{"allow by default", Policy{Default: Allow}, true, false},
		{"deny by default", Policy{Default: Deny}, false, true},
		{"alert only", Policy{Rules: []Rule{{Program: "rm", Outcome: Alert}}}, false, false},
		{"one deny", Policy{Rules: []Rule{{Program: "ls", Outcome: Alert}, {Program: "rm", Outcome: Deny}}}, false, true},
		{"one review", Policy{Rules: []Rule{{Program: "rm", Outcome: Review}}}, false, true},
	} {
		if tc.policy.Empty() != tc.empty || tc.policy.Blocking() != tc.blocking {
			t.Errorf("%s: empty=%v blocking=%v", tc.name, tc.policy.Empty(), tc.policy.Blocking())
		}
	}
}

// The proxy answers with the digest of the policy it enforces: two policies that judge or cite
// differently must not share one, and the same policy written two ways must.
func TestDigest_NamesOnePolicy(t *testing.T) {
	digest := func(p Policy) string {
		t.Helper()
		d, err := p.Digest()
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	rm, ls := Rule{Program: "rm", Outcome: Deny}, Rule{Program: "ls", Outcome: Alert}
	base := digest(Policy{Rules: []Rule{rm, ls}})
	if digest(Policy{Default: Allow, Rules: []Rule{{Program: "rm", Words: []string{}, Outcome: Deny}, ls}}) != base {
		t.Error("the same policy has two digests")
	}
	for name, p := range map[string]Policy{
		"another order":   {Rules: []Rule{ls, rm}},
		"another default": {Default: Deny, Rules: []Rule{rm, ls}},
		"another outcome": {Rules: []Rule{{Program: "rm", Outcome: Alert}, ls}},
		"one more word":   {Rules: []Rule{{Program: "rm", Words: []string{"x"}, Outcome: Deny}, ls}},
		"empty":           {},
	} {
		if digest(p) == base {
			t.Errorf("%s: same digest", name)
		}
	}
}
