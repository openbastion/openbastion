package interfaces

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"log"
	"net"
	"net/netip"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/application"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/engine"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/respwire"
)

const (
	// What a client may say before its ticket, and then.
	maxRedisGreetings     = 8
	maxRedisGreetingWords = 8
	maxRedisGreetingBytes = 1024
	maxRedisWords         = 1 << 16
)

// RedisOpener opens Redis and Valkey targets.
type RedisOpener interface {
	OpenNative(ctx context.Context, cred *proxycore.Credential) (*engine.NativeRedis, error)
}

// redis serves one Redis or Valkey client: redis-cli, a driver. TLS comes first, as the protocol has no
// other way: what is said in clear is not a handshake, and is answered nothing.
func (s *NativeServer) redis(ctx context.Context, conn net.Conn, address netip.Addr, authenticated func()) {
	client := tls.Server(conn, s.TLS)
	if client.HandshakeContext(ctx) != nil {
		return
	}
	stream := &redisStream{conn: client, in: bufio.NewReaderSize(client, 32<<10), out: bufio.NewWriterSize(client, 64<<10)}
	greeting, ok := stream.greet()
	if !ok {
		return
	}
	pending, err := s.Pending.ConsumeNative(greeting.ticket, "redis")
	if err != nil {
		log.Printf("database-proxy: a native client from %s showed no valid ticket", address)
		stream.end("WRONGPASS", noTicket)
		return
	}
	authenticated()
	matches := func(cred *proxycore.Credential) bool { return cred.TargetUser == greeting.user }
	err = openNative(ctx, s.Databases, pending, matches, func(ctx context.Context, opener RedisOpener, cred *proxycore.Credential) (*engine.NativeRedis, error) {
		return opener.OpenNative(ctx, cred)
	}, func(ctx context.Context, target *engine.NativeRedis) error {
		said := []byte(respwire.OK)
		if greeting.hello {
			said = respwire.Hello(target.Server())
		}
		if stream.Write(said) != nil || stream.Flush() != nil {
			return context.Cause(ctx)
		}
		return s.Databases.Workbench.ServeNativeRedis(ctx, stream, target, pending.SessionID)
	})
	if err != nil {
		log.Printf("database-proxy: native connection of session %s ended: %v", pending.SessionID, err)
		_, message := application.NativeEnd(err)
		stream.end("ERR", message)
	}
}

// redisGreeting is who a client says it is. hello: it asked by HELLO, and is answered as such.
type redisGreeting struct {
	user, ticket string
	hello        bool
}

// redisStream is a Redis client.
type redisStream struct {
	conn net.Conn
	in   *bufio.Reader
	out  *bufio.Writer
}

// greet reads commands until one gives a ticket. A client that asks for a version the proxy does not
// speak is told so before its ticket is looked at, so that it may show it again.
func (s *redisStream) greet() (redisGreeting, bool) {
	var none redisGreeting
	for range maxRedisGreetings {
		args, err := respwire.ReadCommand(s.in, maxRedisGreetingWords, maxRedisGreetingBytes)
		if err != nil {
			if errors.Is(err, respwire.ErrProtocol) {
				s.end("ERR", "Protocol error")
			}
			return none, false
		}
		reply := respwire.Error("NOAUTH", "Authentication required.")
		switch name := strings.ToUpper(string(args[0])); {
		case name == "QUIT":
			_ = s.Write([]byte(respwire.OK))
			_ = s.Flush()
			return none, false
		case name == "AUTH" && len(args) == 2:
			return redisGreeting{user: "default", ticket: string(args[1])}, true
		case name == "AUTH" && len(args) == 3:
			return redisGreeting{user: string(args[1]), ticket: string(args[2])}, true
		case name == "HELLO" && len(args) > 1 && string(args[1]) != "2":
			reply = respwire.Error("NOPROTO", "the bastion speaks version 2 of the protocol")
		case name == "HELLO" && len(args) >= 5 && strings.EqualFold(string(args[2]), "AUTH"):
			return redisGreeting{user: string(args[3]), ticket: string(args[4]), hello: true}, true
		}
		if s.Write(reply) != nil || s.Flush() != nil {
			return none, false
		}
	}
	return none, false
}

func (s *redisStream) Read() ([][]byte, error) {
	return respwire.ReadCommand(s.in, maxRedisWords, application.NativeMessageBytes)
}

func (s *redisStream) Write(messages []byte) error {
	_ = s.conn.SetWriteDeadline(time.Now().Add(nativeWriteTime))
	_, err := s.out.Write(messages)
	return err
}

func (s *redisStream) Flush() error {
	_ = s.conn.SetWriteDeadline(time.Now().Add(nativeWriteTime))
	return s.out.Flush()
}

// end says why the connection ends, to a client that still listens.
func (s *redisStream) end(code, message string) {
	_ = s.conn.SetWriteDeadline(time.Now().Add(nativeGoodbyeTime))
	if _, err := s.out.Write(respwire.Error(code, message)); err == nil {
		_ = s.out.Flush()
	}
}

var _ application.NativeRedisStream = (*redisStream)(nil)
