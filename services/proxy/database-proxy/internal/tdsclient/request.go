package tdsclient

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

// What a native client asks, read whole (ADR-0237 j). A text is decoded, recorded, and written again:
// the target never runs another one than what was recorded.

// ErrMalformed: what the client sent is not a request.
var ErrMalformed = errors.New("sqlserver client: protocol error")

// Unserved is a request that is well formed, and that the bastion does not take. It says why.
type Unserved string

func (u Unserved) Error() string { return string(u) }

const (
	headerNotification = 1
	headerTransaction  = 2
	headerTrace        = 3

	callPrepare        = 11
	callExecute        = 12
	callPrepareExecute = 13
	callUnprepare      = 15

	nextCall = 0xff
	maxCalls = 10000

	parameterReturned  = 1
	parameterDefault   = 2
	parameterEncrypted = 8

	transactionBegin    = 5
	transactionCommit   = 7
	transactionRollBack = 8
	transactionSave     = 9
	beginsAnother       = 1

	typeTable = 0xf3
)

// withoutHeaders gives what follows the headers of a request. The transaction they name is not looked at:
// the one of the target's connection is the only one there is.
func withoutHeaders(body []byte) ([]byte, error) {
	f := fields{data: body}
	size := int(f.u32())
	if f.bad || size < 4 || size > len(body) {
		return nil, ErrMalformed
	}
	headers := fields{data: body[4:size]}
	for len(headers.data) > 0 {
		length := int(headers.u32())
		kind := headers.u16()
		if headers.bad || length < 6 || length-6 > len(headers.data) {
			return nil, ErrMalformed
		}
		headers.take(length - 6)
		switch kind {
		case headerTransaction, headerTrace:
		case headerNotification:
			return nil, Unserved("the bastion does not serve query notifications")
		default:
			return nil, ErrMalformed
		}
	}
	return body[size:], nil
}

// text decodes UTF-16, and refuses what would not be recorded as it is.
func text(p []byte) (string, error) {
	if len(p)%2 != 0 {
		return "", ErrMalformed
	}
	units := make([]uint16, len(p)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(p[2*i:])
		if units[i] == 0 {
			return "", Unserved("a text holds a null character")
		}
	}
	for i := 0; i < len(units); i++ {
		if !utf16.IsSurrogate(rune(units[i])) {
			continue
		}
		if i+1 == len(units) || utf16.DecodeRune(rune(units[i]), rune(units[i+1])) == '\ufffd' {
			return "", Unserved("a text is not valid Unicode")
		}
		i++
	}
	return string(utf16.Decode(units)), nil
}

// ReadBatch reads the text of a batch.
func ReadBatch(body []byte) (string, error) {
	rest, err := withoutHeaders(body)
	if err != nil {
		return "", err
	}
	return text(rest)
}

// Action is what a call does.
type Action int

const (
	// RunText runs Text with Values.
	RunText Action = iota
	// PrepareText keeps Text, whose parameters are Declared, for later calls. It runs nothing.
	PrepareText
	// PrepareAndRun does both, and forgets the text of Handle.
	PrepareAndRun
	// RunPrepared runs the text of Handle with Values.
	RunPrepared
	// Forget forgets the text of Handle.
	Forget
	// RunProcedure calls Name with Values.
	RunProcedure
)

// Call is one call of a client.
type Call struct {
	Action   Action
	Text     string
	Declared string
	Handle   int32
	// HandleName is how the client calls what it wants the number of its text in.
	HandleName string
	Name       string
	Recompile  bool
	// Values are the parameters, as the client wrote them, each read whole.
	Values []byte
	// Arguments tells what a procedure is given, and nothing of what the values are.
	Arguments []string
}

// Record is the text of a call to a procedure.
func (c *Call) Record() string {
	return strings.TrimSpace("EXEC " + c.Name + " " + strings.Join(c.Arguments, ", "))
}

type parameter struct {
	name     string
	returned bool
	kind     byte
	null     bool
	text     []byte // of a Unicode type, in UTF-16
	number   int32
	raw      []byte
}

// ReadCalls reads the calls of one message: a driver sends several at once.
func ReadCalls(body []byte) ([]Call, error) {
	rest, err := withoutHeaders(body)
	if err != nil {
		return nil, err
	}
	r := &reader{r: bufio.NewReader(bytes.NewReader(rest)), left: len(rest), last: true, copied: &copied{room: len(rest)}}
	var calls []Call
	for {
		call, more, err := r.call()
		var unserved Unserved
		switch {
		case errors.As(err, &unserved):
			return nil, err
		case err != nil:
			return nil, ErrMalformed
		}
		calls = append(calls, call)
		if !more || r.left == 0 {
			return calls, nil
		}
		if len(calls) == maxCalls {
			return nil, Unserved("too many calls in one message")
		}
	}
}

var systemCalls = map[string]int{"sp_cursor": 1, "sp_cursoropen": 2, "sp_cursorprepare": 3, "sp_cursorexecute": 4, "sp_cursorprepexec": 5, "sp_cursorunprepare": 6, "sp_cursorfetch": 7,
	"sp_cursoroption": 8, "sp_cursorclose": 9, "sp_executesql": callExecuteSQL, "sp_prepare": callPrepare, "sp_execute": callExecute, "sp_prepexec": callPrepareExecute, "sp_prepexecrpc": 14, "sp_unprepare": callUnprepare}

// procedureOf is the name of a procedure, without where it is: [sys].[sp_executesql], say.
func procedureOf(name string) string {
	name = strings.Map(func(c rune) rune {
		if strings.ContainsRune("[]\" \t\r\n", c) {
			return -1
		}
		return c
	}, strings.ToLower(name))
	name, _, _ = strings.Cut(name[strings.LastIndex(name, ".")+1:], ";")
	return name
}

func (r *reader) call() (c Call, more bool, err error) {
	size, err := r.u16()
	if err != nil {
		return c, false, err
	}
	number := 0
	if size == 0xffff {
		if number, err = r.u16(); err != nil {
			return c, false, err
		}
		if number < 1 || number > callUnprepare {
			return c, false, ErrMalformed
		}
	} else {
		raw, err := r.take(2 * min(size, r.left))
		if err != nil {
			return c, false, err
		}
		if c.Name, err = text(raw); err != nil {
			return c, false, err
		}
		if strings.TrimSpace(c.Name) == "" {
			return c, false, ErrMalformed
		}
		number = systemCalls[procedureOf(c.Name)]
	}
	flags, err := r.u16()
	if err != nil {
		return c, false, err
	}
	// The other flags ask for less than the whole answer.
	c.Recompile = flags&flagRecompile != 0
	var parameters []parameter
	for r.left > 0 {
		length, err := r.u8()
		if err != nil {
			return c, false, err
		}
		if length == nextCall {
			more = true
			break
		}
		p, err := r.parameter(int(length))
		if err != nil {
			return c, false, err
		}
		parameters = append(parameters, p)
	}
	return c, more, c.mean(number, parameters)
}

// mean says what a call does, from the first of its parameters.
func (c *Call) mean(number int, parameters []parameter) error {
	fixed := map[int][]string{0: nil, callExecuteSQL: {"stmt statement", "params"}, callPrepare: {"handle", "params", "stmt", "options"}, callExecute: {"handle"},
		callPrepareExecute: {"handle", "params", "stmt"}, callUnprepare: {"handle"}}
	names, ok := fixed[number]
	if !ok {
		return Unserved("the bastion does not serve the cursors of the protocol: ask for a forward-only, read-only result")
	}
	c.Action = map[int]Action{0: RunProcedure, callExecuteSQL: RunText, callPrepare: PrepareText, callExecute: RunPrepared, callPrepareExecute: PrepareAndRun, callUnprepare: Forget}[number]
	for i, p := range parameters {
		if i >= len(names) {
			if number == callPrepare || number == callUnprepare {
				return ErrMalformed
			}
			c.Values = append(c.Values, p.raw...)
			said := "?"
			if p.name != "" {
				said = p.name + " = ?"
			}
			if p.returned {
				said += " OUTPUT"
			}
			c.Arguments = append(c.Arguments, said)
			continue
		}
		name := strings.Fields(names[i])
		if p.name != "" && !slices.Contains(name, strings.ToLower(strings.TrimPrefix(p.name, "@"))) {
			return Unserved("the bastion wants the parameters of this procedure in their order")
		}
		switch name[0] {
		case "handle":
			c.Handle, c.HandleName = p.number, p.name
		case "options":
		default:
			said, err := text(p.text)
			if err != nil {
				return err
			}
			if p.kind != typeNVarChar && p.kind != typeNChar && p.kind != typeNText {
				return Unserved("the bastion wants a statement in Unicode: nvarchar")
			}
			if name[0] == "params" {
				c.Declared = said
			} else {
				c.Text = said
			}
		}
	}
	if len(parameters) < map[int]int{callExecuteSQL: 1, callPrepare: 3, callExecute: 1, callPrepareExecute: 3, callUnprepare: 1}[number] {
		return ErrMalformed
	}
	return nil
}

// parameter reads one, whose name takes length characters.
func (r *reader) parameter(length int) (p parameter, err error) {
	from := len(r.copied.Tokens) - 1
	raw, err := r.take(2 * length)
	if err != nil {
		return p, err
	}
	if p.name, err = text(raw); err != nil {
		return p, err
	}
	status, err := r.u8()
	if err != nil {
		return p, err
	}
	if status&parameterEncrypted != 0 {
		return p, Unserved("the bastion does not serve encrypted parameters")
	}
	if status&^(parameterReturned|parameterDefault) != 0 {
		return p, ErrMalformed
	}
	p.returned = status&parameterReturned != 0
	if p.kind, err = r.u8(); err != nil {
		return p, err
	}
	if p.kind == typeTable || p.kind == typeUDT {
		return p, Unserved("the bastion does not serve parameters that are tables, nor of the types of a user")
	}
	c := Column{kind: p.kind}
	if err := r.typeOf(&c); err != nil {
		return p, err
	}
	start := len(r.copied.Tokens)
	switch p.kind {
	case typeText, typeNText, typeImage: // without what a column has before its value
		size, err := r.u32()
		if err != nil {
			return p, err
		}
		if p.null = size == 0xffffffff; !p.null {
			if int64(size) > int64(r.left) {
				return p, ErrMalformed
			}
			if err := r.skip(int(size)); err != nil {
				return p, err
			}
			p.text = r.copied.Tokens[start+4:]
		}
	default:
		cell, err := r.value(&c, 32)
		if err != nil {
			return p, err
		}
		p.null = cell.Null
		if (p.kind == typeNVarChar || p.kind == typeNChar) && !p.null {
			p.text = r.copied.Tokens[start+2:]
			if c.size == inChunks {
				p.text = joined(r.copied.Tokens[start+8:])
			}
		}
		if p.kind == typeIntN || p.kind == typeInt4 {
			n, _ := strconv.ParseInt(cell.Text, 10, 32)
			p.number = int32(n)
		}
	}
	p.raw = r.copied.Tokens[from:len(r.copied.Tokens):len(r.copied.Tokens)]
	return p, nil
}

// joined gives a value that came in chunks, which were read once already.
func joined(chunks []byte) (whole []byte) {
	f := fields{data: chunks}
	for {
		size := int(f.u32())
		if size == 0 || f.bad {
			return whole
		}
		whole = append(whole, f.take(size)...)
	}
}

// Transaction is what a client asks of its transaction by a message of its own.
type Transaction struct {
	// Text is what does the same.
	Text string
	// Ends and Begins say what becomes of the transaction.
	Ends, Begins bool
	request      Request
}

// Request is what the target is asked.
func (t *Transaction) Request() Request { return t.request }

// isolations are the levels, as the protocol numbers them. The first is the one that the connection has.
var isolations = []string{"", "READ UNCOMMITTED", "READ COMMITTED", "REPEATABLE READ", "SERIALIZABLE", "SNAPSHOT"}

// ReadTransaction reads one.
func ReadTransaction(body []byte) (*Transaction, error) {
	rest, err := withoutHeaders(body)
	if err != nil {
		return nil, err
	}
	f := fields{data: rest}
	kind := f.u16()
	t := &Transaction{}
	var name string
	named := func() string { // its length is in bytes, unlike that of others
		if name, err = text(f.take(f.u8())); err != nil || name == "" {
			return ""
		}
		return " [" + strings.ReplaceAll(name, "]", "]]") + "]"
	}
	begin := func() string {
		level := f.u8()
		if f.bad || level >= len(isolations) {
			f.bad = true
			return ""
		}
		said := "BEGIN TRANSACTION" + named()
		if level != 0 {
			said = "SET TRANSACTION ISOLATION LEVEL " + isolations[level] + "; " + said
		}
		return said
	}
	switch kind {
	case transactionBegin:
		t.Text, t.Begins = begin(), true
	case transactionCommit, transactionRollBack:
		t.Text = map[int]string{transactionCommit: "COMMIT TRANSACTION", transactionRollBack: "ROLLBACK TRANSACTION"}[kind] + named()
		// Rolling back to a point that was saved leaves the transaction open.
		t.Ends = kind == transactionCommit || name == ""
		if flags := f.u8(); flags&beginsAnother != 0 && err == nil {
			t.Text, t.Begins = t.Text+"; "+begin(), true
		}
	case transactionSave:
		t.Text = "SAVE TRANSACTION" + named()
	default:
		return nil, Unserved("the bastion does not serve distributed transactions")
	}
	if err != nil {
		return nil, err
	}
	if f.bad || len(f.data) != 0 {
		return nil, ErrMalformed
	}
	t.request = Request{packetTransaction, rest}
	return t, nil
}
