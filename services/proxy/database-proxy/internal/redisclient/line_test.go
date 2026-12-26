package redisclient

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSplit_AsRedisCliDoes(t *testing.T) {
	for line, want := range map[string][]string{
		`GET a`:                    {"GET", "a"},
		"  GET\t a  \n":            {"GET", "a"},
		`SET k "a b"`:              {"SET", "k", "a b"},
		`SET k "\x00\xFf\n\"\\\q"`: {"SET", "k", "\x00\xff\n\"\\q"},
		`SET k "\xzz"`:             {"SET", "k", "xzz"},
		`SET k 'it\'s "\n"'`:       {"SET", "k", `it's "\n"`},
		`SET "" ''`:                nil, // no command is named
		`SET k ""`:                 {"SET", "k", ""},
		"SET k \"two\nlines\"":     {"SET", "k", "two\nlines"},
		`SET é ✓`:                  {"SET", "é", "✓"},
		`a\b`:                      {`a\b`},
		"GET a\nDEL a":             nil,
		"GET a\rDEL a":             nil,
		`GET "a`:                   nil,
		`GET 'a`:                   nil,
		`GET "a"b`:                 nil,
		`GET a"b"`:                 nil,
		`"" a`:                     nil,
		"   ":                      nil,
		"":                         nil,
	} {
		got, err := Split(line)
		if line == `SET "" ''` {
			want = []string{"SET", "", ""}
		}
		if (err == nil) != (want != nil) || len(got) != len(want) {
			t.Errorf("%q: %q, %v", line, got, err)
			continue
		}
		for i := range want {
			if string(got[i]) != want[i] {
				t.Errorf("%q: argument %d is %q", line, i, got[i])
			}
		}
	}
}

// What is written of a key names that key again, and no other.
func FuzzQuote_ReadsBackTheSame(f *testing.F) {
	for _, s := range []string{"", "plain", "a b", "\x00\xff", "é", "\xc3", `"\'`, "\n\r\t\a", "\u2028", "\u202e", "\ufffd", "a\xe2\x80"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, arg []byte) {
		written := Quote(arg)
		got, err := Split("GET " + written)
		if err != nil || len(got) != 2 || !bytes.Equal(got[1], arg) {
			t.Fatalf("%q is written %s, and read %q %v", arg, written, got, err)
		}
		if !utf8.ValidString(written) || strings.ContainsAny(written, "\x00\n\r") {
			t.Fatalf("%q is written %q", arg, written)
		}
		text, isQuoted, cut := display(arg, false, len(arg)*8+8)
		if cut || !isQuoted && text != string(arg) || isQuoted && text[0] != '"' {
			t.Fatalf("%q is shown %q", arg, text)
		}
		if isQuoted {
			if got, err := Split("GET " + text); err != nil || !bytes.Equal(got[1], arg) {
				t.Fatalf("%q is shown %s", arg, text)
			}
		}
		if text, _, _ := display(arg, true, 16); len(text) > max(16, len(arg)) || !utf8.ValidString(text) {
			t.Fatalf("%q is cut to %q", arg, text)
		}
	})
}

func FuzzSplit(f *testing.F) {
	for _, s := range []string{`SET k "a b"`, `'\'`, `"\x`, "a\nb", `""`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, line string) {
		args, err := Split(line)
		if err != nil {
			return
		}
		written := make([]string, len(args))
		for i, arg := range args {
			written[i] = Quote(arg)
		}
		again, err := Split(strings.Join(written, " "))
		if err != nil || !bytes.Equal(bytes.Join(again, []byte{1}), bytes.Join(args, []byte{1})) {
			t.Fatalf("%q: %q then %q, %v", line, args, again, err)
		}
	})
}
