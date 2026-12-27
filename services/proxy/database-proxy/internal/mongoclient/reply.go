package mongoclient

import (
	"encoding/base64"
	"encoding/hex"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/celltext"
)

// Limits bound what is kept of a reply. The rest is read, and thrown away.
type Limits struct {
	Rows      int
	Bytes     int
	CellBytes int
}

// Text is a document, or a value of one, in Extended JSON: read back, it is the same document, and no
// number was rounded.
type Text struct {
	Text string
	Cut  bool
	// Lossy: a string of it is not text, and is not all there. Sent back, it would not be the same.
	Lossy bool
}

// Reply is what the target answered. Values are the documents of a cursor, or the values of a distinct;
// any other reply is one document, Whole.
type Reply struct {
	Listed    bool
	Values    []Text
	Count     int64 // of the values that came, shown or not
	Truncated bool
	Whole     Text
	// Changed is how many documents a write found, when the target says it.
	Changed int64
	// Failure is what the target refused of a write it made in part.
	Failure *ServerError

	failed        bool
	code, message string
	cursor        int64
	collection    string
}

// The names of what a reply says of the server rather than of the command.
var ofTheServer = map[string]bool{"$clusterTime": true, "operationTime": true, "electionId": true, "opTime": true, "$configServerState": true, "$gleStats": true}

// reply reads the answer to request.
func (r *reader) reply(request int32, limits Limits) (*Reply, error) {
	if err := r.begin(request, maxReplyBytes); err != nil {
		return nil, err
	}
	return r.decode(limits)
}

// decode reads the document of an answer, which is all that is left.
func (r *reader) decode(limits Limits) (*Reply, error) {
	d := &decoder{reader: r, limits: limits, reply: &Reply{}, out: writer{most: limits.CellBytes}}
	if err := d.document(false, "", 0); err != nil {
		return nil, err
	}
	if r.left != 0 || !d.ended {
		return nil, ErrProtocol
	}
	d.reply.Whole = d.out.text()
	return d.reply, nil
}

// writer keeps the beginning of a text.
type writer struct {
	b    []byte
	most int
	cut  bool
	mute bool
	// lossy: something put is not what came.
	lossy bool
}

func (w *writer) put(s string) {
	if w.mute || w.cut || s == "" {
		return
	}
	if len(w.b)+len(s) > w.most {
		s = celltext.Cut(s, w.most-len(w.b))
		w.cut = true
	}
	w.b = append(w.b, s...)
}

func (w *writer) full() bool { return w.mute || w.cut }
func (w *writer) text() Text { return Text{Text: string(w.b), Cut: w.cut, Lossy: w.lossy} }

const plain = "0123456789abcdef"

// quoted writes a string of JSON.
func (w *writer) quoted(p []byte) {
	if w.full() {
		return
	}
	var b strings.Builder
	b.Grow(len(p) + 2)
	b.WriteByte('"')
	for len(p) > 0 {
		c, n := utf8.DecodeRune(p)
		switch {
		case c == utf8.RuneError && n == 1:
			b.WriteString("\uFFFD")
			w.lossy = true
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(byte(c))
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\r':
			b.WriteString(`\r`)
		case c == '\t':
			b.WriteString(`\t`)
		case c < 0x20 || c == 0x7f:
			b.WriteString(`\u00`)
			b.WriteByte(plain[c>>4])
			b.WriteByte(plain[c&15])
		default:
			b.Write(p[:n])
		}
		p = p[n:]
	}
	b.WriteByte('"')
	w.put(b.String())
}

type decoder struct {
	*reader
	limits Limits
	reply  *Reply
	out    writer
	size   int
	ended  bool // the reply says whether the command went well
}

// The types of a value.
const (
	tDouble = iota + 1
	tString
	tDocument
	tArray
	tBinary
	tUndefined
	tObjectID
	tBoolean
	tDate
	tNull
	tRegex
	tPointer
	tCode
	tSymbol
	tScopedCode
	tInt32
	tTimestamp
	tInt64
	tDecimal
	tMaxKey = 0x7f
	tMinKey = 0xff
)

// document writes a document or an array. place is where it is in the reply, for what is looked at
// there: "" at the top.
func (d *decoder) document(array bool, place string, depth int) error {
	if depth > maxDepth {
		return ErrProtocol
	}
	end, err := d.open()
	if err != nil {
		return err
	}
	brackets := "{}"
	if array {
		brackets = "[]"
	}
	d.out.put(brackets[:1])
	first := true
	for i := 0; ; i++ {
		kind, err := d.byte()
		if err != nil {
			return err
		}
		if kind == 0 {
			break
		}
		name, err := d.name()
		if err != nil {
			return err
		}
		if place == "" && depth == 0 {
			if ofTheServer[string(name)] {
				d.out.mute = true
				if err := d.value(kind, "-", depth+1); err != nil {
					return err
				}
				d.out.mute = false
				continue
			}
			if string(name) == "values" && kind == tArray {
				if err := d.list(depth + 1); err != nil {
					return err
				}
				continue
			}
		}
		if place == "cursor" && (string(name) == "firstBatch" || string(name) == "nextBatch") && kind == tArray {
			if err := d.list(depth + 1); err != nil {
				return err
			}
			continue
		}
		if !first {
			d.out.put(",")
		}
		first = false
		if !array {
			d.out.quoted(name)
			d.out.put(":")
		}
		if err := d.value(kind, below(place, string(name), i, array, depth), depth+1); err != nil {
			return err
		}
	}
	d.out.put(brackets[1:])
	if d.left != end {
		return ErrProtocol
	}
	return nil
}

// below names the few places of a reply that are looked at; "-" is any other.
func below(place, name string, at int, array bool, depth int) string {
	switch {
	case depth == 0:
		return name
	case place == "cursor" && !array, place == "writeConcernError" && !array, place == "writeErrors/0" && !array:
		return place + "/" + name
	case place == "writeErrors" && array && at == 0:
		return "writeErrors/0"
	}
	return "-"
}

// open reads the length of a document, and gives what will be left of the message after it.
func (d *decoder) open() (int64, error) {
	length, err := d.int32()
	if err != nil {
		return 0, err
	}
	end := d.left + 4 - int64(length)
	if length < 5 || end < 0 {
		return 0, ErrProtocol
	}
	return end, nil
}

// list keeps each value of an array apart, up to what is allowed of them.
func (d *decoder) list(depth int) error {
	if d.reply.Listed {
		return ErrProtocol
	}
	d.reply.Listed = true
	whole := d.out
	defer func() { d.out = whole }()
	end, err := d.open()
	if err != nil {
		return err
	}
	for {
		kind, err := d.byte()
		if err != nil {
			return err
		}
		if kind == 0 {
			break
		}
		if _, err := d.name(); err != nil {
			return err
		}
		d.out = writer{most: d.limits.CellBytes, mute: d.reply.Truncated || len(d.reply.Values) >= d.limits.Rows}
		if d.out.mute {
			d.reply.Truncated = true
		}
		if err := d.value(kind, "-", depth+1); err != nil {
			return err
		}
		d.reply.Count++
		if d.out.mute {
			continue
		}
		text := d.out.text()
		if d.size += celltext.JSONSize(text.Text); d.size > d.limits.Bytes {
			d.reply.Truncated = true
			continue
		}
		d.reply.Values = append(d.reply.Values, text)
	}
	if d.left != end {
		return ErrProtocol
	}
	return nil
}

const maxNameKept = 64 << 10

func (d *decoder) name() ([]byte, error) {
	var name []byte
	for {
		b, err := d.byte()
		if err != nil {
			return nil, err
		}
		if b == 0 {
			return name, nil
		}
		if len(name) < maxNameKept {
			name = append(name, b)
		}
	}
}

// bytes reads n bytes, and keeps no more than can be shown.
func (d *decoder) bytes(n int64) ([]byte, error) {
	if n < 0 || n > d.left {
		return nil, ErrProtocol
	}
	kept := min(n, int64(d.out.most)+utf8.UTFMax)
	if d.out.full() {
		kept = min(n, maxMessageBytes) // a refusal is read, whatever came before it
	}
	p := make([]byte, kept)
	if err := d.read(p); err != nil {
		return nil, err
	}
	return p, d.skip(n - kept)
}

// text reads a string: its length, its bytes and a zero.
func (d *decoder) text() ([]byte, error) {
	length, err := d.int32()
	if err != nil {
		return nil, err
	}
	if length < 1 {
		return nil, ErrProtocol
	}
	p, err := d.bytes(int64(length) - 1)
	if err != nil {
		return nil, err
	}
	if zero, err := d.byte(); err != nil {
		return nil, err
	} else if zero != 0 {
		return nil, ErrProtocol
	}
	return p, nil
}

func (d *decoder) wrapped(name, value string) { d.out.put(`{"` + name + `":"` + value + `"}`) }

func (d *decoder) wrappedText(name string) error {
	p, err := d.text()
	if err != nil {
		return err
	}
	d.out.put(`{"` + name + `":`)
	d.out.quoted(p)
	d.out.put("}")
	return nil
}

func (d *decoder) value(kind byte, place string, depth int) error {
	switch kind {
	case tDouble:
		n, err := d.uint64()
		if err != nil {
			return err
		}
		d.note(place, math.Float64frombits(n))
		d.double(math.Float64frombits(n))
	case tString:
		p, err := d.text()
		if err != nil {
			return err
		}
		d.say(place, p)
		d.out.quoted(p)
	case tDocument, tArray:
		return d.document(kind == tArray, place, depth)
	case tBinary:
		return d.binary()
	case tUndefined:
		d.out.put(`{"$undefined":true}`)
	case tObjectID:
		var id [12]byte
		if err := d.read(id[:]); err != nil {
			return err
		}
		d.wrapped("$oid", hex.EncodeToString(id[:]))
	case tBoolean:
		b, err := d.byte()
		if err != nil {
			return err
		}
		if b > 1 {
			return ErrProtocol
		}
		d.out.put(strconv.FormatBool(b == 1))
	case tDate:
		n, err := d.uint64()
		if err != nil {
			return err
		}
		d.date(int64(n))
	case tNull:
		d.out.put("null")
	case tRegex:
		pattern, err := d.name()
		if err != nil {
			return err
		}
		options, err := d.name()
		if err != nil {
			return err
		}
		d.out.put(`{"$regularExpression":{"pattern":`)
		d.out.quoted(pattern)
		d.out.put(`,"options":`)
		d.out.quoted(options)
		d.out.put("}}")
	case tPointer:
		p, err := d.text()
		if err != nil {
			return err
		}
		var id [12]byte
		if err := d.read(id[:]); err != nil {
			return err
		}
		d.out.put(`{"$dbPointer":{"$ref":`)
		d.out.quoted(p)
		d.out.put(`,"$id":{"$oid":"` + hex.EncodeToString(id[:]) + `"}}}`)
	case tCode:
		return d.wrappedText("$code")
	case tSymbol:
		return d.wrappedText("$symbol")
	case tScopedCode:
		return d.scopedCode(depth)
	case tInt32:
		n, err := d.int32()
		if err != nil {
			return err
		}
		d.note(place, float64(n))
		d.out.put(strconv.Itoa(int(n)))
	case tTimestamp:
		n, err := d.uint64()
		if err != nil {
			return err
		}
		d.out.put(`{"$timestamp":{"t":` + strconv.FormatUint(n>>32, 10) + `,"i":` + strconv.FormatUint(n&math.MaxUint32, 10) + `}}`)
	case tInt64:
		n, err := d.uint64()
		if err != nil {
			return err
		}
		if place == "cursor/id" {
			d.reply.cursor = int64(n)
			d.reply.Truncated = d.reply.Truncated || n != 0
		}
		d.note(place, float64(int64(n)))
		d.wrapped("$numberLong", strconv.FormatInt(int64(n), 10))
	case tDecimal:
		low, err := d.uint64()
		if err != nil {
			return err
		}
		high, err := d.uint64()
		if err != nil {
			return err
		}
		d.wrapped("$numberDecimal", bson.NewDecimal128(high, low).String())
	case tMaxKey:
		d.out.put(`{"$maxKey":1}`)
	case tMinKey:
		d.out.put(`{"$minKey":1}`)
	default:
		return ErrProtocol
	}
	return nil
}

// note keeps the numbers that say how the command went.
func (d *decoder) note(place string, n float64) {
	r := d.reply
	fail := func() {
		if r.Failure == nil {
			r.Failure = &ServerError{}
		}
		if r.Failure.Code == "" {
			r.Failure.Code = number(n)
		}
	}
	switch place {
	case "ok":
		r.failed, d.ended = n != 1, true
	case "code":
		r.code = number(n)
	case "n":
		r.Changed = max(0, int64(n))
	case "writeErrors/0/code", "writeConcernError/code":
		fail()
	}
}

func number(n float64) string { return strconv.FormatInt(int64(n), 10) }

// say keeps the texts that do.
func (d *decoder) say(place string, p []byte) {
	r := d.reply
	said := func() string { return celltext.Cut(celltext.Valid(p), maxMessageBytes) }
	switch place {
	case "errmsg":
		r.message = said()
	case "cursor/ns":
		r.collection = said()
	case "writeErrors/0/errmsg", "writeConcernError/errmsg":
		if r.Failure == nil {
			r.Failure = &ServerError{}
		}
		if r.Failure.Message == "" {
			r.Failure.Message = said()
		}
	}
}

// double writes a number that reads back as a double.
func (d *decoder) double(f float64) {
	switch {
	case math.IsNaN(f):
		d.wrapped("$numberDouble", "NaN")
	case math.IsInf(f, 1):
		d.wrapped("$numberDouble", "Infinity")
	case math.IsInf(f, -1):
		d.wrapped("$numberDouble", "-Infinity")
	default:
		s := strconv.FormatFloat(f, 'g', -1, 64)
		if !strings.ContainsAny(s, ".e") {
			s += ".0"
		}
		d.out.put(s)
	}
}

func (d *decoder) date(ms int64) {
	at := time.UnixMilli(ms).UTC()
	if year := at.Year(); ms < 0 || year > 9999 {
		d.out.put(`{"$date":{"$numberLong":"` + strconv.FormatInt(ms, 10) + `"}}`)
		return
	}
	d.wrapped("$date", at.Format("2006-01-02T15:04:05.999Z07:00"))
}

func (d *decoder) binary() error {
	length, err := d.int32()
	if err != nil {
		return err
	}
	kind, err := d.byte()
	if err != nil {
		return err
	}
	if kind == 2 { // the old one says its length twice
		again, err := d.int32()
		if err != nil {
			return err
		}
		if length -= 4; again != length {
			return ErrProtocol
		}
	}
	p, err := d.bytes(int64(length))
	if err != nil {
		return err
	}
	d.out.put(`{"$binary":{"base64":"`)
	if !d.out.full() {
		d.out.put(base64.StdEncoding.EncodeToString(p))
	}
	d.out.put(`","subType":"` + hex.EncodeToString([]byte{kind}) + `"}}`)
	return nil
}

func (d *decoder) scopedCode(depth int) error {
	before := d.left
	length, err := d.int32()
	if err != nil {
		return err
	}
	p, err := d.text()
	if err != nil {
		return err
	}
	d.out.put(`{"$code":`)
	d.out.quoted(p)
	d.out.put(`,"$scope":`)
	if err := d.document(false, "-", depth); err != nil {
		return err
	}
	d.out.put("}")
	if before-d.left != int64(length) {
		return ErrProtocol
	}
	return nil
}
