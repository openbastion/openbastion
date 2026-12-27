package respwire

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
)

func read(raw string, words, size int) ([][]byte, error) {
	return ReadCommand(bufio.NewReader(strings.NewReader(raw)), words, size)
}

func TestReadCommand(t *testing.T) {
	in := bufio.NewReader(strings.NewReader("*0\r\n*2\r\n$3\r\nGET\r\n$4\r\na\r\nb\r\n*1\r\n$0\r\n\r\n"))
	for _, want := range [][]string{{"GET", "a\r\nb"}, {""}} {
		args, err := ReadCommand(in, 2, 7)
		var got []string
		for _, arg := range args {
			got = append(got, string(arg))
		}
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("%q %v", got, err)
		}
	}
	if _, err := ReadCommand(in, 2, 7); err != io.EOF {
		t.Fatalf("the end: %v", err)
	}
	for raw, want := range map[string]error{
		"GET a\r\n": ErrProtocol, "*3\r\n": ErrProtocol, "*-1\r\n": ErrProtocol, "*\r\n": ErrProtocol, "*1\n": ErrProtocol, "*1\rx": ErrProtocol, "*1\r\n:1\r\n": ErrProtocol,
		"*1\r\n$8\r\n": ErrProtocol, "*2\r\n$4\r\nabcd\r\n$4\r\n": ErrProtocol, "*1\r\n$-1\r\n": ErrProtocol, "*1\r\n$1\r\nab\r\n": ErrProtocol, "*1\r\n$1\r\na\rb": ErrProtocol,
		"*" + strings.Repeat("0", 13): ErrProtocol, "*1": io.ErrUnexpectedEOF, "*1\r": io.ErrUnexpectedEOF, "*1\r\n": io.ErrUnexpectedEOF, "*1\r\n$2\r\na": io.ErrUnexpectedEOF, "*1\r\n$2\r\n": io.ErrUnexpectedEOF,
	} {
		if _, err := read(raw, 2, 7); !errors.Is(err, want) {
			t.Errorf("%q: %v, want %v", raw, err, want)
		}
	}
}

func TestError_IsOneLine(t *testing.T) {
	if got := string(Error("ERR", "a\r\n+OK\r\n")); got != "-ERR a  +OK  \r\n" {
		t.Errorf("%q", got)
	}
}

func FuzzReadCommand(f *testing.F) {
	f.Add("*2\r\n$3\r\nGET\r\n$1\r\na\r\n")
	f.Add("*0\r\n*1\r\n$0\r\n\r\n")
	f.Add("*2\r\n$999999\r\n")
	f.Fuzz(func(t *testing.T, raw string) {
		args, err := read(raw, 16, 1<<10)
		if err != nil {
			return
		}
		again, total := fmt.Sprintf("*%d\r\n", len(args)), 0
		for _, arg := range args {
			total += len(arg)
			again += fmt.Sprintf("$%d\r\n%s\r\n", len(arg), arg)
		}
		if len(args) == 0 || len(args) > 16 || total > 1<<10 {
			t.Fatalf("%d words, %d bytes", len(args), total)
		}
		same, err := read(again, 16, 1<<10)
		if err != nil || !slices.EqualFunc(args, same, func(a, b []byte) bool { return string(a) == string(b) }) {
			t.Fatalf("%q reads as %q, then %q", raw, args, same)
		}
	})
}
