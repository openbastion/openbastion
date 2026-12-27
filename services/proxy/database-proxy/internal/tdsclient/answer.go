package tdsclient

import (
	"strconv"
	"strings"

	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/celltext"
)

// The tokens of an answer (MS-TDS 2.2.7).
const (
	tokenReturnStatus = 0x79
	tokenColumns      = 0x81
	tokenTables       = 0xa4
	tokenSources      = 0xa5
	tokenOrder        = 0xa9
	tokenError        = 0xaa
	tokenInfo         = 0xab
	tokenReturnValue  = 0xac
	tokenLoginAck     = 0xad
	tokenRow          = 0xd1
	tokenRowNulls     = 0xd2
	tokenChange       = 0xe3
	tokenSSPI         = 0xed
	tokenFedAuth      = 0xee
	tokenDone         = 0xfd
	tokenDoneProc     = 0xfe
	tokenDoneInProc   = 0xff

	doneMore      = 1 << 0
	doneError     = 1 << 1
	doneCount     = 1 << 4
	doneAttention = 1 << 5
	doneFatal     = 1 << 8

	changePacketSize = 4
	changeBegin      = 8
	changeCommit     = 9
	changeRollback   = 10
	changeEnlist     = 11
	changeEnded      = 17
	changeRouting    = 20

	commandSelect = 0xc1

	noColumns      = 0xffff
	maxColumns     = 4096
	maxNotices     = 20
	maxNoticeBytes = 1 << 10
	maxErrorBytes  = 16 << 10

	// The target says these for each USE and each login.
	infoDatabase = 5701
	infoLanguage = 5703
)

// answering is what is known so far of the answer being read.
type answering struct {
	result  *Result
	limits  Limits
	budget  int
	login   bool
	columns []Column

	// shown says that the rows being kept, or kept, are the first of the batch; keep that they are read now.
	shown, keep bool
	filled      bool
	full        func() // called once, when nothing more is kept; may be nil

	failure  *ServerError
	failed   bool // an error, which the target may not explain
	accepted bool
	stopped  bool
	ended    bool
}

// answer reads one whole message.
func (c *Conn) answer(a *answering) error {
	if err := c.in.begin(); err != nil {
		return err
	}
	for {
		over, err := c.in.ended()
		if err != nil {
			return err
		}
		if over {
			if !a.ended {
				return ErrProtocol
			}
			return nil
		}
		c.in.copied.start()
		token, err := c.in.u8()
		if err != nil {
			return err
		}
		if err := c.token(a, token); err != nil {
			return err
		}
	}
}

func (c *Conn) token(a *answering, token byte) error {
	r := c.in
	switch token {
	case tokenColumns:
		return c.describe(a)
	case tokenRow, tokenRowNulls:
		return r.row(a, token == tokenRowNulls)
	case tokenDone, tokenDoneProc, tokenDoneInProc:
		status, err := r.u16()
		if err != nil {
			return err
		}
		command, err := r.u16()
		if err != nil {
			return err
		}
		rows, err := r.u64()
		if err != nil {
			return err
		}
		a.done(status, command, rows)
		r.copied.done()
		return nil
	case tokenReturnValue:
		return r.returned()
	case tokenReturnStatus:
		return r.skip(4)
	case tokenSSPI, tokenFedAuth:
		return ErrAuthMethod
	case tokenError, tokenInfo, tokenLoginAck, tokenChange, tokenOrder, tokenTables, tokenSources:
	default:
		return ErrProtocol
	}
	size, err := r.u16()
	if err != nil {
		return err
	}
	if token == tokenOrder || token == tokenTables || token == tokenSources {
		return r.skip(size)
	}
	body, err := r.take(size)
	if err != nil {
		return err
	}
	f := fields{data: body}
	switch token {
	case tokenLoginAck:
		f.take(5)
		name := strings.TrimRight(f.shortText(), "\x00")
		version := f.take(4)
		if f.bad || !a.login {
			return ErrProtocol
		}
		r.copied.login()
		a.accepted, c.version = true, celltext.Cut(versionText(name, version), 128)
	case tokenChange:
		if err := c.changed(&f); err != nil {
			return err
		}
		r.copied.changed(body)
	default:
		return a.said(&f, token == tokenError)
	}
	return nil
}

// changed follows what the target says of the connection.
func (c *Conn) changed(f *fields) error {
	switch f.u8() {
	case changePacketSize:
		size, err := strconv.Atoi(f.shortText())
		if err != nil || size < 512 || size > maxPacket {
			return ErrProtocol
		}
		c.packetSize = size
	case changeBegin, changeEnlist:
		if p := f.take(f.u8()); len(p) == 8 {
			c.transaction = [8]byte(p)
		} else {
			return ErrProtocol
		}
	case changeCommit, changeRollback, changeEnded:
		c.transaction = [8]byte{}
	case changeRouting:
		return ErrRedirected
	}
	if f.bad {
		return ErrProtocol
	}
	return nil
}

func (a *answering) said(f *fields, isError bool) error {
	number := int32(f.u32())
	f.u8() // its state
	f.u8() // its severity
	message := celltext.Cut(fromUTF16(f.take(2*f.u16())), maxErrorBytes)
	f.shortText() // the server
	procedure := f.shortText()
	line := f.u32()
	if f.bad {
		return ErrProtocol
	}
	switch {
	case isError && a.failure == nil:
		a.failure = &ServerError{Code: strconv.Itoa(int(number)), Message: message, Procedure: procedure, Line: int(min(line, 1<<30))}
	case number == infoDatabase, number == infoLanguage, message == "":
	case len(a.result.Notices) < maxNotices: // the errors after the first too
		a.result.Notices = append(a.result.Notices, celltext.Cut(message, maxNoticeBytes))
	}
	return nil
}

func (a *answering) done(status, command int, rows uint64) {
	a.ended = status&doneMore == 0
	a.stopped = a.stopped || status&doneAttention != 0
	a.failed = a.failed || status&(doneError|doneFatal) != 0
	// The rows shown are counted as they come; what other statements wrote is added up.
	if status&doneCount != 0 && !a.shown && command != commandSelect {
		a.result.Affected += int64(min(rows, 1<<62-uint64(a.result.Affected)))
	}
	a.keep = false
}

func (c *Conn) describe(a *answering) error {
	count, err := c.in.u16()
	if err != nil {
		return err
	}
	if count == noColumns {
		a.columns = nil
		return nil
	}
	if count == 0 || count > maxColumns || a.login {
		return ErrProtocol
	}
	columns := make([]Column, 0, min(count, 64))
	for range count {
		column, err := c.in.column()
		if err != nil {
			return err
		}
		columns = append(columns, column)
	}
	a.columns = columns
	if a.shown {
		a.result.Truncated = true
		a.fill()
		return nil
	}
	a.shown, a.keep, a.result.Columns, a.result.Affected = true, true, columns, 0
	for _, column := range columns {
		a.budget -= celltext.JSONSize(column.Name)
	}
	return nil
}

func (a *answering) fill() {
	a.result.Truncated = true
	if !a.filled {
		a.filled = true
		if a.full != nil {
			a.full()
		}
	}
}

// row reads one row, keeps what the limits allow, and skips the rest as it comes.
func (r *reader) row(a *answering, compressed bool) error {
	if len(a.columns) == 0 {
		return ErrProtocol
	}
	var nulls []byte
	if compressed {
		var err error
		if nulls, err = r.take((len(a.columns) + 7) / 8); err != nil {
			return err
		}
	}
	keep := a.keep && !a.filled
	if keep && (len(a.result.Rows) >= a.limits.Rows || a.budget <= 0) {
		a.fill()
		keep = false
	}
	if a.keep {
		a.result.Affected++
	}
	var cells []Cell
	spent := 0
	for i := range a.columns {
		cell := Cell{Null: true}
		if nulls == nil || nulls[i/8]&(1<<(i%8)) == 0 {
			room := 1
			if keep {
				room = a.limits.CellBytes
			}
			var err error
			if cell, err = r.value(&a.columns[i], room); err != nil {
				return err
			}
		}
		if !keep {
			continue
		}
		if cell.Null {
			spent += 5
		} else {
			spent += celltext.JSONSize(cell.Text)
		}
		if spent > a.budget { // it is not shown in part
			a.fill()
			keep = false
			continue
		}
		cells = append(cells, cell)
	}
	if keep {
		a.budget -= spent
		a.result.Rows = append(a.result.Rows, cells)
	}
	return nil
}
