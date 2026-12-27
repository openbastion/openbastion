// Package mywire is the server's side of the MySQL protocol, as the Database Proxy speaks it to the
// clients of people (ADR-0237 h): the greeting, a login by ticket, and packets of a bounded size. It
// knows nothing of a target.
package mywire

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// The commands of a client that the proxy knows.
const (
	CommandQuit            = 0x01
	CommandInitDB          = 0x02
	CommandQuery           = 0x03
	CommandPing            = 0x0e
	CommandPrepare         = 0x16
	CommandExecute         = 0x17
	CommandLongData        = 0x18
	CommandClose           = 0x19
	CommandResetStatement  = 0x1a
	CommandSetOption       = 0x1b
	CommandResetConnection = 0x1f
)

// ErrProtocol: the client does not speak as it should, or says more than is taken.
var ErrProtocol = errors.New("mysql client: protocol error")

// Error is an answer of the proxy's own, in MySQL's words.
type Error struct {
	Number  uint16
	State   string // five characters
	Message string
}

func (e *Error) Error() string { return "mysql: " + e.Message }

const (
	capLongPassword = 1 << 0
	capFoundRows    = 1 << 1
	capLongFlag     = 1 << 2
	capWithDatabase = 1 << 3
	capProtocol41   = 1 << 9
	capTLS          = 1 << 11
	capTransactions = 1 << 13
	capSecure       = 1 << 15
	capMultiResults = 1 << 17
	capPluginAuth   = 1 << 19

	// offered is what the target is asked for too (mysqlclient): its packets go to the client as they are.
	// Without CLIENT_MULTI_STATEMENTS a message holds one statement, and without CLIENT_LOCAL_FILES no file
	// of the client's is asked for.
	offered  = capLongPassword | capFoundRows | capLongFlag | capWithDatabase | capProtocol41 | capTLS | capTransactions | capSecure | capMultiResults | capPluginAuth
	required = capProtocol41 | capSecure | capPluginAuth

	collation = 45 // utf8mb4_general_ci, which both servers have

	// Version is what a client is told before anybody knows its target. The connectors of MySQL choose
	// their words by it, and those of 8.0 are understood by all that is served.
	Version = "8.0.40-openbastion"

	// Method is the way a client shows its ticket: over TLS it sends it whole, once it is told that its
	// digest is not known.
	Method    = "caching_sha2_password"
	saltBytes = 20

	StatusInTransaction = 1 << 0
	StatusAutocommit    = 1 << 1
)

// Packet frames one packet.
func Packet(sequence byte, body []byte) []byte {
	return append([]byte{byte(len(body)), byte(len(body) >> 8), byte(len(body) >> 16), sequence}, body...)
}

// Read reads one packet of at most limit bytes, and no byte after it.
func Read(r io.Reader, limit int) (sequence byte, body []byte, err error) {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return 0, nil, err
	}
	size := int(header[0]) | int(header[1])<<8 | int(header[2])<<16
	if size == 0 || size > limit || size == 1<<24-1 {
		return header[3], nil, ErrProtocol
	}
	body = make([]byte, size)
	_, err = io.ReadFull(r, body)
	return header[3], body, err
}

// ReadCommand reads what a client asks: a command begins a series of packets, and is one.
func ReadCommand(r io.Reader, limit int) ([]byte, error) {
	sequence, body, err := Read(r, limit)
	if err == nil && sequence != 0 {
		err = ErrProtocol
	}
	return body, err
}

// Greeting is what the server says first. connection is a number nobody's connection has on a target:
// a client that wants to stop a statement names it. salt has no zero byte.
func Greeting(connection uint32, salt [saltBytes]byte) []byte {
	b := append([]byte{10}, Version...)
	b = binary.LittleEndian.AppendUint32(append(b, 0), connection)
	b = append(append(b, salt[:8]...), 0)
	b = binary.LittleEndian.AppendUint16(b, uint16(offered&0xffff))
	b = binary.LittleEndian.AppendUint16(append(b, collation), StatusAutocommit)
	b = binary.LittleEndian.AppendUint16(b, uint16(offered>>16))
	b = append(append(b, saltBytes+1), make([]byte, 10)...)
	b = append(append(b, salt[8:]...), 0)
	return append(append(b, Method...), 0)
}

// WantsTLS says whether the first packet of a client is the request for TLS, which holds nothing else.
func WantsTLS(body []byte) bool {
	return len(body) == 32 && binary.LittleEndian.Uint32(body)&capTLS != 0
}

// Login is who a client says it is.
type Login struct {
	User, Database string
	FoundRows      bool
	Collation      byte
	// Method is how it began to answer: another than Method is to be asked again.
	Method string
}

// ParseLogin reads it. What the client answered to the salt is left aside: it proves nothing here.
func ParseLogin(body []byte) (Login, error) {
	var l Login
	if len(body) < 32 {
		return l, ErrProtocol
	}
	capabilities := binary.LittleEndian.Uint32(body)
	if capabilities&required != required {
		return l, ErrProtocol
	}
	l.FoundRows, l.Collation = capabilities&capFoundRows != 0, body[8]
	user, rest, ok := bytes.Cut(body[32:], []byte{0})
	if !ok || len(rest) == 0 || int(rest[0]) > len(rest)-1 {
		return l, ErrProtocol
	}
	l.User, rest = string(user), rest[1+int(rest[0]):]
	if capabilities&capWithDatabase != 0 {
		database, after, ok := bytes.Cut(rest, []byte{0})
		if !ok {
			return l, ErrProtocol
		}
		l.Database, rest = string(database), after
	}
	method, _, _ := bytes.Cut(rest, []byte{0})
	l.Method = string(method)
	return l, nil
}

// AskMethod has a client begin again with Method, and AskTicket has it send its ticket whole.
func AskMethod(salt [saltBytes]byte) []byte {
	return append(append(append([]byte{0xfe}, Method...), 0), append(salt[:], 0)...)
}

func AskTicket() []byte { return []byte{1, 4} }

// Ticket reads it, as a password.
func Ticket(body []byte) (string, error) {
	ticket, rest, ok := bytes.Cut(body, []byte{0})
	if !ok || len(rest) != 0 {
		return "", ErrProtocol
	}
	return string(ticket), nil
}

// OK answers what the proxy did itself.
func OK(status uint16) []byte { return []byte{0, 0, 0, byte(status), byte(status >> 8), 0, 0} }

// EOF answers a change of option.
func EOF(status uint16) []byte { return []byte{0xfe, 0, 0, byte(status), byte(status >> 8)} }

// Body is the error as a packet holds it.
func (e *Error) Body() []byte {
	b := binary.LittleEndian.AppendUint16([]byte{0xff}, e.Number)
	return append(b, fmt.Sprintf("#%-5.5s%s", e.State, e.Message)...)
}
