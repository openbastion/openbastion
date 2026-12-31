package application

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/engine"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/tdsclient"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/tdswire"
)

// NativeSQLServerTarget is the target of a native client: engine.NativeSQLServer.
type NativeSQLServerTarget interface {
	Run(ctx context.Context, q tdsclient.Request, as engine.SQLServerRun) (engine.Answer, engine.SQLServerReply)
	Prepare(text, declared string) (int32, error)
	Prepared(handle int32) (text, declared string, ok bool)
	Forget(handle int32)
	Reset(keeping bool) error
	ReadOnly() bool
	Transaction() string
	Lost() bool
}

// NativeSQLServerStream carries the messages of a client of SQL Server, once it is logged in. Read is not
// to be called concurrently; it ends when its caller closes the connection.
type NativeSQLServerStream interface {
	Read() (*tdswire.Message, error)
	// Write sends tokens that answer the last message; last ends the answer.
	Write(tokens []byte, last bool) error
}

type nativeSQLServer struct {
	*Workbench
	stream    NativeSQLServerStream
	target    NativeSQLServerTarget
	sessionID string
	messages  <-chan *tdswire.Message
	idle      *time.Timer

	// free holds one token while no request is being answered.
	free chan struct{}
	mu   sync.Mutex
	// busy says that a request is being answered, asked that its client wants it stopped; asking is then
	// done.
	busy, asked bool
	asking      context.Context
	stop        context.CancelFunc
}

// ServeNativeSQLServer is ServeNative, for a client of SQL Server: each text is recorded, sent, its
// outcome recorded, and only then answered.
func (w *Workbench) ServeNativeSQLServer(ctx context.Context, stream NativeSQLServerStream, target NativeSQLServerTarget, sessionID string) error {
	ctx, leave := context.WithCancelCause(ctx)
	defer leave(nil)
	n := &nativeSQLServer{Workbench: w, stream: stream, target: target, sessionID: sessionID, idle: time.NewTimer(time.Hour), free: make(chan struct{}, 1)}
	n.free <- struct{}{}
	n.idle.Stop()
	defer n.idle.Stop()
	n.messages = incoming(ctx, leave, func() (*tdswire.Message, error) { return n.read(ctx) }, func(err error) bool { return errors.Is(err, tdswire.ErrProtocol) })
	return ending(ctx, n.serve(ctx))
}

// read gives the next request. One to stop what runs is not for its turn: it takes effect at once.
func (n *nativeSQLServer) read(ctx context.Context) (*tdswire.Message, error) {
	for {
		m, err := n.stream.Read()
		if err != nil {
			return nil, err
		}
		if m.Kind == tdswire.KindAttention {
			if n.interrupt() {
				continue
			}
			return m, nil // too late: it is answered all the same
		}
		select {
		case <-n.free:
		case <-ctx.Done():
			return nil, context.Cause(ctx)
		}
		n.mu.Lock()
		n.busy, n.asked = true, false
		n.asking, n.stop = context.WithCancel(ctx)
		n.mu.Unlock()
		return m, nil
	}
}

func (n *nativeSQLServer) interrupt() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.busy {
		n.asked = true
		n.stop()
	}
	return n.busy
}

// answer ends the answer to a request. A client that asked to stop it has another one for that.
func (n *nativeSQLServer) answer(tokens []byte) error {
	n.mu.Lock()
	asked := n.asked
	n.busy = false
	n.stop()
	n.mu.Unlock()
	err := n.stream.Write(tokens, true)
	if err == nil && asked {
		err = n.stream.Write(tdswire.Attention(), true)
	}
	n.free <- struct{}{}
	return err
}

func (n *nativeSQLServer) serve(ctx context.Context) error {
	for {
		m, err := n.next(ctx)
		if err != nil {
			return err
		}
		if m.Kind == tdswire.KindAttention {
			err = n.stream.Write(tdswire.Attention(), true)
		} else {
			err = n.handle(ctx, m)
		}
		if err != nil {
			return err
		}
		if n.target.Lost() {
			return errTargetLost
		}
	}
}

func (n *nativeSQLServer) next(ctx context.Context) (*tdswire.Message, error) {
	if n.target.Transaction() != engine.TransactionIdle {
		n.idle.Reset(n.Settings.IdleTransaction)
		defer n.idle.Stop()
	}
	select {
	case m := <-n.messages:
		return m, nil
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	case <-n.idle.C:
		if err := n.undone(ctx); err != nil {
			return nil, err
		}
		return nil, errNativeIdle
	}
}

// undone rolls back the transaction of the client, as a statement.
func (n *nativeSQLServer) undone(ctx context.Context) error {
	_, _, _, err := n.through(ctx, n.sessionID, "ROLLBACK", func(ctx context.Context) (engine.Answer, []byte) {
		answer, _ := n.target.Run(ctx, tdsclient.RollBack(), engine.SQLServerRun{Room: NativeResultBytes})
		return answer, nil
	})
	return err
}

// said is an answer, or a part of one. final is where its last DONE starts.
type said struct {
	tokens []byte
	final  int
}

// failedSQLServer is the answer to what did not run to its end, after tokens that say why.
func failedSQLServer(kind byte, tokens ...[]byte) said {
	all := slices.Concat(tokens...)
	return said{tokens: append(all, tdswire.Done(kind, true)...), final: len(all)}
}

func (n *nativeSQLServer) handle(ctx context.Context, m *tdswire.Message) error {
	var before []byte
	if m.Reset {
		if refused, err := n.reset(ctx, m.Keeping); err != nil {
			return err
		} else if refused != nil {
			return n.answer(failedSQLServer(m.Kind, refused.Token()).tokens)
		}
		before = tdswire.WasReset()
	}
	parts, err := n.parts(m)
	var unserved tdsclient.Unserved
	switch {
	case errors.As(err, &unserved):
		parts = []func(context.Context) (said, error){func(context.Context) (said, error) {
			return failedSQLServer(m.Kind, (&tdswire.Error{Number: tdswire.NumberBastion, Message: unserved.Error()}).Token()), nil
		}}
	case err != nil:
		return errNativeProtocol
	}
	for i, run := range parts {
		part, err := run(ctx)
		if err != nil {
			return err
		}
		tokens := append(before, part.tokens...)
		part.final += len(before)
		before = nil
		if i == len(parts)-1 || n.asking.Err() != nil {
			return n.answer(tokens)
		}
		tdswire.Follow(tokens, part.final)
		if err := n.stream.Write(tokens, false); err != nil {
			return err
		}
	}
	return errNativeProtocol
}

// reset gives a new connection to a client that lends its own. What it undoes is recorded.
func (n *nativeSQLServer) reset(ctx context.Context, keeping bool) (*tdswire.Error, error) {
	if !keeping && n.target.Transaction() != engine.TransactionIdle {
		if err := n.undone(ctx); errors.Is(err, errNoMemory) || errors.Is(err, errSpent) {
			return &tdswire.Error{Number: tdswire.NumberBastion, Message: err.Error()}, nil
		} else if err != nil {
			return nil, err
		}
	}
	if n.target.Lost() || n.target.Reset(keeping) != nil {
		return nil, errTargetLost
	}
	return nil, nil
}

// transactionWords are the texts by which a driver begins and ends its transactions, when it does so by a
// text.
var transactionWords = regexp.MustCompile(`(?i)^\s*(BEGIN|COMMIT|ROLLBACK)(?:\s+TRAN(?:SACTION)?)?\s*;?\s*$`)

// parts are what a message asks, one after the other.
func (n *nativeSQLServer) parts(m *tdswire.Message) ([]func(context.Context) (said, error), error) {
	one := func(run func(context.Context) (said, error)) []func(context.Context) (said, error) {
		return []func(context.Context) (said, error){run}
	}
	now := func(tokens []byte) func(context.Context) (said, error) {
		return func(context.Context) (said, error) {
			return said{tokens: append(tokens, tdswire.Done(m.Kind, false)...), final: len(tokens)}, nil
		}
	}
	if m.Ignored {
		return one(func(context.Context) (said, error) { return failedSQLServer(m.Kind), nil }), nil
	}
	switch m.Kind {
	case tdswire.KindBatch:
		text, err := tdsclient.ReadBatch(m.Body)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(text) == "" {
			return one(now(nil)), nil
		}
		// In read_only no transaction outlives a statement. A driver that begins and ends its own is not
		// told that there is none.
		if words := transactionWords.FindStringSubmatch(text); words != nil && n.target.ReadOnly() {
			switch strings.ToUpper(words[1]) {
			case "BEGIN":
				return one(now(tdswire.Began())), nil
			case "COMMIT":
				return one(now(tdswire.Ended(true))), nil
			}
			return one(now(tdswire.Ended(false))), nil
		}
		return one(func(ctx context.Context) (said, error) {
			return n.recorded(ctx, m.Kind, text, tdsclient.Batch(text), engine.SQLServerRun{})
		}), nil
	case tdswire.KindTransaction:
		t, err := tdsclient.ReadTransaction(m.Body)
		if err != nil {
			return nil, err
		}
		if n.target.ReadOnly() {
			var told []byte
			if t.Ends {
				told = tdswire.Ended(strings.HasPrefix(t.Text, "COMMIT"))
			}
			if t.Begins {
				told = append(told, tdswire.Began()...)
			}
			return one(now(told)), nil
		}
		return one(func(ctx context.Context) (said, error) {
			return n.recorded(ctx, m.Kind, t.Text, t.Request(), engine.SQLServerRun{})
		}), nil
	case tdswire.KindCall:
		calls, err := tdsclient.ReadCalls(m.Body)
		if err != nil {
			return nil, err
		}
		var parts []func(context.Context) (said, error)
		for _, c := range calls {
			parts = append(parts, func(ctx context.Context) (said, error) { return n.call(ctx, c) })
		}
		return parts, nil
	case tdswire.KindBulk:
		return nil, tdsclient.Unserved("the bastion does not serve bulk loads: what they write could not be recorded")
	}
	return nil, errNativeProtocol
}

// What a call counts before the values of a text, less what the target's own does: the text and its
// parameters.
const (
	shiftPrepareAndRun = 1
	shiftRunPrepared   = -1
)

func (n *nativeSQLServer) call(ctx context.Context, c tdsclient.Call) (said, error) {
	answered := func(value []byte) (said, error) {
		tokens := append(tdswire.Status(), value...)
		return said{tokens: append(tokens, tdswire.Done(tdswire.KindCall, false)...), final: len(tokens)}, nil
	}
	refused := func(err error) (said, error) {
		var e *tdswire.Error
		if !errors.As(err, &e) {
			return said{}, err
		}
		return failedSQLServer(tdswire.KindCall, e.Token()), nil
	}
	text, declared, as := c.Text, c.Declared, engine.SQLServerRun{}
	switch c.Action {
	case tdsclient.Forget:
		n.target.Forget(c.Handle)
		return answered(nil)
	case tdsclient.RunProcedure:
		return n.recorded(ctx, tdswire.KindCall, c.Record(), tdsclient.Procedure(c.Name, c.Values, c.Recompile), as)
	case tdsclient.RunPrepared:
		var ok bool
		if text, declared, ok = n.target.Prepared(c.Handle); !ok {
			return refused(&tdswire.Error{Number: tdswire.NumberNotPrepared, Message: fmt.Sprintf("Could not find prepared statement with handle %d.", c.Handle)})
		}
		as.Shift = shiftRunPrepared
	case tdsclient.PrepareText, tdsclient.PrepareAndRun:
		if e := judgeSQLServer(text); e != nil {
			return refused(e)
		}
		n.target.Forget(c.Handle)
		handle, err := n.target.Prepare(text, declared)
		if err != nil {
			return refused(err)
		}
		if c.Action == tdsclient.PrepareText {
			return answered(tdswire.Handle(c.HandleName, handle))
		}
		as.Shift, as.First = shiftPrepareAndRun, tdswire.Handle(c.HandleName, handle)
	}
	return n.recorded(ctx, tdswire.KindCall, text, tdsclient.Run(text, declared, c.Values, c.Recompile), as)
}

// judgeSQLServer refuses a text that would not be recorded as it runs.
func judgeSQLServer(text string) *tdswire.Error {
	if refused := judge(text); refused != nil {
		return &tdswire.Error{Number: tdswire.NumberBastion, Message: refused.Message}
	}
	return nil
}

func (n *nativeSQLServer) recorded(ctx context.Context, kind byte, text string, q tdsclient.Request, as engine.SQLServerRun) (said, error) {
	if refused := judgeSQLServer(text); refused != nil {
		return failedSQLServer(kind, refused.Token()), nil
	}
	as.Room = NativeResultBytes
	var reply engine.SQLServerReply
	answer, _, late, err := n.through(ctx, n.sessionID, text, func(ctx context.Context) (answer engine.Answer, _ []byte) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		if n.asking.Err() != nil { // while it was being recorded: AfterFunc would say it too late
			cancel()
		}
		defer context.AfterFunc(n.asking, cancel)()
		answer, reply = n.target.Run(ctx, q, as)
		return answer, nil
	})
	switch {
	case errors.Is(err, errNoMemory), errors.Is(err, errSpent):
		return failedSQLServer(kind, (&tdswire.Error{Number: tdswire.NumberBastion, Message: err.Error()}).Token()), nil
	case err != nil:
		return said{}, err
	case reply.Tokens != nil:
		return said{tokens: reply.Tokens, final: reply.Final}, nil
	case n.target.Lost():
		return said{}, errTargetLost
	case n.asking.Err() != nil: // the client knows why
		return failedSQLServer(kind, reply.Changes), nil
	}
	return failedSQLServer(kind, reply.Changes, engine.SQLServerRefusal(answer, late).Token()), nil
}
