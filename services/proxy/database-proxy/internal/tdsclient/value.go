package tdsclient

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding"

	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/celltext"
)

// Column of a result.
type Column struct {
	Name string
	Type string

	kind    byte
	size    int
	scale   int
	charset encoding.Encoding
}

// Cell is a value written as text: a date in ISO 8601, bytes as 0x…. A cut one says so.
type Cell struct {
	Null bool
	Cut  bool
	Text string
}

// The types of MS-TDS 2.2.5.4.
const (
	typeNull           = 0x1f
	typeImage          = 0x22
	typeText           = 0x23
	typeGUID           = 0x24
	typeIntN           = 0x26
	typeDate           = 0x28
	typeTime           = 0x29
	typeDateTime2      = 0x2a
	typeDateTimeOffset = 0x2b
	typeInt1           = 0x30
	typeBit            = 0x32
	typeInt2           = 0x34
	typeInt4           = 0x38
	typeSmallDateTime  = 0x3a
	typeReal           = 0x3b
	typeMoney          = 0x3c
	typeDateTime       = 0x3d
	typeFloat          = 0x3e
	typeVariant        = 0x62
	typeNText          = 0x63
	typeBitN           = 0x68
	typeDecimalN       = 0x6a
	typeNumericN       = 0x6c
	typeFloatN         = 0x6d
	typeMoneyN         = 0x6e
	typeDateTimeN      = 0x6f
	typeSmallMoney     = 0x7a
	typeInt8           = 0x7f
	typeVarBinary      = 0xa5
	typeVarChar        = 0xa7
	typeBinary         = 0xad
	typeChar           = 0xaf
	typeNVarChar       = 0xe7
	typeNChar          = 0xef
	typeUDT            = 0xf0
	typeXML            = 0xf1

	// userTimestamp is the old name of rowversion, whose values are bytes.
	userTimestamp = 0x50
	inChunks      = 0xffff
	maxVariant    = 8100
)

var fixedSizes = map[byte]int{typeNull: 0, typeInt1: 1, typeBit: 1, typeInt2: 2, typeInt4: 4, typeSmallDateTime: 4, typeReal: 4, typeMoney: 8, typeDateTime: 8, typeFloat: 8, typeSmallMoney: 4, typeInt8: 8}

var typeNames = map[byte]string{typeNull: "null", typeImage: "image", typeText: "text", typeGUID: "uniqueidentifier", typeDate: "date", typeTime: "time", typeDateTime2: "datetime2",
	typeDateTimeOffset: "datetimeoffset", typeInt1: "tinyint", typeBit: "bit", typeInt2: "smallint", typeInt4: "int", typeSmallDateTime: "smalldatetime", typeReal: "real", typeMoney: "money",
	typeDateTime: "datetime", typeFloat: "float", typeVariant: "sql_variant", typeNText: "ntext", typeBitN: "bit", typeDecimalN: "decimal", typeNumericN: "numeric", typeSmallMoney: "smallmoney",
	typeInt8: "bigint", typeVarBinary: "varbinary", typeVarChar: "varchar", typeBinary: "binary", typeChar: "char", typeNVarChar: "nvarchar", typeNChar: "nchar", typeXML: "xml"}

// sized are the types whose name depends on their size.
var sized = map[byte]map[int]byte{
	typeIntN:      {1: typeInt1, 2: typeInt2, 4: typeInt4, 8: typeInt8},
	typeFloatN:    {4: typeReal, 8: typeFloat},
	typeMoneyN:    {4: typeSmallMoney, 8: typeMoney},
	typeDateTimeN: {4: typeSmallDateTime, 8: typeDateTime},
}

// column reads the description of a column.
func (r *reader) column() (c Column, err error) {
	user, err := r.u32()
	if err != nil {
		return c, err
	}
	if err := r.skip(2); err != nil { // its flags
		return c, err
	}
	if c.kind, err = r.u8(); err != nil {
		return c, err
	}
	if err := r.typeOf(&c); err != nil {
		return c, err
	}
	if user == userTimestamp {
		c.Type = "timestamp"
	}
	if c.kind == typeText || c.kind == typeNText || c.kind == typeImage { // the table it comes from
		parts, err := r.u8()
		if err != nil {
			return c, err
		}
		for range parts {
			if err := r.skipText(); err != nil {
				return c, err
			}
		}
	}
	name, err := r.shortText()
	c.Name = name
	return c, err
}

func (r *reader) typeOf(c *Column) (err error) {
	c.Type = typeNames[c.kind]
	if size, ok := fixedSizes[c.kind]; ok {
		c.size = size
		return nil
	}
	small := func() (int, error) { n, err := r.u8(); return int(n), err }
	collated := false
	switch c.kind {
	case typeDate:
	case typeGUID, typeBitN:
		c.size, err = small()
	case typeIntN, typeFloatN, typeMoneyN, typeDateTimeN:
		if c.size, err = small(); err != nil {
			return err
		}
		alone, ok := sized[c.kind][c.size]
		if !ok {
			return ErrProtocol
		}
		c.Type = typeNames[alone]
	case typeTime, typeDateTime2, typeDateTimeOffset:
		c.scale, err = small()
		if c.scale > 7 {
			return ErrProtocol
		}
	case typeDecimalN, typeNumericN:
		var p []byte
		if p, err = r.take(3); err == nil {
			if c.scale = int(p[2]); c.scale > 38 {
				return ErrProtocol
			}
		}
	case typeVarBinary, typeBinary:
		c.size, err = r.u16()
	case typeVarChar, typeChar, typeNVarChar, typeNChar:
		collated = true
		c.size, err = r.u16()
	case typeText, typeNText:
		collated = true
		_, err = r.u32()
	case typeImage, typeVariant:
		_, err = r.u32()
	case typeXML:
		var described byte
		if described, err = r.u8(); err == nil && described != 0 {
			for range 2 {
				if _, err := r.shortText(); err != nil {
					return err
				}
			}
			err = r.skipText()
		}
	case typeUDT:
		if _, err := r.u16(); err != nil {
			return err
		}
		for range 3 { // its database, its schema, its name
			if c.Type, err = r.shortText(); err != nil {
				return err
			}
		}
		err = r.skipText()
	default:
		return fmt.Errorf("%w: type 0x%x", ErrProtocol, c.kind)
	}
	if err != nil || !collated {
		return err
	}
	collation, err := r.take(5)
	if err != nil {
		return err
	}
	c.charset = charset(collation)
	return nil
}

func (c *Column) wide() bool {
	return c.kind == typeNVarChar || c.kind == typeNChar || c.kind == typeNText || c.kind == typeXML
}

func (c *Column) bytes() bool {
	return c.kind == typeVarBinary || c.kind == typeBinary || c.kind == typeImage || c.kind == typeUDT
}

const nullChunks, unknownChunks = math.MaxUint64, math.MaxUint64 - 1

// value reads a value, and keeps at most room bytes of what it is once written.
func (r *reader) value(c *Column, room int) (Cell, error) {
	null := Cell{Null: true}
	if size, ok := fixedSizes[c.kind]; ok {
		if size == 0 {
			return null, nil
		}
		return r.small(c, size)
	}
	switch c.kind {
	case typeVarChar, typeChar, typeNVarChar, typeNChar, typeVarBinary, typeBinary:
		if c.size == inChunks {
			return r.chunks(c, room)
		}
		size, err := r.u16()
		if err != nil {
			return Cell{}, err
		}
		if size == 0xffff {
			return null, nil
		}
		return r.long(c, size, room)
	case typeXML, typeUDT:
		return r.chunks(c, room)
	case typeText, typeNText, typeImage:
		pointer, err := r.u8()
		if err != nil {
			return Cell{}, err
		}
		if pointer == 0 {
			return null, nil
		}
		if err := r.skip(int(pointer) + 8); err != nil {
			return Cell{}, err
		}
		size, err := r.u32()
		if err != nil {
			return Cell{}, err
		}
		if size > math.MaxInt32 {
			return Cell{}, ErrProtocol
		}
		return r.long(c, int(size), room)
	case typeVariant:
		size, err := r.u32()
		if err != nil {
			return Cell{}, err
		}
		if size == 0 {
			return null, nil
		}
		if size > maxVariant {
			return Cell{}, ErrProtocol
		}
		raw, err := r.take(int(size))
		if err != nil {
			return Cell{}, err
		}
		return variant(raw, room)
	}
	size, err := r.u8()
	if err != nil {
		return Cell{}, err
	}
	if size == 0 {
		return null, nil
	}
	return r.small(c, int(size))
}

func (r *reader) small(c *Column, size int) (Cell, error) {
	raw, err := r.take(size)
	if err != nil {
		return Cell{}, err
	}
	text, ok := write(c.kind, c.scale, raw)
	if !ok {
		return Cell{}, ErrProtocol
	}
	return Cell{Text: text}, nil
}

// kept is how much of a long value has to be read to write room bytes of it.
func kept(c *Column, room int) int {
	switch {
	case c.wide():
		return 2 * (room + 1) // a unit takes a byte at least, and XML starts with a mark
	case c.bytes():
		return max(1, room/2)
	}
	return room
}

func (r *reader) long(c *Column, size, room int) (Cell, error) {
	raw, err := r.take(min(size, kept(c, room)))
	if err != nil {
		return Cell{}, err
	}
	if err := r.skip(size - len(raw)); err != nil {
		return Cell{}, err
	}
	return c.text(raw, len(raw) < size, room), nil
}

func (r *reader) chunks(c *Column, room int) (Cell, error) {
	total, err := r.u64()
	if err != nil {
		return Cell{}, err
	}
	if total == nullChunks {
		return Cell{Null: true}, nil
	}
	most := kept(c, room)
	var raw []byte
	read := uint64(0)
	for {
		size, err := r.u32()
		if err != nil {
			return Cell{}, err
		}
		if size > math.MaxInt32 {
			return Cell{}, ErrProtocol
		}
		if size == 0 {
			break
		}
		part, err := r.take(min(int(size), most-len(raw)))
		if err != nil {
			return Cell{}, err
		}
		if err := r.skip(int(size) - len(part)); err != nil {
			return Cell{}, err
		}
		raw = append(raw, part...)
		read += uint64(size)
	}
	if total != unknownChunks && total != read {
		return Cell{}, ErrProtocol
	}
	return c.text(raw, uint64(len(raw)) < read, room), nil
}

// text writes a long value, of which raw is the beginning when cut says so.
func (c *Column) text(raw []byte, cut bool, room int) Cell {
	if c.bytes() || c.Type == "timestamp" {
		return Cell{Text: "0x" + hex.EncodeToString(raw), Cut: cut}
	}
	var s string
	switch {
	case c.wide():
		if cut && len(raw) >= 2 && raw[len(raw)-1]&0xfc == 0xd8 { // half a character
			raw = raw[:len(raw)-2]
		}
		s = fromUTF16(raw)
		if c.kind == typeXML {
			s = strings.TrimPrefix(s, "\ufeff")
		}
	case c.charset == nil:
		if cut {
			raw = raw[:celltext.LastRune(raw)]
		}
		s = celltext.Valid(raw)
	default:
		decoded, err := c.charset.NewDecoder().Bytes(raw)
		if err != nil {
			decoded = raw
		}
		s = celltext.Valid(decoded)
		if cut {
			s = strings.TrimSuffix(s, string(utf8.RuneError))
		}
	}
	if len(s) > room {
		return Cell{Text: celltext.Cut(s, room), Cut: true}
	}
	return Cell{Text: s, Cut: cut}
}

// variant writes a value that says its own type.
func variant(raw []byte, room int) (Cell, error) {
	f := fields{data: raw}
	c := Column{kind: byte(f.u8())}
	about := fields{data: f.take(f.u8())}
	switch c.kind {
	case typeVarChar, typeChar, typeNVarChar, typeNChar:
		c.charset = charset(about.take(5))
	case typeDecimalN, typeNumericN:
		about.u8()
		c.scale = about.u8()
	case typeTime, typeDateTime2, typeDateTimeOffset:
		c.scale = about.u8()
	}
	if f.bad || about.bad {
		return Cell{}, ErrProtocol
	}
	if c.kind == typeVarBinary || c.kind == typeBinary || c.charset != nil || c.wide() || c.kind == typeVarChar || c.kind == typeChar {
		most := kept(&c, room)
		return c.text(f.data[:min(len(f.data), most)], len(f.data) > most, room), nil
	}
	if text, ok := write(c.kind, c.scale, f.data); ok {
		return Cell{Text: text}, nil
	}
	return Cell{}, ErrProtocol
}

// write writes a short value. The forms are those SQL Server reads back the same way whatever the
// language of the account is.
func write(kind byte, scale int, raw []byte) (string, bool) {
	le := binary.LittleEndian
	switch kind {
	case typeInt1, typeInt2, typeInt4, typeInt8, typeIntN:
		switch len(raw) {
		case 1:
			return strconv.Itoa(int(raw[0])), true
		case 2:
			return strconv.Itoa(int(int16(le.Uint16(raw)))), true
		case 4:
			return strconv.Itoa(int(int32(le.Uint32(raw)))), true
		case 8:
			return strconv.FormatInt(int64(le.Uint64(raw)), 10), true
		}
	case typeBit, typeBitN:
		if len(raw) == 1 {
			return strconv.Itoa(int(min(raw[0], 1))), true
		}
	case typeReal, typeFloat, typeFloatN:
		switch len(raw) {
		case 4:
			return strconv.FormatFloat(float64(math.Float32frombits(le.Uint32(raw))), 'g', -1, 32), true
		case 8:
			return strconv.FormatFloat(math.Float64frombits(le.Uint64(raw)), 'g', -1, 64), true
		}
	case typeMoney, typeSmallMoney, typeMoneyN:
		switch len(raw) {
		case 4:
			return decimal(big.NewInt(int64(int32(le.Uint32(raw)))), 4), true
		case 8:
			return decimal(big.NewInt(int64(uint64(le.Uint32(raw))<<32|uint64(le.Uint32(raw[4:])))), 4), true
		}
	case typeDecimalN, typeNumericN:
		if len(raw) < 5 || len(raw) > 17 || scale > 38 {
			return "", false
		}
		digits := make([]byte, len(raw)-1)
		for i := range digits {
			digits[i] = raw[len(raw)-1-i]
		}
		n := new(big.Int).SetBytes(digits)
		if raw[0] == 0 {
			n.Neg(n)
		}
		return decimal(n, scale), true
	case typeGUID:
		if len(raw) == 16 {
			return strings.ToUpper(fmt.Sprintf("%08x-%04x-%04x-%x-%x", le.Uint32(raw), le.Uint16(raw[4:]), le.Uint16(raw[6:]), raw[8:10], raw[10:])), true
		}
	case typeSmallDateTime, typeDateTime, typeDateTimeN:
		since1900 := func(days int) time.Time { return time.Date(1900, 1, 1+days, 0, 0, 0, 0, time.UTC) }
		switch len(raw) {
		case 4:
			return since1900(int(le.Uint16(raw))).Add(time.Duration(le.Uint16(raw[2:])) * time.Minute).Format("2006-01-02T15:04:05"), true
		case 8: // in 1/300 s
			thirds := int64(le.Uint32(raw[4:]))
			return since1900(int(int32(le.Uint32(raw)))).Add(time.Duration((thirds*10+1)/3) * time.Millisecond).Format("2006-01-02T15:04:05.000"), true
		}
	case typeDate:
		if len(raw) == 3 {
			return day(raw).Format("2006-01-02"), true
		}
	case typeTime:
		if since, ok := sinceMidnight(raw, scale); ok {
			return time.Time{}.Add(since).Format("15:04:05" + fraction(scale)), true
		}
	case typeDateTime2:
		if len(raw) < 3 {
			return "", false
		}
		if since, ok := sinceMidnight(raw[:len(raw)-3], scale); ok {
			return day(raw[len(raw)-3:]).Add(since).Format("2006-01-02T15:04:05" + fraction(scale)), true
		}
	case typeDateTimeOffset:
		if len(raw) < 5 {
			return "", false
		}
		clock, rest := raw[:len(raw)-5], raw[len(raw)-5:]
		if since, ok := sinceMidnight(clock, scale); ok {
			zone := time.FixedZone("", 60*int(int16(le.Uint16(rest[3:]))))
			return day(rest).Add(since).In(zone).Format("2006-01-02T15:04:05" + fraction(scale) + "-07:00"), true
		}
	}
	return "", false
}

func day(raw []byte) time.Time {
	return time.Date(1, 1, 1+int(raw[0])+int(raw[1])<<8+int(raw[2])<<16, 0, 0, 0, 0, time.UTC)
}

func sinceMidnight(raw []byte, scale int) (time.Duration, bool) {
	if len(raw) < 3 || len(raw) > 5 || scale > 7 {
		return 0, false
	}
	n := int64(0)
	for i, b := range raw {
		n |= int64(b) << (8 * i)
	}
	for range 9 - scale {
		if n *= 10; n > int64(24*time.Hour) {
			return 0, false
		}
	}
	return time.Duration(n), true
}

func fraction(scale int) string {
	if scale == 0 {
		return ""
	}
	return "." + strings.Repeat("0", scale)
}

// decimal writes n divided by ten to the power of scale.
func decimal(n *big.Int, scale int) string {
	digits, sign := new(big.Int).Abs(n).String(), ""
	if n.Sign() < 0 {
		sign = "-"
	}
	if scale == 0 {
		return sign + digits
	}
	if missing := scale + 1 - len(digits); missing > 0 {
		digits = strings.Repeat("0", missing) + digits
	}
	return sign + digits[:len(digits)-scale] + "." + digits[len(digits)-scale:]
}
