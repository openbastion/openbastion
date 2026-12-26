package judge_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/cmdpolicy/judge"
)

func TestTry(t *testing.T) {
	blocking := cmdpolicy.Policy{Rules: []cmdpolicy.Rule{{Command: "reboot", Outcome: cmdpolicy.Deny}, {Command: "passwd", Outcome: cmdpolicy.Alert}, {Command: "ls", Outcome: cmdpolicy.Allow}}, Otherwise: cmdpolicy.Allow}
	signals := cmdpolicy.Policy{Rules: []cmdpolicy.Rule{{Command: "passwd", Outcome: cmdpolicy.Alert}}, Otherwise: cmdpolicy.Allow}
	list := cmdpolicy.Policy{Rules: []cmdpolicy.Rule{{Command: "ls", Outcome: cmdpolicy.Allow}}, Otherwise: cmdpolicy.Deny}
	held := cmdpolicy.Policy{Rules: []cmdpolicy.Rule{{Command: "reboot", Outcome: cmdpolicy.Review}, {Command: "passwd", Outcome: cmdpolicy.Alert}, {Command: "halt", Outcome: cmdpolicy.Deny}}}
	for name, tc := range map[string]struct {
		policy cmdpolicy.Policy
		lines  []string
		want   []judge.Tried
	}{
		"each outcome": {blocking, []string{"id", "ls", "sudo passwd bob", "ls; r\\eboot", ""}, []judge.Tried{
			{Effect: judge.Sent}, {Effect: judge.Sent, Rule: 3}, {Effect: judge.Alerted, Rule: 2}, {Effect: judge.Refused, Rule: 1}, {Effect: judge.Sent}}},
		"unreadable, blocking":  {blocking, []string{"$X", "echo )"}, []judge.Tried{{Effect: judge.Refused, Unreadable: judge.UnreadableName}, {Effect: judge.Refused, Unreadable: judge.UnreadableSyntax}}},
		"unreadable, signalled": {signals, []string{"$X", "passwd; $X"}, []judge.Tried{{Effect: judge.Sent, Unreadable: judge.UnreadableName}, {Effect: judge.Alerted, Rule: 1, Unreadable: judge.UnreadableName}}},
		"a list":                {list, []string{"ls", "id", "$X", "ls; $X"}, []judge.Tried{{Effect: judge.Sent, Rule: 1}, {Effect: judge.Refused, Otherwise: true}, {Effect: judge.Refused, Unreadable: judge.UnreadableName}, {Effect: judge.Refused, Unreadable: judge.UnreadableName}}},
		"a review": {held, []string{"id", "sudo reboot", "id; reboot; passwd x", "reboot; halt", "reboot; $X", "if true; then", "reboot", "fi"}, []judge.Tried{
			{Effect: judge.Sent}, {Effect: judge.Reviewed, Rule: 1}, {Effect: judge.Reviewed, Rule: 1}, {Effect: judge.Refused, Rule: 3},
			{Effect: judge.Refused, Unreadable: judge.UnreadableName}, {Effect: judge.Sent, Open: true}, {Effect: judge.Reviewed, Rule: 1, Open: true}, {Effect: judge.Reviewed, Rule: 1}}},
		"a construct": {blocking, []string{"if true; then", "ls", "fi"}, []judge.Tried{{Effect: judge.Sent, Open: true}, {Effect: judge.Sent, Rule: 3, Open: true}, {Effect: judge.Sent, Rule: 3}}},
		"refused in a construct": {blocking, []string{"if true; then", "reboot", "fi"}, []judge.Tried{
			{Effect: judge.Sent, Open: true}, {Effect: judge.Refused, Rule: 1}, {Effect: judge.Refused, Unreadable: judge.UnreadableSyntax}}},
		"a letter that is a key somewhere": {blocking, []string{"ls é", "reboot é", "rebooté", "ls"}, []judge.Tried{
			{Effect: judge.Refused, Unreadable: judge.UnreadableLetter}, {Effect: judge.Refused, Rule: 1, Unreadable: judge.UnreadableLetter}, {Effect: judge.Refused, Rule: 1, Unreadable: judge.UnreadableLetter}, {Effect: judge.Sent, Rule: 3}}},
		"a letter, signalled": {signals, []string{"ls é", "passwd é"}, []judge.Tried{{Effect: judge.Sent}, {Effect: judge.Alerted, Rule: 1}}},
		"too long":            {blocking, []string{strings.Repeat("a", judge.MaxBytes+1)}, []judge.Tried{{Effect: judge.Refused, Unreadable: judge.UnreadableLength}}},
		"as it is typed":      {cmdpolicy.Policy{Rules: []cmdpolicy.Rule{{Command: " systemctl  stop", Outcome: cmdpolicy.Deny}}}, []string{"systemctl stop x"}, []judge.Tried{{Effect: judge.Refused, Rule: 1}}},
	} {
		if got, err := judge.Try(tc.policy, tc.lines); err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %+v %v, want %+v", name, got, err, tc.want)
		}
	}
	for name, lines := range map[string][]string{"none": {}, "too many": make([]string, judge.MaxTrialLines+1), "a tab": {"ls", "re\tboot"}, "an end of line": {"ls\nreboot"}, "not text": {"\xff"}} {
		if got, err := judge.Try(blocking, lines); !errors.Is(err, judge.ErrInvalidTrial) || got != nil {
			t.Errorf("%s: %v %v", name, got, err)
		}
	}
	if _, err := judge.Try(blocking, make([]string, judge.MaxTrialLines)); err != nil {
		t.Errorf("as many lines as permitted: %v", err)
	}
	if _, err := judge.Try(cmdpolicy.Policy{Rules: []cmdpolicy.Rule{{Command: "/bin/ls", Outcome: cmdpolicy.Deny}}}, []string{"ls"}); !errors.Is(err, cmdpolicy.ErrInvalidPolicy) {
		t.Errorf("an invalid policy: %v", err)
	}
}
