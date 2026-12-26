package pgclient

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Limits bound what is kept of a result. Bytes counts what the values take once written in JSON.
type Limits struct {
	Rows      int
	Bytes     int
	CellBytes int
}

// Column of a result.
type Column struct {
	Name string
	Type uint32
}

// Cell is a value as the target writes it in text. A cut one says so.
type Cell struct {
	Null bool
	Cut  bool
	Text string
}

// Result of a statement. Rows and Truncated say what was kept; Affected is the target's own count, or
// what was read when the target was stopped before its end.
type Result struct {
	Columns   []Column
	Rows      [][]Cell
	Truncated bool
	Tag       string
	Affected  int64
	Notices   []string
}

// ServerError is what the target answered. Only Code may leave the operator's screen: the rest may
// quote data.
type ServerError struct {
	Severity string
	Code     string
	Message  string
	Detail   string
	Hint     string
	Position int
}

func (e *ServerError) Error() string { return "postgresql: the target answered " + e.Code }

// ErrCopyRefused: the statement moves data on a channel of its own. Nothing it did is kept.
var ErrCopyRefused = errors.New("postgresql: COPY from or to the client is refused")

const (
	maxNotices     = 20
	maxNoticeBytes = 1 << 10
	maxColumns     = 1664 // PostgreSQL's own bound on a target list
	// cancelGrace is how long the target has to answer once it was asked to stop.
	cancelGrace = 3 * time.Second
)

// Execute runs one statement, as written: PostgreSQL refuses a second one in the same message. When
// ctx ends the target is asked to stop, and Execute returns what it then says.
//
// The error is a *ServerError when the target refused the statement, ErrCopyRefused, ErrStatement
// when nothing was sent, or ErrConnectionLost: then nobody knows whether it ran.
func (c *Conn) Execute(ctx context.Context, statement string, limits Limits) (*Result, error) {
	if c.broken {
		return nil, ErrClosed
	}
	if statement == "" || !utf8.ValidString(statement) || hasNUL(statement) || limits.Rows < 1 || limits.Bytes < 1 || limits.CellBytes < 1 {
		return nil, ErrStatement
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrStatement, err)
	}

	// Asked to stop, the target has a moment to say how the statement ended; then the connection is
	// cut, which ends it.
	stopped := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(stopped)
		_ = c.conn.SetDeadline(time.Now().Add(cancelGrace))
		cancelCtx, done := context.WithTimeout(context.WithoutCancel(ctx), cancelGrace)
		defer done()
		_ = c.cancel(cancelCtx)
	})
	result, err := c.run(statement, limits)
	if !stop() {
		// The request to stop is delivered, or given up, before anything else is run: it must not
		// fall on the next statement.
		<-stopped
		_ = c.conn.SetDeadline(time.Time{})
	}
	var server *ServerError
	if err != nil && !errors.As(err, &server) && !errors.Is(err, ErrCopyRefused) {
		c.hangUp()
		return nil, fmt.Errorf("%w: %w", ErrConnectionLost, err)
	}
	return result, err
}

// run drives the extended protocol. The statement is followed by Flush, and Sync comes only once it
// has ended: until Sync, what it did outside of a transaction block is not committed.
func (c *Conn) run(statement string, limits Limits) (*Result, error) {
	var out []byte
	out = append(out, frame('P', append(append([]byte{0}, statement...), 0, 0, 0))...)
	out = append(out, frame('B', make([]byte, 8))...) // unnamed portal and statement, no parameter, text
	out = append(out, frame('D', []byte{'P', 0})...)
	// One row more than is kept, to know that there was one.
	out = append(out, frame('E', binary.BigEndian.AppendUint32([]byte{0}, uint32(limits.Rows)+1))...)
	out = append(out, frame('H', nil)...)
	if err := c.send(out); err != nil {
		return nil, err
	}

	result := &Result{}
	budget := limits.Bytes
	var failure error
	synced := false
	sync := func() error {
		synced = true
		return c.send(frame('S', nil))
	}
	for {
		kind, size, err := c.in.next()
		if err != nil {
			return nil, err
		}
		if kind == 'D' {
			if err := c.row(result, limits, &budget); err != nil {
				return nil, err
			}
			continue
		}
		if kind == 'd' { // what COPY TO STDOUT sends is dropped
			continue
		}
		body, err := c.in.body(kind, size)
		if err != nil {
			return nil, err
		}
		switch kind {
		case '1', '2', 'n', 'c', 'A': // parsed, bound, no data, copy done, notification
		case 'S':
			if err := c.parameter(body); err != nil {
				return nil, err
			}
		case 'N':
			if notice := parseServerError(body); len(result.Notices) < maxNotices {
				result.Notices = append(result.Notices, cut(notice.Severity+": "+notice.Message, maxNoticeBytes))
			}
		case 'T':
			if result.Columns, err = parseColumns(body); err != nil {
				return nil, err
			}
			for _, column := range result.Columns {
				budget -= jsonSize(column.Name)
			}
		case 'G': // COPY FROM STDIN: the target waits for data, and ignores Sync until it is told no
			failure = ErrCopyRefused
			if err := c.send(frame('f', []byte("refused by the bastion\x00"))); err != nil {
				return nil, err
			}
		case 'H':
			failure = ErrCopyRefused
		case 'E':
			server := parseServerError(body)
			if failure == nil {
				failure = server
			}
			if !synced {
				if err := sync(); err != nil {
					return nil, err
				}
			}
		case 'C', 'I', 's': // ended, empty, or stopped at the bound of rows
			if synced {
				return nil, ErrProtocol
			}
			if kind == 'C' {
				result.Tag, result.Affected = parseTag(body)
			}
			if kind == 's' {
				result.Truncated = true
			}
			if failure != nil {
				// A COPY that ran to its end: an error before Sync undoes it.
				if err := c.send(frame('P', []byte("\x00refused by the bastion\x00\x00\x00"))); err != nil {
					return nil, err
				}
				if err := c.send(frame('H', nil)); err != nil {
					return nil, err
				}
				continue
			}
			if err := sync(); err != nil {
				return nil, err
			}
		case 'Z':
			if !synced || len(body) != 1 || (body[0] != TxIdle && body[0] != TxOpen && body[0] != TxFailed) {
				return nil, ErrProtocol
			}
			c.tx = body[0]
			if failure != nil {
				return nil, failure
			}
			if result.Tag == "" {
				result.Affected = int64(len(result.Rows))
			}
			return result, nil
		default:
			return nil, ErrProtocol
		}
	}
}

// row keeps what the limits allow of a row, and skips the rest of it as it comes.
func (c *Conn) row(result *Result, limits Limits, budget *int) error {
	var number [4]byte
	if err := c.in.read(number[:2]); err != nil {
		return err
	}
	if int(binary.BigEndian.Uint16(number[:2])) != len(result.Columns) {
		return ErrProtocol
	}
	if len(result.Rows) >= limits.Rows || *budget <= 0 {
		result.Truncated = true
		return nil // next skips it
	}
	cells := make([]Cell, 0, len(result.Columns))
	spent := 0
	for range result.Columns {
		if err := c.in.read(number[:]); err != nil {
			return err
		}
		size := int64(int32(binary.BigEndian.Uint32(number[:])))
		if size < -1 {
			return ErrProtocol
		}
		if size == -1 {
			cells = append(cells, Cell{Null: true})
			spent += 5
			continue
		}
		kept := make([]byte, min(size, int64(limits.CellBytes)))
		if err := c.in.read(kept); err != nil {
			return err
		}
		if err := c.in.skip(size - int64(len(kept))); err != nil {
			return err
		}
		cell := Cell{Cut: int64(len(kept)) < size}
		if cell.Cut {
			kept = kept[:lastRune(kept)]
		}
		cell.Text = strings.ToValidUTF8(string(kept), "\uFFFD")
		spent += jsonSize(cell.Text)
		if spent > *budget { // this row does not fit: it is not shown in part
			*budget = 0
			result.Truncated = true
			return nil
		}
		cells = append(cells, cell)
	}
	if c.in.left != 0 {
		return ErrProtocol
	}
	*budget -= spent
	result.Rows = append(result.Rows, cells)
	return nil
}

// jsonSize is at least what s takes in JSON, with its quotes and comma.
func jsonSize(s string) int {
	n := 3
	for i := 0; i < len(s); i++ {
		switch b := s[i]; {
		case b < 0x20 || b == 0x7f:
			n += 6
		case b == '"' || b == '\\':
			n += 2
		case b == 0xe2: // U+2028 and U+2029 are escaped
			n += 4
		default:
			n++
		}
	}
	return n
}

// lastRune is where a cut text ends without a broken character.
func lastRune(p []byte) int {
	for i := len(p) - 1; i >= 0 && i >= len(p)-utf8.UTFMax; i-- {
		if utf8.RuneStart(p[i]) {
			if utf8.FullRune(p[i:]) {
				return len(p)
			}
			return i
		}
	}
	return len(p)
}

func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:lastRune([]byte(s[:n]))]
}

func parseColumns(body []byte) ([]Column, error) {
	if len(body) < 2 {
		return nil, ErrProtocol
	}
	count := int(binary.BigEndian.Uint16(body))
	body = body[2:]
	if count > maxColumns {
		return nil, ErrProtocol
	}
	columns := make([]Column, 0, count)
	for range count {
		name, rest, ok := bytes.Cut(body, []byte{0})
		// table, attribute, type, size, modifier, format
		if !ok || len(rest) < 18 || binary.BigEndian.Uint16(rest[16:]) != 0 {
			return nil, ErrProtocol
		}
		columns = append(columns, Column{Name: strings.ToValidUTF8(string(name), "\uFFFD"), Type: binary.BigEndian.Uint32(rest[6:])})
		body = rest[18:]
	}
	if len(body) != 0 {
		return nil, ErrProtocol
	}
	return columns, nil
}

// parseServerError reads the fields it knows, in what may be the beginning of the message only.
func parseServerError(body []byte) *ServerError {
	e := &ServerError{Code: "XX000"}
	for len(body) > 1 && body[0] != 0 {
		field := body[0]
		value, rest, _ := bytes.Cut(body[1:], []byte{0})
		text := strings.ToValidUTF8(string(value), "\uFFFD")
		body = rest
		switch field {
		case 'V':
			e.Severity = text
		case 'C':
			if isSQLState(text) {
				e.Code = text
			}
		case 'M':
			e.Message = text
		case 'D':
			e.Detail = text
		case 'H':
			e.Hint = text
		case 'P':
			e.Position, _ = strconv.Atoi(text)
		}
	}
	return e
}

func isSQLState(s string) bool {
	if len(s) != 5 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'A' || r > 'Z') {
			return false
		}
	}
	return true
}

// parseTag reads the end of a statement: "INSERT 0 3", "SELECT 3", "CREATE TABLE".
func parseTag(body []byte) (string, int64) {
	tag := cut(strings.ToValidUTF8(string(bytes.TrimSuffix(body, []byte{0})), "\uFFFD"), 128)
	if i := strings.LastIndexByte(tag, ' '); i >= 0 {
		if n, err := strconv.ParseInt(tag[i+1:], 10, 64); err == nil && n >= 0 {
			return tag, n
		}
	}
	return tag, 0
}
