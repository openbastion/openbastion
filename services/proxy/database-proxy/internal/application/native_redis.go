package application

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/workbench"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/engine"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/redisclient"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/respwire"
)

// NativeRedisTarget is the target of a native client: engine.NativeRedis.
type NativeRedisTarget interface {
	Run(ctx context.Context, args [][]byte, room int) (engine.Answer, []byte)
	Stays(database string) bool
	Server() (name, version string)
	Transaction() string
	Lost() bool
}

// NativeRedisStream carries the commands of a Redis client, once it is authenticated. Read is not to be
// called concurrently; it ends when its caller closes the connection.
type NativeRedisStream interface {
	Read() ([][]byte, error)
	// Write may keep what it is given until Flush.
	Write(messages []byte) error
	Flush() error
}

type nativeRedis struct {
	*Workbench
	stream    NativeRedisStream
	target    NativeRedisTarget
	sessionID string
	commands  <-chan [][]byte
	idle      *time.Timer
}

// ServeNativeRedis is ServeNative, for a Redis or Valkey client: each command is recorded, sent, its
// outcome recorded, and only then answered, in the order they came.
func (w *Workbench) ServeNativeRedis(ctx context.Context, stream NativeRedisStream, target NativeRedisTarget, sessionID string) error {
	ctx, leave := context.WithCancelCause(ctx)
	defer leave(nil)
	n := &nativeRedis{Workbench: w, stream: stream, target: target, sessionID: sessionID, idle: time.NewTimer(time.Hour)}
	n.idle.Stop()
	defer n.idle.Stop()
	n.commands = incoming(ctx, leave, stream.Read, func(err error) bool { return errors.Is(err, respwire.ErrProtocol) })
	return ending(ctx, n.serve(ctx))
}

// incoming reads what a client sends, until it leaves or breaks the protocol: what runs is then stopped
// too, for nobody waits for it.
func incoming[T any](ctx context.Context, leave context.CancelCauseFunc, read func() (T, error), broken func(error) bool) <-chan T {
	messages := make(chan T)
	go func() {
		for {
			message, err := read()
			if err != nil {
				if broken(err) {
					leave(errNativeProtocol)
				} else {
					leave(errClientGone)
				}
				return
			}
			select {
			case messages <- message:
			case <-ctx.Done():
				return
			}
		}
	}()
	return messages
}

// ending is why a connection ended: what ended ctx comes first, except for a recorder that is lost.
func ending(ctx context.Context, err error) error {
	if cause := context.Cause(ctx); cause != nil && !errors.Is(err, proxycore.ErrRecordingUnavailable) {
		err = cause
	}
	if errors.Is(err, errClientGone) {
		return nil
	}
	return err
}

func (n *nativeRedis) serve(ctx context.Context) error {
	for {
		args, err := n.next(ctx)
		if err != nil {
			return err
		}
		if err := n.handle(ctx, args); err != nil {
			return err
		}
	}
}

// next is the next command. What was answered is sent once the client has said all it had to, so that a
// series of commands is answered in few packets.
func (n *nativeRedis) next(ctx context.Context) ([][]byte, error) {
	select {
	case args := <-n.commands:
		return args, nil
	default:
	}
	if err := n.stream.Flush(); err != nil {
		return nil, err
	}
	if n.target.Transaction() != engine.TransactionIdle {
		n.idle.Reset(n.Settings.IdleTransaction)
		defer n.idle.Stop()
	}
	select {
	case args := <-n.commands:
		return args, nil
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	case <-n.idle.C:
		if _, err := n.recorded(ctx, [][]byte{[]byte("DISCARD")}); err != nil {
			return nil, err
		}
		return nil, errNativeIdle
	}
}

// handle runs a command, or answers it here when it is about the client's own connection. Those are not
// recorded: nothing of them reaches the target, and one may hold a ticket.
func (n *nativeRedis) handle(ctx context.Context, args [][]byte) error {
	word := func(i int) string {
		if i < len(args) {
			return strings.ToUpper(string(args[i]))
		}
		return ""
	}
	switch name := word(0); {
	case name == "QUIT":
		_ = n.stream.Write([]byte(respwire.OK))
		_ = n.stream.Flush()
		return errClientGone
	case name == "AUTH":
		return n.stream.Write(respwire.Error("ERR", "this connection has its account already: open another one, with a new ticket"))
	case name == "HELLO":
		if len(args) > 1 && word(1) != "2" {
			return n.stream.Write(respwire.Error("NOPROTO", "the bastion speaks version 2 of the protocol"))
		}
		for i := 2; i < len(args); i++ {
			if word(i) == "SETNAME" {
				i++ // a name, which may be any word
			} else {
				return n.stream.Write(respwire.Error("ERR", "this connection has its account already: open another one, with a new ticket"))
			}
		}
		return n.stream.Write(respwire.Hello(n.target.Server()))
	case name == "CLIENT" && (word(1) == "SETINFO" || word(1) == "SETNAME"),
		name == "SELECT" && len(args) == 2 && n.target.Stays(word(1)):
		return n.stream.Write([]byte(respwire.OK))
	}
	reply, err := n.recorded(ctx, args)
	if err != nil {
		return err
	}
	return n.stream.Write(reply)
}

// recorded records a command, runs it, records how it ended, and gives its reply.
func (n *nativeRedis) recorded(ctx context.Context, args [][]byte) ([]byte, error) {
	length := len(args)
	for _, arg := range args {
		length += len(arg)
	}
	var text string
	if length <= workbench.MaxStatementBytes { // written, it is never shorter
		words := make([]string, len(args))
		for i, arg := range args {
			words[i] = redisclient.Quote(arg)
		}
		text = strings.Join(words, " ")
	}
	if text == "" || len(text) > workbench.MaxStatementBytes {
		return respwire.Error("ERR", "the command is longer than what the bastion records"), nil
	}
	waitCtx, cancel := context.WithTimeout(ctx, n.Settings.MemoryWait)
	release, err := n.Memory.Acquire(waitCtx, NativeResultBytes)
	cancel()
	if err != nil {
		return respwire.Error("ERR", "the bastion has no memory left for a reply: try again"), nil
	}
	defer release()
	number, refused, err := n.begin(ctx, n.sessionID, text)
	if err != nil {
		return nil, err
	}
	if refused {
		return respwire.Error("ERR", "the session has recorded as many commands as it may: open another one"), nil
	}
	ctxRun, cancel := context.WithTimeout(ctx, n.Settings.MaxTimeout)
	answer, reply := n.target.Run(ctxRun, args, NativeResultBytes)
	late := errors.Is(ctxRun.Err(), context.DeadlineExceeded)
	cancel()
	if err := n.finish(ctx, n.sessionID, number, answer); err != nil {
		return nil, err
	}
	if n.target.Lost() {
		if late { // the target closed nothing: say what happened
			_ = n.stream.Write(respwire.Error("ERR", "the command lasted longer than the bastion allows: it was given up, and may have run"))
		}
		return nil, errTargetLost
	}
	if reply == nil {
		reply = respwire.Error("ERR", engine.RedisRefusal(answer))
	}
	return reply, nil
}
