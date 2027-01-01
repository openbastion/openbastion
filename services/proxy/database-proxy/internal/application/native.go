package application

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/openbastion/openbastion/pkg/pgclient"
	"github.com/openbastion/openbastion/pkg/pgclient/pgwire"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/workbench"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/engine"
)

// NativeTarget is the target of a native client: engine.NativePostgreSQL.
type NativeTarget interface {
	Parse(ctx context.Context, name, text string, types []byte) ([]byte, error)
	Bind(ctx context.Context, portal, statement string, values []byte) ([]byte, error)
	DescribeStatement(ctx context.Context, name string) ([]byte, error)
	DescribePortal(ctx context.Context, name string) ([]byte, error)
	CloseStatement(name string)
	ClosePortal(ctx context.Context, name string) error
	StatementText(name string) (string, error)
	PortalText(name string) (string, error)
	Execute(ctx context.Context, portal string, rows uint32, sync bool, room int) (engine.Answer, []byte)
	Query(ctx context.Context, text string, room int) (engine.Answer, []byte)
	Sync(ctx context.Context) ([]byte, error)
	Fail(ctx context.Context) error
	Status() byte
	TakeReports() []byte
	Lost() bool
}

// NativeStream carries the messages of a PostgreSQL client, once it is authenticated. Read is not to be
// called concurrently; it ends when its caller closes the connection.
type NativeStream interface {
	Read() (pgwire.FrontendMessage, error)
	// Write may keep what it is given until Flush.
	Write(messages []byte) error
	Flush() error
}

const (
	// NativeResultBytes bounds what one execution gives back. It is not cut: a client cannot be told that
	// a result is partial, so a larger one is an error.
	NativeResultBytes = 16 << 20
	// NativeMessageBytes bounds one message of the client: a statement and its parameters.
	NativeMessageBytes = 1 << 20

	// EndIdentity: the client asked for another role or database than the account's.
	EndIdentity = "identity_mismatch"

	codeNotExecuted = "not_executed"
)

var (
	errNativeProtocol = errors.New("native client: it broke the protocol")
	errNativeIdle     = errors.New("native client: its transaction was left open")
)

// Interrupt stops what one connection runs, from another one. What still waits for its recording is then not
// run (ADR-0245).
type Interrupt struct {
	mu   sync.Mutex
	stop context.CancelFunc
}

// Stop asks the statement that runs to stop. Nothing runs: nothing happens.
func (i *Interrupt) Stop() {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.stop != nil {
		i.stop()
	}
}

func (i *Interrupt) during(ctx context.Context, run func(stopped context.Context)) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	i.mu.Lock()
	i.stop = cancel
	i.mu.Unlock()
	run(ctx)
	i.mu.Lock()
	i.stop = nil
	i.mu.Unlock()
}

// native is the state of one connection.
type native struct {
	*Workbench
	stream    NativeStream
	target    NativeTarget
	sessionID string
	interrupt *Interrupt
	messages  <-chan pgwire.FrontendMessage
	held      *pgwire.FrontendMessage // read ahead of its turn
	idle      *time.Timer
	// skipping says that a message failed: the rest is ignored until the client says Sync.
	skipping bool
	// bound are the portals that were recorded and not executed yet, with the number of their entry.
	bound map[string]int64
}

// ServeNative runs one connection of a native client until it leaves (nil), ctx ends, the target is lost
// or the recorder no longer answers. Every execution goes through the recorder first, the target next,
// the recorder again, and only then to the client. Closing the target is the caller's.
func (w *Workbench) ServeNative(ctx context.Context, stream NativeStream, target NativeTarget, sessionID string, interrupt *Interrupt) error {
	ctx, leave := context.WithCancelCause(ctx)
	defer leave(nil)
	n := &native{Workbench: w, stream: stream, target: target, sessionID: sessionID, interrupt: interrupt, idle: time.NewTimer(time.Hour), bound: map[string]int64{}}
	n.idle.Stop()
	defer n.idle.Stop()
	n.messages = incoming(ctx, leave, stream.Read, func(err error) bool {
		return errors.Is(err, pgwire.ErrMalformedPacket) || errors.Is(err, pgwire.ErrPacketTooLarge)
	})
	err := n.serve(ctx)
	if unsaid := n.unexecuted(ctx, nil); unsaid != nil && !errors.Is(err, proxycore.ErrRecordingUnavailable) {
		err = unsaid
	}
	return ending(ctx, err)
}

func (n *native) serve(ctx context.Context) error {
	for {
		message, err := n.next(ctx)
		if err != nil {
			return err
		}
		if message.Type == 'X' {
			return errClientGone
		}
		if n.skipping && message.Type != 'S' {
			continue
		}
		if err := n.handle(ctx, message); err != nil {
			return err
		}
		if n.target.Lost() {
			_ = n.stream.Flush()
			return errTargetLost
		}
	}
}

// next is the next message of the client. A transaction it leaves open is undone, and the record says so.
func (n *native) next(ctx context.Context) (pgwire.FrontendMessage, error) {
	if n.held != nil {
		message := *n.held
		n.held = nil
		return message, nil
	}
	if n.target.Status() != pgclient.TxIdle {
		n.idle.Reset(n.Settings.IdleTransaction)
		defer n.idle.Stop()
	}
	select {
	case message := <-n.messages:
		return message, nil
	case <-ctx.Done():
		return pgwire.FrontendMessage{}, context.Cause(ctx)
	case <-n.idle.C:
		if _, err := n.recorded(ctx, "ROLLBACK", 0, func(ctx context.Context) (engine.Answer, []byte) {
			return n.target.Query(ctx, "ROLLBACK", NativeResultBytes)
		}); err != nil {
			return pgwire.FrontendMessage{}, err
		}
		return pgwire.FrontendMessage{}, errNativeIdle
	}
}

func (n *native) handle(ctx context.Context, message pgwire.FrontendMessage) error {
	fields := &fields{data: message.Payload}
	switch message.Type {
	case 'S':
		return n.sync(ctx)
	case 'H':
		return n.stream.Flush()
	case 'Q':
		text := fields.text()
		if !fields.end() {
			return errNativeProtocol
		}
		return n.query(ctx, text)
	case 'P':
		name, text, types := fields.text(), fields.text(), fields.rest()
		if fields.bad || len(types) < 2 || len(types) != 2+4*int(binary.BigEndian.Uint16(types)) {
			return errNativeProtocol
		}
		if refused := judge(text); refused != nil {
			return n.fail(ctx, refused)
		}
		return n.step(ctx, func(ctx context.Context) ([]byte, error) { return n.target.Parse(ctx, name, text, types) })
	case 'B':
		portal, statement, values := fields.text(), fields.text(), fields.rest()
		if fields.bad {
			return errNativeProtocol
		}
		return n.bind(ctx, portal, statement, values)
	case 'D', 'C':
		kind, name := fields.byte(), fields.text()
		if !fields.end() || (kind != 'S' && kind != 'P') {
			return errNativeProtocol
		}
		if message.Type == 'D' && kind == 'S' {
			return n.step(ctx, func(ctx context.Context) ([]byte, error) { return n.target.DescribeStatement(ctx, name) })
		}
		if message.Type == 'D' {
			return n.step(ctx, func(ctx context.Context) ([]byte, error) { return n.target.DescribePortal(ctx, name) })
		}
		if kind == 'P' {
			if err := n.unexecuted(ctx, &name); err != nil {
				return err
			}
		}
		return n.step(ctx, func(ctx context.Context) ([]byte, error) {
			if kind == 'S' {
				n.target.CloseStatement(name)
			} else if err := n.target.ClosePortal(ctx, name); err != nil {
				return nil, err
			}
			return pgclient.Frame('3', nil), nil
		})
	case 'E':
		portal, rows := fields.text(), fields.rest()
		if fields.bad || len(rows) != 4 || rows[0] > 0x7f {
			return errNativeProtocol
		}
		return n.execute(ctx, portal, binary.BigEndian.Uint32(rows))
	case 'F': // it names a function, and no text: there would be nothing to record
		return n.fail(ctx, &engine.NativeError{Code: "0A000", Message: "function calls by the protocol are refused by the bastion: call it from a statement"})
	case 'd', 'c', 'f': // the end of a COPY that was refused
		return nil
	}
	return errNativeProtocol
}

// judge refuses a text that would not be recorded as it runs.
func judge(text string) *engine.NativeError {
	if len(text) > workbench.MaxStatementBytes {
		return &engine.NativeError{Code: "54000", Message: "the statement is longer than what the bastion records"}
	}
	if !utf8.ValidString(text) {
		return &engine.NativeError{Code: "22021", Message: "the statement is not UTF-8 text"}
	}
	return nil
}

// bind records the statement before the target hears of it: to plan it, the target may already call the
// functions it names. How it ended is recorded when it is executed, or known not to be.
func (n *native) bind(ctx context.Context, portal, statement string, values []byte) error {
	if portal == "" { // the one a new unnamed portal replaces
		if err := n.unexecuted(ctx, &portal); err != nil {
			return err
		}
	}
	var (
		number   int64
		refused  *engine.NativeError
		lost     error
		started  time.Time
		messages []byte
		err      error
	)
	n.interrupt.during(ctx, func(stopped context.Context) {
		if text, unknown := n.target.StatementText(statement); unknown == nil {
			if number, refused, lost = n.begun(ctx, text); refused != nil || lost != nil {
				return
			}
		}
		started = time.Now()
		stopped, cancel := context.WithTimeout(stopped, n.Settings.Timeout)
		defer cancel()
		messages, err = n.target.Bind(stopped, portal, statement, values)
	})
	switch {
	case lost != nil:
		return lost
	case refused != nil:
		return n.fail(ctx, refused)
	}
	switch {
	case number != 0 && err == nil:
		n.bound[portal] = number
	case number != 0:
		answer := engine.Answer{State: engine.StateUnknown, Took: time.Since(started)}
		var server *pgclient.ServerError
		if errors.As(err, &server) {
			answer.State, answer.Code = engine.StateError, server.Code
		} else if !n.target.Lost() {
			answer.State, answer.Code = engine.StateRefused, engine.CodeNotSent
		}
		if err := n.ended(ctx, number, answer); err != nil {
			return err
		}
	}
	return n.told(ctx, messages, err)
}

// unexecuted records that a portal was closed, or lost, before it was executed; nil: every portal.
func (n *native) unexecuted(ctx context.Context, portal *string) error {
	for name, number := range n.bound {
		if portal != nil && *portal != name {
			continue
		}
		delete(n.bound, name)
		if err := n.ended(ctx, number, engine.Answer{State: engine.StateRefused, Code: codeNotExecuted}); err != nil {
			return err
		}
	}
	return nil
}

// step is a message that executes nothing.
func (n *native) step(ctx context.Context, do func(context.Context) ([]byte, error)) error {
	messages, err := n.attempt(ctx, do)
	return n.told(ctx, messages, err)
}

func (n *native) attempt(ctx context.Context, do func(context.Context) ([]byte, error)) (messages []byte, err error) {
	n.interrupt.during(ctx, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, n.Settings.Timeout)
		defer cancel()
		messages, err = do(ctx)
	})
	return messages, err
}

// told gives the client what a message gave, or why it failed.
func (n *native) told(ctx context.Context, messages []byte, err error) error {
	if writeErr := n.write(messages); writeErr != nil {
		return writeErr
	}
	var refused *engine.NativeError
	var server *pgclient.ServerError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &server): // the client has the target's own words
		n.skipping = true
		return nil
	case errors.As(err, &refused):
		return n.fail(ctx, refused)
	case n.target.Lost():
		return errTargetLost
	}
	return n.fail(ctx, engine.Refusal(engine.Answer{State: engine.StateRefused, Code: engine.CodeNotSent}))
}

// fail tells the client why, and undoes what an error undoes.
func (n *native) fail(ctx context.Context, refused *engine.NativeError) error {
	n.skipping = true
	if err := n.write(pgclient.Frame('E', pgclient.ErrorBody("ERROR", refused.Code, refused.Message))); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, n.Settings.Timeout)
	defer cancel()
	if err := n.target.Fail(ctx); err != nil {
		return errTargetLost
	}
	return nil
}

// sync ends a series of messages.
func (n *native) sync(ctx context.Context) error {
	if err := n.step(ctx, n.target.Sync); err != nil {
		return err
	}
	n.skipping = false
	if n.target.Status() != pgclient.TxOpen {
		if err := n.unexecuted(ctx, nil); err != nil { // no portal outlives its transaction
			return err
		}
	}
	if err := n.write(pgclient.Frame('Z', []byte{n.target.Status()})); err != nil {
		return err
	}
	return n.stream.Flush()
}

func (n *native) query(ctx context.Context, text string) error {
	refused := judge(text)
	if refused == nil {
		var err error
		if refused, err = n.recorded(ctx, text, 0, func(ctx context.Context) (engine.Answer, []byte) { return n.target.Query(ctx, text, NativeResultBytes) }); err != nil {
			return err
		}
	}
	if refused != nil {
		if err := n.fail(ctx, refused); err != nil {
			return err
		}
	}
	if n.target.Lost() {
		return nil // serve says it
	}
	return n.sync(ctx)
}

func (n *native) execute(ctx context.Context, portal string, rows uint32) error {
	text, err := n.target.PortalText(portal)
	var unknown *engine.NativeError
	if errors.As(err, &unknown) {
		return n.fail(ctx, unknown)
	}
	// The answer to a statement that a Sync follows is known once it is committed: that is the outcome
	// to record. A client that waits for an answer says Flush or Sync, so there is a next message.
	following, err := n.next(ctx)
	if err != nil {
		return err
	}
	sync := following.Type == 'S'
	if !sync {
		n.held = &following
	}
	number := n.bound[portal]
	delete(n.bound, portal)
	refused, err := n.recorded(ctx, text, number, func(ctx context.Context) (engine.Answer, []byte) {
		return n.target.Execute(ctx, portal, rows, sync, NativeResultBytes)
	})
	if err != nil {
		return err
	}
	if refused != nil {
		if err := n.fail(ctx, refused); err != nil {
			return err
		}
	}
	if sync && !n.target.Lost() {
		return n.sync(ctx)
	}
	return nil
}

// begun records text, before anything of it is sent. The number is 0 when there is nothing to record:
// the target answers that such a statement is empty.
func (n *native) begun(ctx context.Context, text string) (int64, *engine.NativeError, error) {
	if strings.TrimSpace(text) == "" {
		return 0, nil, nil
	}
	number, refused, err := n.begin(ctx, n.sessionID, text)
	if refused {
		return 0, &engine.NativeError{Code: "53400", Message: "the session has recorded as many statements as it may: open another one"}, nil
	}
	return number, nil, err
}

func (n *native) ended(ctx context.Context, number int64, a engine.Answer) error {
	return n.finish(ctx, n.sessionID, number, a)
}

// begin records what a native client is about to run, unless its session has recorded all it may.
func (w *Workbench) begin(ctx context.Context, sessionID, text string) (number int64, refused bool, err error) {
	if !w.Budgets.Spend(sessionID, len(text)) {
		return 0, true, nil
	}
	if number, err = statementNumber(); err != nil {
		return 0, false, err
	}
	return number, false, w.record(ctx, Entry{SessionID: sessionID, At: time.Now().UTC(), Number: number, Statement: text})
}

// finish records how it ended.
func (w *Workbench) finish(ctx context.Context, sessionID string, number int64, a engine.Answer) error {
	return w.record(ctx, Entry{SessionID: sessionID, At: time.Now().UTC(), Number: number, Outcome: &Outcome{State: a.State, Took: a.Took, Rows: a.Affected, Code: a.Code}})
}

var (
	errNoMemory = errors.New("the bastion has no memory left for a result: try again")
	errSpent    = errors.New("the session has recorded as many commands as it may: open another one")
)

// through records text, runs it, and records how it ended: only then is there an answer to give. late
// says that it was given no more time. errNoMemory and errSpent are for the client, and nothing ran; any
// other error ends the connection.
func (w *Workbench) through(ctx context.Context, sessionID, text string, run func(context.Context) (engine.Answer, []byte)) (answer engine.Answer, reply []byte, late bool, err error) {
	waitCtx, cancel := context.WithTimeout(ctx, w.Settings.MemoryWait)
	release, err := w.Memory.Acquire(waitCtx, NativeResultBytes)
	cancel()
	if err != nil {
		return answer, nil, false, errNoMemory
	}
	defer release()
	number, refused, err := w.begin(ctx, sessionID, text)
	if err != nil {
		return answer, nil, false, err
	}
	if refused {
		return answer, nil, false, errSpent
	}
	runCtx, cancel := context.WithTimeout(ctx, w.Settings.MaxTimeout)
	answer, reply = run(runCtx)
	late = errors.Is(runCtx.Err(), context.DeadlineExceeded)
	cancel()
	return answer, reply, late, w.finish(ctx, sessionID, number, answer)
}

// recorded records text, unless it is entry number already, runs it, records how it ended, and only then
// gives the client the answer. What it returns, it did not tell: what the client must still be told, or
// the end of the connection.
func (n *native) recorded(ctx context.Context, text string, number int64, run func(context.Context) (engine.Answer, []byte)) (*engine.NativeError, error) {
	waitCtx, cancel := context.WithTimeout(ctx, n.Settings.MemoryWait)
	release, err := n.Memory.Acquire(waitCtx, NativeResultBytes)
	cancel()
	if err != nil {
		if number != 0 {
			err = n.ended(ctx, number, engine.Answer{State: engine.StateRefused, Code: codeNoMemory})
		} else {
			err = nil
		}
		return &engine.NativeError{Code: "53200", Message: "the bastion has no memory left for a result: try again"}, err
	}
	defer release()
	var refused *engine.NativeError
	var answer engine.Answer
	var messages []byte
	n.interrupt.during(ctx, func(stopped context.Context) {
		if number == 0 {
			if number, refused, err = n.begun(ctx, text); refused != nil || err != nil {
				return
			}
		}
		stopped, cancel := context.WithTimeout(stopped, n.Settings.MaxTimeout)
		defer cancel()
		answer, messages = run(stopped)
	})
	if refused != nil || err != nil {
		return refused, err
	}
	if number != 0 {
		if err := n.ended(ctx, number, answer); err != nil {
			return nil, err
		}
	}
	if n.target.Lost() && answer.State != engine.StateOK {
		return nil, errTargetLost
	}
	if err := n.write(messages); err != nil {
		return nil, err
	}
	if answer.State == engine.StateOK {
		return nil, nil
	}
	n.skipping = true
	return engine.Refusal(answer), nil
}

func (n *native) write(messages []byte) error {
	return n.stream.Write(append(n.target.TakeReports(), messages...))
}

// fields reads the payload of a message.
type fields struct {
	data []byte
	bad  bool
}

func (f *fields) text() string {
	text, rest, ok := bytes.Cut(f.data, []byte{0})
	if !ok {
		f.bad = true
		return ""
	}
	f.data = rest
	return string(text)
}

func (f *fields) byte() byte {
	if len(f.data) == 0 {
		f.bad = true
		return 0
	}
	b := f.data[0]
	f.data = f.data[1:]
	return b
}

func (f *fields) rest() []byte { return f.data }
func (f *fields) end() bool    { return !f.bad && len(f.data) == 0 }

// NativeEnd is what a native client is told of the end of its connection: a SQLSTATE, and words that say
// nothing of the target.
func NativeEnd(err error) (code, message string) {
	switch {
	case errors.Is(err, errNativeIdle):
		return "25P03", "terminating connection: a transaction was left open too long, and is undone"
	case errors.Is(err, errNativeProtocol):
		return "08P01", "terminating connection: a message is malformed, or longer than the bastion takes"
	}
	switch end := EndCode(err); end {
	case EndRecordingLost:
		return "58000", "terminating connection: the session can no longer be recorded"
	case EndRevoked:
		return "57P01", "terminating connection: the session was ended"
	case EndExpired:
		return "57P01", "terminating connection: the session reached its time limit"
	case EndIdentity:
		return "28000", "the ticket is for another user or another database: the console says which"
	case EndTargetLost:
		return "08006", "terminating connection: the database closed it"
	case EndUnavailable:
		return "58000", "the bastion could not open the session: ask for a new ticket"
	default:
		return "58000", "the bastion ended the connection: " + end
	}
}
