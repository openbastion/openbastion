package mongoclient

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// ErrReplyTooLarge: the command ran, and its answer is larger than there is room for.
var ErrReplyTooLarge = errors.New("mongodb: the answer is larger than allowed")

// Relayed is what the target answered a command of a client: its own document, and what it says of how
// the command went.
type Relayed struct {
	Reply
	Raw []byte
	// Cursor is one that the answer leaves open, on Collection.
	Cursor     int64
	Collection string
}

// Relay is Do, for a client that takes the target's own answer. With a *ServerError there is one too. A
// cursor stays open, for the client to read on: Leave closes it.
func (c *Conn) Relay(ctx context.Context, command bson.D, room int) (*Relayed, error) {
	var raw []byte
	r, err := c.do(ctx, command, func(request int32) (*Reply, error) {
		if err := c.in.begin(request, maxReplyBytes); err != nil {
			return nil, err
		}
		if c.in.left > int64(room) { // read all the same, for the cursor in it
			return c.in.decode(Limits{})
		}
		raw = make([]byte, c.in.left)
		if err := c.in.read(raw); err != nil {
			return nil, err
		}
		return (&reader{in: bufio.NewReader(bytes.NewReader(raw)), left: int64(len(raw))}).decode(Limits{})
	})
	if err != nil {
		return nil, err
	}
	relayed := &Relayed{Reply: *r, Raw: raw, Cursor: r.cursor, Collection: r.collection}
	switch {
	case raw == nil:
		if r.cursor != 0 {
			c.leave(r.collection, r.cursor)
		}
		return nil, ErrReplyTooLarge
	case r.failed:
		return relayed, &ServerError{Code: r.code, Message: r.message}
	}
	return relayed, nil
}

// Leave closes the cursors a client left open. They are by collection, as Relayed names it.
func (c *Conn) Leave(cursors map[int64]string) {
	deadline := time.Now().Add(leaveTimeout)
	of := map[string][]int64{}
	for cursor, collection := range cursors {
		of[collection] = append(of[collection], cursor)
	}
	for collection, all := range of {
		if c.broken || time.Now().After(deadline) {
			return
		}
		c.leave(collection, all...)
	}
}

// Written gives a document as it is recorded, in Extended JSON, or its first most bytes. It is read to
// its end whatever most is: an error says that it is not a document, or is too deep.
func Written(document []byte, most int) (Text, error) {
	r := &reader{in: bufio.NewReaderSize(bytes.NewReader(document), min(len(document), 32<<10)), left: int64(len(document))}
	d := &decoder{reader: r, limits: Limits{CellBytes: most}, reply: &Reply{}, out: writer{most: most}}
	if err := d.document(false, "-", 1); err != nil {
		return Text{}, err
	}
	return d.out.text(), nil
}
