package application

import (
	"context"
	"encoding/binary"
	"errors"
	"strings"
	"time"

	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/engine"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/mywire"
)

// NativeMySQLTarget is the target of a native client: engine.NativeMySQL.
type NativeMySQLTarget interface {
	Query(ctx context.Context, text string, room int) (engine.Answer, []byte)
	Prepare(ctx context.Context, text string) ([]byte, error)
	Text(statement uint32) (string, bool)
	Execute(ctx context.Context, statement uint32, values []byte, room int) (engine.Answer, []byte)
	LongData(statement uint32, data []byte)
	CloseStatement(statement uint32)
	ResetStatement(ctx context.Context, statement uint32) ([]byte, error)
	Reset() error
	Transaction() string
	Commits() bool
	Lost() bool
}

// NativeMySQLStream carries the commands of a MySQL client, once it is logged in. Read is not to be
// called concurrently; it ends when its caller closes the connection.
type NativeMySQLStream interface {
	Read() ([]byte, error)
	// Write sends packets that answer the last command.
	Write(packets []byte) error
}

type nativeMySQL struct {
	*Workbench
	stream    NativeMySQLStream
	target    NativeMySQLTarget
	sessionID string
	commands  <-chan []byte
	idle      *time.Timer
}

// ServeNativeMySQL is ServeNative, for a MySQL or MariaDB client: each statement is recorded, sent, its
// outcome recorded, and only then answered.
func (w *Workbench) ServeNativeMySQL(ctx context.Context, stream NativeMySQLStream, target NativeMySQLTarget, sessionID string) error {
	ctx, leave := context.WithCancelCause(ctx)
	defer leave(nil)
	n := &nativeMySQL{Workbench: w, stream: stream, target: target, sessionID: sessionID, idle: time.NewTimer(time.Hour)}
	n.idle.Stop()
	defer n.idle.Stop()
	n.commands = incoming(ctx, leave, stream.Read, func(err error) bool { return errors.Is(err, mywire.ErrProtocol) })
	return ending(ctx, n.serve(ctx))
}

func (n *nativeMySQL) serve(ctx context.Context) error {
	for {
		command, err := n.next(ctx)
		if err != nil {
			return err
		}
		if err := n.handle(ctx, command[0], command[1:]); err != nil {
			return err
		}
		if n.target.Lost() {
			return errTargetLost
		}
	}
}

func (n *nativeMySQL) next(ctx context.Context) ([]byte, error) {
	if n.target.Transaction() != engine.TransactionIdle {
		n.idle.Reset(n.Settings.IdleTransaction)
		defer n.idle.Stop()
	}
	select {
	case command := <-n.commands:
		return command, nil
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	case <-n.idle.C:
		if _, _, err := n.undone(ctx); err != nil {
			return nil, err
		}
		return nil, errNativeIdle
	}
}

// undone rolls back the transaction of the client, as a statement.
func (n *nativeMySQL) undone(ctx context.Context) (engine.Answer, []byte, error) {
	answer, reply, _, err := n.through(ctx, n.sessionID, "ROLLBACK", func(ctx context.Context) (engine.Answer, []byte) {
		return n.target.Query(ctx, "ROLLBACK", NativeResultBytes)
	})
	return answer, reply, err
}

var (
	errMySQLUnknown = &mywire.Error{Number: 1047, State: "08S01", Message: "this command is not served by the bastion"}
	errMySQLLong    = &mywire.Error{Number: 1153, State: "08S01", Message: "the statement is longer than what the bastion records"}
	errMySQLText    = &mywire.Error{Number: 1300, State: "HY000", Message: "the statement is not UTF-8 text: use the character set utf8mb4"}
	errMySQLEmpty   = &mywire.Error{Number: 1065, State: "42000", Message: "Query was empty"}
)

func (n *nativeMySQL) handle(ctx context.Context, kind byte, body []byte) error {
	switch kind {
	case mywire.CommandQuit:
		return errClientGone
	case mywire.CommandPing:
		return n.stream.Write(mywire.Packet(1, mywire.OK(n.status())))
	case mywire.CommandInitDB:
		return n.query(ctx, engine.UseMySQL(string(body)))
	case mywire.CommandQuery:
		return n.query(ctx, string(body))
	case mywire.CommandPrepare:
		if refused := judgeMySQL(string(body)); refused != nil {
			return n.refuse(refused)
		}
		return n.step(ctx, func(ctx context.Context) ([]byte, error) { return n.target.Prepare(ctx, string(body)) })
	case mywire.CommandSetOption: // one statement in a message, or several: the first is how it is
		if len(body) == 2 && body[0] == 1 {
			return n.stream.Write(mywire.Packet(1, mywire.EOF(n.status())))
		}
		return n.refuse(errMySQLUnknown)
	case mywire.CommandResetConnection:
		return n.reset(ctx)
	case mywire.CommandExecute, mywire.CommandLongData, mywire.CommandClose, mywire.CommandResetStatement:
		if len(body) < 4 {
			return errNativeProtocol
		}
		return n.prepared(ctx, kind, binary.LittleEndian.Uint32(body), body[4:])
	}
	return n.refuse(errMySQLUnknown)
}

func (n *nativeMySQL) prepared(ctx context.Context, kind byte, id uint32, body []byte) error {
	switch kind {
	case mywire.CommandLongData:
		n.target.LongData(id, body)
		return nil
	case mywire.CommandClose:
		n.target.CloseStatement(id)
		return nil
	case mywire.CommandResetStatement:
		return n.step(ctx, func(ctx context.Context) ([]byte, error) { return n.target.ResetStatement(ctx, id) })
	}
	if len(body) < 5 { // its flags, and how many times: once
		return errNativeProtocol
	}
	text, ok := n.target.Text(id)
	if !ok {
		return n.refuse(engine.ErrMySQLStatement)
	}
	return n.recorded(ctx, text, func(ctx context.Context) (engine.Answer, []byte) {
		return n.target.Execute(ctx, id, body[5:], NativeResultBytes)
	})
}

// judgeMySQL refuses a text that would not be recorded as it runs.
func judgeMySQL(text string) *mywire.Error {
	if strings.TrimSpace(text) == "" {
		return errMySQLEmpty
	}
	switch refused := judge(text); {
	case refused == nil:
		return nil
	case refused.Code == "54000":
		return errMySQLLong
	}
	return errMySQLText
}

func (n *nativeMySQL) query(ctx context.Context, text string) error {
	if refused := judgeMySQL(text); refused != nil {
		return n.refuse(refused)
	}
	return n.recorded(ctx, text, func(ctx context.Context) (engine.Answer, []byte) { return n.target.Query(ctx, text, NativeResultBytes) })
}

func (n *nativeMySQL) recorded(ctx context.Context, text string, run func(context.Context) (engine.Answer, []byte)) error {
	answer, reply, _, err := n.through(ctx, n.sessionID, text, run)
	switch {
	case errors.Is(err, errNoMemory), errors.Is(err, errSpent):
		return n.refuse(&mywire.Error{Number: 1041, State: "HY000", Message: err.Error()})
	case err != nil:
		return err
	case len(reply) > 0:
		return n.stream.Write(reply)
	case n.target.Lost():
		return errTargetLost
	}
	return n.refuse(engine.MySQLRefusal(answer))
}

// step is a command that executes nothing.
func (n *nativeMySQL) step(ctx context.Context, do func(context.Context) ([]byte, error)) error {
	ctx, cancel := context.WithTimeout(ctx, n.Settings.Timeout)
	defer cancel()
	reply, err := do(ctx)
	var refused *mywire.Error
	switch {
	case n.target.Lost():
		return errTargetLost
	case errors.As(err, &refused):
		return n.refuse(refused)
	case err != nil:
		return err
	}
	return n.stream.Write(reply)
}

// reset gives a new session to a client that lends its connection. What it undoes is recorded.
func (n *nativeMySQL) reset(ctx context.Context) error {
	if n.target.Transaction() != engine.TransactionIdle {
		if _, _, err := n.undone(ctx); errors.Is(err, errNoMemory) || errors.Is(err, errSpent) {
			return n.refuse(&mywire.Error{Number: 1041, State: "HY000", Message: err.Error()})
		} else if err != nil {
			return err
		}
	}
	if n.target.Lost() || n.target.Reset() != nil {
		return errTargetLost
	}
	return n.stream.Write(mywire.Packet(1, mywire.OK(n.status())))
}

func (n *nativeMySQL) refuse(e *mywire.Error) error {
	return n.stream.Write(mywire.Packet(1, e.Body()))
}

// status is the state of the client's session, as the target last said it.
func (n *nativeMySQL) status() (flags uint16) {
	if n.target.Transaction() != engine.TransactionIdle {
		flags |= mywire.StatusInTransaction
	}
	if n.target.Commits() {
		flags |= mywire.StatusAutocommit
	}
	return flags
}
