package tdsclient

import (
	"bufio"
	"encoding/binary"
	"io"
	"net"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

// The messages of MS-TDS 7.4 this client sends and reads.
const (
	packetBatch       = 1
	packetCall        = 3
	packetReply       = 4
	packetAttention   = 6
	packetTransaction = 14
	packetLogin       = 16
	packetPrelogin    = 18

	statusEnd          = 1
	statusReset        = 8
	statusResetKeeping = 16 // all but the transaction

	headerBytes = 8
	// firstPacket is the size of a packet until the target says another.
	firstPacket = 4096
	maxPacket   = 32767

	preloginVersion    = 0
	preloginEncryption = 1
	preloginInstance   = 2
	preloginThread     = 3
	preloginMARS       = 4
	preloginEnd        = 0xff

	encryptOn       = 1
	encryptRequired = 3
)

// writeMessage sends one message, cut in packets of size bytes.
func writeMessage(w io.Writer, kind, status byte, size int, body []byte) error {
	packet := make([]byte, 0, min(size, headerBytes+len(body)))
	defer func() { clear(packet[:cap(packet)]) }()
	for number := byte(1); ; number++ {
		part := body[:min(len(body), size-headerBytes)]
		body = body[len(part):]
		flags := status
		if len(body) == 0 {
			flags |= statusEnd
		}
		packet = append(packet[:0], kind, flags, 0, 0, 0, 0, number, 0)
		binary.BigEndian.PutUint16(packet[2:], uint16(headerBytes+len(part)))
		packet = append(packet, part...)
		if _, err := w.Write(packet); err != nil {
			return err
		}
		if len(body) == 0 {
			return nil
		}
		status = 0 // a reset is asked by the first packet alone
	}
}

// reader reads the messages of the target, whose packets it hides.
type reader struct {
	r    *bufio.Reader
	left int
	last bool // the packet being read ends its message
	// copied, when not nil, keeps what is read.
	copied *copied
}

func newReader(r io.Reader) *reader { return &reader{r: bufio.NewReaderSize(r, 16<<10), last: true} }

func (r *reader) packet() error {
	var header [headerBytes]byte
	if _, err := io.ReadFull(r.r, header[:]); err != nil {
		return err
	}
	size := int(binary.BigEndian.Uint16(header[2:]))
	if header[0] != packetReply || size < headerBytes {
		return ErrProtocol
	}
	r.left, r.last = size-headerBytes, header[1]&statusEnd != 0
	return nil
}

// begin starts the next message, once the last one was read whole.
func (r *reader) begin() error {
	if r.left != 0 || !r.last {
		return ErrProtocol
	}
	return r.packet()
}

// ended says that nothing of the message is left.
func (r *reader) ended() (bool, error) {
	for r.left == 0 {
		if r.last {
			return true, nil
		}
		if err := r.packet(); err != nil {
			return false, err
		}
	}
	return false, nil
}

func (r *reader) each(n int, do func(part int) error) error {
	for n > 0 {
		over, err := r.ended()
		if err != nil {
			return err
		}
		if over {
			return ErrProtocol
		}
		part := min(n, r.left)
		if err := do(part); err != nil {
			return err
		}
		n -= part
		r.left -= part
	}
	return nil
}

func (r *reader) read(p []byte) error {
	return r.each(len(p), func(part int) error {
		_, err := io.ReadFull(r.r, p[:part])
		r.copied.add(p[:part])
		p = p[part:]
		return err
	})
}

func (r *reader) skip(n int) error {
	if r.copied.wanted() {
		var part [4 << 10]byte
		for n > 0 {
			p := part[:min(n, len(part))]
			if err := r.read(p); err != nil {
				return err
			}
			n -= len(p)
		}
		return nil
	}
	return r.each(n, func(part int) error { _, err := r.r.Discard(part); return err })
}

func (r *reader) take(n int) ([]byte, error) {
	p := make([]byte, n)
	return p, r.read(p)
}

func (r *reader) u8() (byte, error) {
	var p [1]byte
	err := r.read(p[:])
	return p[0], err
}

func (r *reader) u16() (int, error) {
	var p [2]byte
	err := r.read(p[:])
	return int(binary.LittleEndian.Uint16(p[:])), err
}

func (r *reader) u32() (uint32, error) {
	var p [4]byte
	err := r.read(p[:])
	return binary.LittleEndian.Uint32(p[:]), err
}

func (r *reader) u64() (uint64, error) {
	var p [8]byte
	err := r.read(p[:])
	return binary.LittleEndian.Uint64(p[:]), err
}

// shortText reads a text whose length, in characters, takes a byte.
func (r *reader) shortText() (string, error) {
	n, err := r.u8()
	if err != nil {
		return "", err
	}
	p, err := r.take(2 * int(n))
	return fromUTF16(p), err
}

func (r *reader) skipText() error {
	n, err := r.u16()
	if err != nil {
		return err
	}
	return r.skip(2 * n)
}

// fields reads a token that was read whole.
type fields struct {
	data []byte
	bad  bool
}

func (f *fields) take(n int) []byte {
	if n > len(f.data) {
		f.bad, f.data = true, nil
		return make([]byte, n)
	}
	p := f.data[:n]
	f.data = f.data[n:]
	return p
}

func (f *fields) u8() int           { return int(f.take(1)[0]) }
func (f *fields) u16() int          { return int(binary.LittleEndian.Uint16(f.take(2))) }
func (f *fields) u32() uint32       { return binary.LittleEndian.Uint32(f.take(4)) }
func (f *fields) shortText() string { return fromUTF16(f.take(2 * f.u8())) }

func fromUTF16(p []byte) string {
	units := make([]uint16, len(p)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(p[2*i:])
	}
	return string(utf16.Decode(units))
}

// units counts what p takes in UTF-16, without a copy of it.
func units(p []byte) (n int) {
	for len(p) > 0 {
		r, size := utf8.DecodeRune(p)
		p = p[size:]
		n += utf16.RuneLen(r)
	}
	return n
}

// appendUTF16 leaves no copy of s but in p: s may be a secret.
func appendUTF16[T string | []byte](p []byte, s T) []byte {
	b := []byte(nil)
	for len(s) > 0 {
		var r rune
		var n int
		switch v := any(s).(type) {
		case string:
			r, n = utf8.DecodeRuneInString(v)
		case []byte:
			r, n = utf8.DecodeRune(v)
		}
		s = s[n:]
		if r >= 0x10000 {
			high, low := utf16.EncodeRune(r)
			b = append(b[:0], byte(high), byte(high>>8), byte(low), byte(low>>8))
		} else {
			b = append(b[:0], byte(r), byte(r>>8))
		}
		p = append(p, b...)
	}
	clear(b[:cap(b)])
	return p
}

// preloginRequest asks for a connection encrypted from the login to its end, without MARS.
func preloginRequest() []byte {
	options := []struct {
		kind byte
		data []byte
	}{{preloginVersion, make([]byte, 6)}, {preloginEncryption, []byte{encryptOn}}, {preloginInstance, []byte{0}}, {preloginThread, make([]byte, 4)}, {preloginMARS, []byte{0}}}
	var head, data []byte
	at := 5*len(options) + 1
	for _, o := range options {
		head = append(head, o.kind, byte(at>>8), byte(at), 0, byte(len(o.data)))
		data = append(data, o.data...)
		at += len(o.data)
	}
	return append(append(head, preloginEnd), data...)
}

// encrypts says whether the answer to preloginRequest is that the whole connection will be.
func encrypts(answer []byte) (bool, error) {
	for at := 0; at < len(answer) && answer[at] != preloginEnd; at += 5 {
		if at+5 > len(answer) {
			return false, ErrProtocol
		}
		if answer[at] != preloginEncryption {
			continue
		}
		from, size := int(binary.BigEndian.Uint16(answer[at+1:])), int(binary.BigEndian.Uint16(answer[at+3:]))
		if size != 1 || from >= len(answer) {
			return false, ErrProtocol
		}
		return answer[from] == encryptOn || answer[from] == encryptRequired, nil
	}
	return false, ErrProtocol
}

// maxLoginName is SQL Server's own bound of a name and of a password.
const maxLoginName = 128

// loginRequest is a LOGIN7: an SQL Server account, one database, no other server, nothing to replace.
// It holds the password, only disguised: the caller clears it.
func loginRequest(cfg Config, password []byte) []byte {
	const fixed = 94
	b := make([]byte, fixed, fixed+2*(5*maxLoginName))
	le := binary.LittleEndian
	le.PutUint32(b[4:], 0x74000004)
	le.PutUint32(b[8:], 16<<10) // the packets this client would like
	b[24] = 0xe0                // says when the database or the language changes; without the database, no login
	if !cfg.Bare {
		b[25] = 0x02 // the ANSI settings of ODBC
	}
	field := func(at int, write func([]byte) []byte) {
		from := len(b)
		b = write(b)
		le.PutUint16(b[at:], uint16(from))
		le.PutUint16(b[at+2:], uint16((len(b)-from)/2))
	}
	text := func(s string) func([]byte) []byte { return func(p []byte) []byte { return appendUTF16(p, s) } }
	field(36, text("openbastion")) // the machine
	field(40, text(cfg.User))
	field(44, func(p []byte) []byte {
		from := len(p)
		p = appendUTF16(p, password)
		for i := from; i < len(p); i++ {
			p[i] = (p[i]<<4 | p[i]>>4) ^ 0xa5
		}
		return p
	})
	field(48, text("OpenBastion")) // the program
	field(52, text(""))
	field(56, text(""))
	field(60, text("OpenBastion"))
	field(64, text(cfg.Language))
	field(68, text(cfg.Database))
	for _, at := range []int{78, 82, 86} {
		field(at, text(""))
	}
	le.PutUint32(b, uint32(len(b)))
	return b
}

// request is what the target is asked, in the transaction that it said was open.
func request(payload []byte, transaction [8]byte) []byte {
	b := make([]byte, 0, 22+len(payload))
	b = binary.LittleEndian.AppendUint32(b, 22)
	b = binary.LittleEndian.AppendUint32(b, 18)
	b = binary.LittleEndian.AppendUint16(b, headerTransaction)
	b = append(b, transaction[:]...)
	b = binary.LittleEndian.AppendUint32(b, 1)
	return append(b, payload...)
}

// Tunnel carries a TLS handshake inside packets, as TDS 7.4 wants, then nothing of its own.
type Tunnel struct {
	net.Conn
	left int
	open bool
}

// Open says that the handshake is over.
func (t *Tunnel) Open() { t.open = true }

func (t *Tunnel) Write(p []byte) (int, error) {
	if t.open {
		return t.Conn.Write(p)
	}
	return len(p), writeMessage(t.Conn, packetPrelogin, 0, firstPacket, p)
}

func (t *Tunnel) Read(p []byte) (int, error) {
	if t.open {
		return t.Conn.Read(p)
	}
	for t.left == 0 {
		var header [headerBytes]byte
		if _, err := io.ReadFull(t.Conn, header[:]); err != nil {
			return 0, err
		}
		if t.left = int(binary.BigEndian.Uint16(header[2:])) - headerBytes; t.left < 0 || (header[0] != packetPrelogin && header[0] != packetReply) {
			t.left = 0
			return 0, ErrProtocol
		}
	}
	n, err := t.Conn.Read(p[:min(len(p), t.left)])
	t.left -= n
	return n, err
}

var past = time.Unix(1, 0)
