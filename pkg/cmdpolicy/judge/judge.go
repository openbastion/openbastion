// Package judge reads the command lines of a shell and applies a command policy to them
// (ADR-0228). It analyses the syntax of the line as bash does, and judges every command it holds:
// chains, pipes, substitutions, functions, and what the usual launchers run.
//
// It is a guard-rail: a script, an alias, a redefined key or an interpreter go round it. What it
// owes is not to be mistaken in silence: what it cannot read, it says.
package judge

import (
	"fmt"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
)

const (
	// MaxBytes bounds what is read as one construct, in bytes: the bound of the proxy's line.
	MaxBytes = 8192
	// maxOpen bounds the constructs that may be open at once.
	maxOpen = 16
	// maxDepth and maxNested bound the texts read inside a line (bash -c, eval), each in the other
	// and in all.
	maxDepth  = 8
	maxNested = 64
	// maxWork bounds the words compared for one text: launchers that launch launchers would
	// otherwise be read again and again.
	maxWork = 1 << 17
	// maxRecovered bounds the missing ends that the parser puts in an unfinished text.
	maxRecovered = 100
)

// Otherwise is the rank of a verdict that no rule gave: the policy's outcome for the rest.
const Otherwise = 0

// Why a line could not be read. These are the words the operator and the auditor see.
const (
	UnreadableSyntax   = "the shell syntax is not understood"
	UnreadableName     = "the name of a command is computed"
	UnreadableArgument = "a word that a rule compares is computed"
	UnreadableText     = "the text given to a shell is computed or not understood"
	UnreadableLauncher = "what a launcher runs is computed or not understood"
	UnreadableHistory  = "the line recalls the history of the shell"
	UnreadableLength   = "the line is too long"
	UnreadableNesting  = "too many constructs are open or nested"
	// UnreadableLetter is the proxy's: under a blocking policy it does not send such a letter. In a
	// locale of one byte per character, the usual one of a server where none is set, readline takes
	// each byte of it for a Meta key: "ü" alone recalls the oldest command of the history. The locale of
	// the target is not known. The line is refused rather than sent without it: it would be another one.
	UnreadableLetter = "it holds a letter outside ASCII, which a shell may take for a key"
)

// Verdict is what a policy says of a line.
type Verdict struct {
	// Outcome is the most severe outcome among the commands of the line; Allow when it has none.
	Outcome cmdpolicy.Outcome
	// Rule is the rank of the rule that gave Outcome, from 1, or Otherwise.
	Rule int
	// Unreadable says why the line, or a part of it, could not be read; empty when it was.
	Unreadable string
}

// Judge follows the lines of one session. It is not safe for concurrent use.
type Judge struct {
	policy cmdpolicy.Policy
	open   []*construct
}

// construct is a text that the shell may still be reading, and that the next line continues.
type construct struct {
	text string
	// main is the reading the judge believes; the others are what the shell reads if it did not
	// follow, and never make a line refused for what they fail to explain.
	main    bool
	alerted map[int]bool // the alert rules already given for it
}

// New returns the judge of a session under a policy, which must be normalized.
func New(policy cmdpolicy.Policy) *Judge { return &Judge{policy: policy.Clone()} }

// Reset forgets the constructs left open: the operator or the proxy interrupted the shell.
func (j *Judge) Reset() { j.open = nil }

// Open says whether the shell is waiting for the rest of a construct.
func (j *Judge) Open() bool { return hasMain(j.open) }

func hasMain(open []*construct) bool {
	return slices.ContainsFunc(open, func(c *construct) bool { return c.main })
}

// Line judges a submitted line, without its end-of-line.
//
// The judge does not know whether the shell read the previous lines as it did: they may have gone to
// a program, or to a heredoc. So a line that follows an open construct is read both ways, as its
// continuation and as a line of its own, and every reading counts. A reading that is not valid
// syntax counts for nothing, since a shell in that state runs nothing; a line with no valid reading
// is unreadable.
func (j *Judge) Line(line string) Verdict {
	total := newReading(j.policy)
	understood, mainInvalid := false, false
	var open []*construct
	var alerted []int
	for _, c := range append(j.open, &construct{main: !j.Open(), alerted: map[int]bool{}}) {
		text := c.text + line
		if len(text) > MaxBytes {
			if c.main {
				understood = true
				total.unreadable(UnreadableLength)
			}
			continue
		}
		if recallsHistory(text) {
			understood = true
			total.unreadable(UnreadableHistory)
		}
		file, state := parse(text + "\n")
		if state == invalid {
			mainInvalid = mainInvalid || c.main && c.text != ""
			if c.main && strings.Contains(c.text, "`") {
				// bash reads what is between backquotes on its own: what fails there stops nothing.
				understood = true
				total.unreadable(UnreadableSyntax)
			}
			continue
		}
		understood = understood || c.main || state == complete
		if state == incomplete && c.main {
			j.unfinished(text+"\n", total)
		}
		if state == complete {
			one := newReading(j.policy)
			one.file(file, 0)
			total.unreadable(one.why)
			for rule := range one.matched {
				if j.outcome(rule) == cmdpolicy.Alert {
					if c.alerted[rule] {
						continue
					}
					alerted = append(alerted, rule)
				}
				total.matched[rule] = true
			}
			if !continues(text, file) {
				continue
			}
		}
		c.text = text + "\n"
		open = append(open, c)
	}
	if mainInvalid && len(open) > 0 { // the shell dropped it: the oldest of the others takes its place
		open[0].main, understood = true, true
	}
	if len(open) > maxOpen {
		if hasMain(open) {
			total.unreadable(UnreadableNesting)
		}
		open = nil
	}
	// A command signalled as a line of its own is not signalled again when its construct ends.
	for _, c := range open {
		for _, rule := range alerted {
			c.alerted[rule] = true
		}
	}
	j.open = open
	if !understood {
		total.unreadable(UnreadableSyntax)
	}
	return j.verdict(total)
}

// unfinished judges what is already there of a text that waits for its end, as far as it can refuse
// the line: the parser may wait where bash does not, and bash would then run what was never judged.
// The rest of the text cannot change a command that is refused, nor make a computed name readable. An
// alert, or a command that no rule names, waits for the end: it may be abandoned.
func (j *Judge) unfinished(text string, total *reading) {
	file, state := parse(text, syntax.RecoverErrors(maxRecovered))
	if state == invalid { // no end can mend it: bash runs a program named "if" in "> log if ls"
		total.unreadable(UnreadableSyntax)
		return
	}
	if file == nil {
		return
	}
	one := newReading(j.policy)
	one.partial = true
	one.file(file, 0)
	total.unreadable(one.why)
	for rule := range one.matched {
		if rule != Otherwise && j.outcome(rule).Severity() > cmdpolicy.Alert.Severity() {
			total.matched[rule] = true
		}
	}
}

// Secret judges what was typed at a prompt that looks like one for a secret. Only a rule that names
// the command counts: the text is most often a password, which no list permits and which need not be
// readable. It leaves the open constructs as they are.
func (j *Judge) Secret(line string) Verdict {
	r := newReading(j.policy)
	if len(line) <= MaxBytes {
		if file, state := parse(line + "\n"); state == complete {
			r.file(file, 0)
		}
	}
	delete(r.matched, Otherwise)
	r.why = ""
	return j.verdict(r)
}

func (j *Judge) outcome(rule int) cmdpolicy.Outcome {
	if rule == Otherwise {
		return j.policy.Otherwise
	}
	return j.policy.Rules[rule-1].Outcome
}

// verdict keeps the most severe outcome; at equal severity, the first rule, and a rule rather than
// the outcome of the rest.
func (j *Judge) verdict(r *reading) Verdict {
	v := Verdict{Outcome: cmdpolicy.Allow, Unreadable: r.why}
	for rule := range r.matched {
		o := j.outcome(rule)
		switch d := o.Severity() - v.Outcome.Severity(); {
		case d > 0:
			v.Outcome, v.Rule = o, rule
		case d == 0 && rule != Otherwise && (v.Rule == Otherwise || rule < v.Rule):
			v.Outcome, v.Rule = o, rule
		}
	}
	return v
}

type parseState int

const (
	complete parseState = iota
	incomplete
	invalid
)

// parse reads a text as bash. The parser is fed what an operator types: a panic in it must end
// neither the session nor those of the others, and is a text that is not understood.
func parse(text string, options ...syntax.ParserOption) (file *syntax.File, state parseState) {
	defer func() {
		if recover() != nil {
			file, state = nil, invalid
		}
	}()
	file, err := syntax.NewParser(append(options, syntax.Variant(syntax.LangBash))...).Parse(strings.NewReader(text), "")
	switch {
	case err == nil:
		return file, complete
	case syntax.IsIncomplete(err):
		return file, incomplete
	}
	return nil, invalid
}

// continues says whether the shell waits for more although the parser is content: the line ends
// with a backslash, or a heredoc has no end yet.
func continues(text string, file *syntax.File) bool {
	if n := len(text) - len(strings.TrimRight(text, `\`)); n%2 == 1 {
		return true
	}
	var last *syntax.Redirect
	syntax.Walk(file, func(n syntax.Node) bool {
		if r, ok := n.(*syntax.Redirect); ok && (r.Op == syntax.Hdoc || r.Op == syntax.DashHdoc) &&
			(last == nil || r.Pos().Offset() > last.Pos().Offset()) {
			last = r
		}
		return true
	})
	if last == nil {
		return false
	}
	start := int(last.Word.End().Offset())
	if last.Hdoc != nil {
		start = int(last.Hdoc.Pos().Offset())
	} else if i := strings.IndexByte(text[min(start, len(text)):], '\n'); i >= 0 {
		start += i + 1
	} else {
		return true
	}
	end := delimiter(last.Word)
	for _, line := range strings.Split(text[min(start, len(text)):], "\n") {
		if last.Op == syntax.DashHdoc {
			line = strings.TrimLeft(line, "\t")
		}
		if line == end {
			return false
		}
	}
	return true
}

// delimiter is the end of a heredoc, its quotes removed.
func delimiter(w *syntax.Word) string { return wordOf(w).text }

// recallsHistory says whether an interactive shell replaces a part of the text by an earlier
// command before reading it: "!!", "!rm", "^old^new".
func recallsHistory(text string) bool {
	const (
		bare = iota
		single
		double
	)
	quote, lineStart := bare, true
	for i := 0; i < len(text); i++ {
		b := text[i]
		first := lineStart
		lineStart = b == '\n'
		switch {
		case quote == single:
			if b == '\'' {
				quote = bare
			}
		case b == '\\':
			i++
		case b == '"':
			quote = double - quote
		case b == '\'' && quote == bare:
			quote = single
		case b == '^' && first:
			return true
		case b == '!':
			if i+1 == len(text) || strings.IndexByte(" \t\r\n=(", text[i+1]) >= 0 || quote == double && text[i+1] == '"' {
				continue
			}
			if i > 0 && text[i-1] == '$' || i > 1 && text[i-2:i] == "${" {
				continue // $! and ${!name}
			}
			return true
		}
	}
	return false
}

// reading collects what a policy says of the commands of a text.
type reading struct {
	policy  cmdpolicy.Policy
	matched map[int]bool // the ranks of the rules met; Otherwise for a command no rule names
	why     string       // the first reason why something could not be read
	partial bool         // the text waits for its end: what does not parse in it may still do
	nested  int
	work    int
}

// spend says whether n more words may be compared.
func (r *reading) spend(n int) bool {
	if r.work += n; r.work > maxWork {
		r.unreadable(UnreadableNesting)
		return false
	}
	return true
}

func newReading(p cmdpolicy.Policy) *reading {
	return &reading{policy: p, matched: map[int]bool{}}
}

func (r *reading) unreadable(why string) {
	if r.why == "" {
		r.why = why
	}
}

// file judges every command of a parsed text, wherever it stands.
func (r *reading) file(f *syntax.File, depth int) {
	syntax.Walk(f, func(n syntax.Node) bool {
		switch n := n.(type) {
		case *syntax.CallExpr:
			if len(n.Args) > 0 {
				words := make([]word, len(n.Args))
				for i, w := range n.Args {
					words[i] = wordOf(w)
				}
				r.command(words, depth)
			}
		case *syntax.DeclClause: // declare, export, local, readonly, typeset
			r.command([]word{{text: n.Variant.Value, known: true}, {}}, depth)
		case *syntax.LetClause:
			r.command([]word{{text: "let", known: true}, {}}, depth)
		case *syntax.TimeClause:
			r.command([]word{{text: "time", known: true}}, depth)
			r.after(n.Stmt, depth, func(w word) bool { return w.text == "--" })
		case *syntax.CoprocClause:
			r.command([]word{{text: "coproc", known: true}}, depth)
			if n.Stmt != nil && len(n.Stmt.Redirs) > 0 {
				r.unreadable(UnreadableSyntax) // the parser takes the 2 of "coproc 2>&1 reboot" for the command
			}
			// Nor does it see that A=b is not the command of "coproc A=b reboot", and that a name is
			// one in front of a construct only.
			r.after(n.Stmt, depth, func(w word) bool { return assignment(w.text) })
			if n.Name != nil {
				if rest, simple := simpleStart(n.Stmt); simple {
					r.command(append([]word{wordOf(n.Name)}, rest...), depth)
				}
			}
		}
		return true
	})
}

// after judges a simple command that the parser takes to begin with words that are no part of it.
func (r *reading) after(s *syntax.Stmt, depth int, skipped func(word) bool) {
	if s == nil {
		return
	}
	call, ok := s.Cmd.(*syntax.CallExpr)
	if !ok {
		return
	}
	words := make([]word, len(call.Args))
	for i, w := range call.Args {
		words[i] = wordOf(w)
	}
	if i := slices.IndexFunc(words, func(w word) bool { return !skipped(w) }); i > 0 {
		r.command(words[i:], depth)
	}
}

// simpleStart gives the first words of a statement that does not begin with a construct: an unknown one
// where the parser made something else of them.
func simpleStart(s *syntax.Stmt) (words []word, simple bool) {
	for s != nil {
		switch c := s.Cmd.(type) {
		case *syntax.BinaryCmd:
			s = c.X
			continue
		case *syntax.CallExpr:
			for _, w := range c.Args {
				words = append(words, wordOf(w))
			}
			return words, true
		case *syntax.TimeClause, *syntax.CoprocClause, *syntax.DeclClause, *syntax.LetClause, nil:
			return []word{{}}, true
		}
		return nil, false
	}
	return nil, false
}

// text judges a text that a command of the line gives to a shell.
func (r *reading) text(w word, depth int) {
	if r.nested++; depth >= maxDepth || r.nested > maxNested {
		r.unreadable(UnreadableNesting)
		return
	}
	if !w.known {
		r.unreadable(UnreadableText)
		return
	}
	f, state := parse(w.text)
	if state != complete {
		if !r.partial {
			r.unreadable(UnreadableText)
		}
		return
	}
	r.file(f, depth+1)
}

// command judges one command: its name first, then what it launches.
func (r *reading) command(words []word, depth int) {
	if !r.spend(len(words)) {
		return
	}
	name := words[0]
	if !name.known {
		r.unreadable(UnreadableName)
		return
	}
	program := name.text[strings.LastIndexByte(name.text, '/')+1:]
	args := words[1:]
	named := false
	for i, rule := range r.policy.Rules {
		want := strings.Fields(rule.Command)
		if want[0] != program {
			continue
		}
		m := r.match(want[1:], args)
		switch {
		case m == surely, m == perhaps && rule.Outcome != cmdpolicy.Allow:
			r.matched[i+1], named = true, true
		case m == unknown && rule.Outcome != cmdpolicy.Allow:
			r.unreadable(UnreadableArgument)
		}
	}
	if !named {
		r.matched[Otherwise] = true
	}
	r.launched(program, args, depth)
}

// answer says how the arguments of a command compare to the words of a rule.
type answer int

const (
	never   answer = iota
	unknown        // a computed word stands where the rule compares one
	perhaps        // if a word is the value of the option before it, or if it is not
	surely
)

// match compares the first words of a command, its options left aside, to those of a rule. The word
// after an option may be its value: both readings are tried.
func (r *reading) match(want []string, args []word) answer {
	type at struct {
		want, args  int
		afterOption bool
	}
	known := map[at]answer{} // each position is read once: a long line cannot multiply the readings
	var from func(at) answer
	from = func(p at) answer {
		if p.want == len(want) {
			return surely
		}
		if p.args == len(args) || !r.spend(1) {
			return never
		}
		if found, ok := known[p]; ok {
			return found
		}
		a, out := args[p.args], never
		switch {
		case !a.known:
			out = unknown
		case len(a.text) > 1 && a.text[0] == '-':
			out = from(at{p.want, p.args + 1, !strings.Contains(a.text, "=")})
		default:
			if a.text == want[p.want] {
				out = from(at{p.want + 1, p.args + 1, false})
			}
			if p.afterOption {
				skipped := from(at{p.want, p.args + 1, false})
				if out >= perhaps || skipped >= perhaps {
					out = min(max(out, skipped), max(perhaps, min(out, skipped)))
				} else {
					out = max(out, skipped)
				}
			}
		}
		known[p] = out
		return out
	}
	return from(at{})
}

// String is for tests and logs: it holds nothing of the line.
func (v Verdict) String() string {
	s := fmt.Sprintf("%s by rule %d", v.Outcome, v.Rule)
	if v.Rule == Otherwise {
		s = string(v.Outcome)
	}
	if v.Unreadable != "" {
		s += " (" + v.Unreadable + ")"
	}
	return s
}
