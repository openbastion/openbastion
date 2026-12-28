// Package tdsclient is the Database Proxy's own side of an SQL Server target (ADR-0237): over TLS to
// the pinned server, it runs one batch at a time and keeps a bounded part of what comes back.
//
// It reads no environment variable and no file, reaches the one address it is given, wherever the
// target would send it, and never sends a batch twice.
package tdsclient

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

var (
	ErrUnreachable     = errors.New("sqlserver: target unreachable")
	ErrTLSRequired     = errors.New("sqlserver: the target does not encrypt the whole connection")
	ErrTLSVerification = errors.New("sqlserver: target TLS verification failed")
	ErrAuthMethod      = errors.New("sqlserver: the target wants another authentication than an SQL Server login")
	ErrAuthFailed      = errors.New("sqlserver: the target refused the account or its database")
	ErrRedirected      = errors.New("sqlserver: the target sends to another server")
	ErrProtocol        = errors.New("sqlserver: the target broke the protocol")
	ErrConfiguration   = errors.New("sqlserver: incomplete target configuration")
	// ErrConnectionLost: the connection ended before the target said how the batch did. It may have run.
	ErrConnectionLost = errors.New("sqlserver: connection lost during a batch")
	ErrClosed         = errors.New("sqlserver: connection closed")
	// ErrCancelled: the target stopped the batch, as asked. What it had finished stays.
	ErrCancelled = errors.New("sqlserver: the batch was stopped")
	// ErrStatement: nothing was sent.
	ErrStatement = errors.New("sqlserver: the batch was not sent")
)

const (
	// housekeeping bounds what this package runs for itself around a batch.
	housekeeping = 5 * time.Second
	// cancelGrace is how long the target has to answer once it was asked to stop.
	cancelGrace = 5 * time.Second
	// abortedBatch is the error of a batch the client asked to stop.
	abortedBatch = "3980"
)

// Config is where, and as whom. TLS verifies the server; without it nothing opens.
type Config struct {
	Address  string
	User     string
	Database string
	TLS      *tls.Config
	Dial     func(ctx context.Context, network, address string) (net.Conn, error)
	// Language is that of the messages and of the dates; empty, the account's own.
	Language string
	// Bare asks for the server's own settings, instead of those of ODBC.
	Bare bool
}

// Limits bound what is kept of a result. Bytes counts what the values take once written in JSON.
type Limits struct {
	Rows      int
	Bytes     int
	CellBytes int
	// StopWhenFull asks the target to stop once nothing more is kept. What follows in the batch does
	// not run: it is for a batch that only reads.
	StopWhenFull bool
}

// Result of a batch: its first rows, and how many rows its other statements wrote.
type Result struct {
	Columns   []Column
	Rows      [][]Cell
	Truncated bool
	Affected  int64
	Notices   []string
}

// ServerError is what the target said of a batch it refused, in whole or in part. Its message may
// quote data.
type ServerError struct {
	Code      string
	Message   string
	Procedure string
	// Line is that of the batch, or of Procedure, from 1.
	Line int
}

func (e *ServerError) Error() string { return "sqlserver: error " + e.Code }

// Conn runs the batches of an operator. One at a time: Execute is not to be called concurrently.
type Conn struct {
	conn        net.Conn
	in          *reader
	packetSize  int
	transaction [8]byte
	version     string
	greeting    Reply
	broken      bool

	// sending is held while a message leaves: a request to stop does not cut one in two.
	sending  sync.Mutex
	stopping bool

	closeOnce sync.Once
}

// Open connects, verifies the server, then logs in. Nothing derived from password leaves before the
// server is proven. password stays the caller's to purge.
func Open(ctx context.Context, cfg Config, password []byte) (*Conn, error) {
	bad := func(s string, required bool) bool {
		return required && s == "" || !utf8.ValidString(s) || strings.ContainsRune(s, 0) || len(appendUTF16(nil, s)) > 2*maxLoginName
	}
	if cfg.Address == "" || cfg.TLS == nil || cfg.Dial == nil || bad(cfg.User, true) || bad(cfg.Database, true) || bad(cfg.Language, false) || len(password) == 0 || !utf8.Valid(password) || units(password) > maxLoginName {
		return nil, ErrConfiguration
	}
	raw, err := cfg.Dial(ctx, "tcp", cfg.Address)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	stop := context.AfterFunc(ctx, func() { _ = raw.SetDeadline(past) })
	c, err := login(ctx, raw, cfg, password)
	if !stop() || err != nil {
		_ = raw.Close()
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%w: %w", ErrUnreachable, ctx.Err())
		}
		return nil, err
	}
	return c, nil
}

func login(ctx context.Context, raw net.Conn, cfg Config, password []byte) (*Conn, error) {
	if err := writeMessage(raw, packetPrelogin, 0, firstPacket, preloginRequest()); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	// The answer is read alone: what follows it belongs to TLS, and to nobody who could have put it there
	// before the server was proven.
	var header [headerBytes]byte
	if _, err := io.ReadFull(raw, header[:]); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	size := int(header[2])<<8 | int(header[3])
	if header[0] != packetReply || header[1]&statusEnd == 0 || size < headerBytes || size > firstPacket {
		return nil, ErrProtocol
	}
	answer := make([]byte, size-headerBytes)
	if _, err := io.ReadFull(raw, answer); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	encrypted, err := encrypts(answer)
	if err != nil {
		return nil, err
	}
	if !encrypted {
		return nil, ErrTLSRequired
	}
	// TDS 7.4 wraps the handshake in its packets, and nothing after it: TLS 1.3 has more to say then.
	config := cfg.TLS.Clone()
	config.MaxVersion = tls.VersionTLS12
	// SQL Server hangs up on a packet that comes in several records, as Go sends the first ones.
	config.DynamicRecordSizingDisabled = true
	through := &Tunnel{Conn: raw}
	conn := tls.Client(through, config)
	if err := conn.HandshakeContext(ctx); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrTLSVerification, err)
	}
	through.Open()

	c := &Conn{conn: conn, in: newReader(conn), packetSize: firstPacket}
	request := loginRequest(cfg, password)
	err = writeMessage(conn, packetLogin, 0, firstPacket, request)
	clear(request)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	a := answering{result: &Result{}, login: true}
	c.in.copied = &copied{room: maxGreeting}
	err = c.answer(&a)
	c.greeting = c.in.copied.reply()
	c.in.copied = nil
	if err != nil {
		if errors.Is(err, ErrProtocol) || errors.Is(err, ErrAuthMethod) || errors.Is(err, ErrRedirected) {
			return nil, err
		}
		if a.failure == nil {
			return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
		}
	}
	if a.failure != nil {
		return nil, fmt.Errorf("%w: %w", ErrAuthFailed, a.failure)
	}
	if !a.accepted || a.failed || c.greeting.TooLong {
		return nil, ErrProtocol
	}
	return c, nil
}

// ServerVersion is what the target says it is.
func (c *Conn) ServerVersion() string { return c.version }

// InTransaction says whether a transaction was open after the last batch.
func (c *Conn) InTransaction() bool { return c.transaction != [8]byte{} }

// Broken says that the connection can no longer run anything.
func (c *Conn) Broken() bool { return c.broken }

// Close leaves. The target rolls an open transaction back.
func (c *Conn) Close() {
	c.broken = true
	c.closeOnce.Do(func() {
		_ = c.conn.SetDeadline(time.Now().Add(time.Second))
		_ = c.conn.Close()
	})
}

// Execute runs one batch, as written. When ctx ends the target is asked to stop, and Execute returns
// what it then says.
//
// The error is a *ServerError when the target refused the batch or one of its statements, those before
// it having run; ErrCancelled when it stopped; ErrStatement or ErrClosed when nothing was sent;
// ErrConnectionLost when nobody knows whether it ran.
func (c *Conn) Execute(ctx context.Context, statement string, limits Limits) (*Result, error) {
	if c.broken {
		return nil, ErrClosed
	}
	if statement == "" || !utf8.ValidString(statement) || strings.ContainsRune(statement, 0) || limits.Rows < 1 || limits.Bytes < 1 || limits.CellBytes < 1 {
		return nil, ErrStatement
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrStatement, err)
	}
	var result *Result
	var err error
	c.stoppable(ctx, func() { result, err = c.batch(statement, limits, 0) })
	return result, err
}

// stoppable asks the target to stop what run waits for, when ctx ends.
func (c *Conn) stoppable(ctx context.Context, run func()) {
	c.stopping = false
	stopped := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(stopped)
		// A target that reads nothing cannot hold what is being sent for ever.
		_ = c.conn.SetDeadline(time.Now().Add(cancelGrace))
		c.askToStop()
	})
	run()
	if !stop() {
		<-stopped
		// Asked to stop after its answer, the target still says it did.
		if !c.broken && c.asked() {
			if over := c.untilStopped(); over != nil {
				c.Close()
			}
		}
		_ = c.conn.SetDeadline(time.Time{})
	}
}

// askToStop sends the request to stop, once for a batch.
func (c *Conn) askToStop() {
	c.sending.Lock()
	defer c.sending.Unlock()
	if !c.stopping {
		c.stopping = true
		_ = writeMessage(c.conn, packetAttention, 0, firstPacket, nil)
	}
}

// asked says whether a request to stop waits for its answer.
func (c *Conn) asked() bool {
	c.sending.Lock()
	defer c.sending.Unlock()
	return c.stopping
}

func (c *Conn) heard() {
	c.sending.Lock()
	defer c.sending.Unlock()
	c.stopping = false
}

func (c *Conn) untilStopped() error {
	for {
		a := answering{result: &Result{}}
		if err := c.answer(&a); err != nil {
			return err
		}
		if a.stopped {
			c.heard()
			return nil
		}
	}
}

// batch sends one batch and reads all of its answer.
func (c *Conn) batch(statement string, limits Limits, status byte) (*Result, error) {
	return c.exchange(packetBatch, status, appendUTF16(nil, statement), limits)
}

func (c *Conn) exchange(kind, status byte, payload []byte, limits Limits) (*Result, error) {
	c.sending.Lock()
	err := writeMessage(c.conn, kind, status, c.packetSize, request(payload, c.transaction))
	c.sending.Unlock()
	a := answering{result: &Result{}, limits: limits, budget: limits.Bytes}
	if limits.StopWhenFull {
		a.full = func() {
			_ = c.conn.SetDeadline(time.Now().Add(cancelGrace))
			c.askToStop()
		}
	}
	if c.in.copied != nil {
		c.in.copied.full = func() {
			_ = c.conn.SetDeadline(time.Now().Add(cancelGrace))
			c.askToStop()
		}
	}
	if err == nil {
		err = c.answer(&a)
	}
	first := a
	tooLong := c.in.copied != nil && c.in.copied.TooLong
	// What is stopped ends with an error, seldom explained, then the target says that it stopped.
	if a.failure != nil && a.failure.Code == abortedBatch && c.asked() {
		a.failure = nil
	}
	if err == nil && !a.stopped && (tooLong || a.filled && limits.StopWhenFull || a.failed && a.failure == nil && c.asked()) {
		if err = c.untilStopped(); err == nil {
			a.stopped = true
		}
	}
	if err != nil {
		c.Close()
		if a.failure != nil && !a.stopped { // the target says why it hangs up
			return nil, a.failure
		}
		return nil, fmt.Errorf("%w: %w", ErrConnectionLost, err)
	}
	if a.filled && limits.StopWhenFull {
		_ = c.conn.SetDeadline(time.Time{})
		a.result.Affected = int64(len(a.result.Rows)) // where it stopped says nothing
	}
	if a.stopped {
		c.heard()
	}
	if tooLong {
		_ = c.conn.SetDeadline(time.Time{})
		c.in.copied.Ran = !a.failed && !first.stopped
	}
	switch {
	case a.failure != nil:
		return a.result, a.failure
	case a.stopped && !(a.filled && limits.StopWhenFull):
		return a.result, ErrCancelled
	case a.failed && !a.stopped:
		return a.result, &ServerError{Code: "0"}
	}
	return a.result, nil
}

// Reset undoes all a batch left: its transaction, locks, temporary tables, settings and database.
func (c *Conn) Reset() error {
	return c.aside("IF @@TRANCOUNT > 0 ROLLBACK", statusReset)
}

// ResetKeeping is Reset, but for an open transaction.
func (c *Conn) ResetKeeping() error { return c.aside("DECLARE @nothing int", statusResetKeeping) }

// Set runs what is the proxy's own, within its own time.
func (c *Conn) Set(statement string) error { return c.aside(statement, 0) }

func (c *Conn) aside(statement string, status byte) error {
	if c.broken {
		return ErrClosed
	}
	_ = c.conn.SetDeadline(time.Now().Add(housekeeping))
	_, err := c.batch(statement, Limits{Rows: 1, Bytes: 1, CellBytes: 1}, status)
	_ = c.conn.SetDeadline(time.Time{})
	return err
}

func versionText(name string, version []byte) string {
	return name + " " + strconv.Itoa(int(version[0])) + "." + strconv.Itoa(int(version[1])) + "." + strconv.Itoa(int(version[2])<<8|int(version[3]))
}
