// Package celltext measures and cuts what a target answered, before it is kept.
package celltext

import (
	"strings"
	"unicode/utf8"
)

// JSONSize is at least what s takes in JSON, with its quotes and comma.
func JSONSize(s string) int {
	n := 3
	for i := 0; i < len(s); i++ {
		switch b := s[i]; {
		case b < 0x20 || b == 0x7f:
			n += 6
		case b == '"' || b == '\\':
			n += 2
		case b == 0xe2: // U+2028 and U+2029 are escaped
			n += 4
		default:
			n++
		}
	}
	return n
}

// LastRune is where a cut text ends without a broken character.
func LastRune(p []byte) int {
	for i := len(p) - 1; i >= 0 && i >= len(p)-utf8.UTFMax; i-- {
		if utf8.RuneStart(p[i]) {
			if utf8.FullRune(p[i:]) {
				return len(p)
			}
			return i
		}
	}
	return len(p)
}

// Cut keeps at most n bytes of s, and whole characters.
func Cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:LastRune([]byte(s[:n]))]
}

// Valid is p as UTF-8, whatever it was.
func Valid(p []byte) string { return strings.ToValidUTF8(string(p), "\uFFFD") }
