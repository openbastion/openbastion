package tdsclient

import (
	"context"
	"encoding/binary"
	"fmt"
	"slices"
)

// What a native client is given (ADR-0237 j): the target's answer in the target's own words, once it was
// read whole. Execute reads the same tokens; here they are also kept.

// maxGreeting bounds what the target says of a login.
const maxGreeting = 64 << 10

// Reply is the answer to a request.
type Reply struct {
	// Tokens is what the target said, whole. There is none when the request was stopped.
	Tokens []byte
	// Changes are, among them, those that say how the connection changed: they stand even without the rest.
	Changes []byte
	// Affected counts rows, as Result does.
	Affected int64
	// TooLong: the answer took more than its room, and the target was asked to stop. Ran says that it had
	// done everything by then.
	TooLong, Ran bool

	final  int   // the last DONE
	values []int // each value returned
	ack    int   // what accepts a login
}

// Final is where the last DONE starts in Tokens.
func (r *Reply) Final() int { return r.final }

// Shift moves the numbers of the values returned: a client counts the parameters of the call that it made.
func (r *Reply) Shift(by int) {
	for _, at := range r.values {
		n := binary.LittleEndian.Uint16(r.Tokens[at+1:])
		binary.LittleEndian.PutUint16(r.Tokens[at+1:], uint16(int(n)+by))
	}
}

// Return adds a value to those returned, before them all: a client takes the first for the number of what
// it prepared.
func (r *Reply) Return(value []byte) {
	at := r.final
	if len(r.values) > 0 {
		at = r.values[0]
	}
	r.Tokens = slices.Insert(r.Tokens, at, value...)
	r.final += len(value)
	for i := range r.values {
		r.values[i] += len(value)
	}
}

// Greeting is what the target said of the login, less what it says of its packets. version is that of the
// protocol that the client speaks.
func (c *Conn) Greeting(version uint32) Reply {
	binary.BigEndian.PutUint32(c.greeting.Tokens[c.greeting.ack+4:], version)
	return c.greeting
}

// Hide drops, from what the client is told, that a transaction began or ended.
type Hide bool

// copied keeps the tokens being read. A nil one keeps nothing.
type copied struct {
	Reply
	room int
	hide Hide
	from int // the token being read
	full func()
}

func (k *copied) wanted() bool { return k != nil && !k.TooLong }

func (k *copied) add(p []byte) {
	if !k.wanted() {
		return
	}
	if len(k.Tokens)+len(p) > k.room {
		k.Tokens, k.values, k.TooLong = nil, nil, true
		if k.full != nil {
			k.full()
		}
		return
	}
	k.Tokens = append(k.Tokens, p...)
}

func (k *copied) start() {
	if k != nil {
		k.from = len(k.Tokens)
	}
}

func (k *copied) done() {
	if k != nil {
		k.final = k.from
	}
}

func (k *copied) login() {
	if k != nil {
		k.ack = k.from
	}
}

// changed is told of a change that was read whole.
func (k *copied) changed(body []byte) {
	if k == nil {
		return
	}
	transaction := body[0] >= changeBegin && body[0] <= changeEnlist || body[0] == changeEnded
	if body[0] == changePacketSize || bool(k.hide) && transaction {
		if k.wanted() {
			k.Tokens = k.Tokens[:k.from]
		}
		return
	}
	if len(k.Changes)+len(body) > maxGreeting {
		return
	}
	k.Changes = append(k.Changes, tokenChange, byte(len(body)), byte(len(body)>>8))
	k.Changes = append(k.Changes, body...)
}

func (k *copied) reply() Reply { return k.Reply }

// returned reads a value that a call gives back.
func (r *reader) returned() error {
	if r.copied == nil {
		return ErrProtocol // no call was made
	}
	if r.copied.wanted() {
		r.copied.values = append(r.copied.values, r.copied.from)
	}
	if err := r.skip(2); err != nil {
		return err
	}
	if _, err := r.shortText(); err != nil {
		return err
	}
	if err := r.skip(1 + 4 + 2); err != nil { // its status, its type for users, its flags
		return err
	}
	var c Column
	var err error
	if c.kind, err = r.u8(); err == nil {
		err = r.typeOf(&c)
	}
	if err == nil {
		_, err = r.value(&c, 1)
	}
	return err
}

// Request is what a native client may have asked of the target.
type Request struct {
	kind    byte
	payload []byte
}

// Batch runs a text.
func Batch(text string) Request { return Request{packetBatch, appendUTF16(nil, text)} }

// collation of the texts this client writes: they are Unicode, so that it says nothing of them.
var anyCollation = []byte{0x09, 0x04, 0xd0, 0x00, 0x34}

const (
	callExecuteSQL = 10

	shortTextBytes = 8000
	flagRecompile  = 1
)

func appendText(b []byte, text string) []byte {
	b = append(b, 0, 0, typeNVarChar) // no name, given and not returned
	p := appendUTF16(nil, text)
	if len(p) <= shortTextBytes {
		b = binary.LittleEndian.AppendUint16(b, shortTextBytes)
		b = append(b, anyCollation...)
		b = binary.LittleEndian.AppendUint16(b, uint16(len(p)))
		return append(b, p...)
	}
	b = binary.LittleEndian.AppendUint16(b, inChunks)
	b = append(b, anyCollation...)
	b = binary.LittleEndian.AppendUint64(b, uint64(len(p)))
	b = binary.LittleEndian.AppendUint32(b, uint32(len(p)))
	b = append(b, p...)
	return binary.LittleEndian.AppendUint32(b, 0)
}

// Run runs a text with parameters: declared says what they are, values what they are worth.
func Run(text, declared string, values []byte, recompile bool) Request {
	b := binary.LittleEndian.AppendUint16([]byte{0xff, 0xff}, callExecuteSQL)
	b = append(b, 0, 0)
	if recompile {
		b[4] = flagRecompile
	}
	b = appendText(b, text)
	if declared != "" || len(values) > 0 {
		b = append(appendText(b, declared), values...)
	}
	return Request{packetCall, b}
}

// Procedure calls one by its name.
func Procedure(name string, values []byte, recompile bool) Request {
	p := appendUTF16(nil, name)
	b := binary.LittleEndian.AppendUint16(nil, uint16(len(p)/2))
	b = append(append(b, p...), 0, 0)
	if recompile {
		b[len(b)-2] = flagRecompile
	}
	return Request{packetCall, append(b, values...)}
}

// RollBack ends the transaction. No setting of the connection stops it, as one may stop a text.
func RollBack() Request { return Request{packetTransaction, []byte{transactionRollBack, 0, 0, 0}} }

// Relay runs a request and gives the answer of the target, of at most room bytes. Its errors are those of
// Execute; there may be a Reply beside them.
func (c *Conn) Relay(ctx context.Context, q Request, room int, hide Hide) (*Reply, error) {
	if c.broken {
		return nil, ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrStatement, err)
	}
	kept := &copied{room: room, hide: hide}
	c.in.copied = kept
	defer func() { c.in.copied = nil }()
	var result *Result
	var err error
	c.stoppable(ctx, func() { result, err = c.exchange(q.kind, 0, q.payload, Limits{Rows: 1, Bytes: 1, CellBytes: 1}) })
	if result == nil {
		return nil, err
	}
	reply := kept.reply()
	reply.Affected = result.Affected
	return &reply, err
}
