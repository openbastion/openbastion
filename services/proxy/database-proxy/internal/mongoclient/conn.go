// Package mongoclient is the Database Proxy's own side of a MongoDB target (ADR-0237): over TLS to the
// pinned server, it sends one command at a time and keeps a bounded part of what comes back.
//
// It reads no environment variable and no file, connects to no other member the target announces and
// never sends a command twice: everything it does is in its Config. Of the official driver it only
// takes the package that reads and writes documents.
package mongoclient

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/celltext"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/pgwire/scram"
)

var (
	ErrUnreachable     = errors.New("mongodb: target unreachable")
	ErrTLSRequired     = errors.New("mongodb: the target does not speak TLS")
	ErrTLSVerification = errors.New("mongodb: target TLS verification failed")
	// ErrAuthMethod: the target wants a certificate of its clients, or knows the account by another
	// mechanism than SCRAM-SHA-256.
	ErrAuthMethod    = errors.New("mongodb: the target wants another authentication")
	ErrAuthFailed    = errors.New("mongodb: the target refused the account")
	ErrProtocol      = errors.New("mongodb: the target broke the protocol")
	ErrConfiguration = errors.New("mongodb: incomplete target configuration")
	// ErrConnectionLost: the connection ended before the target answered. The command may have run.
	ErrConnectionLost = errors.New("mongodb: connection lost during a command")
	ErrClosed         = errors.New("mongodb: connection closed")
	// ErrNotSent: nothing was sent.
	ErrNotSent = errors.New("mongodb: the command was not sent")

	errRead  = errors.New("mongodb: reading the target")
	errWrite = errors.New("mongodb: writing to the target")
)

// ServerError is what the target said of a command it refused. Its text may quote data: only the code
// is in Error.
type ServerError struct {
	Code    string
	Message string
}

func (e *ServerError) Error() string { return "mongodb: the target answered " + e.Code }

const (
	maxMessageBytes = 32 << 10
	// authDatabase is where the accounts are known.
	authDatabase = "admin"
	mechanism    = "SCRAM-SHA-256"

	codeAuthenticationFailed = 18
	codeMechanismUnavailable = 334
)

// Config is where, and as whom. TLS verifies the server; without it nothing opens.
type Config struct {
	Address  string
	User     string
	Database string
	TLS      *tls.Config
	Dial     func(ctx context.Context, network, address string) (net.Conn, error)
}

// Conn runs one command at a time: Do is not to be called concurrently.
type Conn struct {
	conn     net.Conn
	in       *reader
	request  int32
	database string
	version  string
	// member: the target is one of a replica set, which reads from a secondary only when it is told so.
	member bool
	// asked: the target asked for a certificate of its client, which has none.
	asked  bool
	broken bool

	closeOnce sync.Once
}

// Open connects, verifies the server, then authenticates. Nothing derived from password leaves before
// the server is proven. password stays the caller's to purge.
func Open(ctx context.Context, cfg Config, password []byte) (*Conn, error) {
	if cfg.Address == "" || cfg.User == "" || cfg.Database == "" || cfg.TLS == nil || cfg.Dial == nil || len(password) == 0 {
		return nil, ErrConfiguration
	}
	raw, err := cfg.Dial(ctx, "tcp", cfg.Address)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	c := &Conn{database: cfg.Database}
	verified := cfg.TLS.Clone()
	verified.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
		c.asked = true
		return &tls.Certificate{}, nil // none
	}
	conn := tls.Client(raw, verified)
	c.conn, c.in = conn, newReader(conn)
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
		switch {
		case c.wantsCertificate(err):
			return ErrAuthMethod
		// A server without TLS leaves at the first message it cannot read.
		case errors.As(err, &clear), errors.Is(err, io.EOF), errors.Is(err, syscall.ECONNRESET):
			return ErrTLSRequired
		}
		return fmt.Errorf("%w: %w", ErrTLSVerification, err)
	}
	hello, err := c.own(bson.D{{Key: "hello", Value: 1}, {Key: "saslSupportedMechs", Value: authDatabase + "." + cfg.User},
		{Key: "client", Value: bson.D{{Key: "application", Value: bson.D{{Key: "name", Value: "openbastion"}}},
			{Key: "driver", Value: bson.D{{Key: "name", Value: "openbastion"}, {Key: "version", Value: "1"}}},
			{Key: "os", Value: bson.D{{Key: "type", Value: "linux"}}}}}})
	if err != nil {
		if c.wantsCertificate(err) {
			return ErrAuthMethod
		}
		return err
	}
	if _, isMember := hello.Lookup("setName").StringValueOK(); isMember {
		c.member = true
	}
	// An account the target does not know has no list: the refusal then comes from the exchange.
	if known, ok := hello.Lookup("saslSupportedMechs").ArrayOK(); ok {
		values, err := known.Values()
		if err != nil {
			return ErrProtocol
		}
		if !slices.ContainsFunc(values, func(v bson.RawValue) bool { s, _ := v.StringValueOK(); return s == mechanism }) {
			return ErrAuthMethod
		}
	}
	if err := c.authenticate(cfg.User, password); err != nil {
		return err
	}
	info, err := c.own(bson.D{{Key: "buildInfo", Value: 1}})
	if err != nil {
		return err
	}
	version, ok := info.Lookup("version").StringValueOK()
	if !ok || version == "" {
		return ErrProtocol
	}
	c.version = "MongoDB " + celltext.Cut(version, 64)
	return nil
}

func (c *Conn) authenticate(user string, password []byte) error {
	client, err := scram.NewClient(user, password)
	if err != nil {
		return err
	}
	defer client.Purge()
	first, err := client.Start()
	if err != nil {
		return fmt.Errorf("%w: %w", ErrConfiguration, err)
	}
	refusal := func(err error) error {
		var server *ServerError
		if errors.As(err, &server) {
			if server.Code == strconv.Itoa(codeMechanismUnavailable) {
				return ErrAuthMethod
			}
			if server.Code == strconv.Itoa(codeAuthenticationFailed) {
				return fmt.Errorf("%w: %w", ErrAuthFailed, err)
			}
		}
		return err
	}
	step := func(command bson.D) (id bson.RawValue, said string, done bool, err error) {
		r, err := c.own(command)
		if err != nil {
			return id, "", false, refusal(err)
		}
		id = r.Lookup("conversationId")
		_, payload, okPayload := r.Lookup("payload").BinaryOK()
		done, okDone := r.Lookup("done").BooleanOK()
		if id.IsZero() || !okPayload || !okDone {
			return id, "", false, ErrProtocol
		}
		return id, string(payload), done, nil
	}
	id, said, done, err := step(bson.D{{Key: "saslStart", Value: 1}, {Key: "mechanism", Value: mechanism}, {Key: "payload", Value: []byte(first)},
		{Key: "options", Value: bson.D{{Key: "skipEmptyExchange", Value: true}}}})
	if err != nil {
		return err
	}
	if done {
		return ErrProtocol // it proved nothing yet
	}
	proof, err := client.Continue(said)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrProtocol, err)
	}
	next := func(payload string) bson.D {
		return bson.D{{Key: "saslContinue", Value: 1}, {Key: "conversationId", Value: id}, {Key: "payload", Value: []byte(payload)}}
	}
	if _, said, done, err = step(next(proof)); err != nil {
		return err
	}
	if err := client.VerifyServerFinal(said); err != nil {
		return fmt.Errorf("%w: %w", ErrProtocol, err)
	}
	if !done {
		if _, _, done, err = step(next("")); err != nil {
			return err
		}
	}
	if !done {
		return ErrProtocol
	}
	return nil
}

// own runs a command of the client itself, on the database of the accounts, whose reply is short.
func (c *Conn) own(command bson.D) (bson.Raw, error) {
	err := c.write(append(command, bson.E{Key: "$db", Value: authDatabase}))
	var reply bson.Raw
	if err == nil || errors.Is(err, errWrite) { // it had left already: what it said is still there to read, and comes first
		var said error
		reply, said = c.in.short(c.request)
		err = errors.Join(said, err)
	}
	if err != nil {
		if errors.Is(err, errRead) {
			return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
		}
		return nil, err
	}
	if ok, known := reply.Lookup("ok").AsFloat64OK(); !known {
		return nil, ErrProtocol
	} else if ok != 1 {
		code, _ := reply.Lookup("code").AsInt64OK()
		message, _ := reply.Lookup("errmsg").StringValueOK()
		return nil, &ServerError{Code: strconv.FormatInt(code, 10), Message: celltext.Cut(message, maxMessageBytes)}
	}
	return reply, nil
}

// wantsCertificate says whether the target left because its clients must have a certificate. It closes
// without a word at the first message, once it has asked for one; TLS 1.3 lets the client believe it is
// in until then.
func (c *Conn) wantsCertificate(err error) bool {
	var alert *net.OpError
	return c.asked && (errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) || (errors.As(err, &alert) && alert.Op == "remote error"))
}

// Do sends one command, once, on the database of the account. An error of the target is a *ServerError.
// When ctx ends first the connection is closed, which the target takes for a request to stop, and the
// command may have run. A cursor the reply leaves open is closed: no more is read.
func (c *Conn) Do(ctx context.Context, command bson.D, limits Limits) (*Reply, error) {
	r, err := c.do(ctx, command, func(request int32) (*Reply, error) { return c.in.reply(request, limits) })
	if err != nil {
		return nil, err
	}
	if r.cursor != 0 {
		c.leave(r.collection, r.cursor)
	}
	if r.failed {
		return nil, &ServerError{Code: r.code, Message: r.message}
	}
	return r, nil
}

// do sends one command, and has read take its answer.
func (c *Conn) do(ctx context.Context, command bson.D, read func(request int32) (*Reply, error)) (*Reply, error) {
	if c.broken {
		return nil, ErrClosed
	}
	if ctx.Err() != nil || len(command) == 0 {
		return nil, ErrNotSent
	}
	if c.in.in.Buffered() > 0 { // more than one reply came: the next would be taken for another's
		c.Close()
		return nil, ErrClosed
	}
	late := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = c.conn.SetDeadline(time.Unix(1, 0))
		close(late)
	})
	r, err := c.exchange(command, read)
	if !stop() {
		<-late
		_ = c.conn.SetDeadline(time.Time{})
	}
	if errors.Is(err, errDocument) {
		return nil, ErrNotSent
	}
	if err != nil {
		c.Close()
		return nil, fmt.Errorf("%w: %w", ErrConnectionLost, err)
	}
	return r, nil
}

func (c *Conn) exchange(command bson.D, read func(request int32) (*Reply, error)) (*Reply, error) {
	command = append(slices.Clone(command), bson.E{Key: "$db", Value: c.database})
	if c.member {
		command = append(command, bson.E{Key: "$readPreference", Value: bson.D{{Key: "mode", Value: "primaryPreferred"}}})
	}
	if err := c.write(command); err != nil {
		return nil, err
	}
	return read(c.request)
}

const leaveTimeout = 5 * time.Second

// leave closes cursors of one collection. A connection that cannot say it did is closed, and its cursors with it.
func (c *Conn) leave(namespace string, cursors ...int64) {
	collection, ok := strings.CutPrefix(namespace, c.database+".")
	if ok {
		_ = c.conn.SetDeadline(time.Now().Add(leaveTimeout))
		r, err := c.exchange(bson.D{{Key: "killCursors", Value: collection}, {Key: "cursors", Value: cursors}}, func(request int32) (*Reply, error) {
			return c.in.reply(request, Limits{CellBytes: 1024, Bytes: 1024, Rows: 1})
		})
		_ = c.conn.SetDeadline(time.Time{})
		ok = err == nil && !r.failed
	}
	if !ok {
		c.Close()
	}
}

// ServerVersion is what the target says it is.
func (c *Conn) ServerVersion() string { return c.version }

// Broken says that the connection can no longer run anything.
func (c *Conn) Broken() bool { return c.broken }

// Close leaves. The target stops what still runs for this connection.
func (c *Conn) Close() {
	c.broken = true
	c.closeOnce.Do(func() {
		_ = c.conn.SetDeadline(time.Now().Add(time.Second))
		_ = c.conn.Close()
	})
}
