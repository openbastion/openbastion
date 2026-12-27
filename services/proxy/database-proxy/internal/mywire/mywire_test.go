package mywire

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"testing"
)

var salt = [saltBytes]byte([]byte("abcdefghijklmnopqrst"))

func TestGreeting_IsWhatAServerSays(t *testing.T) {
	g := Greeting(0x80000001, salt)
	rest, ok := bytes.CutPrefix(g, []byte("\x0a"+Version+"\x00\x01\x00\x00\x80abcdefgh\x00"))
	if !ok || len(rest) != 2+1+2+2+1+10+13+len(Method)+1 {
		t.Fatalf("%q", g)
	}
	capabilities := uint32(binary.LittleEndian.Uint16(rest)) | uint32(binary.LittleEndian.Uint16(rest[5:]))<<16
	for name, bit := range map[string]uint32{"compression": 1 << 5, "files of the client": 1 << 7, "several statements": 1 << 16, "several results of a prepared statement": 1 << 18, "attributes": 1 << 20,
		"longer proofs": 1 << 21, "expired passwords": 1 << 22, "the state of the session": 1 << 23, "no EOF": 1 << 24} {
		if capabilities&bit != 0 {
			t.Errorf("offered: %s", name)
		}
	}
	if capabilities&capTLS == 0 || rest[7] != 21 || string(rest[18:]) != "ijklmnopqrst\x00"+Method+"\x00" {
		t.Errorf("%q", rest)
	}
}

func opening(capabilities uint32) string {
	return string(binary.LittleEndian.AppendUint32(nil, capabilities)) + "\x00\x00\x00\x01\x08" + strings.Repeat("\x00", 23)
}

func TestLogin_ReadsWhoAClientSaysItIs(t *testing.T) {
	all := opening(offered)
	got, err := ParseLogin([]byte(all + "app\x00\x02xydb\x00" + Method + "\x00\x05attrs"))
	if want := (Login{User: "app", Database: "db", FoundRows: true, Collation: 8, Method: Method}); err != nil || got != want {
		t.Errorf("%+v, %v", got, err)
	}
	got, err = ParseLogin([]byte(opening(required) + "app\x00\x00mysql_native_password\x00"))
	if want := (Login{User: "app", Collation: 8, Method: "mysql_native_password"}); err != nil || got != want {
		t.Errorf("without a database: %+v, %v", got, err)
	}
	for name, body := range map[string]string{"nothing": "", "a request for TLS alone": all, "no end of its name": all + "app", "no proof": all + "app\x00", "a proof that is cut": all + "app\x00\x03xy",
		"no end of its database": all + "app\x00\x00db", "before 4.1": opening(offered&^uint32(capProtocol41)) + "app\x00\x00db\x00", "without methods": opening(offered&^uint32(capPluginAuth)) + "app\x00\x00db\x00"} {
		if got, err := ParseLogin([]byte(body)); !errors.Is(err, ErrProtocol) {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
	if !WantsTLS([]byte(all)) || WantsTLS([]byte(all+"app\x00")) || WantsTLS([]byte(opening(required))) || WantsTLS(nil) {
		t.Error("who wants TLS")
	}
	for body, want := range map[string]string{"t\x00": "t", "\x00": ""} {
		if got, err := Ticket([]byte(body)); err != nil || got != want {
			t.Errorf("%q: %q, %v", body, got, err)
		}
	}
	for _, body := range []string{"", "t", "t\x00x"} {
		if _, err := Ticket([]byte(body)); !errors.Is(err, ErrProtocol) {
			t.Errorf("%q: %v", body, err)
		}
	}
}

func TestRead_StopsAtTheLastByte(t *testing.T) {
	r := strings.NewReader("\x02\x00\x00\x00\x0exafter")
	if body, err := ReadCommand(r, 2); err != nil || string(body) != "\x0ex" || r.Len() != 5 {
		t.Errorf("%q, %v, %d left", body, err, r.Len())
	}
	for raw, want := range map[string]error{"": io.EOF, "\x01\x00": io.ErrUnexpectedEOF, "\x02\x00\x00\x00a": io.ErrUnexpectedEOF, "\x00\x00\x00\x00": ErrProtocol, "\x03\x00\x00\x00abc": ErrProtocol, "\x01\x00\x00\x01a": ErrProtocol} {
		if _, err := ReadCommand(strings.NewReader(raw), 2); !errors.Is(err, want) {
			t.Errorf("%q: %v, want %v", raw, err, want)
		}
	}
	if _, _, err := Read(strings.NewReader("\xff\xff\xff\x00"), 1<<24); !errors.Is(err, ErrProtocol) {
		t.Errorf("a packet in several parts: %v", err)
	}
}

func TestAnswers_AreThoseOfTheProtocol(t *testing.T) {
	for want, got := range map[string][]byte{
		"\x02\x00\x00\x07ab": Packet(7, []byte("ab")), "\xfe" + Method + "\x00abcdefghijklmnopqrst\x00": AskMethod(salt), "\x01\x04": AskTicket(),
		"\x00\x00\x00\x03\x00\x00\x00": OK(3), "\xfe\x00\x00\x02\x00": EOF(2), "\xff\x15\x04#28000no": (&Error{Number: 1045, State: "28000", Message: "no"}).Body(), "\xff\x01\x00#XX   no": (&Error{Number: 1, State: "XX", Message: "no"}).Body(),
	} {
		if string(got) != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

func FuzzLogin(f *testing.F) {
	f.Add([]byte(opening(offered) + "app\x00\x02xydb\x00" + Method + "\x00"))
	f.Add([]byte(opening(required) + "app\x00\xff"))
	f.Fuzz(func(t *testing.T, body []byte) {
		l, err := ParseLogin(body)
		if err == nil && (len(l.User)+len(l.Database)+len(l.Method) > len(body) || strings.ContainsRune(l.User+l.Database, 0)) {
			t.Fatalf("%+v", l)
		}
		_, _ = Ticket(body)
		if got, err := ReadCommand(bytes.NewReader(body), 64); err == nil && (len(got) == 0 || len(got) > 64) {
			t.Fatalf("%d bytes", len(got))
		}
	})
}
