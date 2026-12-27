package mysqlclient

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"strconv"

	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/celltext"
)

// The first byte of an answer.
const (
	headOK    = 0x00
	headMore  = 0x01
	headLocal = 0xfb // the server asks for a file of the client
	headEOF   = 0xfe
	headError = 0xff
)

// What both sides can do. CLIENT_LOCAL_FILES and CLIENT_MULTI_STATEMENTS are never offered, so that
// the server refuses LOAD DATA LOCAL and a second statement in a message by itself.
const (
	capLongPassword  = 1 << 0
	capFoundRows     = 1 << 1
	capLongFlag      = 1 << 2
	capWithDatabase  = 1 << 3
	capProtocol41    = 1 << 9
	capTLS           = 1 << 11
	capTransactions  = 1 << 13
	capSecure        = 1 << 15
	capMultiResults  = 1 << 17
	capPluginAuth    = 1 << 19
	capConnectAttrs  = 1 << 20
	required         = capProtocol41 | capSecure | capPluginAuth
	offered          = capLongPassword | capLongFlag | capWithDatabase | capProtocol41 | capTLS | capTransactions | capSecure | capMultiResults | capPluginAuth | capConnectAttrs
	charsetUTF8MB4   = 45
	statusInTrans    = 1 << 0
	statusAutocommit = 1 << 1
	statusMore       = 1 << 3
	statusInReadOnly = 1 << 13
	maxChunk         = 1<<24 - 1
	maxGreetingBytes = 4 << 10
	// maxControlPacket bounds every packet but a row.
	maxControlPacket = 1 << 20
)

const (
	commandQuery          = 0x03
	commandReset          = 0x1f
	commandPrepare        = 0x16
	commandCloseStatement = 0x19
	commandQuit           = 0x01
)

// ServerError is what the target answered. Only Code may leave the operator's screen: the message may
// quote data.
type ServerError struct {
	Code    string // the number of the error, which says more than its SQLSTATE
	State   string
	Message string

	number uint16
}

func (e *ServerError) Error() string { return "mysql: the target answered " + e.Code }

func parseServerError(body []byte) *ServerError {
	e := &ServerError{Code: "0", State: "HY000"}
	if len(body) < 3 {
		return e
	}
	e.number = binary.LittleEndian.Uint16(body[1:])
	e.Code = strconv.Itoa(int(e.number))
	body = body[3:]
	if len(body) >= 6 && body[0] == '#' {
		e.State, body = celltext.Valid(body[1:6]), body[6:]
	}
	e.Message = celltext.Cut(celltext.Valid(body), maxErrorBytes)
	return e
}

// greeting is what the server says before TLS. Nobody has proven it: the version shown and the
// identity of the connection are asked again once the server is.
type greeting struct {
	capabilities uint32
	method       string
	salt         []byte
}

func parseGreeting(body []byte) (greeting, error) {
	if len(body) > 0 && body[0] == headError {
		return greeting{}, parseServerError(body)
	}
	if len(body) == 0 || body[0] != 10 {
		return greeting{}, ErrProtocol
	}
	_, rest, ok := bytes.Cut(body[1:], []byte{0})
	// identity, salt, filler, capabilities, charset, status, capabilities, length of the salt, reserved
	if !ok || len(rest) < 4+8+1+2+1+2+2+1+10 {
		return greeting{}, ErrProtocol
	}
	g := greeting{salt: bytes.Clone(rest[4:12])}
	g.capabilities = uint32(binary.LittleEndian.Uint16(rest[13:])) | uint32(binary.LittleEndian.Uint16(rest[18:]))<<16
	if g.capabilities&capTLS == 0 {
		return greeting{}, ErrTLSRequired
	}
	if g.capabilities&required != required {
		return greeting{}, ErrProtocol
	}
	size := max(13, int(rest[20])-8)
	rest = rest[31:]
	if len(rest) < size {
		return greeting{}, ErrProtocol
	}
	g.salt = append(g.salt, bytes.TrimSuffix(rest[:size], []byte{0})...)
	if len(g.salt) != saltBytes {
		return greeting{}, ErrProtocol
	}
	name, _, _ := bytes.Cut(rest[size:], []byte{0})
	g.method = string(name)
	return g, nil
}

// opening is what a login and the request for TLS before it have in common.
func opening(cfg Config) []byte {
	wanted := uint32(offered)
	if cfg.FoundRows {
		wanted |= capFoundRows
	}
	p := binary.LittleEndian.AppendUint32(nil, wanted&cfg.capabilities)
	p = binary.LittleEndian.AppendUint32(p, maxChunk)
	return append(append(p, charsetUTF8MB4), make([]byte, 23)...)
}

func loginPacket(cfg Config, method string, proof []byte) []byte {
	p := opening(cfg)
	p = append(append(p, cfg.User...), 0)
	p = append(append(p, byte(len(proof))), proof...)
	p = append(append(p, cfg.Database...), 0)
	p = append(append(p, method...), 0)
	if cfg.capabilities&capConnectAttrs != 0 {
		const name, value = "program_name", "openbastion"
		p = append(p, byte(len(name)+len(value)+2), byte(len(name)))
		p = append(append(append(p, name...), byte(len(value))), value...)
	}
	return p
}

// reader takes the packets of the target apart without ever holding more of one than its caller keeps.
type reader struct {
	r        *bufio.Reader
	left     int  // what the current chunk still has
	more     bool // another chunk continues the packet
	sequence byte
}

func newReader(r io.Reader, sequence byte) *reader {
	return &reader{r: bufio.NewReaderSize(r, 32<<10), sequence: sequence}
}

func (r *reader) chunk() error {
	var header [4]byte
	if _, err := io.ReadFull(r.r, header[:]); err != nil {
		return err
	}
	if header[3] != r.sequence {
		return ErrProtocol
	}
	r.sequence++
	r.left = int(header[0]) | int(header[1])<<8 | int(header[2])<<16
	r.more = r.left == maxChunk
	return nil
}

// next starts the next packet, once what was left of the last one is skipped.
func (r *reader) next() error {
	for {
		if _, err := r.r.Discard(r.left); err != nil {
			return err
		}
		more := r.more
		if err := r.chunk(); err != nil || !more {
			return err
		}
	}
}

// ended says whether the packet has nothing more.
func (r *reader) ended() (bool, error) {
	for r.left == 0 && r.more {
		if err := r.chunk(); err != nil {
			return false, err
		}
	}
	return r.left == 0, nil
}

func (r *reader) read(p []byte) error {
	for len(p) > 0 {
		if done, err := r.ended(); err != nil {
			return err
		} else if done {
			return ErrProtocol
		}
		n, err := io.ReadFull(r.r, p[:min(len(p), r.left)])
		r.left -= n
		if err != nil {
			return err
		}
		p = p[n:]
	}
	return nil
}

func (r *reader) skip(n uint64) error {
	for n > 0 {
		if done, err := r.ended(); err != nil {
			return err
		} else if done {
			return ErrProtocol
		}
		step := int(min(n, uint64(r.left)))
		if _, err := r.r.Discard(step); err != nil {
			return err
		}
		r.left -= step
		n -= uint64(step)
	}
	return nil
}

// packet reads one whole packet that is not a row.
func (r *reader) packet() ([]byte, error) {
	if err := r.next(); err != nil {
		return nil, err
	}
	return r.rest(nil)
}

// rest reads what is left of the packet that began with first.
func (r *reader) rest(first []byte) ([]byte, error) {
	if r.more || r.left > maxControlPacket {
		return nil, ErrProtocol
	}
	body := make([]byte, len(first)+r.left)
	copy(body, first)
	return body, r.read(body[len(first):])
}

const isNull = math.MaxUint64

// size reads the length of a value: isNull for none.
func (r *reader) size() (uint64, error) {
	var b [8]byte
	if err := r.read(b[:1]); err != nil {
		return 0, err
	}
	width := 0
	switch b[0] {
	case 0xfb:
		return isNull, nil
	case 0xfc:
		width = 2
	case 0xfd:
		width = 3
	case 0xfe:
		width = 8
	case 0xff:
		return 0, ErrProtocol
	default:
		return uint64(b[0]), nil
	}
	b[0] = 0
	err := r.read(b[:width])
	return binary.LittleEndian.Uint64(b[:]), err
}

// fields reads values out of a packet that is whole.
type fields struct {
	data []byte
	bad  bool
}

func (f *fields) take(n uint64) []byte {
	if f.bad || n > uint64(len(f.data)) {
		f.bad = true
		return nil
	}
	taken := f.data[:n]
	f.data = f.data[n:]
	return taken
}

func (f *fields) number() uint64 {
	first := f.take(1)
	if f.bad {
		return 0
	}
	var wide [8]byte
	switch first[0] {
	case 0xfc:
		copy(wide[:], f.take(2))
	case 0xfd:
		copy(wide[:], f.take(3))
	case 0xfe:
		copy(wide[:], f.take(8))
	case 0xfb, 0xff:
		f.bad = true
	default:
		return uint64(first[0])
	}
	return binary.LittleEndian.Uint64(wide[:])
}

func (f *fields) text() []byte { return f.take(f.number()) }

func (f *fields) short() uint16 {
	if b := f.take(2); !f.bad {
		return binary.LittleEndian.Uint16(b)
	}
	return 0
}
