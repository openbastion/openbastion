package redisclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"

	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/celltext"
)

// ErrReplyTooLarge: the command ran, and its reply was read to its end without being kept.
var ErrReplyTooLarge = errors.New("redis: the reply is larger than what one command may return")

// Relayed is a reply as the target wrote it, for a client that reads the protocol itself.
type Relayed struct {
	Raw  []byte
	Kind Kind
	// Text is the line of a status or of an error, and Count how many items a list has.
	Text  string
	Count int64

	room int
	over bool
}

// Relay is Do, for a reply to pass on: it is checked, and given whole or not at all. An error of the
// target is a *ServerError, and Relayed then has its line.
func (c *Conn) Relay(ctx context.Context, args [][]byte, room int) (*Relayed, error) {
	r := &Relayed{room: room}
	if err := c.once(ctx, args, func() error { return c.in.relay(r, 0) }); err != nil {
		return nil, err
	}
	if r.over {
		return nil, ErrReplyTooLarge
	}
	if r.Kind == Error {
		return r, NewServerError(r.Text)
	}
	return r, nil
}

// fits says whether n more bytes may be kept. From the first that may not, nothing is.
func (r *Relayed) fits(n int64) bool {
	if !r.over && int64(len(r.Raw))+n > int64(r.room) {
		r.over, r.Raw = true, nil
	}
	return !r.over
}

func (r *reader) relay(to *Relayed, depth int) error {
	if depth > maxDepth {
		return ErrProtocol
	}
	kind, rest, err := r.line()
	if err != nil {
		return err
	}
	if to.fits(int64(len(rest)) + 3) {
		to.Raw = append(append(append(to.Raw, kind), rest...), '\r', '\n')
	}
	is, count := Kind(""), int64(0)
	switch kind {
	case '+':
		is = Status
	case '-':
		is = Error
	case ':':
		if _, err := strconv.ParseInt(string(rest), 10, 64); err != nil {
			return ErrProtocol
		}
		is = Integer
	case '$', '*':
		most := int64(maxLength)
		if is = String; kind == '*' {
			is, most = List, maxCount
		}
		if count, err = size(rest, most); err != nil {
			return err
		}
		if count < 0 {
			is, count = Nil, 0
		}
	default:
		return ErrProtocol
	}
	if depth == 0 {
		to.Kind, to.Count = is, count
		if is == Status || is == Error {
			to.Text = celltext.Valid(rest)
		}
	}
	switch is {
	case String:
		if !to.fits(count + 2) {
			return r.discard(count)
		}
		start := len(to.Raw)
		to.Raw = append(to.Raw, make([]byte, count+2)...)
		if _, err := io.ReadFull(r.in, to.Raw[start:]); err != nil {
			return fmt.Errorf("%w: %w", errRead, err)
		}
		if to.Raw[len(to.Raw)-2] != '\r' || to.Raw[len(to.Raw)-1] != '\n' {
			return ErrProtocol
		}
	case List:
		for range count {
			if err := r.relay(to, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}
