package pgclient

import (
	"context"
	"encoding/binary"
	"errors"
	"strings"

	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/celltext"
)

// ErrResultTooLarge: the statement gave more than may be kept. Nothing it did is kept.
var ErrResultTooLarge = errors.New("postgresql: the result is larger than what one statement may return")

// Exchange is one step of the extended protocol, for a client that has its own idea of them (ADR-0139).
// The proxy writes every message of it: nothing is passed through unread.
type Exchange struct {
	// Request is messages made by Frame, without Flush nor Sync, which are Exchange's.
	Request []byte
	// Ends are the kinds that end the step; Kinds those that may come before. Anything else that is not
	// said at any time breaks the protocol.
	Ends, Kinds string
	// Quiet are the kinds that are not given back.
	Quiet string
	// Sync ends the implicit transaction with the step.
	Sync bool
	// Room bounds what is given back.
	Room int
}

// Reply is what the target answered.
type Reply struct {
	// Messages are the target's, as it wrote them, whole. The one of a refusal is among them.
	Messages []byte
	Tag      string
	Affected int64
	// Synced says that the target is waiting for a new step, with no implicit transaction open.
	Synced bool
}

// Frame writes a message to the target.
func Frame(kind byte, body []byte) []byte { return frame(kind, body) }

// poison is a statement that cannot be parsed: an error is what undoes an implicit transaction.
var poison = append(frame('P', []byte("\x00refused by the bastion\x00\x00\x00")), frame('H', nil)...)

// Exchange runs one step. Its error is a *ServerError, ErrCopyRefused or ErrResultTooLarge when the
// step failed, and the target is then synced; ErrStatement when nothing was sent; ErrConnectionLost.
func (c *Conn) Exchange(ctx context.Context, x Exchange) (*Reply, error) {
	if c.broken {
		return nil, ErrClosed
	}
	if x.Room < 1 || (x.Ends == "" && !x.Sync) {
		return nil, ErrStatement
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	reply := &Reply{}
	err := c.guard(ctx, func() error { return c.exchange(x, reply, stop) })
	return reply, err
}

// Abort undoes the implicit transaction, or fails the open one, as an error of the target would.
func (c *Conn) Abort(ctx context.Context) error {
	_, err := c.Exchange(ctx, Exchange{Request: poison, Ends: "1", Room: 1})
	var server *ServerError
	if errors.As(err, &server) {
		return nil
	}
	if err == nil { // it parsed what cannot be
		c.hangUp()
		return ErrProtocol
	}
	return err
}

func (c *Conn) exchange(x Exchange, reply *Reply, stop func()) error {
	out := append([]byte(nil), x.Request...)
	if x.Ends == "" {
		out = append(out, frame('S', nil)...)
	} else {
		out = append(out, frame('H', nil)...)
	}
	if err := c.send(out); err != nil {
		return err
	}
	synced, rows := x.Ends == "", int64(0)
	sync := func() error {
		synced = true
		return c.send(frame('S', nil))
	}
	var failure error
	give := func(kind byte, body []byte) {
		if !strings.ContainsRune(x.Quiet, rune(kind)) {
			reply.Messages = append(reply.Messages, frame(kind, body)...)
		}
	}
	for {
		kind, size, err := c.in.next()
		if err != nil {
			return err
		}
		expected := strings.IndexByte(x.Ends, kind) >= 0
		switch {
		case kind == 'd' && errors.Is(failure, ErrCopyRefused): // what COPY TO STDOUT sends is dropped
			continue
		case kind == 'D':
			if synced || strings.IndexByte(x.Kinds, 'D') < 0 {
				return ErrProtocol
			}
			rows++
			if failure != nil {
				continue
			}
			if int64(len(reply.Messages))+size+5 > int64(x.Room) {
				failure, reply.Messages = ErrResultTooLarge, nil
				stop() // the target is asked not to read the rest of it
				continue
			}
			reply.Messages = binary.BigEndian.AppendUint32(append(reply.Messages, 'D'), uint32(size+4))
			start := len(reply.Messages)
			reply.Messages = append(reply.Messages, make([]byte, size)...)
			if err := c.in.read(reply.Messages[start:]); err != nil {
				return err
			}
			continue
		}
		body, err := c.in.body(kind, size)
		if err != nil {
			return err
		}
		switch kind {
		case 'S':
			if err := c.parameter(body); err != nil {
				return err
			}
			continue
		case 'N', 'A':
			if len(reply.Messages)+len(body) <= x.Room && failure == nil {
				give(kind, whole(kind, body, size))
			}
			continue
		case 'G': // COPY FROM STDIN: the target waits for data, and ignores Sync until it is told no
			failure, reply.Messages = ErrCopyRefused, nil
			if err := c.send(frame('f', []byte("refused by the bastion\x00"))); err != nil {
				return err
			}
			continue
		case 'H':
			failure, reply.Messages = ErrCopyRefused, nil
			continue
		case 'c':
			if errors.Is(failure, ErrCopyRefused) {
				continue
			}
			return ErrProtocol
		case 'E':
			if failure == nil {
				failure = parseServerError(body)
				give(kind, whole(kind, body, size))
			}
			if !synced {
				if err := sync(); err != nil {
					return err
				}
			}
			continue
		case 'Z':
			if !synced || len(body) != 1 || (body[0] != TxIdle && body[0] != TxOpen && body[0] != TxFailed) {
				return ErrProtocol
			}
			c.tx = body[0]
			reply.Synced = true
			return failure
		}
		if synced || (!expected && strings.IndexByte(x.Kinds, kind) < 0) {
			return ErrProtocol
		}
		if failure == nil {
			give(kind, body)
		}
		if !expected {
			continue
		}
		switch kind {
		case 'C':
			reply.Tag, reply.Affected = parseTag(body)
		case 's':
			reply.Affected = rows
		}
		switch {
		case failure != nil: // it ran to its end before it could be stopped: an error before Sync undoes it
			if err := c.send(poison); err != nil {
				return err
			}
		case x.Sync:
			if err := sync(); err != nil {
				return err
			}
		default:
			return nil
		}
	}
}

// whole is body, or a message of its own when what the target said was too long to be kept.
func whole(kind byte, body []byte, size int64) []byte {
	if int64(len(body)) == size {
		return body
	}
	e := parseServerError(body)
	return ErrorBody(e.Severity, e.Code, celltext.Cut(e.Message, maxNoticeBytes))
}

// ErrorBody writes the body of an error, or of a notice.
func ErrorBody(severity, code, message string) []byte {
	if severity == "" {
		severity = "ERROR"
	}
	var body []byte
	for _, field := range [][2]string{{"S", severity}, {"V", severity}, {"C", code}, {"M", message}} {
		body = append(append(append(body, field[0]...), field[1]...), 0)
	}
	return append(body, 0)
}
