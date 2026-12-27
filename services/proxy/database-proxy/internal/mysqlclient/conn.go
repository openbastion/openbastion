// Package mysqlclient is the Database Proxy's own side of a MySQL or MariaDB target (ADR-0237): over
// TLS to the pinned server, it runs one statement at a time and keeps a bounded part of what comes back.
//
// It reads no environment variable and no file, and offers the server neither: everything it does is
// in its Config.
package mysqlclient

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

var (
	ErrUnreachable     = errors.New("mysql: target unreachable")
	ErrTLSRequired     = errors.New("mysql: the target does not offer TLS")
	ErrTLSVerification = errors.New("mysql: target TLS verification failed")
	ErrAuthMethod      = errors.New("mysql: the target wants another authentication than " + cachingSHA2 + " or " + nativePassword)
	ErrAuthFailed      = errors.New("mysql: the target refused the account")
	ErrProtocol        = errors.New("mysql: the target broke the protocol")
	ErrConfiguration   = errors.New("mysql: incomplete target configuration")
	// ErrConnectionLost: the connection ended before the target said how the statement did. It may
	// have run.
	ErrConnectionLost = errors.New("mysql: connection lost during a statement")
	ErrClosed         = errors.New("mysql: connection closed")
	// ErrNotARead: the target says the statement returns no rows. It did not run.
	ErrNotARead = errors.New("mysql: the statement returns no rows")
	// ErrStatement: nothing was sent.
	ErrStatement = errors.New("mysql: the statement was not sent")
)

const (
	maxErrorBytes = 32 << 10
	// housekeeping bounds what this package runs for itself around a statement.
	housekeeping = 5 * time.Second
	// cancelGrace is how long the target has to answer once it was asked to stop.
	cancelGrace = 3 * time.Second
)

// Config is where, and as whom. TLS verifies the server; without it nothing opens.
type Config struct {
	Address  string
	User     string
	Database string
	TLS      *tls.Config
	Dial     func(ctx context.Context, network, address string) (net.Conn, error)
	// FoundRows counts the rows an UPDATE found, and not those it changed, as some drivers want.
	FoundRows bool

	capabilities uint32
}

// link is one authenticated connection.
type link struct {
	conn   net.Conn
	in     *reader
	remote string
	inTx   bool
	auto   bool // each statement commits by itself
}

// Conn runs the statements of an operator on one connection. A second one, opened with it, only asks
// the target to stop a statement: MySQL takes that from a logged-in account alone, and the secret is
// not kept for later.
//
// One statement at a time: Execute is not to be called concurrently.
type Conn struct {
	*link
	stopper *link
	id      string
	version string
	// broken says the connection cannot be used again, whatever is done.
	broken bool

	closeOnce sync.Once
}

// Open connects, verifies the server, then authenticates. Nothing derived from password leaves before
// the server is proven. password stays the caller's to purge.
func Open(ctx context.Context, cfg Config, password []byte) (*Conn, error) {
	if cfg.Address == "" || cfg.User == "" || cfg.Database == "" || cfg.TLS == nil || cfg.Dial == nil || len(password) == 0 ||
		strings.ContainsRune(cfg.User, 0) || strings.ContainsRune(cfg.Database, 0) || strings.ContainsRune(string(password), 0) {
		return nil, ErrConfiguration
	}
	main, err := connect(ctx, cfg, password)
	if err != nil {
		return nil, err
	}
	c := &Conn{link: main}
	fail := func(err error) (*Conn, error) {
		c.hangUp()
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%w: %w", ErrUnreachable, ctx.Err())
		}
		return nil, err
	}
	cfg.Address = main.remote // the same server, whatever the name says now
	if c.stopper, err = connect(ctx, cfg, password); err != nil {
		return fail(err)
	}
	stop := context.AfterFunc(ctx, func() {
		_ = c.conn.SetDeadline(time.Unix(1, 0))
		_ = c.stopper.conn.SetDeadline(time.Unix(1, 0))
	})
	err = c.introduce()
	if !stop() || err != nil {
		return fail(err)
	}
	return c, nil
}

// introduce asks the proven server who it is, and keeps the second connection from being closed for
// saying nothing.
func (c *Conn) introduce() error {
	r, err := c.query("SELECT VERSION(), CONNECTION_ID()", Limits{Rows: 1, Bytes: 1 << 10, CellBytes: 256})
	if err != nil {
		return err
	}
	if len(r.Rows) != 1 || len(r.Rows[0]) != 2 || r.Rows[0][1].Text == "" || strings.Trim(r.Rows[0][1].Text, "0123456789") != "" {
		return ErrProtocol
	}
	c.version, c.id = r.Rows[0][0].Text, r.Rows[0][1].Text
	_, err = c.stopper.query("SET SESSION wait_timeout = 86400", Limits{Rows: 1, Bytes: 1, CellBytes: 1})
	return err
}

// connect opens one connection and logs in. A target that declines TLS is left there: there is no
// clear-text fallback.
func connect(ctx context.Context, cfg Config, password []byte) (*link, error) {
	raw, err := cfg.Dial(ctx, "tcp", cfg.Address)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	stop := context.AfterFunc(ctx, func() { _ = raw.SetDeadline(time.Unix(1, 0)) })
	l, err := login(ctx, raw, cfg, password)
	if !stop() || err != nil {
		_ = raw.Close()
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%w: %w", ErrUnreachable, ctx.Err())
		}
		return nil, err
	}
	return l, nil
}

func login(ctx context.Context, raw net.Conn, cfg Config, password []byte) (*link, error) {
	// The greeting is read alone: what follows it belongs to TLS, and to nobody who could have put it
	// there before the server was proven.
	var header [4]byte
	if _, err := io.ReadFull(raw, header[:]); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	size := int(header[0]) | int(header[1])<<8 | int(header[2])<<16
	if size > maxGreetingBytes || header[3] != 0 {
		return nil, ErrProtocol
	}
	body := make([]byte, size)
	if _, err := io.ReadFull(raw, body); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	hello, err := parseGreeting(body)
	if err != nil {
		return nil, err
	}
	cfg.capabilities = hello.capabilities
	if _, err := raw.Write(frame(1, opening(cfg))); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	conn := tls.Client(raw, cfg.TLS)
	if err := conn.HandshakeContext(ctx); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrTLSVerification, err)
	}
	l := &link{conn: conn, in: newReader(conn, 2), remote: raw.RemoteAddr().String()}
	return l, l.authenticate(cfg, hello, password)
}

func frame(sequence byte, body []byte) []byte {
	return append([]byte{byte(len(body)), byte(len(body) >> 8), byte(len(body) >> 16), sequence}, body...)
}

// write sends one packet, shorter than a chunk: a statement is bounded far below.
func (l *link) write(body []byte) error {
	if len(body) >= maxChunk {
		return ErrProtocol
	}
	packet := frame(l.in.sequence, body)
	l.in.sequence++
	_, err := l.conn.Write(packet)
	clear(packet)
	return err
}

func (l *link) command(kind byte, body string) error {
	l.in.sequence = 0
	return l.write(append([]byte{kind}, body...))
}

// ServerVersion is what the target says it is.
func (c *Conn) ServerVersion() string { return c.version }

// InTransaction says whether a transaction was open after the last statement.
func (c *Conn) InTransaction() bool { return c.inTx }

// Commits says whether each statement committed by itself after the last one.
func (c *Conn) Commits() bool { return c.auto }

// Broken says that the connection can no longer run anything.
func (c *Conn) Broken() bool { return c.broken }

func (c *Conn) hangUp() {
	c.broken = true
	c.closeOnce.Do(func() {
		_ = c.conn.Close()
		if c.stopper != nil {
			_ = c.stopper.conn.Close()
		}
	})
}

// Close leaves politely, within a second. An open transaction is rolled back by the target.
func (c *Conn) Close() {
	if !c.broken {
		for _, l := range []*link{c.link, c.stopper} {
			_ = l.conn.SetDeadline(time.Now().Add(time.Second))
			_ = l.command(commandQuit, "")
		}
	}
	c.hangUp()
}

// Reset undoes all a statement left: its transaction, variables, temporary tables, locks.
func (c *Conn) Reset() error {
	if c.broken {
		return ErrClosed
	}
	return c.aside(func() error {
		if err := c.command(commandReset, ""); err != nil {
			return err
		}
		body, err := c.in.packet()
		if err != nil {
			return err
		}
		if len(body) > 0 && body[0] == headError {
			return parseServerError(body)
		}
		return c.finished(body)
	})
}

// aside runs what is this package's own, within its own time. Whatever is not an answer of the target
// ends the connection.
func (c *Conn) aside(run func() error) error {
	_ = c.conn.SetDeadline(time.Now().Add(housekeeping))
	err := run()
	_ = c.conn.SetDeadline(time.Time{})
	var server *ServerError
	if err != nil && !errors.As(err, &server) {
		c.hangUp()
	}
	return err
}
