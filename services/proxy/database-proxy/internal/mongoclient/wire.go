package mongoclient

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// One message each way (OP_MSG): a header of four numbers, flags, then one document. No compression is
// ever offered, and no checksum asked for.
const (
	opMsg       = 2013
	headerBytes = 16
	// maxReplyBytes is the server's own bound of a message.
	maxReplyBytes = 48_000_000
	maxOwnReply   = 64 << 10
	maxDepth      = 200
)

// errDocument: the command cannot be written, and nothing was sent.
var errDocument = errors.New("mongodb: the command cannot be written")

func (c *Conn) write(command bson.D) error {
	document, err := bson.Marshal(command)
	if err != nil {
		return errDocument
	}
	c.request++
	length := headerBytes + 5 + len(document)
	message := make([]byte, 0, length)
	for _, n := range []int32{int32(length), c.request, 0, opMsg, 0} { // the last one is the flags
		message = binary.LittleEndian.AppendUint32(message, uint32(n))
	}
	message = append(append(message, 0), document...)
	if _, err := c.conn.Write(message); err != nil {
		return fmt.Errorf("%w: %w: %w", errRead, errWrite, err)
	}
	return nil
}

// reader takes a message apart as it arrives: a target may answer much more than is kept.
type reader struct {
	in *bufio.Reader
	// left is what remains of the message.
	left int64
}

func newReader(r io.Reader) *reader { return &reader{in: bufio.NewReaderSize(r, 32<<10)} }

func (r *reader) read(p []byte) error {
	if r.left < int64(len(p)) {
		return ErrProtocol
	}
	r.left -= int64(len(p))
	if _, err := io.ReadFull(r.in, p); err != nil {
		return fmt.Errorf("%w: %w", errRead, err)
	}
	return nil
}

func (r *reader) skip(n int64) error {
	if n < 0 || r.left < n {
		return ErrProtocol
	}
	r.left -= n
	if _, err := io.CopyN(io.Discard, r.in, n); err != nil {
		return fmt.Errorf("%w: %w", errRead, err)
	}
	return nil
}

func (r *reader) byte() (byte, error) {
	var b [1]byte
	err := r.read(b[:])
	return b[0], err
}

func (r *reader) int32() (int32, error) {
	var b [4]byte
	err := r.read(b[:])
	return int32(binary.LittleEndian.Uint32(b[:])), err
}

func (r *reader) uint64() (uint64, error) {
	var b [8]byte
	err := r.read(b[:])
	return binary.LittleEndian.Uint64(b[:]), err
}

// begin reads up to the document of the answer to request, which is all that is left then.
func (r *reader) begin(request int32, most int64) error {
	r.left = headerBytes
	var header [4]int32
	for i := range header {
		n, err := r.int32()
		if err != nil {
			return err
		}
		header[i] = n
	}
	if int64(header[0]) > most || header[0] < headerBytes+5+5 || header[2] != request || header[3] != opMsg {
		return ErrProtocol
	}
	r.left = int64(header[0]) - headerBytes
	flags, err := r.int32()
	if err != nil {
		return err
	}
	kind, err := r.byte()
	if err != nil {
		return err
	}
	if flags != 0 || kind != 0 {
		return ErrProtocol
	}
	return nil
}

// short reads an answer of the client's own exchanges.
func (r *reader) short(request int32) (bson.Raw, error) {
	if err := r.begin(request, maxOwnReply); err != nil {
		return nil, err
	}
	document := make(bson.Raw, r.left)
	if err := r.read(document); err != nil {
		return nil, err
	}
	if document.Validate() != nil {
		return nil, ErrProtocol
	}
	return document, nil
}
