package interfaces

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net"
	"net/netip"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/application"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/engine"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/tdsclient"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/tdswire"
)

// SQLServerOpener opens SQL Server targets.
type SQLServerOpener interface {
	OpenNative(ctx context.Context, cred *proxycore.Credential, language string, bare bool) (*engine.NativeSQLServer, error)
}

// sqlserver serves one client of SQL Server: sqlcmd, a driver.
func (s *NativeServer) sqlserver(ctx context.Context, conn net.Conn, address netip.Addr, authenticated func()) {
	stream, login := s.sqlserverLogin(ctx, conn)
	if stream == nil {
		return
	}
	pending, err := s.Pending.ConsumeNative(login.Ticket, "sqlserver")
	login.Ticket = ""
	if err != nil {
		log.Printf("database-proxy: a native client from %s showed no valid ticket", address)
		stream.end(tdswire.NumberLogin, noTicket)
		return
	}
	authenticated()
	matches := func(cred *proxycore.Credential) bool {
		return login.User == cred.TargetUser && (login.Database == "" || login.Database == cred.TargetDatabase)
	}
	err = openNative(ctx, s.Databases, pending, matches, func(ctx context.Context, opener SQLServerOpener, cred *proxycore.Credential) (*engine.NativeSQLServer, error) {
		return opener.OpenNative(ctx, cred, login.Language, login.Bare)
	}, func(ctx context.Context, target *engine.NativeSQLServer) error {
		greeting, final := target.Greeting(login.Version)
		stream.within(nativeWriteTime)
		if stream.Welcome(login, greeting, final) != nil {
			return context.Cause(ctx)
		}
		return s.Databases.Workbench.ServeNativeSQLServer(ctx, stream, target, pending.SessionID)
	})
	if err != nil {
		log.Printf("database-proxy: native connection of session %s ended: %v", pending.SessionID, err)
		_, message := application.NativeEnd(err)
		stream.end(tdswire.NumberBastion, message)
	}
}

// sqlserverStream is a client of SQL Server.
type sqlserverStream struct {
	tdswire.Stream
	conn net.Conn
}

// tlsRecord is how a connection that starts by TLS begins: TDS 8.0, which clients call strict.
const tlsRecord = 0x16

// sqlserverLogin reads up to the ticket. A client that goes on in clear is not asked for it.
func (s *NativeServer) sqlserverLogin(ctx context.Context, conn net.Conn) (stream *sqlserverStream, login tdswire.Login) {
	// Read to its last byte and no further: what follows belongs to TLS, and to nobody who could have put
	// it there in clear.
	var first [1]byte
	if _, err := io.ReadFull(conn, first[:]); err != nil {
		return nil, login
	}
	begun := io.MultiReader(bytes.NewReader(first[:]), conn)
	config := s.TLS.Clone()
	strict := first[0] == tlsRecord
	var client *tls.Conn
	if strict {
		config.NextProtos = []string{"tds/8.0"}
		client = tls.Server(&prefixed{Conn: conn, in: begun}, config)
		if client.HandshakeContext(ctx) != nil {
			return nil, login
		}
		if sqlserverPrelogin(client, client, true) != nil {
			return nil, login
		}
	} else {
		if sqlserverPrelogin(begun, conn, false) != nil {
			return nil, login
		}
		// The handshake goes in packets, and nothing after it: TLS 1.3 has more to say then.
		config.MaxVersion = tls.VersionTLS12
		through := &tdsclient.Tunnel{Conn: conn}
		client = tls.Server(through, config)
		if client.HandshakeContext(ctx) != nil {
			return nil, login
		}
		through.Open()
	}
	stream = &sqlserverStream{Stream: tdswire.Stream{In: bufio.NewReaderSize(client, 32<<10), Out: client}, conn: client}
	login, err := stream.ReadLogin(strict)
	var refused *tdswire.Error
	if errors.As(err, &refused) {
		stream.end(refused.Number, refused.Message)
	}
	if err != nil {
		return nil, tdswire.Login{}
	}
	return stream, login
}

func sqlserverPrelogin(in io.Reader, out io.Writer, secured bool) error {
	answer, err := tdswire.ReadPrelogin(in, secured)
	if err != nil {
		return err
	}
	_, err = out.Write(answer)
	return err
}

// prefixed is a connection of which the first byte was read already.
type prefixed struct {
	net.Conn
	in io.Reader
}

func (p *prefixed) Read(b []byte) (int, error) { return p.in.Read(b) }

func (s *sqlserverStream) within(d time.Duration) { _ = s.conn.SetWriteDeadline(time.Now().Add(d)) }

func (s *sqlserverStream) Read() (*tdswire.Message, error) {
	return s.Stream.Read(application.NativeMessageBytes)
}

func (s *sqlserverStream) Write(tokens []byte, last bool) error {
	s.within(nativeWriteTime)
	return s.Stream.Write(tokens, last)
}

// end says why the connection ends, to a client that still listens.
func (s *sqlserverStream) end(number int32, message string) {
	s.within(nativeGoodbyeTime)
	e := &tdswire.Error{Number: number, Message: message, Fatal: true}
	_ = s.Stream.Write(append(e.Token(), tdswire.Done(tdswire.KindBatch, true)...), true)
}

var _ application.NativeSQLServerStream = (*sqlserverStream)(nil)
