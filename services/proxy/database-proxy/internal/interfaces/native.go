package interfaces

import (
	"bufio"
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"log"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/openbastion/openbastion/pkg/pgclient/pgwire"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/application"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/domain"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/engine"
)

// NativeEngines are the ones whose native clients can be served (ADR-0139, ADR-0237 f to j).
var NativeEngines = []string{"postgresql", "mysql", "redis", "mongodb", "sqlserver"}

const (
	nativeClient       = "native" // as the audit names it
	nativeEntryTime    = 15 * time.Second
	nativeWriteTime    = time.Minute
	nativeGoodbyeTime  = 2 * time.Second
	maxNativeEntries   = 128 // connections that have not shown a ticket yet
	maxNativeEntriesBy = 16  // of them, those of one address
)

// PostgreSQLOpener opens PostgreSQL targets.
type PostgreSQLOpener interface {
	OpenNative(ctx context.Context, cred *proxycore.Credential, application string, parameters map[string]string) (*engine.NativePostgreSQL, error)
}

// NativeServer takes the database clients of people: psql, mysql, redis-cli, mongosh, sqlcmd, DBeaver, drivers
// (ADR-0139). Each engine has a listener of its own; what one address may hold open counts for all of
// them. It ends their TLS; what goes to the target goes over another connection, that the proxy opened
// itself.
type NativeServer struct {
	Pending   *domain.TicketStore
	Databases *Databases
	TLS       *tls.Config
	// EntryTime is what a client has to say who it is.
	EntryTime time.Duration

	cancels *domain.CancelRegistry
	mu      sync.Mutex
	entries map[netip.Addr]int
	total   int
	// The connections of MongoDB's clients, by address: those that showed a ticket, and those that watch.
	mongoClients, mongoWatches map[netip.Addr]int
}

func NewNativeServer(pending *domain.TicketStore, databases *Databases, certificate tls.Certificate) *NativeServer {
	return &NativeServer{Pending: pending, Databases: databases, TLS: &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{certificate}},
		EntryTime: nativeEntryTime, cancels: domain.NewCancelRegistry(), entries: map[netip.Addr]int{},
		mongoClients: map[netip.Addr]int{}, mongoWatches: map[netip.Addr]int{}}
}

// Serve accepts the clients of an engine until ctx ends.
func (s *NativeServer) Serve(ctx context.Context, protocol string, listener net.Listener) error {
	handle := map[string]nativeDoor{"postgresql": s.postgresql, "mysql": s.mysql, "redis": s.redis, "mongodb": s.mongodb, "sqlserver": s.sqlserver}[protocol]
	if handle == nil {
		return errors.New("no native client of " + protocol + " is served")
	}
	defer context.AfterFunc(ctx, func() { _ = listener.Close() })()
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			var temporary interface{ Timeout() bool }
			if errors.As(err, &temporary) && !errors.Is(err, net.ErrClosed) { // out of descriptors, say
				log.Printf("database-proxy: native clients: %v", err)
				time.Sleep(100 * time.Millisecond)
				continue
			}
			return err
		}
		go s.handle(ctx, conn, handle)
	}
}

// enter counts a connection that has not shown a ticket yet.
func (s *NativeServer) enter(from netip.Addr) (leave func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.total >= maxNativeEntries || s.entries[from] >= maxNativeEntriesBy {
		return nil, false
	}
	s.total++
	s.entries[from]++
	return sync.OnceFunc(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.total--
		if s.entries[from]--; s.entries[from] == 0 {
			delete(s.entries, from)
		}
	}), true
}

// nativeDoor serves one connection, whose deadline is what is left to say who it is. authenticated is to
// be called once it has.
type nativeDoor func(ctx context.Context, conn net.Conn, from netip.Addr, authenticated func())

func (s *NativeServer) handle(ctx context.Context, conn net.Conn, serve nativeDoor) {
	defer conn.Close()
	from, err := netip.ParseAddrPort(conn.RemoteAddr().String())
	if err != nil {
		return
	}
	address := from.Addr().Unmap()
	leave, ok := s.enter(address)
	if !ok {
		return
	}
	defer leave()
	_ = conn.SetDeadline(time.Now().Add(s.EntryTime))
	release := func() {}
	defer func() { release() }()
	serve(ctx, conn, address, func() {
		leave()
		release = s.Databases.Listener.Live.Hold() // until the client is told why it ended
		_ = conn.SetDeadline(time.Time{})
	})
}

func (s *NativeServer) postgresql(ctx context.Context, conn net.Conn, address netip.Addr, authenticated func()) {
	client, request := s.negotiate(ctx, conn, address)
	if client == nil {
		return
	}
	stream := &nativeStream{conn: client, in: bufio.NewReaderSize(client, 32<<10), out: bufio.NewWriterSize(client, 64<<10)}
	pending, err := s.authenticate(stream)
	if err != nil {
		if errors.Is(err, domain.ErrInvalidTicket) {
			log.Printf("database-proxy: a native client from %s showed no valid ticket", address)
			stream.end("28P01", noTicket)
		}
		return
	}
	authenticated()
	if err := s.serve(ctx, stream, request, pending, address); err != nil {
		log.Printf("database-proxy: native connection of session %s ended: %v", pending.SessionID, err)
		stream.end(application.NativeEnd(err))
	}
}

const noTicket = "the ticket is unknown, expired or already used: ask for a new one"

// negotiate reads what comes before the password. Everything but a request to cancel waits for TLS: a
// client that goes on in clear is told so, and never asked for its ticket.
func (s *NativeServer) negotiate(ctx context.Context, conn net.Conn, from netip.Addr) (*tls.Conn, pgwire.StartupRequest) {
	var none pgwire.StartupRequest
	var secured *tls.Conn
	current := conn
	refuse := func(code, message string) (*tls.Conn, pgwire.StartupRequest) {
		_ = pgwire.WriteErrorResponse(current, "FATAL", code, message)
		return nil, none
	}
	for range 3 { // at most: encryption by GSSAPI, then TLS, then the startup
		// It is read to its last byte and no further: what follows a request for TLS belongs to TLS, and
		// to nobody who could have put it there in clear.
		packet, err := pgwire.ReadStartupPacket(current)
		if err != nil {
			if errors.Is(err, pgwire.ErrUnsupportedProtocol) {
				return refuse("0A000", "only version 3.0 of the protocol is served")
			}
			return nil, none
		}
		switch packet.Kind {
		case pgwire.CancelRequest:
			// It says nothing back, whatever becomes of it: that is the protocol.
			_ = s.cancels.Cancel(domain.CancelKey{ProcessID: packet.CancelPID, SecretKey: packet.CancelSecret}, from)
			return nil, none
		case pgwire.GSSENCRequest:
			if secured != nil || pgwire.WriteSSLResponse(conn, false) != nil {
				return nil, none
			}
		case pgwire.SSLRequest:
			if secured != nil || pgwire.WriteSSLResponse(conn, true) != nil {
				return nil, none
			}
			secured = tls.Server(conn, s.TLS)
			if err := secured.HandshakeContext(ctx); err != nil {
				return nil, none
			}
			current = secured
		case pgwire.Startup:
			if secured == nil {
				return refuse("28000", "TLS is required: use sslmode=verify-full")
			}
			request, err := pgwire.ReadStartupRequest(packet.Parameters)
			if errors.Is(err, pgwire.ErrStartupParameter) {
				return refuse("0A000", "the bastion refuses this connection: "+err.Error())
			}
			if err != nil {
				return refuse("08P01", "malformed startup packet")
			}
			return secured, request
		}
	}
	return nil, none
}

// authenticate asks for the ticket, as a password, and spends it.
func (s *NativeServer) authenticate(stream *nativeStream) (domain.PendingSession, error) {
	if err := pgwire.WriteAuthenticationRequest(stream.out, pgwire.AuthenticationCleartextPassword, nil); err != nil {
		return domain.PendingSession{}, err
	}
	if err := stream.out.Flush(); err != nil {
		return domain.PendingSession{}, err
	}
	message, err := pgwire.ReadFrontendMessageWithin(stream.in, 1024)
	if err != nil {
		return domain.PendingSession{}, err // psql leaves here, asks for the password, and comes back
	}
	ticket, err := pgwire.ParsePasswordMessage(message)
	if err != nil {
		return domain.PendingSession{}, err
	}
	return s.Pending.ConsumeNative(string(ticket), "postgresql")
}

// serve runs one connection of a PostgreSQL client, from the credential to the end of what it opened.
func (s *NativeServer) serve(ctx context.Context, stream *nativeStream, request pgwire.StartupRequest, pending domain.PendingSession, from netip.Addr) error {
	matches := func(cred *proxycore.Credential) bool {
		return request.Matches(cmp.Or(cred.ClientUser, cred.TargetUser), cred.TargetDatabase)
	}
	return openNative(ctx, s.Databases, pending, matches, func(ctx context.Context, opener PostgreSQLOpener, cred *proxycore.Credential) (*engine.NativePostgreSQL, error) {
		return opener.OpenNative(ctx, cred, request.ApplicationName, request.Parameters)
	}, func(ctx context.Context, target *engine.NativePostgreSQL) error {
		interrupt := &application.Interrupt{}
		key, forget, err := s.cancels.Register(from, interrupt.Stop)
		if err != nil {
			return err
		}
		defer forget()
		if err := stream.ready(target, key); err != nil {
			return context.Cause(ctx)
		}
		return s.Databases.Workbench.ServeNative(ctx, stream, target, pending.SessionID, interrupt)
	})
}

// openNative opens the target of a ticket, for a client that named the account's own identity, and has
// serve run the connection. O is what the engine must be, T what it opens.
func openNative[O any, T interface{ Close() }](ctx context.Context, d *Databases, pending domain.PendingSession, matches func(*proxycore.Credential) bool,
	open func(context.Context, O, *proxycore.Credential) (T, error), serve func(context.Context, T) error) error {
	meta := proxycore.SessionMetadata{SessionID: pending.SessionID, ActorID: pending.ActorID, Site: pending.Site, ScopeToken: string(pending.ScopeToken), ExpiresAt: pending.ExpiresAt}
	return d.Listener.ServeRecorded(ctx, meta, func(ctx context.Context, cred *proxycore.Credential) error {
		if !matches(cred) {
			_ = d.Audit.AuditIdentityRefused(context.WithoutCancel(ctx), pending.SessionID)
			return errNativeIdentity
		}
		ctx, leave, err := d.enter(ctx, pending, cred)
		if err != nil {
			return err
		}
		defer leave()
		opener, ok := d.Engines[pending.Protocol].(O)
		if !ok {
			return &proxycore.ScreenFailure{Code: engine.CodeConfiguration, Err: errors.New("no such engine")}
		}
		mode := cred.DatabaseMode
		target, err := open(ctx, opener, cred)
		cred.Purge() // the target has taken it, or never will
		if err != nil {
			return d.notOpened(ctx, pending.SessionID, err)
		}
		defer target.Close()
		if err := d.Audit.AuditOpened(ctx, pending.SessionID, pending.Protocol, mode, nativeClient); err != nil {
			return &proxycore.ScreenFailure{Code: codeAuditUnavailable, Err: err}
		}
		d.Workbench.Budgets.Open(pending.SessionID, pending.ExpiresAt)
		err = serve(ctx, target)
		if errors.Is(err, proxycore.ErrRecordingUnavailable) {
			d.cut(pending.SessionID, proxycore.ErrRecordingUnavailable)
		}
		return err
	})
}

// errNativeIdentity does not say which of the two is wrong, nor what is right.
var errNativeIdentity = &proxycore.ScreenFailure{Code: application.EndIdentity, Err: errors.New("the client asked for another role or database than the account's")}

// nativeStream is an authenticated client.
type nativeStream struct {
	conn net.Conn
	in   *bufio.Reader
	out  *bufio.Writer
}

func (s *nativeStream) Read() (pgwire.FrontendMessage, error) {
	return pgwire.ReadFrontendMessageWithin(s.in, application.NativeMessageBytes)
}

func (s *nativeStream) Write(messages []byte) error {
	_ = s.conn.SetWriteDeadline(time.Now().Add(nativeWriteTime))
	_, err := s.out.Write(messages)
	return err
}

func (s *nativeStream) Flush() error {
	_ = s.conn.SetWriteDeadline(time.Now().Add(nativeWriteTime))
	return s.out.Flush()
}

// ready is what a client waits for before its first statement. The target's own process and key are not
// in it.
func (s *nativeStream) ready(target *engine.NativePostgreSQL, key domain.CancelKey) error {
	if err := pgwire.WriteAuthenticationRequest(s.out, pgwire.AuthenticationOK, nil); err != nil {
		return err
	}
	if err := s.Write(target.TakeReports()); err != nil {
		return err
	}
	if err := pgwire.WriteBackendKeyData(s.out, key.ProcessID, key.SecretKey); err != nil {
		return err
	}
	if err := pgwire.WriteReadyForQuery(s.out, target.Status()); err != nil {
		return err
	}
	return s.Flush()
}

// end says why the connection ends, to a client that still listens.
func (s *nativeStream) end(code, message string) {
	_ = s.conn.SetWriteDeadline(time.Now().Add(nativeGoodbyeTime))
	if pgwire.WriteErrorResponse(s.out, "FATAL", code, message) == nil {
		_ = s.out.Flush()
	}
}
