package tdsclient

import (
	"bytes"
	"encoding/binary"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/workbench/mssqltest"
)

// asked is a request with its headers, as a native client sends it.
func asked(parts ...[]byte) []byte {
	return slices.Concat(append([][]byte{{22, 0, 0, 0, 18, 0, 0, 0, 2, 0, 9, 9, 9, 9, 9, 9, 9, 9, 1, 0, 0, 0}}, parts...)...)
}

func numbered(number byte, parameters ...[]byte) []byte {
	return append([]byte{0xff, 0xff, number, 0, 0, 0}, slices.Concat(parameters...)...)
}

func byName(name string, parameters ...[]byte) []byte {
	p := appendUTF16(nil, name)
	return slices.Concat(binary.LittleEndian.AppendUint16(nil, uint16(len(p)/2)), p, []byte{0, 0}, slices.Concat(parameters...))
}

func unnamed(text string) []byte { return appendText(nil, text) }

func called(name string, p []byte) []byte {
	return slices.Concat([]byte{byte(len(name))}, appendUTF16(nil, name), p[1:])
}

func integer(n byte) []byte { return []byte{0, 0, typeIntN, 4, 4, n, 0, 0, 0} }

func TestReadCalls_WhatACallDoes(t *testing.T) {
	long := strings.Repeat("a", 5000)
	for name, c := range map[string]struct {
		body []byte
		want Call
	}{
		"a text":               {numbered(10, unnamed("SELECT @p"), unnamed("@p int"), called("@p", integer(1))), Call{Action: RunText, Text: "SELECT @p", Declared: "@p int", Values: called("@p", integer(1)), Arguments: []string{"@p = ?"}}},
		"by a name":            {byName(` [SYS] . "sp_ExecuteSql" ;1`, called("@Statement", unnamed("é😀"))), Call{Action: RunText, Text: "é😀"}},
		"one that is long":     {numbered(10, unnamed(long)), Call{Action: RunText, Text: long}},
		"a text to prepare":    {numbered(11, called("@handle", integer(0)), unnamed("@p int"), unnamed("x"), integer(1)), Call{Action: PrepareText, Text: "x", Declared: "@p int", HandleName: "@handle"}},
		"one that runs":        {numbered(13, integer(4), unnamed(""), unnamed("x"), integer(1)), Call{Action: PrepareAndRun, Text: "x", Handle: 4, Values: integer(1), Arguments: []string{"?"}}},
		"one that was":         {numbered(12, integer(5), []byte{0, 1, typeIntN, 4, 0}), Call{Action: RunPrepared, Handle: 5, Values: []byte{0, 1, typeIntN, 4, 0}, Arguments: []string{"? OUTPUT"}}},
		"one to forget":        {numbered(15, integer(6)), Call{Action: Forget, Handle: 6}},
		"a procedure":          {byName("dbo.p", called("@a", integer(1)), integer(2)), Call{Action: RunProcedure, Name: "dbo.p", Values: append(called("@a", integer(1)), integer(2)...), Arguments: []string{"@a = ?", "?"}}},
		"another sp_":          {byName("sp_who"), Call{Action: RunProcedure, Name: "sp_who"}},
		"an old type of texts": {numbered(10, slices.Concat([]byte{0, 0, typeNText, 0xff, 0xff, 0xff, 0x7f, 9, 4, 0xd0, 0, 0x34, 2, 0, 0, 0}, []byte("x\x00"))), Call{Action: RunText, Text: "x"}},
	} {
		calls, err := ReadCalls(asked(c.body))
		if err != nil || len(calls) != 1 {
			t.Errorf("%s: %+v %v", name, calls, err)
			continue
		}
		got := calls[0]
		if c.want.Name == "" {
			got.Name = ""
		}
		if got.Action != c.want.Action || got.Text != c.want.Text || got.Declared != c.want.Declared || got.Handle != c.want.Handle || got.HandleName != c.want.HandleName || got.Name != c.want.Name ||
			!bytes.Equal(got.Values, c.want.Values) || !slices.Equal(got.Arguments, c.want.Arguments) {
			t.Errorf("%s: %+v", name, got)
		}
	}
	calls, err := ReadCalls(asked(numbered(12, integer(1)), []byte{nextCall}, numbered(12, integer(2)), []byte{nextCall}, byName("p"), []byte{nextCall}))
	if err != nil || len(calls) != 3 || calls[1].Handle != 2 || calls[2].Record() != "EXEC p" {
		t.Errorf("several: %+v %v", calls, err)
	}
	if _, err := ReadCalls(asked(slices.Concat(slices.Repeat(append(byName("p"), nextCall), maxCalls+1)))); !unserved(err) {
		t.Errorf("without end: %v", err)
	}
}

func unserved(err error) bool { var u Unserved; return errors.As(err, &u) }

func TestReadRequests_WhatIsNotTaken(t *testing.T) {
	for name, body := range map[string][]byte{
		"a cursor": numbered(2, integer(0)), "one by its name": byName("Master..[sp_cursorOpen]", integer(0)), "a table": byName("p", []byte{0, 0, typeTable}), "a type of a user": byName("p", []byte{0, 0, typeUDT}),
		"an encrypted value": byName("p", []byte{0, 8, typeIntN}), "a text in a page of codes": numbered(10, []byte{0, 0, 0xa7, 8, 0, 9, 4, 0xd0, 0, 0x34, 1, 0, 'x'}), "a number for a text": numbered(10, integer(1)),
		"in another order": numbered(10, called("@params", unnamed("")), called("@stmt", unnamed("x"))), "a null in a text": numbered(10, unnamed("x\x00y")), "a null in a name": byName("p\x00"), "a null in the name of a value": byName("p", called("@\x00", integer(1))),
		"half a character": numbered(10, []byte{0, 0, typeNVarChar, 8, 0, 9, 4, 0xd0, 0, 0x34, 2, 0, 0x3d, 0xd8}),
	} {
		if calls, err := ReadCalls(asked(body)); !unserved(err) {
			t.Errorf("%s: %+v %v", name, calls, err)
		}
	}
	for name, body := range map[string][]byte{
		"no headers": {1, 0}, "headers that are longer": {99, 0, 0, 0}, "headers that are shorter": {3, 0, 0, 0}, "one that is longer": {10, 0, 0, 0, 7, 0, 0, 0, 2, 0}, "one that is empty": {10, 0, 0, 0, 0, 0, 0, 0, 2, 0}, "an unknown one": {10, 0, 0, 0, 6, 0, 0, 0, 9, 0},
		"no call": asked(), "an unknown one of the protocol": asked(numbered(16)), "its zero": asked(numbered(0)), "without a name": asked(byName("")), "a name that is cut": asked([]byte{9, 0, 'a'}), "a text without its handle": asked(numbered(13, integer(1))),
		"no text": asked(numbered(10)), "more than it has": asked(numbered(15, integer(1), integer(1))), "an unknown status": asked(byName("p", []byte{0, 4, typeIntN})), "a value that is cut": asked(byName("p", integer(1)[:7])),
		"an old text that lies": asked(numbered(10, []byte{0, 0, typeNText, 0, 0, 0, 0, 9, 4, 0xd0, 0, 0x34, 0xf0, 0xff, 0xff, 0x7f, 'x', 0})), "an unknown type": asked(byName("p", []byte{0, 0, 1, 1})),
	} {
		if calls, err := ReadCalls(body); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: %+v %v", name, calls, err)
		}
	}
	if _, err := ReadBatch([]byte{10, 0, 0, 0, 6, 0, 0, 0, 1, 0}); !unserved(err) {
		t.Errorf("a notification: %v", err)
	}
	if text, err := ReadBatch(asked(appendUTF16(nil, "é😀"))); err != nil || text != "é😀" {
		t.Errorf("%q %v", text, err)
	}
	for _, half := range [][]byte{{0x3d, 0xd8}, {0x00, 0xde}, {0x3d, 0xd8, 'a', 0}, {0x00, 0xde, 0x3d, 0xd8}} {
		if text, err := ReadBatch(asked(half)); !unserved(err) {
			t.Errorf("% x: %q %v", half, text, err)
		}
	}
	if _, err := ReadBatch(asked([]byte{'a'})); !errors.Is(err, ErrMalformed) {
		t.Errorf("half a unit: %v", err)
	}
}

func TestReadTransaction(t *testing.T) {
	name := append([]byte{4}, appendUTF16(nil, "a]")...)
	for want, c := range map[string]struct {
		body         []byte
		ends, begins bool
	}{
		"BEGIN TRANSACTION": {[]byte{5, 0, 0, 0}, false, true}, "SET TRANSACTION ISOLATION LEVEL SNAPSHOT; BEGIN TRANSACTION [a]]]": {slices.Concat([]byte{5, 0, 5}, name), false, true},
		"COMMIT TRANSACTION": {[]byte{7, 0, 0, 0}, true, false}, "COMMIT TRANSACTION [a]]]; BEGIN TRANSACTION": {slices.Concat([]byte{7, 0}, name, []byte{1, 0, 0}), true, true},
		"ROLLBACK TRANSACTION": {[]byte{8, 0, 0, 0}, true, false}, "ROLLBACK TRANSACTION [a]]]": {slices.Concat([]byte{8, 0}, name, []byte{0}), false, false}, "SAVE TRANSACTION [a]]]": {slices.Concat([]byte{9, 0}, name), false, false},
	} {
		got, err := ReadTransaction(asked(c.body))
		if err != nil || got.Text != want || got.Ends != c.ends || got.Begins != c.begins || !bytes.Equal(got.Request().payload, c.body) {
			t.Errorf("%+v %v, not %s", got, err, want)
		}
	}
	if _, err := ReadTransaction(asked([]byte{0, 0, 0, 0})); !unserved(err) {
		t.Errorf("a distributed one: %v", err)
	}
	for _, body := range [][]byte{{5, 0, 6, 0}, {5, 0, 0}, {5, 0, 0, 0, 0}, {7, 0, 1, 'a', 0}, {7, 0, 0, 1}, {9, 0, 9, 'a'}} {
		if got, err := ReadTransaction(asked(body)); !errors.Is(err, ErrMalformed) {
			t.Errorf("% x: %+v %v", body, got, err)
		}
	}
}

// What a client writes beside a text never changes the text that runs, which is the one that is recorded.
func TestReal_ATextIsTheOneThatRuns(t *testing.T) {
	each(t, func(t *testing.T, s *mssqltest.Server) {
		c := open(t, s, "app")
		run(t, c, "CREATE TABLE #ran (a int)")
		const other = "INSERT INTO #ran VALUES (1)"
		for name, q := range map[string]Request{
			"a value for the text itself": Run("SELECT 1", "@stmt nvarchar(99)", called("@stmt", unnamed(other)), false), "by its other name": Run("SELECT 1", "@statement nvarchar(99)", called("@statement", unnamed(other)), false),
			"one that is not declared": Run("SELECT 1", "", called("@stmt", unnamed(other)), false), "one for what is declared": Run("SELECT 1", "", called("@params", unnamed("@a int")), false),
			"a text for what is declared": Run("SELECT 1", "@a int) "+other+" --", integer(1), false), "with a value of its own": Run("SELECT 1", "@a int = 1) "+other+" --", nil, false), "one that ends it": Run("SELECT 1", ") "+other+" --", nil, false),
			"another statement": Run("SELECT 1", "@a int; "+other, integer(1), false),
		} {
			reply, err := c.Relay(t.Context(), q, 1<<20, false)
			if c.broken {
				t.Fatalf("%s: %v", name, err)
			}
			t.Logf("%s: %d bytes, %v", name, len(reply.Tokens), err)
			if got := one(t, c, "(SELECT COUNT(*) FROM #ran)"); got.Text != "0" {
				t.Fatalf("%s: it ran", name)
			}
		}
	})
}

func TestReal_ARelayedAnswerIsWhole(t *testing.T) {
	each(t, func(t *testing.T, s *mssqltest.Server) {
		c := open(t, s, "app")
		reply, err := c.Relay(t.Context(), Batch("SELECT 1 AS a; BEGIN TRANSACTION; SELECT N'é' AS b"), 1<<20, false)
		if err != nil {
			t.Fatal(err)
		}
		// What was relayed is read again as the answer that it is.
		again := &Conn{in: newReader(bytes.NewReader(reply4(reply.Tokens)))}
		a := answering{result: &Result{}, limits: Limits{Rows: 9, Bytes: 9999, CellBytes: 99}, budget: 9999}
		if err := again.answer(&a); err != nil || len(a.result.Rows) != 1 || !bytes.Contains(reply.Tokens, reply.Changes) || len(reply.Changes) == 0 || reply.Tokens[reply.Final()] != tokenDone {
			t.Errorf("%v %+v %+v", err, a.result, reply)
		}
		reply, err = c.Relay(t.Context(), RollBack(), 1<<20, true)
		if err != nil || len(reply.Changes) != 0 || bytes.Contains(reply.Tokens, []byte{tokenChange, 11, 0, changeRollback}) {
			t.Errorf("one that is hidden: %+v %v", reply, err)
		}
		if got := one(t, c, "@@TRANCOUNT"); got.Text != "0" {
			t.Errorf("it is still open: %s", got.Text)
		}
		reply, err = c.Relay(t.Context(), Batch("SELECT REPLICATE(CAST('a' AS varchar(max)), 9000)"), 4096, false)
		if !errors.Is(err, ErrCancelled) || !reply.TooLong || !reply.Ran || reply.Tokens != nil {
			t.Errorf("one that is too long: %+v %v", reply, err)
		}
		if got := one(t, c, "1"); got.Text != "1" {
			t.Error("it does not go on")
		}
	})
}

func reply4(tokens []byte) []byte {
	var b []byte
	for ; len(tokens) > 4000; tokens = tokens[4000:] {
		b = append(append(b, packetReply, 0, 0x0f, 0xa8, 0, 0, 0, 0), tokens[:4000]...)
	}
	b = append(b, packetReply, 1, 0, 0, 0, 0, 0, 0)
	binary.BigEndian.PutUint16(b[len(b)-6:], uint16(8+len(tokens)))
	return append(b, tokens...)
}

func FuzzRequests(f *testing.F) {
	for _, seed := range [][]byte{asked(appendUTF16(nil, "SELECT 1")), asked(numbered(10, unnamed("SELECT @p"), unnamed("@p int"), called("@p", integer(1)))), asked(numbered(13, integer(0), unnamed(""), unnamed("x")), []byte{nextCall}, byName("dbo.p", integer(1))),
		asked(numbered(12, integer(1), []byte{0, 0, typeNVarChar, 0xff, 0xff, 9, 4, 0xd0, 0, 0x34, 0xfe, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 2, 0, 0, 0, 'a', 0, 0, 0, 0, 0})), asked([]byte{8, 0, 0, 1, 2, 0})} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		if text, err := ReadBatch(body); err == nil && !bytes.HasSuffix(body, appendUTF16(nil, text)) {
			t.Fatalf("%q is not what was sent", text)
		}
		if q, err := ReadTransaction(body); err == nil && (q.Text == "" || !bytes.HasSuffix(body, q.request.payload)) {
			t.Fatalf("%+v", q)
		}
		calls, err := ReadCalls(body)
		if err != nil {
			return
		}
		for _, c := range calls {
			if !bytes.Contains(body, c.Values) || len(c.Text) > 2*len(body) || c.Action == RunProcedure && c.Name == "" {
				t.Fatalf("%+v", c)
			}
			// The values are read again as what follows a text: as many of them, and nothing else.
			if again, err := ReadCalls(asked(Run("x", c.Declared, c.Values, false).payload)); err != nil || len(again) != 1 || len(again[0].Arguments) != len(c.Arguments) {
				t.Fatalf("%+v is read again as %+v: %v", c, again, err)
			}
		}
	})
}
