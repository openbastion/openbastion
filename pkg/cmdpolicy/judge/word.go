package judge

import (
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// word is an argument as the command receives it: its quotes and backslashes removed. It is not
// known when the shell computes it: a variable, a substitution, a pattern, a brace expansion.
type word struct {
	text  string
	known bool
}

// braces is what the shell expands into several words: {a,b} or {1..3}.
var braces = regexp.MustCompile(`\{[^{}]*(,|\.\.)[^{}]*\}`)

// quoted stands, in the mask of a word, for a character that has no special meaning.
const quoted = 'x'

func wordOf(w *syntax.Word) word {
	var text, mask strings.Builder
	known := true
	for _, part := range w.Parts {
		switch p := part.(type) {
		case *syntax.Lit:
			unescape(p.Value, false, &text, &mask)
		case *syntax.SglQuoted:
			if p.Dollar { // $'\x72m': escapes this package does not read
				known = false
			}
			text.WriteString(p.Value)
			mask.WriteString(strings.Repeat(string(quoted), len(p.Value)))
		case *syntax.DblQuoted:
			if p.Dollar { // $"...": translated
				known = false
			}
			for _, inner := range p.Parts {
				lit, ok := inner.(*syntax.Lit)
				if !ok {
					known = false
					continue
				}
				unescape(lit.Value, true, &text, &mask)
			}
		default:
			known = false
		}
	}
	t, m := text.String(), mask.String()
	if strings.ContainsAny(m, "*?") || strings.Contains(m, "[") && strings.Contains(m, "]") || braces.MatchString(m) {
		known = false
	}
	if strings.HasPrefix(m, "~") && !strings.Contains(m, "/") {
		known = false // ~, ~user: a directory whose name is not in the line
	}
	return word{text: t, known: known}
}

// unescape removes the backslashes of a literal, and marks in mask what they protected.
func unescape(raw string, inQuotes bool, text, mask *strings.Builder) {
	for i := 0; i < len(raw); i++ {
		b := raw[i]
		if b == '\\' && i+1 < len(raw) {
			next := raw[i+1]
			if next == '\n' { // a line continued: both disappear
				i++
				continue
			}
			if !inQuotes || strings.IndexByte("$`\"\\", next) >= 0 {
				text.WriteByte(next)
				mask.WriteByte(quoted)
				i++
				continue
			}
		}
		text.WriteByte(b)
		if inQuotes {
			mask.WriteByte(quoted)
		} else {
			mask.WriteByte(b)
		}
	}
}
