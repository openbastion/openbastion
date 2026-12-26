package judge

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
)

// Effect is what the proxy does with a line.
type Effect string

const (
	Sent     Effect = "sent"
	Alerted  Effect = "alerted"  // signalled to the audit, then sent
	Reviewed Effect = "reviewed" // sent only if another person approves it (ADR-0228 § 8)
	Refused  Effect = "refused"
)

// Effect is the decision of the SSH Proxy, and the answer of a trial: a line that cannot be read is
// refused by a blocking policy only (ADR-0228 § 4 and 5).
func (v Verdict) Effect(blocking bool) Effect {
	switch {
	case v.Outcome.Severity() > cmdpolicy.Review.Severity(), v.Unreadable != "" && blocking:
		return Refused
	case v.Outcome == cmdpolicy.Review:
		return Reviewed
	case v.Outcome == cmdpolicy.Alert:
		return Alerted
	}
	return Sent
}

// MaxTrialLines bounds the lines of one trial.
const MaxTrialLines = 20

// ErrInvalidTrial is a trial that would not say what the proxy does; its text says why.
var ErrInvalidTrial = errors.New("invalid trial of a command policy")

// Tried is what the proxy would do with one line. It repeats nothing of the line.
type Tried struct {
	Effect Effect `json:"effect"`
	// Rule is the rank of the rule that decided, from 1; 0 when none did.
	Rule int `json:"rule"`
	// Otherwise is true when the line is refused because no rule names one of its commands.
	Otherwise bool `json:"otherwise"`
	// Unreadable says why the line could not be read; empty when it was.
	Unreadable string `json:"unreadable"`
	// Open says that the shell waits for the rest of a construct: the next line continues it.
	Open bool `json:"open"`
}

// Try says what the SSH Proxy would do with lines typed one after the other at the prompt of a shell.
// It is the judge of the proxy, not a copy of it.
func Try(policy cmdpolicy.Policy, lines []string) ([]Tried, error) {
	normalized, err := policy.Normalized()
	if err != nil {
		return nil, err
	}
	if len(lines) == 0 || len(lines) > MaxTrialLines {
		return nil, fmt.Errorf("%w: from 1 to %d lines", ErrInvalidTrial, MaxTrialLines)
	}
	j, blocking := New(normalized), normalized.Blocking()
	out := make([]Tried, 0, len(lines))
	for i, line := range lines {
		if !utf8.ValidString(line) {
			return nil, fmt.Errorf("%w: line %d is not valid UTF-8 text", ErrInvalidTrial, i+1)
		}
		for _, r := range line {
			if unicode.IsControl(r) { // a key, not a text: what it does depends on the shell
				return nil, fmt.Errorf("%w: line %d holds a control character, such as a tab", ErrInvalidTrial, i+1)
			}
		}
		ascii := strings.Map(func(r rune) rune {
			if r >= utf8.RuneSelf {
				return -1
			}
			return r
		}, line)
		unsent := blocking && ascii != line
		if unsent {
			line = ascii // what the proxy keeps of it
		}
		v := j.Line(line)
		if unsent {
			v.Unreadable = UnreadableLetter
		}
		t := Tried{Effect: v.Effect(blocking), Rule: v.Rule, Unreadable: v.Unreadable}
		if t.Effect == Refused {
			t.Otherwise = v.Outcome == cmdpolicy.Deny && v.Rule == Otherwise
			if v.Outcome.Severity() <= cmdpolicy.Review.Severity() {
				t.Rule = 0 // a rule that would let the line run, approved or not, is not what refuses it
			}
			j.Reset() // the proxy interrupts what the line was a part of
		}
		t.Open = j.Open()
		out = append(out, t)
	}
	return out, nil
}
