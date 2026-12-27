package mysqlclient

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
)

// ErrResultTooLarge: the answer is larger than there is room for. The target said how the statement
// ended all the same: it is a *ServerError too when it was stopped.
var ErrResultTooLarge = errors.New("mysql: the result is larger than allowed")

// Request is a command of a client, for the target to answer in its own packets.
type Request struct {
	Kind byte
	Body []byte
	// Text is what the target reads of it, now or again: it prepares a statement anew when a table has
	// changed.
	Text string
	// Reads refuses what returns no rows, as ExecuteRead does.
	Reads bool
	// Hide keeps from the client the transaction it did not open.
	Hide bool
	Room int
}

// Reply is what the target answered, whole, headers included.
type Reply struct {
	Packets  []byte
	Affected int64
	// Of a statement that was prepared.
	Statement uint32
	Columns   int
}

// Relay gives a command to the target, and its answer as it wrote it: also with a *ServerError, whose
// packet it is. The other errors are those of Execute.
func (c *Conn) Relay(ctx context.Context, r Request) (*Reply, error) {
	if c.broken {
		return nil, ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrStatement, err)
	}
	// A client may have chosen another character set, under which the target would read another text than
	// the one recorded. In none that it takes from a client does ASCII mean anything else: then nothing is
	// said, for it would undo what SHOW WARNINGS and ROW_COUNT() tell of the last statement.
	if !ascii(r.Text) {
		if err := c.Do("SET character_set_client = utf8mb4"); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrStatement, err)
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	a := &relayed{link: c.link, room: r.Room, hide: r.Hide, full: cancel}
	asked, err := c.stoppable(ctx, func() error {
		if r.Reads {
			if err := c.prepare(r.Text); err != nil {
				return err
			}
		}
		if err := c.command(r.Kind, string(r.Body)); err != nil {
			return err
		}
		if r.Kind == commandPrepare {
			return a.prepared()
		}
		return a.results()
	})
	if c.broken {
		return nil, err
	}
	// An error does not say what became of the transaction: it matters when there may be one.
	c.settle(nil, asked || err != nil && (c.inTx || !c.auto))
	if a.over {
		return nil, errors.Join(ErrResultTooLarge, err)
	}
	var server *ServerError
	if errors.As(err, &server) && len(a.Packets) == 0 { // said to the proxy, when it asked first
		a.Packets = frame(1, append(append(binary.LittleEndian.AppendUint16([]byte{headError}, server.number), "#"+server.State...), server.Message...))
	}
	return &a.Reply, err
}

func ascii(s string) bool {
	for i := range len(s) {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// Do runs what is the proxy's own, and changes nothing else.
func (c *Conn) Do(statement string) error {
	if c.broken {
		return ErrClosed
	}
	return c.aside(func() error { _, err := c.query(statement, nothing); return err })
}

// Speak has the connection use the character set of a collation, by its number: the one a client gives
// when it logs in. One that the target does not know, or takes from no client, changes nothing.
func (c *Conn) Speak(collation byte) error {
	if c.broken {
		return ErrClosed
	}
	return c.aside(func() error {
		r, err := c.query(fmt.Sprintf("SELECT CHARACTER_SET_NAME, COLLATION_NAME FROM information_schema.COLLATIONS WHERE ID = %d", collation), Limits{Rows: 1, Bytes: 1 << 10, CellBytes: 256})
		if err == nil && len(r.Rows) == 1 && len(r.Rows[0]) == 2 && plainName(r.Rows[0][0].Text) && plainName(r.Rows[0][1].Text) {
			_, err = c.query("SET NAMES "+r.Rows[0][0].Text+" COLLATE "+r.Rows[0][1].Text, nothing)
		}
		var server *ServerError
		if errors.As(err, &server) {
			return nil
		}
		return err
	})
}

func plainName(s string) bool {
	for i := range len(s) {
		if b := s[i]; b != '_' && (b < '0' || b > '9') && (b < 'a' || b > 'z') {
			return false
		}
	}
	return s != ""
}

// Tell sends a command that is not answered.
func (c *Conn) Tell(kind byte, body []byte) error {
	if c.broken {
		return ErrClosed
	}
	return c.aside(func() error { return c.command(kind, string(body)) })
}

// relayed keeps the packets of the target as they come.
type relayed struct {
	Reply
	link *link
	room int
	hide bool
	// over says that they no longer fit: they are then read, and lost. full is called once.
	over bool
	full func()
}

// seen is how much is read of a packet that is not kept: all that says how a statement ended.
const seen = 4 << 10

// packet reads one, and says how long it is.
func (a *relayed) packet() (body []byte, size int, err error) {
	in := a.link.in
	if err := in.next(); err != nil {
		return nil, 0, err
	}
	size = in.left
	if !a.over && (in.more || len(a.Packets)+4+size > a.room) {
		a.over, a.Packets = true, nil
		a.full()
	}
	if a.over {
		body = make([]byte, min(size, seen))
		return body, size, in.read(body)
	}
	at := len(a.Packets)
	a.Packets = append(a.Packets, byte(size), byte(size>>8), byte(size>>16), in.sequence-1)
	a.Packets = append(a.Packets, make([]byte, size)...)
	body = a.Packets[at+4:]
	return body, size, in.read(body)
}

// ends reads the state that ends an answer, and takes out of it what the client is not to know.
func (a *relayed) ends(status []byte) (more bool) {
	flags := binary.LittleEndian.Uint16(status)
	if a.hide {
		binary.LittleEndian.PutUint16(status, flags&^(statusInTrans|statusInReadOnly))
	}
	return a.link.status(flags)
}

func (a *relayed) results() error {
	for first := true; ; first = false {
		more, err := a.result(first)
		if err != nil || !more {
			return err
		}
	}
}

func (a *relayed) result(first bool) (more bool, err error) {
	body, size, err := a.packet()
	if err != nil {
		return false, err
	}
	if size == 0 || body[0] == headLocal || body[0] == headEOF { // no file is offered, and none is read
		return false, ErrProtocol
	}
	switch body[0] {
	case headError:
		return false, parseServerError(body)
	case headOK:
		f := fields{data: body[1:]}
		affected := f.number()
		f.number()
		status := f.take(4)
		if f.bad || affected > 1<<62 {
			return false, ErrProtocol
		}
		if first {
			a.Affected = int64(affected)
		}
		return a.ends(status), nil
	}
	f := fields{data: body}
	count := f.number()
	if f.bad || len(f.data) != 0 || count > maxColumns {
		return false, ErrProtocol
	}
	if err := a.definitions(int(count)); err != nil {
		return false, err
	}
	for rows := int64(0); ; rows++ {
		body, size, err := a.packet()
		switch {
		case err != nil:
			return false, err
		case size == 0:
			return false, ErrProtocol
		case body[0] == headError:
			return false, parseServerError(body)
		case body[0] == headEOF && size < 9:
			if size != 5 {
				return false, ErrProtocol
			}
			if first {
				a.Affected = rows
			}
			return a.ends(body[3:]), nil
		}
	}
}

// definitions reads the columns of a result, or the parameters of a statement, and what ends them.
func (a *relayed) definitions(count int) error {
	for range count {
		if _, _, err := a.packet(); err != nil {
			return err
		}
	}
	body, size, err := a.packet()
	if err != nil {
		return err
	}
	if size != 5 || body[0] != headEOF {
		return ErrProtocol
	}
	a.ends(body[3:])
	return nil
}

func (a *relayed) prepared() error {
	body, size, err := a.packet()
	if err != nil {
		return err
	}
	if size > 0 && body[0] == headError {
		return parseServerError(body)
	}
	if size < 9 || body[0] != headOK {
		return ErrProtocol
	}
	a.Statement, a.Columns = binary.LittleEndian.Uint32(body[1:]), int(binary.LittleEndian.Uint16(body[5:]))
	for _, count := range []int{int(binary.LittleEndian.Uint16(body[7:])), a.Columns} {
		if count > 0 {
			if err := a.definitions(count); err != nil {
				return err
			}
		}
	}
	return nil
}
