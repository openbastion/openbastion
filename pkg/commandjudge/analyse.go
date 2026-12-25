package commandjudge

import (
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// Unreadable says why the commands of a line are not known. It never quotes the line.
type Unreadable string

const (
	InvalidSyntax   Unreadable = "syntax"
	ComputedName    Unreadable = "computed_name"
	ComputedText    Unreadable = "computed_text"
	ComputedWord    Unreadable = "computed_word"
	UnknownOption   Unreadable = "launcher_option"
	HistoryRecall   Unreadable = "history"
	TooLong         Unreadable = "too_long"
	TooManyUnclosed Unreadable = "unfinished"
)

// maxDepth bounds text run by text: bash -c "bash -c '…'".
const maxDepth = 8

// word is one word of a command as the shell will pass it on.
type word struct {
	text  string
	known bool // text is exact: nothing in the word is computed
	one   bool // the word stays one word, whatever it is computed to
}

// command is a program and its words.
type command struct {
	name string
	args []word
	more bool // words the line does not show may follow (xargs)
}

type status int

const (
	complete status = iota
	unfinished
	invalid
)

// analysis is what a text would make the shell run.
type analysis struct {
	status     status
	commands   []command
	unreadable Unreadable
	quoted     []span // single-quoted parts, where bash does not look for history
}

type span struct{ from, to uint }

func (a *analysis) cannotRead(why Unreadable) {
	if a.unreadable == "" {
		a.unreadable = why
	}
}

// analyse reads text as bash would. An unfinished text gives the commands already there.
func analyse(text string, depth int) (a analysis) {
	// The parser is not ours and reads hostile text in a process that relays every session.
	defer func() {
		if recover() != nil {
			a = analysis{status: invalid, unreadable: InvalidSyntax}
		}
	}()
	file, err := parse(text)
	switch {
	case syntax.IsIncomplete(err):
		a.status = unfinished
		// Going on past what is missing, the parser may find that the text is no good anyway: bash
		// does not wait for the end of `>log if x`, it runs a program named if.
		if file, err = parse(text, syntax.RecoverErrors(100)); err != nil && !syntax.IsIncomplete(err) {
			return analysis{status: invalid, unreadable: InvalidSyntax}
		} else if file == nil {
			return a
		}
	case err != nil:
		return analysis{status: invalid, unreadable: InvalidSyntax}
	case strings.HasSuffix(text, `\`) && (len(text)-len(strings.TrimRight(text, `\`)))%2 == 1:
		a.status = unfinished // the next line continues this one; the parser takes the end of the text for its end
	}
	misread := false
	syntax.Walk(file, func(node syntax.Node) bool {
		switch n := node.(type) {
		case *syntax.CallExpr:
			if len(n.Args) > 0 {
				a.run(wordsOf(n.Args), false, depth)
			}
		case *syntax.DeclClause:
			a.commands = append(a.commands, command{name: n.Variant.Value, more: true})
		case *syntax.LetClause:
			a.commands = append(a.commands, command{name: "let", more: true})
		case *syntax.CoprocClause:
			if n.Stmt != nil && len(n.Stmt.Redirs) > 0 {
				misread = true // the parser takes the 2 of `coproc 2>&1 x` for the command
			}
		case *syntax.Redirect:
			if (n.Op == syntax.Hdoc || n.Op == syntax.DashHdoc) && !n.ClosePos.IsValid() {
				a.status = unfinished
			}
		case *syntax.SglQuoted:
			if !n.Dollar {
				a.quoted = append(a.quoted, span{n.Pos().Offset(), n.End().Offset()})
			}
		}
		return true
	})
	if misread {
		a.status, a.unreadable = invalid, InvalidSyntax
	}
	return a
}

// parse reads a text with the Enter that ends it: at the end of the text alone, the parser calls
// unfinished what no next line can mend.
func parse(text string, options ...syntax.ParserOption) (*syntax.File, error) {
	return syntax.NewParser(append(options, syntax.Variant(syntax.LangBash))...).Parse(strings.NewReader(text+"\n"), "")
}

// run adds the command made of words, and the ones it launches.
func (a *analysis) run(words []word, more bool, depth int) {
	if !words[0].known {
		a.cannotRead(ComputedName)
		return
	}
	name := words[0].text
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	c := command{name: name, args: words[1:], more: more}
	a.commands = append(a.commands, c)
	if launch, ok := launchers[name]; ok {
		if depth >= maxDepth {
			a.cannotRead(ComputedText)
			return
		}
		launch(a, c, depth+1)
	}
}

// runText adds the commands of a text the command hands to a shell.
func (a *analysis) runText(w word, depth int) {
	if !w.known {
		a.cannotRead(ComputedText)
		return
	}
	inner := analyse(w.text, depth)
	a.commands = append(a.commands, inner.commands...)
	if inner.unreadable != "" {
		a.cannotRead(inner.unreadable)
	}
	// A shell given its text at once runs a last line left open by a \ or a here-document; only a
	// text that does not parse runs nothing, and that is not for us to bet on.
	if inner.status == unfinished {
		if _, err := parse(w.text); err != nil {
			a.cannotRead(InvalidSyntax)
		}
	}
}

func wordsOf(nodes []*syntax.Word) []word {
	words := make([]word, len(nodes))
	for i, n := range nodes {
		words[i] = readWord(n)
	}
	return words
}

// readWord gives a word without its quotes: /bin/rm, 'rm' and r\m are read as the shell reads them.
func readWord(w *syntax.Word) word {
	var text strings.Builder
	out := word{known: true, one: true}
	computed := func(one bool) { out.known, out.one = false, out.one && one }
	for _, part := range w.Parts {
		switch p := part.(type) {
		case *syntax.Lit:
			if !unquote(&text, p.Value, len(w.Parts) == 1) {
				computed(false)
			}
		case *syntax.SglQuoted:
			if p.Dollar && strings.Contains(p.Value, `\`) {
				computed(true) // $'\x72m'
			}
			text.WriteString(p.Value)
		case *syntax.DblQuoted:
			if p.Dollar {
				computed(true) // $"…" is translated
			}
			for _, q := range p.Parts {
				if lit, ok := q.(*syntax.Lit); ok {
					unquoteDouble(&text, lit.Value)
					continue
				}
				param, ok := q.(*syntax.ParamExp)
				computed(!ok || param.Param != nil && param.Param.Value != "@" && param.Index == nil && !param.Excl)
			}
		default:
			computed(false)
		}
	}
	out.text = text.String()
	return out
}

// unquote writes unquoted text without its backslashes. It reports false when the shell would
// make something else of it: a pattern, or a list in braces. whole says that s is all of the word.
func unquote(out *strings.Builder, s string, whole bool) bool {
	plain, bracket, brace := true, false, false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\\':
			i++
			if i < len(s) && s[i] != '\n' {
				out.WriteByte(s[i])
			}
			continue
		case '*', '?':
			plain = false
		case '[':
			bracket = true
		case ']':
			plain = plain && !bracket
		case '{':
			brace = true
		case ',', '.':
			// {a,b} and {1..3}. One dot is enough to doubt: the other may be in another part.
			plain = plain && !brace
		}
		out.WriteByte(s[i])
	}
	// The end of a list may be in another part of the word: {r"m",x}.
	return plain && (!brace || whole || strings.HasSuffix(s, "}"))
}

func unquoteDouble(out *strings.Builder, s string) {
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && strings.IndexByte("$`\"\\\n", s[i+1]) >= 0 {
			i++
			if s[i] == '\n' {
				continue
			}
		}
		out.WriteByte(s[i])
	}
}
