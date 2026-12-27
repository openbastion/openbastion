package engine

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/mysqlclient"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/mywire"
)

// NativeMySQL is a connection that a client of MySQL or MariaDB drives (ADR-0237 h). It keeps the text of
// what the client prepared: Execute runs it, and the caller records it first, as it does for Query.
type NativeMySQL struct {
	c          *mySQL
	collation  byte
	statements map[uint32]nativeMySQLStatement
	texts      int
}

type nativeMySQLStatement struct {
	text string
	rows bool // it returns some
}

// ErrMySQLStatement: a client named a statement it did not prepare, or closed.
var ErrMySQLStatement = &mywire.Error{Number: 1243, State: "HY000", Message: "this prepared statement does not exist"}

// OpenNative is Open, for a native client, which counts rows and names a collation as it logs in.
func (e *MySQL) OpenNative(ctx context.Context, cred *proxycore.Credential, foundRows bool, collation byte) (*NativeMySQL, error) {
	c, err := e.open(ctx, cred, foundRows)
	if err != nil {
		return nil, err
	}
	n := &NativeMySQL{c: c, collation: collation, statements: map[uint32]nativeMySQLStatement{}}
	if err := c.conn.Speak(collation); err != nil {
		c.Close()
		return nil, failure(CodeTargetError, err)
	}
	return n, nil
}

// Query runs one statement and gives the target's own packets. Without any, MySQLRefusal says why.
func (n *NativeMySQL) Query(ctx context.Context, text string, room int) (Answer, []byte) {
	reads := n.c.readOnly && n.c.blocks && !plain(text)
	return n.run(ctx, mysqlclient.Request{Kind: mywire.CommandQuery, Body: []byte(text), Text: text, Reads: reads, Room: room})
}

// Prepare has the target read a statement: it runs nothing. The error is a *mywire.Error when there is
// something to tell the client, which has the target's own words otherwise.
func (n *NativeMySQL) Prepare(ctx context.Context, text string) ([]byte, error) {
	if len(n.statements) >= maxNativeStatements || n.texts+len(text) > maxNativeTexts {
		return nil, &mywire.Error{Number: 1461, State: "42000", Message: "too many prepared statements on this connection"}
	}
	r, err := n.c.conn.Relay(ctx, mysqlclient.Request{Kind: mywire.CommandPrepare, Body: []byte(text), Text: text, Hide: n.c.readOnly, Room: nativeRoom})
	if r == nil {
		return nil, MySQLRefusal(describeMySQL(ctx, nil, err))
	}
	if err == nil {
		n.texts -= len(n.statements[r.Statement].text) // a target that gives a number twice
		n.statements[r.Statement] = nativeMySQLStatement{text: text, rows: r.Columns > 0}
		n.texts += len(text)
	}
	return r.Packets, nil
}

// Text is what executing a statement runs.
func (n *NativeMySQL) Text(id uint32) (string, bool) {
	s, ok := n.statements[id]
	return s.text, ok
}

// Execute runs a prepared statement. values are its parameters, as the client wrote them.
func (n *NativeMySQL) Execute(ctx context.Context, id uint32, values []byte, room int) (Answer, []byte) {
	s, ok := n.statements[id]
	if !ok {
		return Answer{State: StateRefused, Code: codeStatementNotOK}, nil
	}
	if n.c.readOnly && n.c.blocks && !s.rows && !plain(s.text) {
		return Answer{State: StateRefused, Code: codeNotARead}, nil
	}
	// No cursor: the rows come at once, as a server that opens none may answer.
	body := append(binary.LittleEndian.AppendUint32(nil, id), 0, 1, 0, 0, 0)
	return n.run(ctx, mysqlclient.Request{Kind: mywire.CommandExecute, Body: append(body, values...), Text: s.text, Room: room})
}

func (n *NativeMySQL) run(ctx context.Context, r mysqlclient.Request) (Answer, []byte) {
	if n.c.readOnly {
		defer n.undo()
		r.Hide = true
		for _, begin := range beginReadOnly {
			if n.c.conn.Do(begin) != nil || n.c.conn.Broken() {
				if n.c.conn.Broken() {
					return Answer{State: StateRefused, Code: codeConnectionLost}, nil
				}
				return Answer{State: StateRefused, Code: CodeNotSent}, nil
			}
		}
	}
	started := time.Now()
	reply, err := n.c.conn.Relay(ctx, r)
	var answer Answer
	var server *mysqlclient.ServerError
	switch {
	case errors.Is(err, mysqlclient.ErrResultTooLarge) && errors.As(err, &server):
		answer = Answer{State: StateCancelled, Code: codeResultTooLarge}
	case errors.Is(err, mysqlclient.ErrResultTooLarge): // it ended before it could be stopped
		answer = Answer{State: StateOK, Code: codeResultTooLarge}
	case err != nil:
		answer = describeMySQL(ctx, nil, err)
	default:
		answer = Answer{State: StateOK, Affected: reply.Affected}
	}
	answer.Took = time.Since(started)
	if reply == nil {
		return answer, nil
	}
	return answer, reply.Packets
}

// undo ends the transaction of a read-only statement, and keeps the rest of the client's session.
func (n *NativeMySQL) undo() {
	if !n.c.conn.Broken() && (n.c.conn.Do("ROLLBACK AND NO CHAIN NO RELEASE") != nil || n.c.conn.InTransaction()) {
		n.c.conn.Close()
	}
}

// LongData gives the target a part of a parameter, and CloseStatement forgets a statement: neither is
// answered. One that does not exist is nobody's.
func (n *NativeMySQL) LongData(id uint32, data []byte) {
	if _, ok := n.statements[id]; ok {
		_ = n.c.conn.Tell(mywire.CommandLongData, append(binary.LittleEndian.AppendUint32(nil, id), data...))
	}
}

func (n *NativeMySQL) CloseStatement(id uint32) {
	if s, ok := n.statements[id]; ok {
		n.texts -= len(s.text)
		delete(n.statements, id)
		_ = n.c.conn.Tell(mywire.CommandClose, binary.LittleEndian.AppendUint32(nil, id))
	}
}

// ResetStatement forgets the long data of a statement.
func (n *NativeMySQL) ResetStatement(ctx context.Context, id uint32) ([]byte, error) {
	if _, ok := n.statements[id]; !ok {
		return nil, ErrMySQLStatement
	}
	r, err := n.c.conn.Relay(ctx, mysqlclient.Request{Kind: mywire.CommandResetStatement, Body: binary.LittleEndian.AppendUint32(nil, id), Hide: n.c.readOnly, Room: nativeRoom})
	if r == nil {
		return nil, MySQLRefusal(describeMySQL(ctx, nil, err))
	}
	return r.Packets, nil
}

// Reset gives the client a session as it was opened. A transaction it left is the caller's to end first.
func (n *NativeMySQL) Reset() error {
	clear(n.statements)
	n.texts = 0
	if err := n.c.conn.Reset(); err != nil {
		return err
	}
	return n.c.conn.Speak(n.collation)
}

// Transaction is the client's own: in read_only it has none.
func (n *NativeMySQL) Transaction() string { return n.c.Transaction() }
func (n *NativeMySQL) Commits() bool       { return n.c.readOnly || n.c.conn.Commits() }
func (n *NativeMySQL) Lost() bool          { return n.c.Lost() }
func (n *NativeMySQL) Close()              { n.c.Close() }

// What a client says of its own session, and returns no rows. A target that takes a block of statements
// as one is sent nothing else in read_only that returns none (ExecuteRead): SET STATEMENT … FOR may hold
// a block, and a comment may hide one.
var (
	sessionWords = regexp.MustCompile("(?i)^\\s*(?:(?:BEGIN|COMMIT|ROLLBACK)(?:\\s+WORK)?|START\\s+TRANSACTION(?:\\s+(?:READ\\s+(?:ONLY|WRITE)|WITH\\s+CONSISTENT\\s+SNAPSHOT))?|USE\\s+(?:[A-Za-z0-9_$]+|`[^`]+`)|SET\\s+([@`A-Za-z][^\\s=]*).*)\\s*;?\\s*$")
	comments     = regexp.MustCompile(`/\*|--|#`)
)

func plain(text string) bool {
	words := sessionWords.FindStringSubmatch(strings.ReplaceAll(text, "\n", " "))
	return words != nil && !strings.EqualFold(words[1], "STATEMENT") && !comments.MatchString(text)
}

// UseMySQL is the statement that chooses a database, for a client that asks by a command.
func UseMySQL(database string) string {
	return "USE `" + strings.ReplaceAll(database, "`", "``") + "`"
}

// MySQLRefusal is what a client is told of a statement for which the target wrote no answer.
func MySQLRefusal(a Answer) *mywire.Error {
	switch {
	case a.Code == codeNotARead:
		return &mywire.Error{Number: 1792, State: "25006", Message: "this account is read-only in the bastion, and this statement does not only read"}
	case a.Code == codeResultTooLarge:
		said := "the result is larger than what the bastion returns for one statement: ask for fewer rows"
		if a.State == StateOK {
			said = "the statement ran, and its result is larger than what the bastion returns: ask for fewer rows"
		}
		return &mywire.Error{Number: 1105, State: "HY000", Message: said}
	case a.Code == CodeNotSent:
		return &mywire.Error{Number: 1317, State: "70100", Message: "the statement was stopped before it ran"}
	}
	return &mywire.Error{Number: 1105, State: "HY000", Message: fmt.Sprintf("the statement did not run (%s)", a.Code)}
}
