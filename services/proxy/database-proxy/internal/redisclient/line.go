package redisclient

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/celltext"
)

// ErrLine is a command line that does not say one command.
var ErrLine = errors.New("redis: not one command line")

const hexadecimal = "0123456789abcdef"

// Split reads a command line as redis-cli does: words, "…" with escapes, '…' where only \' is one. It
// refuses a line break outside quotes: what is on two lines is two commands, and only one is run.
func Split(line string) ([][]byte, error) {
	var args [][]byte
	line = strings.TrimSpace(line)
	for i := 0; i < len(line); {
		if line[i] == ' ' || line[i] == '\t' {
			i++
			continue
		}
		var arg []byte
		var err error
		switch line[i] {
		case '"', '\'':
			if arg, i, err = quoted(line, i); err != nil {
				return nil, err
			}
		default:
			start := i
			for i < len(line) && line[i] != ' ' && line[i] != '\t' {
				if b := line[i]; b == '"' || b == '\'' || b < 0x20 || b == 0x7f {
					return nil, ErrLine
				}
				i++
			}
			arg = []byte(line[start:i])
		}
		if i < len(line) && line[i] != ' ' && line[i] != '\t' {
			return nil, ErrLine
		}
		args = append(args, arg)
	}
	if len(args) == 0 || len(args[0]) == 0 {
		return nil, ErrLine
	}
	return args, nil
}

// quoted reads the text that opens at i, and says where it ends.
func quoted(line string, i int) ([]byte, int, error) {
	quote, arg := line[i], []byte{}
	for i++; i < len(line); i++ {
		b := line[i]
		if b == quote {
			return arg, i + 1, nil
		}
		if b != '\\' || i+1 == len(line) || (quote == '\'' && line[i+1] != '\'') {
			arg = append(arg, b)
			continue
		}
		i++
		if line[i] == 'x' && i+2 < len(line) {
			high, low := digit(line[i+1]), digit(line[i+2])
			if high >= 0 && low >= 0 {
				arg = append(arg, byte(high<<4|low))
				i += 2
				continue
			}
		}
		if at := strings.IndexByte("nrtba", line[i]); at >= 0 && quote == '"' {
			arg = append(arg, "\n\r\t\b\a"[at])
			continue
		}
		arg = append(arg, line[i])
	}
	return nil, 0, ErrLine
}

func digit(b byte) int {
	if 'A' <= b && b <= 'F' {
		b += 'a' - 'A'
	}
	return strings.IndexByte(hexadecimal, b)
}

// Quote writes an argument so that Split, and redis-cli, read these very bytes.
func Quote(arg []byte) string {
	if plain(arg) {
		return string(arg)
	}
	var out strings.Builder
	out.WriteByte('"')
	for i := 0; i < len(arg); {
		piece, size := escape(arg[i:])
		out.WriteString(piece)
		i += size
	}
	out.WriteByte('"')
	return out.String()
}

// plain says whether arg can be written with no quotes.
func plain(arg []byte) bool {
	if len(arg) == 0 || !utf8.Valid(arg) {
		return false
	}
	for _, r := range string(arg) {
		if r == '"' || r == '\'' || r == '\\' || !unicode.IsPrint(r) || r == ' ' {
			return false
		}
	}
	return true
}

// escape writes the first character of p, or its first byte when it is not one.
func escape(p []byte) (string, int) {
	r, size := utf8.DecodeRune(p)
	switch {
	case r == '"' || r == '\\':
		return `\` + string(r), 1
	case r == '\n':
		return `\n`, 1
	case r == '\r':
		return `\r`, 1
	case r == '\t':
		return `\t`, 1
	case (r == utf8.RuneError && size == 1) || !unicode.IsPrint(r):
		var out strings.Builder
		for _, b := range p[:size] {
			out.WriteString(`\x`)
			out.WriteByte(hexadecimal[b>>4])
			out.WriteByte(hexadecimal[b&15])
		}
		return out.String(), size
	}
	return string(p[:size]), size
}

// display is a value as it is shown: itself when it is text, else as Quote writes it. It takes at most
// limit bytes; more says that p is only the beginning.
func display(p []byte, more bool, limit int) (text string, isQuoted, cut bool) {
	whole := p
	if more {
		whole = p[:celltext.LastRune(p)]
	}
	if isText(whole) {
		return string(whole), false, more
	}
	var out strings.Builder
	out.WriteByte('"')
	for i := 0; i < len(p); {
		piece, size := escape(p[i:])
		if out.Len()+len(piece) >= limit {
			more = true
			break
		}
		out.WriteString(piece)
		i += size
	}
	out.WriteByte('"')
	return out.String(), true, more
}

func isText(p []byte) bool {
	if !utf8.Valid(p) {
		return false
	}
	for _, b := range p {
		if (b < 0x20 && b != '\n' && b != '\r' && b != '\t') || b == 0x7f {
			return false
		}
	}
	return true
}
