// Package pgclient is the Database Proxy's own side of a PostgreSQL target (ADR-0237): one
// connection, over TLS to the pinned server, authenticated by SCRAM-SHA-256 and nothing else, that
// runs one statement at a time and keeps a bounded part of what comes back.
//
// It reads no environment variable and no file: everything it does is in its Config.
package pgclient

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"slices"
	"sync"
	"time"

	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/pgwire"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/pgwire/scram"
)

var (
	ErrUnreachable     = errors.New("postgresql: target unreachable")
	ErrTLSRequired     = errors.New("postgresql: the target does not offer TLS")
	ErrTLSVerification = errors.New("postgresql: target TLS verification failed")
	ErrAuthMethod      = errors.New("postgresql: the target does not authenticate by SCRAM-SHA-256")
	ErrAuthFailed      = errors.New("postgresql: the target refused the account")
	ErrProtocol        = errors.New("postgresql: the target broke the protocol")
	ErrConfiguration   = errors.New("postgresql: incomplete target configuration")
	// ErrConnectionLost: the connection ended before the target said how the statement did. It may
	// have run.
	ErrConnectionLost = errors.New("postgresql: connection lost during a statement")
	ErrClosed         = errors.New("postgresql: connection closed")
	ErrStatement      = errors.New("postgresql: the statement is not text that can be sent")
)

const (
	// maxControlMessage bounds every message but a row: a description of 1,664 columns fits.
	maxControlMessage = 1 << 20
	// maxErrorBytes is what is read of an error or a notice; the rest is skipped.
	maxErrorBytes  = 32 << 10
	maxAuthRounds  = 8
	maxSetupFrames = 256
	maxReports     = 64 << 10
)

// Config is where, and as whom. TLS verifies the server; without it nothing opens.
type Config struct {
	Address         string
	User            string
	Database        string
	ApplicationName string
	// Parameters are more startup parameters, which the caller has judged.
	Parameters map[string]string
	// Report keeps what the target says of its parameters, for TakeReports.
	Report bool
	TLS    *tls.Config
	Dial   func(ctx context.Context, network, address string) (net.Conn, error)
}

// The state of the transaction, as the target last said it.
const (
	TxIdle   = 'I'
	TxOpen   = 'T'
	TxFailed = 'E'
)

// Conn is one connection. One statement at a time: Execute is not to be called concurrently.
type Conn struct {
	cfg     Config
	remote  string
	conn    net.Conn
	in      *reader
	tx      byte
	version string
	reports []byte // ParameterStatus messages not taken yet
	pid     uint32
	secret  uint32
	// broken says the connection cannot be used again, whatever is done.
	broken bool

	closeOnce sync.Once
}

// Open connects, verifies the server, then authenticates. Nothing derived from password leaves before
// the server is proven. password stays the caller's to purge.
func Open(ctx context.Context, cfg Config, password []byte) (*Conn, error) {
	if cfg.Address == "" || cfg.User == "" || cfg.Database == "" || cfg.TLS == nil || cfg.Dial == nil || len(password) == 0 ||
		hasNUL(cfg.User) || hasNUL(cfg.Database) || hasNUL(cfg.ApplicationName) {
		return nil, ErrConfiguration
	}
	for name, value := range cfg.Parameters {
		if name == "" || value == "" || hasNUL(name) || hasNUL(value) {
			return nil, ErrConfiguration
		}
	}
	conn, remote, err := dialTLS(ctx, cfg, cfg.Address)
	if err != nil {
		return nil, err
	}
	c := &Conn{cfg: cfg, remote: remote, conn: conn, in: newReader(conn)}
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })
	err = c.start(password)
	if !stop() || err != nil {
		c.hangUp()
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%w: %w", ErrUnreachable, ctx.Err())
		}
		return nil, err
	}
	return c, nil
}

// dialTLS opens a connection to address and proves the server. A target that declines TLS is left
// there: there is no clear-text fallback.
func dialTLS(ctx context.Context, cfg Config, address string) (net.Conn, string, error) {
	raw, err := cfg.Dial(ctx, "tcp", address)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	stop := context.AfterFunc(ctx, func() { _ = raw.SetDeadline(time.Unix(1, 0)) })
	defer stop()
	fail := func(err error) (net.Conn, string, error) {
		_ = raw.Close()
		return nil, "", err
	}
	var request [8]byte
	binary.BigEndian.PutUint32(request[:4], 8)
	binary.BigEndian.PutUint32(request[4:], pgwire.SSLRequestCode)
	if _, err := raw.Write(request[:]); err != nil {
		return fail(fmt.Errorf("%w: %w", ErrUnreachable, err))
	}
	// One byte, read alone: what follows it belongs to TLS, and to nobody who could have put it
	// there before the server was proven.
	var answer [1]byte
	if _, err := io.ReadFull(raw, answer[:]); err != nil {
		return fail(fmt.Errorf("%w: %w", ErrUnreachable, err))
	}
	if answer[0] != 'S' {
		return fail(ErrTLSRequired)
	}
	conn := tls.Client(raw, cfg.TLS)
	if err := conn.HandshakeContext(ctx); err != nil {
		if ctx.Err() != nil {
			return fail(fmt.Errorf("%w: %w", ErrUnreachable, ctx.Err()))
		}
		return fail(fmt.Errorf("%w: %w", ErrTLSVerification, err))
	}
	return conn, raw.RemoteAddr().String(), nil
}

func (c *Conn) start(password []byte) error {
	var body []byte
	body = binary.BigEndian.AppendUint32(body, pgwire.ProtocolVersion3)
	parameters := [][2]string{{"user", c.cfg.User}, {"database", c.cfg.Database}, {"client_encoding", "UTF8"}, {"application_name", c.cfg.ApplicationName}}
	for _, name := range slices.Sorted(maps.Keys(c.cfg.Parameters)) {
		parameters = append(parameters, [2]string{name, c.cfg.Parameters[name]})
	}
	for _, p := range parameters {
		if p[1] != "" {
			body = append(append(append(append(body, p[0]...), 0), p[1]...), 0)
		}
	}
	body = append(body, 0)
	packet := binary.BigEndian.AppendUint32(nil, uint32(len(body)+4))
	if _, err := c.conn.Write(append(packet, body...)); err != nil {
		return fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	if err := c.authenticate(password); err != nil {
		return err
	}
	for range maxSetupFrames {
		kind, body, err := c.in.message()
		if err != nil {
			return fmt.Errorf("%w: %w", ErrUnreachable, err)
		}
		switch kind {
		case 'S':
			if err := c.parameter(body); err != nil {
				return err
			}
		case 'K':
			if len(body) != 8 {
				return ErrProtocol
			}
			c.pid, c.secret = binary.BigEndian.Uint32(body), binary.BigEndian.Uint32(body[4:])
		case 'N':
		case 'E':
			return parseServerError(body)
		case 'Z':
			if len(body) != 1 || body[0] != TxIdle {
				return ErrProtocol
			}
			c.tx = TxIdle
			return nil
		default:
			return ErrProtocol
		}
	}
	return ErrProtocol
}

// authenticate accepts one exchange: SCRAM-SHA-256, to its end. A target that asks for the password,
// or for nothing at all, has not proven that it knows the account.
func (c *Conn) authenticate(password []byte) error {
	client, err := scram.NewClient(c.cfg.User, password)
	if err != nil {
		return err
	}
	defer client.Purge()
	const (
		wantMechanisms = iota
		wantContinue
		wantFinal
		wantOK
	)
	step := wantMechanisms
	for range maxAuthRounds {
		kind, body, err := c.in.message()
		if err != nil {
			return fmt.Errorf("%w: %w", ErrUnreachable, err)
		}
		switch kind {
		case 'N':
			continue
		case 'E':
			return refusal(parseServerError(body))
		case 'R':
		default:
			return ErrProtocol
		}
		if len(body) < 4 {
			return ErrProtocol
		}
		code, data := int32(binary.BigEndian.Uint32(body)), body[4:]
		switch {
		case code == pgwire.AuthenticationSASL && step == wantMechanisms:
			if !offers(data, "SCRAM-SHA-256") {
				return ErrAuthMethod
			}
			first, err := client.Start()
			if err != nil {
				return fmt.Errorf("%w: %w", ErrConfiguration, err)
			}
			payload := append([]byte("SCRAM-SHA-256"), 0)
			payload = binary.BigEndian.AppendUint32(payload, uint32(len(first)))
			if err := c.send(frame('p', append(payload, first...))); err != nil {
				return fmt.Errorf("%w: %w", ErrUnreachable, err)
			}
			step = wantContinue
		case code == pgwire.AuthenticationSASLContinue && step == wantContinue:
			final, err := client.Continue(string(data))
			if err != nil {
				return fmt.Errorf("%w: %w", ErrProtocol, err)
			}
			if err := c.send(frame('p', []byte(final))); err != nil {
				return fmt.Errorf("%w: %w", ErrUnreachable, err)
			}
			step = wantFinal
		case code == pgwire.AuthenticationSASLFinal && step == wantFinal:
			if err := client.VerifyServerFinal(string(data)); err != nil {
				return fmt.Errorf("%w: %w", ErrProtocol, err)
			}
			step = wantOK
		case code == pgwire.AuthenticationOK && step == wantOK && len(data) == 0:
			return nil
		case step == wantMechanisms:
			return ErrAuthMethod
		default:
			return ErrProtocol
		}
	}
	return ErrProtocol
}

// refusal says when what the target refused is the account itself (class 28).
func refusal(err error) error {
	var server *ServerError
	if errors.As(err, &server) && len(server.Code) == 5 && server.Code[:2] == "28" {
		return fmt.Errorf("%w: %w", ErrAuthFailed, err)
	}
	return err
}

func offers(list []byte, mechanism string) bool {
	for name := range bytes.SplitSeq(list, []byte{0}) {
		if string(name) == mechanism {
			return true
		}
	}
	return false
}

// parameter follows what the target reports. The encoding must stay UTF-8: another one, and what the
// target runs is no longer the text that was recorded.
func (c *Conn) parameter(body []byte) error {
	name, rest, ok := bytes.Cut(body, []byte{0})
	value, tail, ok2 := bytes.Cut(rest, []byte{0})
	if !ok || !ok2 || len(tail) != 0 {
		return ErrProtocol
	}
	switch string(name) {
	case "client_encoding":
		if string(value) != "UTF8" {
			return fmt.Errorf("%w: the client encoding is no longer UTF8", ErrProtocol)
		}
	case "server_version":
		if len(value) <= 128 {
			c.version = string(value)
		}
	}
	if c.cfg.Report && len(c.reports)+len(body) <= maxReports {
		c.reports = append(c.reports, frame('S', body)...)
	}
	return nil
}

// TakeReports gives the ParameterStatus messages that came since the last call.
func (c *Conn) TakeReports() []byte {
	reports := c.reports
	c.reports = nil
	return reports
}

// ServerVersion is what the target says it is.
func (c *Conn) ServerVersion() string { return c.version }

// Transaction is the state of the transaction after the last statement.
func (c *Conn) Transaction() byte { return c.tx }

// Broken says that the connection can no longer run anything.
func (c *Conn) Broken() bool { return c.broken }

func (c *Conn) send(p []byte) error {
	_, err := c.conn.Write(p)
	return err
}

func (c *Conn) hangUp() {
	c.broken = true
	c.closeOnce.Do(func() { _ = c.conn.Close() })
}

// Close leaves politely, within a second. An open transaction is rolled back by the target.
func (c *Conn) Close() {
	if !c.broken {
		_ = c.conn.SetDeadline(time.Now().Add(time.Second))
		_ = c.send(frame('X', nil))
	}
	c.hangUp()
}

// cancel asks the target, over a second connection to the same address and proven the same way, to
// stop what this one runs. It is a request: the statement may end otherwise.
func (c *Conn) cancel(ctx context.Context) error {
	if c.pid == 0 {
		return ErrProtocol
	}
	conn, _, err := dialTLS(ctx, c.cfg, c.remote)
	if err != nil {
		return err
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	var request [16]byte
	binary.BigEndian.PutUint32(request[:4], 16)
	binary.BigEndian.PutUint32(request[4:], pgwire.CancelRequestCode)
	binary.BigEndian.PutUint32(request[8:], c.pid)
	binary.BigEndian.PutUint32(request[12:], c.secret)
	if _, err := conn.Write(request[:]); err != nil {
		return err
	}
	// The target closes once the request is delivered.
	_, _ = io.Copy(io.Discard, io.LimitReader(conn, 1))
	return nil
}

func frame(kind byte, body []byte) []byte {
	out := make([]byte, 0, len(body)+5)
	out = binary.BigEndian.AppendUint32(append(out, kind), uint32(len(body)+4))
	return append(out, body...)
}

func hasNUL(s string) bool { return bytes.IndexByte([]byte(s), 0) >= 0 }

// reader takes the target's messages apart without ever holding more of one than its caller keeps.
type reader struct {
	r    *bufio.Reader
	left int64 // what the current message still has
}

func newReader(r io.Reader) *reader { return &reader{r: bufio.NewReaderSize(r, 32<<10)} }

// next starts the next message, once what was left of the last one is skipped.
func (r *reader) next() (kind byte, size int64, err error) {
	if err := r.skip(r.left); err != nil {
		return 0, 0, err
	}
	var header [5]byte
	if _, err := io.ReadFull(r.r, header[:]); err != nil {
		return 0, 0, err
	}
	size = int64(int32(binary.BigEndian.Uint32(header[1:]))) - 4
	if size < 0 {
		return 0, 0, ErrProtocol
	}
	r.left = size
	return header[0], size, nil
}

func (r *reader) skip(n int64) error {
	if n > r.left {
		return ErrProtocol
	}
	copied, err := io.CopyN(io.Discard, r.r, n)
	r.left -= copied
	return err
}

func (r *reader) read(p []byte) error {
	if int64(len(p)) > r.left {
		return ErrProtocol
	}
	n, err := io.ReadFull(r.r, p)
	r.left -= int64(n)
	return err
}

// message reads one whole message that is not a row. An error or a notice is cut at maxErrorBytes.
func (r *reader) message() (byte, []byte, error) {
	kind, size, err := r.next()
	if err != nil {
		return 0, nil, err
	}
	body, err := r.body(kind, size)
	return kind, body, err
}

func (r *reader) body(kind byte, size int64) ([]byte, error) {
	if kind == 'E' || kind == 'N' {
		size = min(size, maxErrorBytes)
	} else if size > maxControlMessage {
		return nil, ErrProtocol
	}
	body := make([]byte, size)
	return body, r.read(body)
}
