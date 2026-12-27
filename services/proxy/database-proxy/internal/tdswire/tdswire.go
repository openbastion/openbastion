// Package tdswire is the server's side of TDS, the protocol of SQL Server, for the native clients the
// Database Proxy takes (ADR-0237 j): it reads who a client is and what it asks, and frames what it is
// answered.
package tdswire

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strconv"
	"unicode/utf16"
)

// The messages of a client.
const (
	KindBatch       = 1
	KindCall        = 3
	KindAttention   = 6
	KindBulk        = 7
	KindTransaction = 14

	kindReply    = 4
	kindLogin    = 16
	kindPrelogin = 18

	statusEnd          = 1
	statusIgnore       = 2
	statusReset        = 8
	statusResetKeeping = 16

	headerBytes   = 8
	defaultPacket = 4096
	minPacket     = 512
	maxPacket     = 32767

	// maxLogin bounds what a client says before its ticket, and the ticket.
	maxLogin = 16 << 10
)

// ErrProtocol: what a client sent is not TDS.
var ErrProtocol = errors.New("sqlserver client: protocol error")

// Message is one thing that a client asks.
type Message struct {
	Kind byte
	// Reset: the client lends its connection, and wants it as new first. Keeping: but for its transaction.
	Reset, Keeping bool
	// Ignored: the client gave it up before its end, and still waits for an answer.
	Ignored bool
	Body    []byte
}

// readMessage reads one message of at most limit bytes, and no byte after it.
func readMessage(in io.Reader, limit int) (*Message, error) {
	m := &Message{}
	for first := true; ; first = false {
		var header [headerBytes]byte
		if _, err := io.ReadFull(in, header[:]); err != nil {
			return nil, err
		}
		size := int(binary.BigEndian.Uint16(header[2:])) - headerBytes
		status := header[1]
		if first {
			m.Kind, m.Reset, m.Keeping = header[0], status&(statusReset|statusResetKeeping) != 0, status&statusResetKeeping != 0
		}
		if size < 0 || header[0] != m.Kind || len(m.Body)+size > limit || size == 0 && status&statusEnd == 0 {
			return nil, fmt.Errorf("%w: a packet of %d bytes", ErrProtocol, size)
		}
		at := len(m.Body)
		m.Body = append(m.Body, make([]byte, size)...)
		if _, err := io.ReadFull(in, m.Body[at:]); err != nil {
			return nil, err
		}
		if status&statusEnd != 0 {
			m.Ignored = status&statusIgnore != 0
			return m, nil
		}
	}
}

// Stream is one client.
type Stream struct {
	In     io.Reader
	Out    io.Writer
	size   int
	number byte
	held   []byte // of the answer, not sent yet
}

// Read reads what the client asks. It is not to be called concurrently.
func (s *Stream) Read(limit int) (*Message, error) { return readMessage(s.In, limit) }

// Write sends tokens of an answer; last ends it.
func (s *Stream) Write(tokens []byte, last bool) error {
	size := max(s.size, minPacket) - headerBytes
	send := func(part []byte, status byte) error {
		s.number++
		packet := make([]byte, 0, headerBytes+len(part))
		packet = append(packet, kindReply, status, 0, 0, 0, 0, s.number, 0)
		binary.BigEndian.PutUint16(packet[2:], uint16(headerBytes+len(part)))
		_, err := s.Out.Write(append(packet, part...))
		return err
	}
	s.held = append(s.held, tokens...)
	rest := s.held
	for len(rest) > size {
		if err := send(rest[:size], 0); err != nil {
			return err
		}
		rest = rest[size:]
	}
	if !last {
		s.held = append([]byte(nil), rest...)
		return nil
	}
	err := send(rest, statusEnd)
	s.held, s.number = nil, 0
	return err
}

const (
	optionVersion    = 0
	optionEncryption = 1
	optionInstance   = 2
	optionThread     = 3
	optionMARS       = 4
	optionFederated  = 6
	optionsEnd       = 0xff

	encryptOff      = 0
	encryptOn       = 1
	encryptNever    = 2
	encryptRequired = 3
)

// ReadPrelogin reads what a client says first, up to its last byte and no further, and answers it: a
// connection that is not secured yet has to be, for all of what follows.
func ReadPrelogin(in io.Reader, secured bool) (answer []byte, err error) {
	m, err := readMessage(in, defaultPacket)
	if err != nil {
		return nil, err
	}
	if m.Kind != kindPrelogin {
		return nil, ErrProtocol
	}
	wants, federated := byte(encryptNever), false
	for at := 0; ; at += 5 {
		if at >= len(m.Body) {
			return nil, ErrProtocol
		}
		if m.Body[at] == optionsEnd {
			break
		}
		if at+5 > len(m.Body) {
			return nil, ErrProtocol
		}
		from, size := int(binary.BigEndian.Uint16(m.Body[at+1:])), int(binary.BigEndian.Uint16(m.Body[at+3:]))
		if from+size > len(m.Body) {
			return nil, ErrProtocol
		}
		switch m.Body[at] {
		case optionEncryption:
			if size != 1 {
				return nil, ErrProtocol
			}
			wants = m.Body[from]
		case optionFederated:
			federated = true
		}
	}
	reply := byte(encryptOn)
	if wants == encryptOff || wants == encryptNever {
		reply = encryptRequired
	}
	if secured {
		reply = encryptNever // the packets are in TLS already
	}
	// A version of the protocol that every client knows, whatever the target is.
	options := []option{{optionVersion, []byte{16, 0, 0x03, 0xe8, 0, 0}}, {optionEncryption, []byte{reply}}, {optionInstance, []byte{0}}, {optionThread, nil}, {optionMARS, []byte{0}}}
	if federated {
		options = append(options, option{optionFederated, []byte{0}})
	}
	return framed(options), nil
}

type option struct {
	kind byte
	data []byte
}

func framed(options []option) []byte {
	var head, data []byte
	at := 5*len(options) + 1
	for _, o := range options {
		head = append(head, o.kind, byte(at>>8), byte(at), 0, byte(len(o.data)))
		data = append(data, o.data...)
		at += len(o.data)
	}
	body := append(append(head, optionsEnd), data...)
	return append([]byte{kindReply, statusEnd, 0, byte(headerBytes + len(body)), 0, 0, 1, 0}, body...)
}

// Login is who a client says it is, and how it wants to be spoken to.
type Login struct {
	User, Database, Language string
	// Ticket is what it gave as a password.
	Ticket string
	// Bare: it does not ask for the settings of ODBC.
	Bare bool
	// Version is that of the protocol.
	Version uint32

	extended bool
}

const (
	loginFixed = 94

	version74     = 0x74000004
	versionStrict = 0x08000000

	optionODBC       = 0x02
	optionIntegrated = 0x80
	optionPassword   = 0x01
	optionExtension  = 0x10

	featureFederated = 2
	featuresEnd      = 0xff
)

// ReadLogin reads the login. strict is the version of the protocol that starts by TLS. When the error is
// an *Error, the client is to be told.
func (s *Stream) ReadLogin(strict bool) (login Login, err error) {
	s.size = defaultPacket
	m, err := readMessage(s.In, maxLogin)
	if err != nil {
		return login, err
	}
	defer clear(m.Body)
	b := m.Body
	if m.Kind != kindLogin || len(b) < loginFixed || int64(binary.LittleEndian.Uint32(b)) != int64(len(b)) {
		return login, ErrProtocol
	}
	login.Version = binary.LittleEndian.Uint32(b[4:])
	if login.Version != version74 && (!strict || login.Version != versionStrict) { // sqlcmd says 7.4 in both
		return login, refusal("the bastion speaks TDS 7.4 and 8.0: use a more recent client")
	}
	var bad bool
	field := func(at int) []byte {
		from, size := int(binary.LittleEndian.Uint16(b[at:])), 2*int(binary.LittleEndian.Uint16(b[at+2:]))
		if size == 0 {
			return nil
		}
		if from < loginFixed || from+size > len(b) {
			bad = true
			return nil
		}
		return b[from : from+size]
	}
	text := func(p []byte) string {
		units := make([]uint16, len(p)/2)
		for i := range units {
			units[i] = binary.LittleEndian.Uint16(p[2*i:])
		}
		return string(utf16.Decode(units))
	}
	login.User, login.Language, login.Database = text(field(40)), text(field(64)), text(field(68))
	password := field(44)
	for i, c := range password {
		c ^= 0xa5
		password[i] = c<<4 | c>>4
	}
	login.Ticket = text(password)
	login.Bare = b[25]&optionODBC == 0
	login.extended = b[27]&optionExtension != 0
	federated, ok := false, true
	if login.extended {
		at, size := int(binary.LittleEndian.Uint16(b[56:])), int(binary.LittleEndian.Uint16(b[58:]))
		if size != 4 || at < loginFixed || at+4 > len(b) {
			return login, ErrProtocol
		}
		federated, ok = wantsFederated(b, int64(binary.LittleEndian.Uint32(b[at:])))
	}
	size := int64(binary.LittleEndian.Uint32(b[8:]))
	if size == 0 {
		size = defaultPacket
	}
	integrated := b[25]&optionIntegrated != 0 || binary.LittleEndian.Uint16(b[80:]) != 0
	attached, changed := field(82), field(86)
	switch {
	case bad || !ok:
		return login, ErrProtocol
	case integrated || federated:
		return login, refusal("the bastion takes SQL Server authentication only: the user of the account, and the ticket as its password")
	case attached != nil || changed != nil || b[27]&optionPassword != 0:
		return login, refusal("the bastion neither attaches a file nor changes a password")
	}
	s.size = int(min(max(size, minPacket), maxPacket))
	return login, nil
}

// wantsFederated looks for an authentication by a token among the features that a client asks. The others
// are not granted, which a client takes as it would from a server that does not know them.
func wantsFederated(b []byte, at int64) (federated, ok bool) {
	for {
		if at < loginFixed || at >= int64(len(b)) {
			return false, false
		}
		if b[at] == featuresEnd {
			return federated, true
		}
		if at+5 > int64(len(b)) {
			return false, false
		}
		federated = federated || b[at] == featureFederated
		at += 5 + int64(binary.LittleEndian.Uint32(b[at+1:]))
	}
}

// Welcome is the answer to the login: what the target said of its own, whose last token, a DONE, starts at
// final; then what the client asked of this side.
func (s *Stream) Welcome(login Login, said []byte, final int) error {
	tokens := append([]byte(nil), said[:final]...)
	size := s.size
	tokens = append(tokens, change(changePacketSize, shortText(strconv.Itoa(size)), shortText(strconv.Itoa(defaultPacket)))...)
	if login.extended {
		tokens = append(tokens, tokenFeatures, featuresEnd)
	}
	s.size = defaultPacket
	err := s.Write(append(tokens, said[final:]...), true)
	s.size = size
	return err
}
