package interfaces

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"log"
	"net"
	"net/netip"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/application"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/engine"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/mywire"
)

// maxMySQLLogin bounds what a client says before its ticket, and the ticket.
const maxMySQLLogin = 8 << 10

// MySQLOpener opens MySQL and MariaDB targets.
type MySQLOpener interface {
	OpenNative(ctx context.Context, cred *proxycore.Credential, foundRows bool, collation byte) (*engine.NativeMySQL, error)
}

// mysql serves one MySQL or MariaDB client: mysql, mariadb, a driver.
func (s *NativeServer) mysql(ctx context.Context, conn net.Conn, address netip.Addr, authenticated func()) {
	stream, login, ticket := s.mysqlLogin(ctx, conn)
	if stream == nil {
		return
	}
	pending, err := s.Pending.ConsumeNative(ticket, "mysql")
	if err != nil {
		log.Printf("database-proxy: a native client from %s showed no valid ticket", address)
		stream.end(1045, "28000", noTicket)
		return
	}
	authenticated()
	matches := func(cred *proxycore.Credential) bool {
		return login.User == cred.TargetUser && (login.Database == "" || login.Database == cred.TargetDatabase)
	}
	err = openNative(ctx, s.Databases, pending, matches, func(ctx context.Context, opener MySQLOpener, cred *proxycore.Credential) (*engine.NativeMySQL, error) {
		return opener.OpenNative(ctx, cred, login.FoundRows, login.Collation)
	}, func(ctx context.Context, target *engine.NativeMySQL) error {
		if stream.Write(mywire.Packet(stream.sequence, mywire.OK(mywire.StatusAutocommit))) != nil {
			return context.Cause(ctx)
		}
		stream.sequence = 1 // of what answers a command, from now on
		return s.Databases.Workbench.ServeNativeMySQL(ctx, stream, target, pending.SessionID)
	})
	if err != nil {
		log.Printf("database-proxy: native connection of session %s ended: %v", pending.SessionID, err)
		state, message := application.NativeEnd(err)
		stream.end(1105, state, message)
	}
}

// mysqlStream is a MySQL client. sequence is the number of the next packet it waits for.
type mysqlStream struct {
	conn     net.Conn
	in       *bufio.Reader
	sequence byte
}

// mysqlLogin speaks first, as the protocol has it, and reads up to the ticket. A client that goes on in
// clear is told so, and never asked for it.
func (s *NativeServer) mysqlLogin(ctx context.Context, conn net.Conn) (stream *mysqlStream, login mywire.Login, ticket string) {
	var drawn [24]byte
	if _, err := rand.Read(drawn[:]); err != nil {
		return nil, login, ""
	}
	salt := [20]byte(drawn[4:])
	for i := range salt {
		salt[i] = salt[i]%94 + 33 // some clients read it as text
	}
	// The highest numbers: no server has given as many. KILL of this one reaches nobody.
	if _, err := conn.Write(mywire.Packet(0, mywire.Greeting(binary.LittleEndian.Uint32(drawn[:])|1<<31, salt))); err != nil {
		return nil, login, ""
	}
	// Read to its last byte and no further: what follows belongs to TLS, and to nobody who could have put
	// it there in clear.
	sequence, body, err := mywire.Read(conn, maxMySQLLogin)
	if err != nil || sequence != 1 {
		return nil, login, ""
	}
	if !mywire.WantsTLS(body) {
		(&mysqlStream{conn: conn, sequence: 2}).end(3159, "HY000", "TLS is required: use --ssl-mode=VERIFY_IDENTITY, or --ssl-verify-server-cert with a client of MariaDB")
		return nil, login, ""
	}
	client := tls.Server(conn, s.TLS)
	if client.HandshakeContext(ctx) != nil {
		return nil, login, ""
	}
	st := &mysqlStream{conn: client, in: bufio.NewReaderSize(client, 32<<10), sequence: 2}
	if body, err = st.hear(); err == nil {
		login, err = mywire.ParseLogin(body)
	}
	if err != nil {
		st.end(1043, "08S01", "Bad handshake")
		return nil, login, ""
	}
	if login.Method != mywire.Method {
		if st.say(mywire.AskMethod(salt)) != nil {
			return nil, login, ""
		}
		if _, err := st.hear(); err != nil { // what it makes of the salt, which proves nothing here
			return nil, login, ""
		}
	}
	if st.say(mywire.AskTicket()) != nil {
		return nil, login, ""
	}
	if body, err = st.hear(); err == nil {
		ticket, err = mywire.Ticket(body)
	}
	if err != nil {
		return nil, login, ""
	}
	return st, login, ticket
}

// hear and say are the turns of a login, whose packets are numbered one after the other.
func (s *mysqlStream) hear() ([]byte, error) {
	sequence, body, err := mywire.Read(s.in, maxMySQLLogin)
	if err == nil && sequence != s.sequence {
		err = mywire.ErrProtocol
	}
	s.sequence++
	return body, err
}

func (s *mysqlStream) say(body []byte) error {
	err := s.Write(mywire.Packet(s.sequence, body))
	s.sequence++
	return err
}

func (s *mysqlStream) Read() ([]byte, error) {
	return mywire.ReadCommand(s.in, application.NativeMessageBytes)
}

func (s *mysqlStream) Write(packets []byte) error {
	_ = s.conn.SetWriteDeadline(time.Now().Add(nativeWriteTime))
	_, err := s.conn.Write(packets)
	return err
}

// end says why the connection ends, to a client that still listens.
func (s *mysqlStream) end(number uint16, state, message string) {
	_ = s.conn.SetWriteDeadline(time.Now().Add(nativeGoodbyeTime))
	_, _ = s.conn.Write(mywire.Packet(s.sequence, (&mywire.Error{Number: number, State: state, Message: message}).Body()))
}

var _ application.NativeMySQLStream = (*mysqlStream)(nil)
