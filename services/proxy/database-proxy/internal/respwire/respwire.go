// Package respwire reads what a Redis or Valkey client sends, and writes what the proxy itself answers
// it (ADR-0237 g): RESP2, the version the proxy speaks on both sides.
package respwire

import (
	"bufio"
	"errors"
	"io"
	"strconv"
	"strings"
)

// ErrProtocol: what came is not a command, or is longer than what is taken. Nothing after it can be read.
var ErrProtocol = errors.New("resp: malformed command")

const maxDigits = 12

// ReadCommand reads one command: an array of strings, of at most words and at most size bytes in all.
// A command typed in clear text, without an array, is not one.
func ReadCommand(in *bufio.Reader, words, size int) ([][]byte, error) {
	for {
		n, err := header(in, '*')
		if err != nil {
			return nil, err
		}
		if n == 0 { // it asks for nothing, and is answered nothing
			continue
		}
		if n > words {
			return nil, ErrProtocol
		}
		var args [][]byte // as long as what came, and not as what was announced
		for range n {
			length, err := header(in, '$')
			if err != nil {
				return nil, unended(err)
			}
			if size -= length; size < 0 {
				return nil, ErrProtocol
			}
			arg := make([]byte, length+2)
			if _, err := io.ReadFull(in, arg); err != nil {
				return nil, unended(err)
			}
			if arg[length] != '\r' || arg[length+1] != '\n' {
				return nil, ErrProtocol
			}
			args = append(args, arg[:length:length])
		}
		return args, nil
	}
}

func unended(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// header reads a type and its length, one byte at a time: a line without an end is not waited for.
func header(in *bufio.Reader, kind byte) (int, error) {
	b, err := in.ReadByte()
	if err != nil {
		return 0, err
	}
	if b != kind {
		return 0, ErrProtocol
	}
	n, digits := 0, 0
	for {
		if b, err = in.ReadByte(); err != nil {
			return 0, unended(err)
		}
		if b == '\r' && digits > 0 {
			break
		}
		if b < '0' || b > '9' || digits == maxDigits {
			return 0, ErrProtocol
		}
		n, digits = n*10+int(b-'0'), digits+1
	}
	if b, err = in.ReadByte(); err != nil {
		return 0, unended(err)
	}
	if b != '\n' {
		return 0, ErrProtocol
	}
	return n, nil
}

// OK is what a command that only succeeds is answered.
const OK = "+OK\r\n"

// Error writes an error: a word in capitals, then the message.
func Error(code, message string) []byte {
	return []byte("-" + code + " " + strings.NewReplacer("\r", " ", "\n", " ").Replace(message) + "\r\n")
}

// Hello writes what HELLO is answered of a server of that name and version.
func Hello(server, version string) []byte {
	var out strings.Builder
	text := func(s string) { out.WriteString("$" + strconv.Itoa(len(s)) + "\r\n" + s + "\r\n") }
	out.WriteString("*14\r\n")
	text("server")
	text(server)
	text("version")
	text(version)
	text("proto")
	out.WriteString(":2\r\n")
	text("id")
	out.WriteString(":1\r\n") // the proxy's own: the target's connection is not the client's to name
	text("mode")
	text("standalone")
	text("role")
	text("master")
	text("modules")
	out.WriteString("*0\r\n")
	return []byte(out.String())
}
