package interfaces

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"log"
	"math/rand/v2"
	"net"
	"net/netip"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/application"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/engine"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/mongowire"
)

const (
	maxMongoGreetingBytes = 16 << 10
	// maxMongoGreetings is what a client may say before its ticket: a driver that watches asks twice a
	// second at most.
	maxMongoGreetings = 64
	// maxMongoWatches is how many connections of an address may watch, for each that showed a ticket.
	maxMongoWatches = 4
)

// MongoDBOpener opens MongoDB targets.
type MongoDBOpener interface {
	OpenNative(ctx context.Context, cred *proxycore.Credential) (*engine.NativeMongoDB, error)
}

// mongodb serves one connection of a MongoDB client: mongosh, a driver. TLS comes first, as the protocol
// has no other way: what is said in clear is not a handshake, and is answered nothing.
//
// A driver opens a second connection, on which it only ever asks what the server is, and gives up all the
// others when it loses that one. It shows no ticket there: it is let watch as long as its address has a
// connection that did.
func (s *NativeServer) mongodb(ctx context.Context, conn net.Conn, address netip.Addr, authenticated func()) {
	client := tls.Server(conn, s.TLS)
	if client.HandshakeContext(ctx) != nil {
		return
	}
	stream := &mongoStream{conn: client, in: bufio.NewReaderSize(client, 32<<10), number: rand.Int32()}
	login := stream.greet(func() bool { // its time to say who it is has passed
		unwatch, ok := s.watch(address)
		if !ok {
			return false
		}
		defer unwatch()
		authenticated()
		stream.watch(s.EntryTime, func() bool { return s.watched(address) })
		return true
	})
	if login == nil {
		return
	}
	user, ticket, ok := mongowire.Login(login)
	if !ok {
		stream.refuse(login, 334, "MechanismUnavailable", "the ticket is taken by the mechanism PLAIN: add authMechanism=PLAIN to the address")
		return
	}
	pending, err := s.Pending.ConsumeNative(ticket, "mongodb")
	if err != nil {
		log.Printf("database-proxy: a native client from %s showed no valid ticket", address)
		stream.refuse(login, 18, "AuthenticationFailed", noTicket)
		return
	}
	authenticated()
	defer s.mongoClient(address)()
	matches := func(cred *proxycore.Credential) bool { return cred.TargetUser == user }
	welcomed := false
	err = openNative(ctx, s.Databases, pending, matches, func(ctx context.Context, opener MongoDBOpener, cred *proxycore.Credential) (*engine.NativeMongoDB, error) {
		return opener.OpenNative(ctx, cred)
	}, func(ctx context.Context, target *engine.NativeMongoDB) error {
		welcomed = true
		if stream.Answer(login, mongowire.Welcome()) != nil {
			return context.Cause(ctx)
		}
		return s.Databases.Workbench.ServeNativeMongoDB(ctx, stream, target, pending.SessionID)
	})
	if err != nil {
		log.Printf("database-proxy: native connection of session %s ended: %v", pending.SessionID, err)
		if !welcomed { // from there on, who served the connection said it
			_, message := application.NativeEnd(err)
			_ = stream.refuse(login, 18, "AuthenticationFailed", message)
		}
	}
}

// mongoClient counts a connection that showed a ticket, until what it gives is called.
func (s *NativeServer) mongoClient(from netip.Addr) (left func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mongoClients[from]++
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.mongoClients[from]--; s.mongoClients[from] == 0 {
			delete(s.mongoClients, from)
		}
	}
}

func (s *NativeServer) watched(from netip.Addr) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mongoClients[from] > 0
}

// watch counts a connection that shows no ticket, beside those that did.
func (s *NativeServer) watch(from netip.Addr) (left func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mongoWatches[from] >= maxMongoWatches*s.mongoClients[from] {
		return nil, false
	}
	s.mongoWatches[from]++
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.mongoWatches[from]--; s.mongoWatches[from] == 0 {
			delete(s.mongoWatches, from)
		}
	}, true
}

// mongoStream is a MongoDB client.
type mongoStream struct {
	conn   net.Conn
	in     *bufio.Reader
	number int32
}

// greet answers what a client asks before its ticket, and gives the command that shows it. late is called
// once the time for it has passed: what it says is whether it took the connection over.
func (s *mongoStream) greet(late func() bool) *mongowire.Command {
	for range maxMongoGreetings {
		if _, err := s.in.Peek(1); isTimeout(err) {
			late()
			return nil
		}
		command, err := mongowire.Read(s.in, maxMongoGreetingBytes)
		switch {
		case err != nil:
			return nil
		case command.Name == "saslStart":
			return command
		case mongowire.IsHello(command.Name):
			if s.Answer(command, s.Hello()) != nil {
				return nil
			}
		default:
			if s.refuse(command, 13, "Unauthorized", "this command needs a ticket first") != nil {
				return nil
			}
		}
	}
	return nil
}

// watch answers a client that asks what the server is, and nothing else, while goes says so.
func (s *mongoStream) watch(every time.Duration, goes func() bool) {
	for {
		_ = s.conn.SetDeadline(time.Now().Add(every))
		if _, err := s.in.Peek(1); isTimeout(err) && goes() {
			continue
		}
		_ = s.conn.SetDeadline(time.Now().Add(every))
		command, err := mongowire.Read(s.in, maxMongoGreetingBytes)
		if err != nil || !mongowire.IsHello(command.Name) || !goes() || s.Answer(command, s.Hello()) != nil {
			return
		}
	}
}

func isTimeout(err error) bool {
	var timeout net.Error
	return errors.As(err, &timeout) && timeout.Timeout()
}

func (s *mongoStream) Read() (*mongowire.Command, error) {
	return mongowire.Read(s.in, application.NativeMessageBytes)
}

func (s *mongoStream) Hello() []byte { return mongowire.Hello(s.number) }

func (s *mongoStream) Answer(to *mongowire.Command, document []byte) error {
	_ = s.conn.SetWriteDeadline(time.Now().Add(nativeWriteTime))
	_, err := s.conn.Write(to.Answer(document))
	return err
}

func (s *mongoStream) refuse(to *mongowire.Command, code int32, name, message string) error {
	return s.Answer(to, (&mongowire.Error{Code: code, Name: name, Message: message}).Document())
}

var _ application.NativeMongoDBStream = (*mongoStream)(nil)
