package mongowire

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func framed(op int32, body ...[]byte) []byte {
	all := slices.Concat(body...)
	var out []byte
	for _, n := range []int32{int32(16 + len(all)), 7, 0, op} {
		out = binary.LittleEndian.AppendUint32(out, uint32(n))
	}
	return append(out, all...)
}

func sequence(name string, documents ...[]byte) []byte {
	all := slices.Concat(documents...)
	return slices.Concat([]byte{1}, binary.LittleEndian.AppendUint32(nil, uint32(5+len(name)+len(all))), []byte(name), []byte{0}, all)
}

var (
	count = Document(bson.D{{Key: "count", Value: "t"}, {Key: "$db", Value: "shop"}})
	one   = Document(bson.D{{Key: "_id", Value: int32(1)}})
	empty = Document(bson.D{})
	hello = Document(bson.D{{Key: "ismaster", Value: 1}})
	head  = make([]byte, 5) // no flag, and a body
)

func TestRead_TakesACommandAsItIs(t *testing.T) {
	in := bytes.NewReader(slices.Concat(framed(2013, head, count, sequence("documents", one, one), sequence("others")), framed(2013, []byte{2, 0, 0, 0}, sequence("documents", one), []byte{0}, count),
		framed(2004, []byte("\x00\x00\x00\x00admin.$cmd\x00\x00\x00\x00\x00\xff\xff\xff\xff"), hello)))
	c, err := Read(in, 1<<10)
	if err != nil || c.Name != "count" || c.Database != "shop" || c.Quiet || len(c.Body) != 3 || c.Body[1].Key != "documents" || len(c.Body[1].Value.(bson.A)) != 2 || len(c.Body[2].Value.(bson.A)) != 0 {
		t.Fatalf("%+v %v", c, err)
	}
	if got := c.Answer(one); !bytes.Equal(got[8:12], []byte{7, 0, 0, 0}) || int(binary.LittleEndian.Uint32(got)) != len(got) || !bytes.HasSuffix(got, one) {
		t.Errorf("%q", got)
	}
	if c, err = Read(in, 1<<10); err != nil || !c.Quiet || c.Answer(one) != nil || c.Body[1].Key != "documents" {
		t.Errorf("the list first, without an answer: %+v %v", c, err)
	}
	if c, err = Read(in, 1<<10); err != nil || c.Name != "ismaster" || c.Database != "admin" {
		t.Errorf("the old form: %+v %v", c, err)
	}
	if got := c.Answer(one); len(got) != 36+len(one) || got[12] != 1 || got[32] != 1 {
		t.Errorf("%q", got)
	}
	if _, err := Read(in, 1<<10); err != io.EOF {
		t.Errorf("%v", err)
	}
}

func TestRead_RefusesWhatTwoCouldReadDifferently(t *testing.T) {
	old := func(collection string, documents ...[]byte) []byte {
		return framed(2004, append([][]byte{[]byte("\x00\x00\x00\x00" + collection + "\x00\x00\x00\x00\x00\xff\xff\xff\xff")}, documents...)...)
	}
	twice := Document(bson.D{{Key: "count", Value: "t"}, {Key: "count", Value: "u"}, {Key: "$db", Value: "shop"}})
	for name, raw := range map[string][]byte{
		"a field twice": framed(2013, head, twice), "two databases": framed(2013, head, Document(bson.D{{Key: "count", Value: "t"}, {Key: "$db", Value: "a"}, {Key: "$db", Value: "b"}})),
		"two bodies": framed(2013, head, count, []byte{0}, count), "a list of the body": framed(2013, head, count, sequence("count")), "a list twice": framed(2013, head, count, sequence("a"), sequence("a")),
		"no body": framed(2013, head[:4], sequence("a", one)), "nothing": framed(2013, head[:4]), "no flags": framed(2013, head[:3]), "an empty body": framed(2013, head, empty), "another kind": framed(2013, head, count, []byte{2}),
		"a checksum": framed(2013, []byte{1, 0, 0, 0, 0}, count), "an unknown flag": framed(2013, []byte{4, 0, 0, 0, 0}, count), "compressed": framed(2012, head, count), "an old write": framed(2002, head, count),
		"no database": framed(2013, head, one), "a database that is no name": framed(2013, head, Document(bson.D{{Key: "count", Value: "t"}, {Key: "$db", Value: 1}})), "the database first": framed(2013, head, Document(bson.D{{Key: "$db", Value: "shop"}, {Key: "count", Value: "t"}})),
		"a document that ends early": framed(2013, head, []byte("\x0a\x00\x00\x00\x00\x01\x02\x03\x04\x00")), "a cut document": framed(2013, head, count[:len(count)-1]), "more than its document": framed(2013, head, count, []byte{9}), "a list too long": framed(2013, head, count, []byte{1, 99, 0, 0, 0, 'a', 0}), "a list too short": framed(2013, head, count, []byte{1, 3, 0, 0, 0, 'a', 0}),
		"a list with no name": framed(2013, head, count, []byte{1, 5, 0, 0, 0, 'a'}), "a list cut": framed(2013, head, count, []byte{1, 5}), "a list with a cut document": framed(2013, head, count, sequence("a", one[:6])),
		"too long": framed(2013, head, Document(bson.D{{Key: "count", Value: strings.Repeat("t", 1<<10)}, {Key: "$db", Value: "shop"}})), "shorter than its header": {15, 0, 0, 0, 7, 0, 0, 0, 0, 0, 0, 0, 0xdd, 7, 0, 0}, "a negative length": {0, 0, 0, 0x80, 7, 0, 0, 0, 0, 0, 0, 0, 0xdd, 7, 0, 0},
		"an old command": old("shop.$cmd", Document(bson.D{{Key: "count", Value: "t"}})), "an old query": old("shop.t", hello), "an old one with more": old("admin.$cmd", hello, hello), "an old one of nothing": old("admin.$cmd", empty), "an old one cut": framed(2004, []byte("\x00\x00\x00\x00admin.$cmd\x00\x00\x00")), "an old one with no flags": framed(2004, []byte("\x00")),
	} {
		if c, err := Read(bytes.NewReader(raw), 1<<10); !errors.Is(err, ErrProtocol) {
			t.Errorf("%s: %+v %v", name, c, err)
		}
	}
	deep := bson.D{}
	for range 250 {
		deep = bson.D{{Key: "", Value: deep}}
	}
	if _, err := Read(bytes.NewReader(framed(2013, head, Document(bson.D{{Key: "find", Value: deep}, {Key: "$db", Value: "shop"}}))), 1<<12); !errors.Is(err, ErrProtocol) {
		t.Errorf("a deep one: %v", err)
	}
	for _, raw := range [][]byte{framed(2013, head, count)[:20], framed(2013)[:9]} {
		if _, err := Read(bytes.NewReader(raw), 1<<10); err != io.ErrUnexpectedEOF {
			t.Errorf("cut: %v", err)
		}
	}
}

func TestLogin_IsATicketAndNothingElse(t *testing.T) {
	ask := func(method any, payload any) *Command {
		return &Command{Name: "saslStart", Body: bson.D{{Key: "saslStart", Value: 1}, {Key: "mechanism", Value: method}, {Key: "payload", Value: payload}}}
	}
	said := func(s string) bson.Binary { return bson.Binary{Data: []byte(s)} }
	for _, payload := range []string{"\x00app\x00ticket", "app\x00app\x00ticket"} {
		if user, ticket, ok := Login(ask(Method, said(payload))); !ok || user != "app" || ticket != "ticket" {
			t.Errorf("%q %q %v", user, ticket, ok)
		}
	}
	for name, c := range map[string]*Command{"another method": ask("SCRAM-SHA-256", said("\x00app\x00ticket")), "for another": ask(Method, said("root\x00app\x00ticket")), "no user": ask(Method, said("\x00\x00ticket")),
		"too few": ask(Method, said("app\x00ticket")), "too many": ask(Method, said("\x00app\x00ticket\x00")), "a text": ask(Method, "\x00app\x00ticket"), "another command": {Name: "saslContinue", Body: ask(Method, said("\x00app\x00ticket")).Body}} {
		if user, ticket, ok := Login(c); ok || user+ticket != "" {
			t.Errorf("%s: %q %q", name, user, ticket)
		}
	}
}

func FuzzRead(f *testing.F) {
	f.Add(framed(2013, head, count, sequence("documents", one, one)))
	f.Add(framed(2004, []byte("\x00\x00\x00\x00admin.$cmd\x00\x00\x00\x00\x00\xff\xff\xff\xff"), hello))
	f.Fuzz(func(t *testing.T, raw []byte) {
		c, err := Read(bytes.NewReader(raw), 1<<16)
		if err != nil {
			return
		}
		seen := map[string]bool{"$db": true}
		for _, e := range c.Body {
			if seen[e.Key] {
				t.Fatalf("%q is there twice, or is not the command's", e.Key)
			}
			seen[e.Key] = true
		}
		if c.Database == "" || len(c.Body) == 0 || c.Body[0].Key != c.Name {
			t.Fatalf("%+v", c)
		}
		if _, err := bson.Marshal(c.Body); err != nil {
			t.Fatalf("it cannot be sent: %v", err)
		}
		_, _, _ = Login(c)
	})
}
