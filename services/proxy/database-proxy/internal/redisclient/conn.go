// Package redisclient is the Database Proxy's own side of a Redis or Valkey target (ADR-0237): over TLS
// to the pinned server, it sends one command at a time and keeps a bounded part of what comes back.
//
// It reads no environment variable and no file, follows no redirection and never sends a command
// twice: everything it does is in its Config.
package redisclient

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/celltext"
)

var (
	ErrUnreachable     = errors.New("redis: target unreachable")
	ErrTLSRequired     = errors.New("redis: the target does not speak TLS")
	ErrTLSVerification = errors.New("redis: target TLS verification failed")
	// ErrAuthMethod: the target wants a certificate of its clients (tls-auth-clients).
	ErrAuthMethod    = errors.New("redis: the target wants a client certificate")
	ErrAuthFailed    = errors.New("redis: the target refused the account")
	ErrProtocol      = errors.New("redis: the target broke the protocol")
	ErrConfiguration = errors.New("redis: incomplete target configuration")
	// ErrConnectionLost: the connection ended before the target answered. The command may have run.
	ErrConnectionLost = errors.New("redis: connection lost during a command")
	ErrClosed         = errors.New("redis: connection closed")
	// ErrNotSent: nothing was sent.
	ErrNotSent = errors.New("redis: the command was not sent")

	errRead  = errors.New("redis: reading the target")
	errWrite = errors.New("redis: writing to the target")
)

// ServerError is what the target said of a command it refused. Its text may quote data: only the code
// is in Error.
type ServerError struct {
	Code    string
	Message string
}

func (e *ServerError) Error() string { return "redis: the target answered " + e.Code }

const maxMessageBytes = 32 << 10

// NewServerError reads the line of an error: a word in capitals, then the message.
func NewServerError(line string) *ServerError {
	code, _, _ := strings.Cut(line, " ")
	if code == "" || len(code) > 32 || strings.Trim(code, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" {
		code = "ERR"
	}
	return &ServerError{Code: code, Message: celltext.Cut(line, maxMessageBytes)}
}

// Config is where, and as whom. TLS verifies the server; without it nothing opens.
type Config struct {
	Address  string
	User     string
	Database int
	TLS      *tls.Config
	Dial     func(ctx context.Context, network, address string) (net.Conn, error)
}

// Conn runs one command at a time: Do is not to be called concurrently.
type Conn struct {
	conn    net.Conn
	in      *reader
	version string
	broken  bool

	closeOnce sync.Once
}

// Open connects, verifies the server, then authenticates. Nothing derived from password leaves before
// the server is proven. password stays the caller's to purge.
func Open(ctx context.Context, cfg Config, password []byte) (*Conn, error) {
	if cfg.Address == "" || cfg.User == "" || cfg.Database < 0 || cfg.TLS == nil || cfg.Dial == nil || len(password) == 0 {
		return nil, ErrConfiguration
	}
	raw, err := cfg.Dial(ctx, "tcp", cfg.Address)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	conn := tls.Client(raw, cfg.TLS)
	c := &Conn{conn: conn, in: newReader(conn)}
	stop := context.AfterFunc(ctx, func() { _ = raw.SetDeadline(time.Unix(1, 0)) })
	err = c.login(ctx, conn, cfg, password)
	if !stop() || err != nil {
		c.Close()
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%w: %w", ErrUnreachable, ctx.Err())
		}
		return nil, err
	}
	return c, nil
}

func (c *Conn) login(ctx context.Context, conn *tls.Conn, cfg Config, password []byte) error {
	if err := conn.HandshakeContext(ctx); err != nil {
		var clear tls.RecordHeaderError
		if errors.As(err, &clear) {
			return ErrTLSRequired
		}
		if wantsCertificate(err) {
			return ErrAuthMethod
		}
		return fmt.Errorf("%w: %w", ErrTLSVerification, err)
	}
	refusal := func(err error) error {
		if errors.Is(err, errWrite) { // it had left already: what it said is still there to read, and comes first
			_, said := c.in.reply(Limits{Values: 1, Bytes: 1, CellBytes: 1})
			err = errors.Join(said, err)
		}
		if wantsCertificate(err) {
			return ErrAuthMethod
		}
		if errors.Is(err, errRead) {
			return fmt.Errorf("%w: %w", ErrUnreachable, err)
		}
		return err
	}
	own := Limits{Values: 64, Bytes: 64 << 10, CellBytes: 256}
	r, err := c.exchange([][]byte{[]byte("AUTH"), []byte(cfg.User), password}, own)
	if err != nil {
		return refusal(err)
	}
	if r.Kind != Status || r.Text != "OK" {
		if r.Kind == Error {
			return fmt.Errorf("%w: %w", ErrAuthFailed, NewServerError(r.Text))
		}
		return ErrProtocol
	}
	if cfg.Database != 0 { // an account that only reads may not have the right to choose
		if r, err = c.exchange([][]byte{[]byte("SELECT"), []byte(strconv.Itoa(cfg.Database))}, own); err != nil {
			return refusal(err)
		}
		if r.Kind == Error {
			return NewServerError(r.Text)
		}
	}
	// HELLO without a version changes nothing, and every account may ask it.
	if r, err = c.exchange([][]byte{[]byte("HELLO")}, own); err != nil {
		return refusal(err)
	}
	if r.Kind == Error {
		return NewServerError(r.Text)
	}
	said := map[string]string{}
	for i := 0; i+1 < len(r.Items); i += 2 {
		said[r.Items[i].Text] = r.Items[i+1].Text
	}
	if said["version"] == "" || said["proto"] != "2" {
		return ErrProtocol
	}
	c.version = celltext.Cut(strings.TrimSpace(said["server"]+" "+said["version"]), 128)
	return nil
}

// wantsCertificate says whether the target left because its clients must have a certificate. TLS 1.3
// says it at the first read, once the client believes it is in.
func wantsCertificate(err error) bool {
	var alert *net.OpError
	return errors.As(err, &alert) && alert.Op == "remote error" &&
		(strings.Contains(alert.Error(), "certificate") || strings.Contains(alert.Error(), "handshake failure"))
}

// exchange sends a command and reads its reply.
func (c *Conn) exchange(args [][]byte, limits Limits) (*Reply, error) {
	if err := c.send(args); err != nil {
		return nil, err
	}
	return c.in.reply(limits)
}

func (c *Conn) send(args [][]byte) error {
	length := 16
	for _, arg := range args {
		length += len(arg) + 16
	}
	command := bytes.NewBuffer(make([]byte, 0, length)) // never grown: no copy of a secret stays behind
	fmt.Fprintf(command, "*%d\r\n", len(args))
	for _, arg := range args {
		fmt.Fprintf(command, "$%d\r\n", len(arg))
		command.Write(arg)
		command.WriteString("\r\n")
	}
	_, err := c.conn.Write(command.Bytes())
	clear(command.Bytes())
	if err != nil {
		return fmt.Errorf("%w: %w: %w", errRead, errWrite, err)
	}
	return nil
}

// Do sends one command, once. An error of the target is a *ServerError. The target has no way to stop
// a command: when ctx ends first, the connection is closed, and the command may have run.
func (c *Conn) Do(ctx context.Context, args [][]byte, limits Limits) (r *Reply, err error) {
	if err = c.once(ctx, args, func() (err error) { r, err = c.in.reply(limits); return err }); err != nil {
		return nil, err
	}
	if r.Kind == Error {
		return nil, NewServerError(r.Text)
	}
	return r, nil
}

// once sends one command, and has read take its reply. Whatever ends it early ends the connection.
func (c *Conn) once(ctx context.Context, args [][]byte, read func() error) error {
	if c.broken {
		return ErrClosed
	}
	if ctx.Err() != nil || len(args) == 0 {
		return ErrNotSent
	}
	if c.in.in.Buffered() > 0 { // more than one reply came: the next would be taken for another's
		c.Close()
		return ErrClosed
	}
	late := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = c.conn.SetDeadline(time.Unix(1, 0))
		close(late)
	})
	err := c.send(args)
	if err == nil {
		err = read()
	}
	if !stop() {
		<-late
		_ = c.conn.SetDeadline(time.Time{})
	}
	if err != nil {
		c.Close()
		return fmt.Errorf("%w: %w", ErrConnectionLost, err)
	}
	return nil
}

// ServerVersion is what the target says it is. Valkey 7 says it is Redis.
func (c *Conn) ServerVersion() string { return c.version }

// Broken says that the connection can no longer run anything.
func (c *Conn) Broken() bool { return c.broken }

// Close leaves. The target forgets a transaction that was not executed.
func (c *Conn) Close() {
	c.broken = true
	c.closeOnce.Do(func() {
		_ = c.conn.SetDeadline(time.Now().Add(time.Second))
		_ = c.conn.Close()
	})
}
