// Package mongowire is the server's side of MongoDB's protocol, for the native clients the Database
// Proxy takes (ADR-0237 i): it reads what a client asks, and frames what it is answered.
package mongowire

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/mongoclient"
)

const (
	opReply = 1
	opQuery = 2004 // what a client says first, before it knows what it speaks to
	opMsg   = 2013

	headerBytes = 16

	moreToCome     = 1 << 1
	exhaustAllowed = 1 << 16 // a leave, that is not taken

	// What a client is told that it may send. It splits what it writes in parts of this size, so that each
	// is short enough to be recorded.
	maxDocumentBytes = 128 << 10
	maxBatch         = 1000
	// wireVersion is that of MongoDB 7.0, whatever the target: a client says who it is after it has read it.
	wireVersion = 21
)

// ErrProtocol: what a client sent is not a command.
var ErrProtocol = errors.New("mongodb client: protocol error")

// Command is one thing that a client asks.
type Command struct {
	// Name is its first field.
	Name string
	// Database is the one it is for.
	Database string
	// Body is the command, without its database.
	Body bson.D
	// Quiet: the client does not wait for an answer, and would take one for that of its next command.
	Quiet bool

	id     int32
	legacy bool
}

// Read reads one command of at most limit bytes.
func Read(in io.Reader, limit int) (*Command, error) {
	var header [headerBytes]byte
	if _, err := io.ReadFull(in, header[:]); err != nil {
		return nil, err
	}
	number := func(b []byte) int32 { return int32(binary.LittleEndian.Uint32(b)) }
	length := int(number(header[:]))
	if length < headerBytes || length > limit {
		return nil, fmt.Errorf("%w: a message of %d bytes", ErrProtocol, length)
	}
	c := &Command{id: number(header[4:])}
	rest := make([]byte, length-headerBytes)
	if _, err := io.ReadFull(in, rest); err != nil {
		return nil, err
	}
	var err error
	switch number(header[12:]) {
	case opQuery:
		err = c.query(rest)
	case opMsg:
		err = c.message(rest)
	default: // compressed, among others: it was not offered
		err = ErrProtocol
	}
	if err != nil {
		return nil, err
	}
	return c, c.settle()
}

// query reads the old form of a command: flags, a collection, two numbers, then a document. It serves for
// the first exchange, and nothing else is taken from it.
func (c *Command) query(data []byte) error {
	c.legacy = true
	if len(data) < 4 {
		return ErrProtocol
	}
	collection, rest, ok := strings.Cut(string(data[4:]), "\x00")
	database, isCommand := strings.CutSuffix(collection, ".$cmd")
	if !ok || !isCommand || len(rest) < 8 {
		return ErrProtocol
	}
	body, left, err := document([]byte(rest[8:]))
	if err != nil || len(left) != 0 {
		return ErrProtocol
	}
	c.Body, c.Database = body, database
	if len(body) == 0 || !IsHello(body[0].Key) {
		return ErrProtocol
	}
	return nil
}

// message reads the present form: flags, then a document, and lists of documents that belong in it.
func (c *Command) message(data []byte) error {
	if len(data) < 4 {
		return ErrProtocol
	}
	flags := binary.LittleEndian.Uint32(data)
	if flags&^(moreToCome|exhaustAllowed) != 0 { // a checksum is only for who asked for it
		return ErrProtocol
	}
	c.Quiet = flags&moreToCome != 0
	data = data[4:]
	var lists bson.D
	for whole := false; len(data) > 0; {
		kind := data[0]
		data = data[1:]
		switch {
		case kind == 0 && !whole:
			whole = true
			var err error
			if c.Body, data, err = document(data); err != nil {
				return err
			}
		case kind == 1:
			if len(data) < 4 {
				return ErrProtocol
			}
			size := int(int32(binary.LittleEndian.Uint32(data)))
			if size < 4 || size > len(data) {
				return ErrProtocol
			}
			name, documents, ok := strings.Cut(string(data[4:size]), "\x00")
			if !ok {
				return ErrProtocol
			}
			data = data[size:]
			list := bson.A{}
			for rest := []byte(documents); len(rest) > 0; {
				var one bson.D
				var err error
				if one, rest, err = document(rest); err != nil {
					return err
				}
				list = append(list, one)
			}
			lists = append(lists, bson.E{Key: name, Value: list})
		default:
			return ErrProtocol
		}
	}
	if len(c.Body) == 0 {
		return ErrProtocol
	}
	c.Body = append(c.Body, lists...)
	return nil
}

// document reads the first one of data, whose depth and strings are looked at before anything is made of
// it.
func document(data []byte) (bson.D, []byte, error) {
	if len(data) < 5 {
		return nil, nil, ErrProtocol
	}
	size := int(int32(binary.LittleEndian.Uint32(data)))
	if size < 5 || size > len(data) {
		return nil, nil, ErrProtocol
	}
	if _, err := mongoclient.Written(data[:size], 0); err != nil {
		return nil, nil, ErrProtocol
	}
	var body bson.D
	if err := bson.Unmarshal(data[:size], &body); err != nil {
		return nil, nil, ErrProtocol
	}
	return body, data[size:], nil
}

// settle takes the database out of the command. A field that is there twice is refused: the target would
// take one of them, and the bastion might look at the other.
func (c *Command) settle() error {
	c.Name = c.Body[0].Key
	seen := map[string]bool{}
	kept := c.Body[:0]
	for _, e := range c.Body {
		if seen[e.Key] {
			return ErrProtocol
		}
		seen[e.Key] = true
		if e.Key == "$db" {
			database, ok := e.Value.(string)
			if !ok {
				return ErrProtocol
			}
			c.Database = database
			continue
		}
		kept = append(kept, e)
	}
	c.Body = kept
	if c.Name == "$db" || c.Database == "" {
		return ErrProtocol
	}
	return nil
}

// Answer frames a document as what the command is answered, as it was asked. It gives none to a client
// that does not wait for it.
func (c *Command) Answer(document []byte) []byte {
	if c.Quiet {
		return nil
	}
	before := 5 // flags, and the kind of what follows
	op := int32(opMsg)
	if c.legacy {
		before, op = 20, opReply // flags, a cursor, where it starts and how many documents it holds
	}
	length := headerBytes + before + len(document)
	message := make([]byte, headerBytes+before, length)
	binary.LittleEndian.PutUint32(message, uint32(length))
	binary.LittleEndian.PutUint32(message[8:], uint32(c.id))
	binary.LittleEndian.PutUint32(message[12:], uint32(op))
	if c.legacy {
		message[headerBytes+16] = 1
	}
	return append(message, document...)
}

// IsHello says whether a command is the one that asks a server what it is. It has three names.
func IsHello(name string) bool { return name == "hello" || name == "isMaster" || name == "ismaster" }

// Hello is what a client is told of the bastion: a server alone, with neither sessions nor other members.
// connection is a number for its logs.
func Hello(connection int32) []byte {
	return Document(bson.D{{Key: "helloOk", Value: true}, {Key: "ismaster", Value: true}, {Key: "isWritablePrimary", Value: true},
		{Key: "maxBsonObjectSize", Value: int32(maxDocumentBytes)}, {Key: "maxMessageSizeBytes", Value: int32(maxDocumentBytes)}, {Key: "maxWriteBatchSize", Value: int32(maxBatch)},
		{Key: "connectionId", Value: connection}, {Key: "minWireVersion", Value: int32(0)}, {Key: "maxWireVersion", Value: int32(wireVersion)}, {Key: "readOnly", Value: false}, {Key: "ok", Value: 1.0}})
}

// Error is a refusal, as a server words it.
type Error struct {
	Code    int32
	Name    string
	Message string
}

func (e *Error) Error() string { return e.Message }

// Document is the refusal as it is sent.
func (e *Error) Document() []byte {
	return Document(bson.D{{Key: "ok", Value: 0.0}, {Key: "errmsg", Value: e.Message}, {Key: "code", Value: e.Code}, {Key: "codeName", Value: e.Name}})
}

// Document writes what the bastion says itself.
func Document(d bson.D) []byte {
	b, err := bson.Marshal(d)
	if err != nil {
		panic(err) // it is made of texts and numbers
	}
	return b
}

// Method is how a client gives its ticket: as it is, for TLS protects it.
const Method = "PLAIN"

// Login is who a client says it is. ok is false when it does not say it by Method, or not wholly.
func Login(c *Command) (user, ticket string, ok bool) {
	var method string
	var payload []byte
	for _, e := range c.Body {
		switch v := e.Value.(type) {
		case string:
			if e.Key == "mechanism" {
				method = v
			}
		case bson.Binary:
			if e.Key == "payload" {
				payload = v.Data
			}
		}
	}
	parts := strings.Split(string(payload), "\x00") // for whom, who, and the password
	if c.Name != "saslStart" || method != Method || len(parts) != 3 || parts[1] == "" || (parts[0] != "" && parts[0] != parts[1]) {
		return "", "", false
	}
	return parts[1], parts[2], true
}

// Welcome is what follows a ticket that opened.
func Welcome() []byte {
	return Document(bson.D{{Key: "conversationId", Value: int32(1)}, {Key: "done", Value: true}, {Key: "payload", Value: bson.Binary{}}, {Key: "ok", Value: 1.0}})
}
