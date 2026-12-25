// Package commandjudge reads the lines an operator submits to a shell and says what an SSH command
// policy makes of them (ADR-0228). It reads them as bash does and never says more of a line than
// the rule that applies: a line may hold a secret.
//
// It is apart from pkg/commandpolicy because only the SSH Proxy and Password Vault may depend on
// the shell parser.
package commandjudge

import (
	"strings"

	"github.com/openbastion/openbastion/pkg/commandpolicy"
)

const (
	// MaxTextBytes bounds a construct, all its lines together.
	MaxTextBytes = 8192
	// maxOpen bounds how many readings of unfinished lines are followed at once.
	maxOpen = 64
	// maxOpenBytes bounds their length together, and so the time a line takes: each is read again.
	maxOpenBytes = 16 * MaxTextBytes
)

// Verdict is what the policy makes of one submitted line.
type Verdict struct {
	Outcome commandpolicy.Outcome
	// Rule is the rank, from 1, of the rule that applies; 0 is the default outcome or, when
	// Unreadable is set, no rule at all.
	Rule int
	// Program is the program that rule names. It comes from the policy, never from the line.
	Program string
	// Unreadable says why the commands of the line are not all known. Under a blocking policy the
	// line is then refused; under one that only alerts, its alerts may be incomplete.
	Unreadable Unreadable
}

// Line is a line as it was submitted.
type Line struct {
	Text string
	// Secret: typed at what looks like a password prompt. The rules apply, but the line is never
	// called unreadable (ADR-0228 § 7).
	Secret bool
	// Unfollowed: keys the proxy cannot follow may have changed the line.
	Unfollowed bool
	// Truncated: the line was longer than what was kept of it.
	Truncated bool
}

// Judge follows one terminal. It is not safe for concurrent use.
//
// Lines go to whatever reads the terminal, which is not always the shell: `read`, a program that
// asks a question. A quote typed there opens nothing in the shell, and a Judge that believed it
// did would take the commands after it for quoted text. So each unfinished line is also a place
// where the shell may have started reading, and a line is judged after every one of them.
type Judge struct {
	policy  commandpolicy.Policy
	open    []string     // unfinished texts, oldest first; each ends with a newline
	first   bool         // open[0] starts where the shell was known to start a command
	alerted map[int]bool // rules already reported for the lines still open
}

// New returns the Judge of a policy.
func New(policy commandpolicy.Policy) (*Judge, error) {
	normalized, err := policy.Normalized()
	if err != nil {
		return nil, err
	}
	return &Judge{policy: normalized, alerted: map[int]bool{}}, nil
}

// Open reports whether an earlier line may still be waiting for its end.
func (j *Judge) Open() bool { return len(j.open) > 0 }

// InConstruct reports whether the shell should be waiting for the end of a construct. The end of
// the input would then run what was never judged: a here-document ends there.
func (j *Judge) InConstruct() bool { return j.first }

// Reset forgets the unfinished lines: they were abandoned with Ctrl-C.
func (j *Judge) Reset() {
	j.open, j.first = nil, false
	clear(j.alerted)
}

// Line judges a submitted line. A refused line is not run, and what it would have ended is
// abandoned with it.
func (j *Judge) Line(line Line) Verdict {
	verdict := j.judge(line)
	blocking := j.policy.Blocking()
	if verdict.Unreadable != "" && blocking {
		verdict.Outcome = commandpolicy.Deny
	}
	if line.Unfollowed || verdict.Outcome == commandpolicy.Deny {
		j.Reset() // what the shell holds now is not what was typed
		return verdict
	}
	if !j.Open() {
		clear(j.alerted)
	} else if verdict.Outcome == commandpolicy.Alert {
		j.alerted[verdict.Rule] = true
	}
	return verdict
}

func (j *Judge) judge(line Line) Verdict {
	starts := append(append([]string{}, j.open...), "")
	main := 0 // the reading the shell should have
	if !j.first {
		main = len(starts) - 1
	}
	verdict := Verdict{Outcome: commandpolicy.Allow}
	cannotRead := func(why Unreadable) {
		if verdict.Unreadable == "" && !line.Secret {
			verdict.Unreadable = why
		}
	}
	if line.Truncated {
		cannotRead(TooLong)
	}
	j.open, j.first = nil, false
	var quoted []span
	for i, start := range starts {
		text := start + line.Text
		if len(text) > MaxTextBytes {
			if i == main {
				cannotRead(TooLong)
			}
			continue
		}
		a := analyse(text, 0)
		if i == main {
			if start == "" && a.status == complete {
				quoted = a.quoted
			}
			// The rest of an unfinished text cannot make a computed command readable; it can
			// complete a syntax or an option.
			computed := a.unreadable == ComputedName || a.unreadable == ComputedText
			if computed || a.unreadable != "" && a.status != unfinished {
				cannotRead(a.unreadable)
			}
		}
		found, doubt := j.apply(a)
		if i == main && doubt {
			cannotRead(ComputedWord)
		}
		// Verdicts of equal severity: the reading of the whole construct comes first.
		if found.Outcome.MoreSevere(verdict.Outcome) {
			found.Unreadable = verdict.Unreadable
			verdict = found
		}
		if a.status == unfinished {
			if i == main {
				j.first = true
				j.open = append([]string{text + "\n"}, j.open...)
			} else {
				j.open = append(j.open, text+"\n")
			}
		}
	}
	if recallsHistory(line.Text, quoted) {
		cannotRead(HistoryRecall)
	}
	if line.Secret {
		// Most likely for a program: the shell still waits for a new command. The other reading,
		// a prompt the operator printed, stays among the open ones.
		j.first = false
	}
	total := 0
	for _, text := range j.open {
		total += len(text)
	}
	if len(j.open) > maxOpen || total > maxOpenBytes {
		cannotRead(TooManyUnclosed)
		j.Reset()
	}
	if verdict.Outcome == commandpolicy.Deny {
		verdict.Unreadable = ""
	}
	return verdict
}

// apply finds the most severe outcome of the commands of a text. A command still being written can
// already be refused by a rule, but not yet by the default: its next words may allow it. The second
// result reports that a rule would depend on a word that is not known.
func (j *Judge) apply(a analysis) (Verdict, bool) {
	worst, doubt := Verdict{Outcome: commandpolicy.Allow}, false
	for _, c := range a.commands {
		found := Verdict{}
		for i, r := range j.policy.Rules {
			if r.Program != c.name {
				continue
			}
			switch matches(r, c) {
			case no:
				continue
			case perhaps:
				doubt = doubt || a.status == complete
				continue
			}
			if a.status == unfinished && r.Outcome != commandpolicy.Deny {
				continue
			}
			if r.Outcome == commandpolicy.Alert && j.alerted[i+1] {
				r.Outcome = commandpolicy.Allow // said once for a construct, not once a line
			}
			if found.Outcome == "" || r.Outcome.MoreSevere(found.Outcome) {
				found = Verdict{Outcome: r.Outcome, Rule: i + 1, Program: r.Program}
			}
		}
		if found.Outcome == "" && a.status != unfinished {
			found.Outcome = j.policy.Default
		}
		if found.Outcome.MoreSevere(worst.Outcome) {
			worst = found
		}
	}
	return worst, doubt
}

type match int

const (
	no match = iota
	perhaps
	yes
)

// matches compares the first words of a command with a rule.
//
// `systemctl -H host stop` stops a service: options come before the word a rule names, some with a
// value, and which ones is not known here. A rule that stops or reports a command therefore
// applies if any reading of the options leads to its words. One that allows a command does not
// guess: its words must come right after the program.
func matches(r commandpolicy.Rule, c command) match {
	if r.Outcome == commandpolicy.Allow {
		if len(c.args) < len(r.Words) {
			return no
		}
		for i, w := range r.Words {
			if !c.args[i].known || c.args[i].text != w {
				return no
			}
		}
		return yes
	}
	// reached holds, for each position in the arguments, how many words of the rule some reading
	// has compared when it gets there, one bit for each number: at most commandpolicy.MaxWords.
	reached := make([]uint16, len(c.args)+2)
	reached[0] = 1
	result, all := no, uint16(1)<<len(r.Words)
	for i := 0; i <= len(c.args); i++ {
		if reached[i]&all != 0 {
			return yes
		}
		if reached[i] == 0 || i == len(c.args) {
			if reached[i] != 0 && c.more {
				result = perhaps
			}
			continue
		}
		arg := c.args[i]
		if !arg.known {
			result = perhaps
			continue
		}
		if strings.HasPrefix(arg.text, "-") {
			reached[i+1] |= reached[i]
			if i+1 < len(c.args) && c.args[i+1].one {
				reached[i+2] |= reached[i]
			}
			continue
		}
		for k, w := range r.Words {
			if reached[i]&(1<<k) != 0 && arg.text == w {
				reached[i+1] |= 1 << (k + 1)
			}
		}
	}
	return result
}

// recallsHistory reports whether bash may replace part of the line by a command of its history
// before reading it: !rm, !!, ^a^b. quoted holds the single-quoted parts, where it does not.
func recallsHistory(line string, quoted []span) bool {
	if strings.HasPrefix(line, "^") {
		return true
	}
next:
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '\\':
			i++
		case '!':
			if i+1 == len(line) || strings.IndexByte(" \t=\"", line[i+1]) >= 0 {
				continue
			}
			for _, q := range quoted {
				if uint(i) >= q.from && uint(i) < q.to {
					continue next
				}
			}
			return true
		}
	}
	return false
}
