package mysqlclient

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/celltext"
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
	Type string
	// binary values are not text: they are written 0x….
	binary bool
}

// Cell is a value as the target writes it in text. A cut one says so.
type Cell struct {
	Null bool
	Cut  bool
	Text string
}

// Result of a statement. Rows and Truncated say what was kept; Affected is the target's own count, or
// the rows it returned.
type Result struct {
	Columns   []Column
	Rows      [][]Cell
	Truncated bool
	Tag       string
	Affected  int64
	Notices   []string

	warnings int
}

const (
	maxNotices     = 20
	maxNoticeBytes = 1 << 10
	maxColumns     = 4096 // MySQL's own bound
	// Interrupted is the code of a statement that was asked to stop.
	Interrupted = "1317"
)

// Execute runs one statement, as written: the server refuses a second one in the same message. When
// ctx ends the target is asked to stop, and Execute returns what it then says.
//
// The error is a *ServerError when the target refused the statement, ErrStatement or ErrClosed when
// nothing was sent, or ErrConnectionLost: then nobody knows whether it ran.
func (c *Conn) Execute(ctx context.Context, statement string, limits Limits) (*Result, error) {
	return c.execute(ctx, statement, limits, c.query)
}

// ExecuteRead is Execute for a statement that returns rows, or ErrNotARead: the target is asked first,
// by preparing it. What returns none may leave a read-only transaction and write after it, as a block
// of MariaDB does (BEGIN NOT ATOMIC COMMIT; SET PASSWORD …; END).
func (c *Conn) ExecuteRead(ctx context.Context, statement string, limits Limits) (*Result, error) {
	return c.execute(ctx, statement, limits, func(statement string, limits Limits) (*Result, error) {
		if err := c.prepare(statement); err != nil {
			return nil, err
		}
		return c.query(statement, limits)
	})
}

func (c *Conn) execute(ctx context.Context, statement string, limits Limits, run func(string, Limits) (*Result, error)) (*Result, error) {
	if c.broken {
		return nil, ErrClosed
	}
	if statement == "" || !utf8.ValidString(statement) || strings.ContainsRune(statement, 0) || limits.Rows < 1 || limits.Bytes < 1 || limits.CellBytes < 1 {
		return nil, ErrStatement
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrStatement, err)
	}
	// What the last statement set is set again. The character set first: under another one, what the
	// target runs is no longer the text that was recorded. Then the rows a SELECT without a LIMIT
	// returns: one more than is kept, to know that there was one.
	if err := c.aside(func() error {
		_, err := c.query(fmt.Sprintf("SET NAMES utf8mb4, SESSION sql_select_limit = %d", limits.Rows+1), limits)
		return err
	}); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrStatement, err)
	}

	var result *Result
	asked, err := c.stoppable(ctx, func() (err error) {
		result, err = run(statement, limits)
		return err
	})
	if !c.broken {
		c.settle(result, err != nil || asked)
	}
	return result, err
}

var nothing = Limits{Rows: 1, Bytes: 1, CellBytes: 1}

// stoppable runs what ctx may stop, and says whether the target was asked to. Asked, it has a moment to
// say how the statement ended; then the connection is cut.
func (c *Conn) stoppable(ctx context.Context, run func() error) (asked bool, err error) {
	stopped := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(stopped)
		_ = c.conn.SetDeadline(time.Now().Add(cancelGrace))
		_ = c.stopper.conn.SetDeadline(time.Now().Add(cancelGrace))
		_, _ = c.stopper.query("KILL QUERY "+c.id, nothing)
		_ = c.stopper.conn.SetDeadline(time.Time{})
	})
	err = run()
	if asked = !stop(); asked {
		<-stopped
		_ = c.conn.SetDeadline(time.Time{})
	}
	var server *ServerError
	if err != nil && !errors.As(err, &server) && !errors.Is(err, ErrNotARead) {
		c.hangUp()
		err = fmt.Errorf("%w: %w", ErrConnectionLost, err)
	}
	return asked, err
}

// settle reads what the answer did not say. An error does not tell whether the transaction is still
// open, and a request to stop that came late may fall on what follows: this is what it falls on.
func (c *Conn) settle(result *Result, unsure bool) {
	if result != nil && result.warnings > 0 {
		_ = c.aside(func() error {
			r, err := c.query(fmt.Sprintf("SHOW WARNINGS LIMIT %d", maxNotices), Limits{Rows: maxNotices, Bytes: maxNotices * maxNoticeBytes, CellBytes: maxNoticeBytes})
			if err != nil {
				return err
			}
			for _, row := range r.Rows {
				if len(row) == 3 {
					result.Notices = append(result.Notices, row[0].Text+" "+row[1].Text+": "+row[2].Text)
				}
			}
			return nil
		})
	}
	for range 3 {
		if !unsure || c.broken {
			return
		}
		err := c.aside(func() error { _, err := c.query("DO 0", nothing); return err })
		var server *ServerError
		unsure = errors.As(err, &server) && server.Code == Interrupted
	}
	if unsure {
		c.hangUp()
	}
}

// RunsBlocks says whether the target takes a block of statements as one, as MariaDB does: it is asked
// to prepare one. Reset undoes the mode this leaves, under which a block is written in one way only.
func (c *Conn) RunsBlocks() (bool, error) {
	if c.broken {
		return false, ErrClosed
	}
	blocks := true
	err := c.aside(func() error {
		if _, err := c.query("SET SESSION sql_mode = ''", nothing); err != nil {
			return err
		}
		err := c.prepare("BEGIN NOT ATOMIC SELECT 1; END")
		var server *ServerError
		if errors.As(err, &server) && server.Code == syntaxError {
			blocks, err = false, nil
		}
		if errors.Is(err, ErrNotARead) {
			err = nil
		}
		return err
	})
	return blocks, err
}

const syntaxError = "1064"

// notPreparable is a statement the target does not prepare.
const notPreparable = "1295"

// prepare asks whether a statement returns rows, without running it.
func (l *link) prepare(statement string) error {
	if err := l.command(commandPrepare, statement); err != nil {
		return err
	}
	body, err := l.in.packet()
	if err != nil {
		return err
	}
	if len(body) > 0 && body[0] == headError {
		if refused := parseServerError(body); refused.Code != notPreparable {
			return refused
		}
		return ErrNotARead
	}
	if len(body) < 9 || body[0] != headOK {
		return ErrProtocol
	}
	columns, parameters := binary.LittleEndian.Uint16(body[5:]), binary.LittleEndian.Uint16(body[7:])
	for _, count := range []uint16{parameters, columns} {
		if count == 0 {
			continue
		}
		for range int(count) + 1 { // and what ends them
			if _, err := l.in.packet(); err != nil {
				return err
			}
		}
	}
	if err := l.command(commandCloseStatement, string(body[1:5])); err != nil { // not answered
		return err
	}
	if columns == 0 {
		return ErrNotARead
	}
	return nil
}

// query runs one statement, whatever is around it.
func (l *link) query(statement string, limits Limits) (*Result, error) {
	if err := l.command(commandQuery, statement); err != nil {
		return nil, err
	}
	result := &Result{}
	budget := limits.Bytes
	shown := false
	for {
		more, err := l.answer(result, limits, &budget, &shown)
		if err != nil {
			return nil, err
		}
		if !more {
			if shown {
				result.Tag = ""
			}
			return result, nil
		}
	}
}

// answer reads one result: a procedure may give several, and the first that has rows is the one shown.
func (l *link) answer(result *Result, limits Limits, budget *int, shown *bool) (more bool, err error) {
	if err := l.in.next(); err != nil {
		return false, err
	}
	var head [1]byte
	if err := l.in.read(head[:]); err != nil {
		return false, err
	}
	if head[0] == headOK || head[0] == headError || head[0] == headLocal {
		body, err := l.in.rest(head[:])
		switch {
		case err != nil:
			return false, err
		case head[0] == headError:
			return false, parseServerError(body)
		case head[0] == headLocal: // never offered: no file is read, and nothing is answered
			return false, ErrProtocol
		}
		return l.done(body, result, !*shown)
	}
	body, err := l.in.rest(head[:])
	if err != nil {
		return false, err
	}
	f := fields{data: body}
	count := f.number()
	if f.bad || len(f.data) != 0 || count > maxColumns {
		return false, ErrProtocol
	}
	columns := make([]Column, 0, count)
	for range count {
		body, err := l.in.packet()
		if err != nil {
			return false, err
		}
		column, err := parseColumn(body)
		if err != nil {
			return false, err
		}
		columns = append(columns, column)
	}
	if body, err = l.in.packet(); err != nil {
		return false, err
	}
	if len(body) != 5 || body[0] != headEOF {
		return false, ErrProtocol
	}
	keep := !*shown
	if keep {
		*shown, result.Columns = true, columns
		for _, column := range columns {
			*budget -= celltext.JSONSize(column.Name)
		}
	} else {
		result.Truncated = true
	}
	returned := int64(0)
	for {
		end, err := l.row(columns, result, limits, budget, keep)
		if err != nil {
			return false, err
		}
		if end == nil {
			returned++
			continue
		}
		if keep {
			result.Affected = returned
			if returned == int64(limits.Rows)+1 { // the target was told to stop there
				result.Affected--
			}
		}
		result.warnings = int(binary.LittleEndian.Uint16(end[1:]))
		return l.status(binary.LittleEndian.Uint16(end[3:])), nil
	}
}

// row reads one row, keeps what the limits allow, and skips the rest as it comes. It returns the
// packet that ends the rows, if this is it.
func (l *link) row(columns []Column, result *Result, limits Limits, budget *int, keep bool) (end []byte, err error) {
	if err := l.in.next(); err != nil {
		return nil, err
	}
	if !l.in.more && l.in.left > 0 {
		first, err := l.in.r.Peek(1)
		if err != nil {
			return nil, err
		}
		if first[0] == headError || first[0] == headEOF && l.in.left < 9 {
			body, err := l.in.rest(nil)
			switch {
			case err != nil:
				return nil, err
			case body[0] == headError:
				return nil, parseServerError(body)
			case len(body) != 5:
				return nil, ErrProtocol
			}
			return body, nil
		}
	}
	if !keep || len(result.Rows) >= limits.Rows || *budget <= 0 {
		result.Truncated = true
		return nil, nil // next skips it
	}
	cells := make([]Cell, 0, len(columns))
	spent := 0
	for _, column := range columns {
		size, err := l.in.size()
		if err != nil {
			return nil, err
		}
		if size == isNull {
			cells = append(cells, Cell{Null: true})
			spent += 5
			continue
		}
		room := uint64(limits.CellBytes)
		if column.binary {
			room = max(1, room/2)
		}
		kept := make([]byte, min(size, room))
		if err := l.in.read(kept); err != nil {
			return nil, err
		}
		if err := l.in.skip(size - uint64(len(kept))); err != nil {
			return nil, err
		}
		cell := Cell{Cut: uint64(len(kept)) < size}
		switch {
		case column.binary:
			cell.Text = "0x" + hex.EncodeToString(kept)
		case cell.Cut:
			cell.Text = celltext.Valid(kept[:celltext.LastRune(kept)])
		default:
			cell.Text = celltext.Valid(kept)
		}
		if spent += celltext.JSONSize(cell.Text); spent > *budget { // it is not shown in part
			*budget = 0
			result.Truncated = true
			return nil, nil
		}
		cells = append(cells, cell)
	}
	if done, err := l.in.ended(); err != nil || !done {
		return nil, errors.Join(ErrProtocol, err)
	}
	*budget -= spent
	result.Rows = append(result.Rows, cells)
	return nil, nil
}

// finished reads the end of what returns no rows.
func (l *link) finished(body []byte) error {
	_, err := l.done(body, &Result{}, false)
	return err
}

func (l *link) done(body []byte, result *Result, keep bool) (more bool, err error) {
	f := fields{data: body}
	head := f.take(1)
	affected := f.number()
	f.number() // the last identity given
	status, warnings := f.short(), f.short()
	if f.bad || head[0] != headOK || affected > 1<<62 {
		return false, ErrProtocol
	}
	result.warnings = int(warnings)
	if keep {
		result.Affected = int64(affected)
		if len(f.data) > 0 {
			result.Tag = celltext.Cut(celltext.Valid(f.text()), 128)
		}
	}
	return l.status(status), nil
}

func (l *link) status(flags uint16) (more bool) {
	l.inTx, l.auto = flags&statusInTrans != 0, flags&statusAutocommit != 0
	return flags&statusMore != 0
}

const (
	charsetBinary = 63
	flagUnsigned  = 1 << 5
	flagEnum      = 1 << 8
	flagSet       = 1 << 11
)

func parseColumn(body []byte) (Column, error) {
	f := fields{data: body}
	for range 4 { // catalogue, schema, table, original table
		f.text()
	}
	name := f.text()
	f.text() // original name
	fixed := f.take(f.number())
	if f.bad || len(fixed) < 10 {
		return Column{}, ErrProtocol
	}
	charset, kind, flags := binary.LittleEndian.Uint16(fixed), fixed[6], binary.LittleEndian.Uint16(fixed[7:])
	c := Column{Name: celltext.Valid(name)}
	c.Type, c.binary = typeName(kind, flags, charset == charsetBinary)
	return c, nil
}

// typeName names the type of a column, and says whether its values are bytes.
func typeName(kind byte, flags uint16, bytes bool) (string, bool) {
	switch kind {
	case 15, 253:
		if bytes {
			return "varbinary", true
		}
		return "varchar", false
	case 249, 250, 251, 252:
		if bytes {
			return "blob", true
		}
		return "text", false
	case 254:
		switch {
		case flags&flagEnum != 0:
			return "enum", false
		case flags&flagSet != 0:
			return "set", false
		case bytes:
			return "binary", true
		}
		return "char", false
	case 16:
		return "bit", true
	case 255:
		return "geometry", true
	}
	name, ok := typeNames[kind]
	if !ok {
		return fmt.Sprint(kind), bytes
	}
	if flags&flagUnsigned != 0 && kind != 13 && kind != 7 {
		name += " unsigned"
	}
	return name, false
}

var typeNames = map[byte]string{0: "decimal", 1: "tinyint", 2: "smallint", 3: "int", 4: "float", 5: "double", 6: "null", 7: "timestamp", 8: "bigint", 9: "mediumint",
	10: "date", 11: "time", 12: "datetime", 13: "year", 245: "json", 246: "decimal", 247: "enum", 248: "set"}
