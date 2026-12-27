package tdswire

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"testing"
)

func packet(kind, status byte, body string) string {
	return string([]byte{kind, status, byte((8 + len(body)) >> 8), byte(8 + len(body)), 0, 0, 1, 0}) + body
}

func prelogin(options ...byte) string { return packet(kindPrelogin, 1, string(options)) }

func TestReadPrelogin(t *testing.T) {
	for name, c := range map[string]struct {
		said    string
		secured bool
		reply   byte
	}{
		"for the login only":   {prelogin(1, 0, 6, 0, 1, 255, 0), false, encryptRequired},
		"for all":              {prelogin(1, 0, 6, 0, 1, 255, 1), false, encryptOn},
		"required":             {prelogin(1, 0, 6, 0, 1, 255, 3), false, encryptOn},
		"never":                {prelogin(1, 0, 6, 0, 1, 255, 2), false, encryptRequired},
		"nothing said":         {prelogin(255), false, encryptRequired},
		"in TLS already":       {prelogin(1, 0, 6, 0, 1, 255, 2), true, encryptNever},
		"in several packets":   {packet(kindPrelogin, 0, "\x01\x00\x06") + packet(kindPrelogin, 1, "\x00\x01\xff\x01"), false, encryptOn},
		"with one to be asked": {prelogin(6, 0, 11, 0, 1, 1, 0, 12, 0, 1, 255, 1, 1), false, encryptOn},
	} {
		in := strings.NewReader(c.said + "TLS")
		answer, err := ReadPrelogin(in, c.secured)
		if err != nil || in.Len() != 3 {
			t.Fatalf("%s: %v, %d bytes left", name, err, in.Len())
		}
		at := int(binary.BigEndian.Uint16(answer[8+5+1:]))
		if answer[8+5] != optionEncryption || answer[8+at] != c.reply || int(binary.BigEndian.Uint16(answer[2:])) != len(answer) {
			t.Errorf("%s: %q", name, answer)
		}
		if federated := bytes.Contains(answer[8:], []byte{optionFederated, 0}); federated != (name == "with one to be asked") {
			t.Errorf("%s: %q", name, answer)
		}
	}
	for name, said := range map[string]string{
		"another message": packet(1, 1, "\xff"), "no end": prelogin(1, 0, 5, 0, 1), "one that is cut": prelogin(1, 0, 5), "outside": prelogin(1, 0, 6, 0, 9, 255, 1), "far outside": prelogin(1, 255, 255, 255, 255, 255, 1),
		"an encryption without a value": prelogin(1, 0, 6, 0, 0, 255), "nothing": prelogin(), "too long": strings.Repeat(packet(kindPrelogin, 0, strings.Repeat("a", 1000)), 5), "short of its header": "\x12\x01\x00\x07\x00\x00\x00\x00", "empty packets": strings.Repeat(packet(kindPrelogin, 0, ""), 5),
	} {
		if _, err := ReadPrelogin(strings.NewReader(said), false); !errors.Is(err, ErrProtocol) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestStream_ReadsWhatAClientAsks(t *testing.T) {
	s := &Stream{In: strings.NewReader(packet(1, 8, "ab") + packet(1, 1, "cd") + packet(3, 16|1, "x") + packet(14, 3, "") + packet(1, 0, "a") + packet(1, 1, "bc") + packet(1, 0, "a") + packet(3, 1, "b"))}
	for _, want := range []Message{{Kind: 1, Reset: true, Body: []byte("abcd")}, {Kind: 3, Reset: true, Keeping: true, Body: []byte("x")}, {Kind: 14, Ignored: true, Body: []byte{}}} {
		got, err := s.Read(4)
		if err != nil || got.Kind != want.Kind || got.Reset != want.Reset || got.Keeping != want.Keeping || got.Ignored != want.Ignored || !bytes.Equal(got.Body, want.Body) {
			t.Errorf("%+v %v, not %+v", got, err, want)
		}
	}
	if _, err := s.Read(2); !errors.Is(err, ErrProtocol) {
		t.Errorf("longer than what it may: %v", err)
	}
	s = &Stream{In: strings.NewReader(packet(1, 0, "a") + packet(3, 1, "b"))}
	if _, err := s.Read(9); !errors.Is(err, ErrProtocol) {
		t.Errorf("two kinds: %v", err)
	}
}

func TestStream_CutsAnAnswerInPackets(t *testing.T) {
	var out bytes.Buffer
	s := &Stream{Out: &out, size: 512}
	said := strings.Repeat("0123456789", 200)
	for i, last := range []bool{false, false, true} {
		if err := s.Write([]byte(said[i*600:min(i*600+600, 1700)]), last); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Write([]byte("next"), true); err != nil {
		t.Fatal(err)
	}
	var got []string
	for b := out.Bytes(); len(b) > 0; {
		size := binary.BigEndian.Uint16(b[2:])
		if b[0] != kindReply || size > 512 {
			t.Fatalf("%q", b[:8])
		}
		got = append(got, string(b[8:size])+string([]byte{'0' + b[1], '0' + b[6]}))
		b = b[size:]
	}
	if len(got) != 5 || got[0] != said[:504]+"01" || got[3] != said[1512:1700]+"14" || got[4] != "next11" {
		t.Errorf("%q", got)
	}
}

func TestTheTokensOfTheBastion(t *testing.T) {
	long := (&Error{Number: 50000, Message: strings.Repeat("é", 40000)}).Token()
	if int(binary.LittleEndian.Uint16(long[1:])) != len(long)-3 || binary.LittleEndian.Uint16(long[9:]) != maxMessageUTF16 {
		t.Errorf("a long message: %d bytes, % x", len(long), long[:12])
	}
	for want, got := range map[string][]byte{
		"\xfd\x02\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00": Done(KindBatch, true), "\xfe\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00": Done(KindCall, false),
		"\xfd\x20\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00": Attention(), "\xe3\x0b\x00\x08\x08\x01\x00\x00\x00\x00\x00\x00\x00\x00": Began(),
		"\xe3\x0b\x00\x09\x00\x08\x01\x00\x00\x00\x00\x00\x00\x00": Ended(true), "\xe3\x0b\x00\x0a\x00\x08\x01\x00\x00\x00\x00\x00\x00\x00": Ended(false),
		"\xe3\x03\x00\x12\x00\x00": WasReset(), "\xac\x00\x00\x02@\x00h\x00\x01\x00\x00\x00\x00\x00\x00\x26\x04\x04\x07\x00\x00\x00": Handle("@h", 7), "\x79\x00\x00\x00\x00": Status(),
	} {
		if string(got) != want {
			t.Errorf("% x, not % x", got, want)
		}
	}
	short := (&Error{Number: 50000, Message: "!"}).Token()
	if int(binary.LittleEndian.Uint16(short[1:])) != len(short)-3 || short[8] != severityUser || (&Error{Fatal: true}).Token()[8] != severityFatal {
		t.Errorf("% x", short)
	}
}

func TestReadLogin_ThePacketsThatAClientAsks(t *testing.T) {
	for asked, want := range map[uint32]int{0: defaultPacket, 1: minPacket, 8000: 8000, 1 << 20: maxPacket, 1 << 31: maxPacket} {
		login := make([]byte, 94)
		binary.LittleEndian.PutUint32(login, 94)
		binary.LittleEndian.PutUint32(login[4:], version74)
		binary.LittleEndian.PutUint32(login[8:], asked)
		s := &Stream{In: strings.NewReader(packet(kindLogin, 1, string(login)))}
		if _, err := s.ReadLogin(false); err != nil || s.size != want {
			t.Errorf("%d: %d %v", asked, s.size, err)
		}
	}
}

func FuzzLogin(f *testing.F) {
	login := make([]byte, 94)
	binary.LittleEndian.PutUint32(login[4:], version74)
	login = append(login, "s\x00a\x00d\x00"...)
	binary.LittleEndian.PutUint32(login, uint32(len(login)))
	copy(login[40:], []byte{94, 0, 2, 0, 98, 0, 1, 0})
	f.Add([]byte(packet(kindLogin, 1, string(login))))
	login[27] |= optionExtension
	copy(login[56:], []byte{94, 0, 4, 0})
	f.Add([]byte(packet(kindLogin, 1, string(login))))
	f.Add([]byte(prelogin(1, 0, 6, 0, 1, 255, 1)))
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, strict := range []bool{false, true} {
			s := &Stream{In: bytes.NewReader(data)}
			l, err := s.ReadLogin(strict)
			if err == nil && (len(l.User)+len(l.Database)+len(l.Ticket)+len(l.Language) > 6*len(data) || s.size < minPacket || s.size > maxPacket) {
				t.Fatalf("%+v %d", l, s.size)
			}
		}
		_, _ = ReadPrelogin(bytes.NewReader(data), false)
		if m, err := readMessage(bytes.NewReader(data), 64); err == nil && len(m.Body) > 64 {
			t.Fatalf("%d bytes", len(m.Body))
		}
	})
}
