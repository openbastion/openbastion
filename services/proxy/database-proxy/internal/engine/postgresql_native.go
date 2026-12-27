package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/pgclient"
)

// NativePostgreSQL is a connection that a client of PostgreSQL drives (ADR-0139). It keeps the client's
// prepared statements and portals by their names, and gives the target names of its own: SQL has the same
// names at hand, and what a name stands for must be what was recorded under it.
//
// Bind and Execute may run something of the client's, and Query does: the caller records it first.
type NativePostgreSQL struct {
	c          *postgreSQL
	statements map[string]*nativeStatement
	portals    map[string]*nativePortal
	texts      int
	// prepared is what the target's unnamed statement holds. No SQL can change it: only a Parse does.
	prepared *nativeStatement
	// begun says that the read-only transaction of the next execution is open.
	begun bool
	// pending says that the target has an implicit transaction which a Sync will commit.
	pending bool
	reports []byte
}

type nativeStatement struct {
	text  string
	types []byte // of the parameters, as the client wrote them
}

type nativePortal struct {
	target string // its name there
	text   string
}

const (
	maxNativeStatements = 1000
	maxNativeTexts      = 4 << 20
	maxNativePortals    = 256
	// nativeRoom bounds the answer to a step that runs nothing.
	nativeRoom = 2 << 20
)

// NativeError is what the proxy itself refuses, in PostgreSQL's words.
type NativeError struct{ Code, Message string }

func (e *NativeError) Error() string { return "postgresql: " + e.Message }

var (
	errNoStatement   = &NativeError{"26000", "this prepared statement does not exist"}
	errNoPortal      = &NativeError{"34000", "this portal does not exist"}
	errStatementName = &NativeError{"42P05", "this prepared statement already exists"}
	errPortalName    = &NativeError{"42P03", "this portal already exists"}
	errTooManyNames  = &NativeError{"53400", "too many prepared statements or portals on this connection"}
)

// OpenNative is Open, for a native client: application and parameters are what it asked for, judged.
func (e *PostgreSQL) OpenNative(ctx context.Context, cred *proxycore.Credential, application string, parameters map[string]string) (*NativePostgreSQL, error) {
	if application == "" {
		application = "openbastion"
	}
	c, err := e.open(ctx, cred, pgclient.Config{ApplicationName: application, Parameters: parameters, Report: true})
	if err != nil {
		return nil, err
	}
	return &NativePostgreSQL{c: c, statements: map[string]*nativeStatement{}, portals: map[string]*nativePortal{}}, nil
}

// Parse prepares a statement. The target reads it, and runs nothing.
func (n *NativePostgreSQL) Parse(ctx context.Context, name, text string, types []byte) ([]byte, error) {
	old := n.statements[name]
	switch {
	case old != nil && name != "":
		return nil, errStatementName
	case old != nil:
		n.forget(name)
	case len(n.statements) >= maxNativeStatements:
		return nil, errTooManyNames
	}
	if n.texts+len(text) > maxNativeTexts {
		return nil, errTooManyNames
	}
	if err := n.begin(ctx); err != nil {
		return nil, err
	}
	statement := &nativeStatement{text: text, types: types}
	n.prepared = nil
	reply, err := n.step(ctx, pgclient.Exchange{Request: statement.parse(), Ends: "1", Room: nativeRoom})
	if err != nil {
		return reply, err
	}
	n.prepared, n.statements[name] = statement, statement
	n.texts += len(text)
	return reply, nil
}

func (s *nativeStatement) parse() []byte {
	return pgclient.Frame('P', append(append(append([]byte{0}, s.text...), 0), s.types...))
}

// again prepares statement once more, unless it is the last one the target read.
func (n *NativePostgreSQL) again(statement *nativeStatement) []byte {
	if n.prepared == statement {
		return nil
	}
	n.prepared = nil
	return statement.parse()
}

// Bind opens a portal. values are the parameters and the formats, as the client wrote them.
func (n *NativePostgreSQL) Bind(ctx context.Context, portal, name string, values []byte) ([]byte, error) {
	statement, old := n.statements[name], n.portals[portal]
	switch {
	case statement == nil:
		return nil, errNoStatement
	case old != nil && portal != "":
		return nil, errPortalName
	case old == nil && len(n.portals) >= maxNativePortals:
		return nil, errTooManyNames
	}
	if err := n.begin(ctx); err != nil {
		return nil, err
	}
	var drawn [12]byte
	if _, err := rand.Read(drawn[:]); err != nil {
		return nil, err
	}
	target := "ob_" + hex.EncodeToString(drawn[:])
	var request []byte
	if old != nil {
		request = closePortal(old)
		delete(n.portals, portal)
	}
	request = append(request, n.again(statement)...)
	request = append(request, pgclient.Frame('B', append(append([]byte(target), 0, 0), values...))...)
	reply, err := n.step(ctx, pgclient.Exchange{Request: request, Ends: "2", Kinds: "13", Quiet: "13", Room: nativeRoom})
	if err != nil {
		return reply, err
	}
	n.prepared, n.portals[portal] = statement, &nativePortal{target: target, text: statement.text}
	return reply, nil
}

func closePortal(p *nativePortal) []byte {
	return pgclient.Frame('C', append([]byte("P"+p.target), 0))
}

// DescribeStatement and DescribePortal say the columns, and the parameters, of what is not run yet.
func (n *NativePostgreSQL) DescribeStatement(ctx context.Context, name string) ([]byte, error) {
	statement := n.statements[name]
	if statement == nil {
		return nil, errNoStatement
	}
	if err := n.begin(ctx); err != nil {
		return nil, err
	}
	reply, err := n.step(ctx, pgclient.Exchange{Request: append(n.again(statement), pgclient.Frame('D', []byte{'S', 0})...), Ends: "Tn", Kinds: "1t", Quiet: "1", Room: nativeRoom})
	if err == nil {
		n.prepared = statement
	}
	return reply, err
}

func (n *NativePostgreSQL) DescribePortal(ctx context.Context, name string) ([]byte, error) {
	portal := n.portals[name]
	if portal == nil {
		return nil, errNoPortal
	}
	return n.step(ctx, pgclient.Exchange{Request: pgclient.Frame('D', append([]byte("P"+portal.target), 0)), Ends: "Tn", Room: nativeRoom})
}

// CloseStatement and ClosePortal forget a name. One that stands for nothing is no error.
func (n *NativePostgreSQL) CloseStatement(name string) { n.forget(name) }

func (n *NativePostgreSQL) ClosePortal(ctx context.Context, name string) error {
	portal := n.portals[name]
	if portal == nil {
		return nil
	}
	delete(n.portals, name)
	_, err := n.step(ctx, pgclient.Exchange{Request: closePortal(portal), Ends: "3", Room: nativeRoom})
	return err
}

func (n *NativePostgreSQL) forget(name string) {
	if statement := n.statements[name]; statement != nil {
		n.texts -= len(statement.text)
		delete(n.statements, name)
	}
}

// StatementText is what binding the statement runs, and PortalText what executing the portal does.
func (n *NativePostgreSQL) StatementText(name string) (string, error) {
	if s := n.statements[name]; s != nil {
		return s.text, nil
	}
	return "", errNoStatement
}

func (n *NativePostgreSQL) PortalText(name string) (string, error) {
	if p := n.portals[name]; p != nil {
		return p.text, nil
	}
	return "", errNoPortal
}

// Execute runs a portal, for at most rows of its rows (0: all), and answers in the target's own
// messages. sync commits it, when no transaction is open: the answer then says whether that held.
func (n *NativePostgreSQL) Execute(ctx context.Context, name string, rows uint32, sync bool, room int) (Answer, []byte) {
	portal := n.portals[name]
	if portal == nil {
		return Answer{State: StateRefused, Code: codeStatementNotOK}, nil
	}
	body := append([]byte(portal.target), 0, byte(rows>>24), byte(rows>>16), byte(rows>>8), byte(rows))
	return n.run(ctx, pgclient.Exchange{Request: pgclient.Frame('E', body), Ends: "CIs", Kinds: "D", Sync: sync, Room: room})
}

// Query runs the statement of a simple query, by the extended protocol: the target then refuses a
// second one in the same message.
func (n *NativePostgreSQL) Query(ctx context.Context, text string, room int) (Answer, []byte) {
	if err := n.begin(ctx); err != nil {
		return notBegun(n.c.conn), nil
	}
	n.forget("")
	n.prepared = nil
	request := (&nativeStatement{text: text, types: []byte{0, 0}}).parse()
	request = append(request, pgclient.Frame('B', make([]byte, 8))...)
	request = append(request, pgclient.Frame('D', []byte{'P', 0})...)
	request = append(request, pgclient.Frame('E', make([]byte, 5))...)
	return n.run(ctx, pgclient.Exchange{Request: request, Ends: "CIs", Kinds: "12TnD", Quiet: "12n", Sync: true, Room: room})
}

func notBegun(conn *pgclient.Conn) Answer {
	if conn.Broken() {
		return Answer{State: StateRefused, Code: codeConnectionLost}
	}
	return Answer{State: StateRefused, Code: CodeNotSent}
}

func (n *NativePostgreSQL) run(ctx context.Context, x pgclient.Exchange) (Answer, []byte) {
	started := time.Now()
	reply, err := n.exchange(ctx, x)
	answer := Answer{State: StateOK}
	switch {
	case errors.Is(err, pgclient.ErrResultTooLarge):
		answer = Answer{State: StateCancelled, Code: codeResultTooLarge}
	case err != nil:
		answer = describe(ctx, nil, err)
	default:
		answer.Tag, answer.Affected = reply.Tag, reply.Affected
	}
	answer.Took = time.Since(started)
	if n.c.readOnly {
		n.undo(ctx) // each execution has a transaction of its own, and none is committed
	}
	if reply == nil {
		return answer, nil
	}
	return answer, reply.Messages
}

// step is an exchange that executes nothing.
func (n *NativePostgreSQL) step(ctx context.Context, x pgclient.Exchange) ([]byte, error) {
	reply, err := n.exchange(ctx, x)
	if reply == nil {
		return nil, err
	}
	return reply.Messages, err
}

func (n *NativePostgreSQL) exchange(ctx context.Context, x pgclient.Exchange) (*pgclient.Reply, error) {
	reply, err := n.c.conn.Exchange(ctx, x)
	n.reports = append(n.reports, n.c.conn.TakeReports()...)
	if reply != nil && !reply.Synced {
		n.pending = true
	}
	if err != nil {
		n.prepared = nil
	}
	if reply != nil && reply.Synced {
		n.settled()
	}
	return reply, err
}

// settled follows a Sync: outside of a transaction block, the portals are gone.
func (n *NativePostgreSQL) settled() {
	n.pending = false
	if n.c.conn.Transaction() != pgclient.TxOpen {
		clear(n.portals)
	}
}

// begin opens the read-only transaction in which the next execution runs, and uses it. A read_write
// account has the transactions its client asks for, and no other.
func (n *NativePostgreSQL) begin(ctx context.Context) error {
	if !n.c.readOnly || n.begun {
		return nil
	}
	n.prepared = nil
	if err := n.c.beginReadOnly(ctx); err != nil {
		if !n.c.conn.Broken() {
			n.c.undo(ctx)
		}
		return err
	}
	n.begun = true
	return nil
}

func (n *NativePostgreSQL) undo(ctx context.Context) {
	n.begun, n.prepared, n.pending = false, nil, false
	clear(n.portals)
	n.c.undo(ctx)
	n.reports = append(n.reports, n.c.conn.TakeReports()...)
}

// Sync ends a series of messages: it commits what no transaction block holds.
func (n *NativePostgreSQL) Sync(ctx context.Context) ([]byte, error) {
	if n.c.readOnly {
		if n.begun {
			n.undo(ctx)
		}
		return nil, n.lost()
	}
	if !n.pending {
		return nil, n.lost()
	}
	return n.step(ctx, pgclient.Exchange{Sync: true, Room: nativeRoom})
}

// Fail does to the transaction what an error of the target does, when the error is the proxy's: what
// the client sent before it, in the same series, is not committed.
func (n *NativePostgreSQL) Fail(ctx context.Context) error {
	if n.c.readOnly {
		if n.begun {
			n.undo(ctx)
		}
		return n.lost()
	}
	if !n.pending && n.c.conn.Transaction() != pgclient.TxOpen {
		return n.lost()
	}
	n.prepared = nil
	if err := n.c.conn.Abort(ctx); err != nil {
		return err
	}
	n.settled()
	return nil
}

func (n *NativePostgreSQL) lost() error {
	if n.c.conn.Broken() {
		return pgclient.ErrClosed
	}
	return nil
}

// Status is the state of the transaction as the client is told it. In read_only it is always idle: no
// transaction outlives the statement it was opened for.
func (n *NativePostgreSQL) Status() byte {
	if n.c.readOnly {
		return pgclient.TxIdle
	}
	return n.c.conn.Transaction()
}

// TakeReports gives what the target said of its parameters since the last call, as it wrote it.
func (n *NativePostgreSQL) TakeReports() []byte {
	reports := append(n.reports, n.c.conn.TakeReports()...)
	n.reports = nil
	return reports
}

func (n *NativePostgreSQL) Lost() bool { return n.c.conn.Broken() }
func (n *NativePostgreSQL) Close()     { n.c.conn.Close() }

// Refusal is the message of a failure that the target did not write itself; nil, the client has its own.
func Refusal(a Answer) *NativeError {
	if a.State == StateOK || a.Failure != nil {
		return nil
	}
	switch a.Code {
	case codeCopyRefused:
		return &NativeError{"0A000", "COPY from or to the client is refused by the bastion"}
	case codeResultTooLarge:
		return &NativeError{"53400", "the result is larger than what the bastion returns for one statement: ask for fewer rows, or fetch them in parts"}
	case CodeNotSent:
		return &NativeError{"57014", "canceling statement due to user request"}
	}
	return &NativeError{"XX000", "the statement did not run"}
}
