package redisclient

import (
	"bufio"
	"fmt"
	"io"
	"strconv"

	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/celltext"
)

// Limits bound what is kept of a reply. Bytes counts what the values take once written in JSON.
type Limits struct {
	Values    int
	Bytes     int
	CellBytes int
}

// Kind of a value: the types of RESP2, the only version this client speaks.
type Kind string

const (
	Status  Kind = "status"
	Error   Kind = "error"
	Integer Kind = "integer"
	String  Kind = "string"
	Nil     Kind = "nil"
	List    Kind = "list"
)

// Value of a reply. Quoted says that Text is written as an argument, for what is not text. Count is how
// many items a list has at the target, of which Items keeps the first.
type Value struct {
	Kind   Kind
	Text   string
	Quoted bool
	Cut    bool
	Items  []Value
	Count  int64
}

// Reply of a command. Truncated says that some of it was read and not kept.
type Reply struct {
	Value
	Truncated bool
}

const (
	maxLineBytes = 64 << 10
	maxDepth     = 256
	// maxCount and maxLength are beyond what a target has; what they allow is read, never held.
	maxCount  = 1 << 32
	maxLength = 1 << 33
)

type reader struct {
	in *bufio.Reader

	limits    Limits
	values    int
	bytes     int
	truncated bool
}

func newReader(conn io.Reader) *reader { return &reader{in: bufio.NewReaderSize(conn, maxLineBytes)} }

// reply reads one reply to its end, and keeps what limits allow.
func (r *reader) reply(limits Limits) (*Reply, error) {
	r.limits, r.values, r.bytes, r.truncated = limits, 0, 0, false
	value, err := r.value(0)
	if err != nil {
		return nil, err
	}
	return &Reply{Value: value, Truncated: r.truncated}, nil
}

// line reads a type and what follows it on its line.
func (r *reader) line() (byte, []byte, error) {
	line, err := r.in.ReadSlice('\n')
	if err == bufio.ErrBufferFull {
		return 0, nil, ErrProtocol
	}
	if err != nil {
		return 0, nil, fmt.Errorf("%w: %w", errRead, err)
	}
	if len(line) < 3 || line[len(line)-2] != '\r' {
		return 0, nil, ErrProtocol
	}
	return line[0], line[1 : len(line)-2], nil
}

// size reads the length of a string or of a list; -1 is no value at all.
func size(digits []byte, most int64) (int64, error) {
	n, err := strconv.ParseInt(string(digits), 10, 64)
	if err != nil || n < -1 || n > most {
		return 0, ErrProtocol
	}
	return n, nil
}

func (r *reader) value(depth int) (Value, error) {
	if depth > maxDepth {
		return Value{}, ErrProtocol
	}
	kind, rest, err := r.line()
	if err != nil {
		return Value{}, err
	}
	switch kind {
	case '+':
		return r.keep(Value{Kind: Status, Text: celltext.Valid(rest)}), nil
	case '-':
		return r.keep(Value{Kind: Error, Text: celltext.Valid(rest)}), nil
	case ':':
		if _, err := strconv.ParseInt(string(rest), 10, 64); err != nil {
			return Value{}, ErrProtocol
		}
		return r.keep(Value{Kind: Integer, Text: string(rest)}), nil
	case '$':
		n, err := size(rest, maxLength)
		if err != nil {
			return Value{}, err
		}
		if n < 0 {
			return r.keep(Value{Kind: Nil}), nil
		}
		held := make([]byte, min(n, int64(r.limits.CellBytes)))
		if r.truncated { // it is read, and not kept
			held = nil
		}
		if _, err := io.ReadFull(r.in, held); err != nil {
			return Value{}, fmt.Errorf("%w: %w", errRead, err)
		}
		if err := r.discard(n - int64(len(held))); err != nil {
			return Value{}, err
		}
		v := Value{Kind: String}
		v.Text, v.Quoted, v.Cut = display(held, int64(len(held)) < n, r.limits.CellBytes)
		return r.keep(v), nil
	case '*':
		n, err := size(rest, maxCount)
		if err != nil {
			return Value{}, err
		}
		if n < 0 {
			return r.keep(Value{Kind: Nil}), nil
		}
		list := r.keep(Value{Kind: List, Count: n})
		for range n {
			item, err := r.value(depth + 1)
			if err != nil {
				return Value{}, err
			}
			// Of a list that did not fit, what was kept of it is.
			if !r.truncated || item.Kind == List && len(item.Items) > 0 {
				list.Items = append(list.Items, item)
			}
		}
		return list, nil
	}
	return Value{}, ErrProtocol
}

// keep counts v, and says that the reply is truncated from the first value that does not fit.
func (r *reader) keep(v Value) Value {
	r.values++
	r.bytes += celltext.JSONSize(v.Text)
	if r.values > r.limits.Values || r.bytes > r.limits.Bytes {
		r.truncated = true
	}
	return v
}

// discard reads n bytes and the end of their line.
func (r *reader) discard(n int64) error {
	if _, err := io.CopyN(io.Discard, r.in, n); err != nil {
		return fmt.Errorf("%w: %w", errRead, err)
	}
	var end [2]byte
	if _, err := io.ReadFull(r.in, end[:]); err != nil {
		return fmt.Errorf("%w: %w", errRead, err)
	}
	if end != [2]byte{'\r', '\n'} {
		return ErrProtocol
	}
	return nil
}
