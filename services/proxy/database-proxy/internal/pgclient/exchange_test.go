package pgclient

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/workbench/pgtest"
)

const room = 1 << 20

func exchange(t testing.TB, c *Conn, x Exchange) (*Reply, error) {
	t.Helper()
	if x.Room == 0 {
		x.Room = room
	}
	return c.Exchange(context.Background(), x)
}

func runs(text string) []byte {
	return join(Frame('P', []byte("\x00"+text+"\x00\x00\x00")), Frame('B', make([]byte, 8)), Frame('E', make([]byte, 5)))
}

func TestReal_AnExchangeGivesWhatTheTargetSaidAndNoMore(t *testing.T) {
	c := open(t, "postgres", pgtest.AdminPassword)
	reply, err := exchange(t, c, Exchange{Request: runs("SELECT 'one', NULL"), Ends: "CIs", Kinds: "12D", Quiet: "12", Sync: true})
	want := join(frame('D', []byte("\x00\x02\x00\x00\x00\x03one\xff\xff\xff\xff")), frame('C', []byte("SELECT 1\x00")))
	if err != nil || !bytes.Equal(reply.Messages, want) || reply.Tag != "SELECT 1" || reply.Affected != 1 || !reply.Synced {
		t.Fatalf("%q %+v %v", reply.Messages, reply, err)
	}
	// Without Sync nothing is committed, and Abort undoes it.
	run(t, c, "CREATE TEMP TABLE kept (id int)")
	for _, id := range []string{"1", "2"} {
		if reply, err := exchange(t, c, Exchange{Request: runs("INSERT INTO kept VALUES (" + id + ")"), Ends: "CIs", Kinds: "12"}); err != nil || reply.Synced {
			t.Fatalf("%+v %v", reply, err)
		}
	}
	if err := c.Abort(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := run(t, c, "SELECT count(*) FROM kept"); got.Rows[0][0].Text != "0" {
		t.Fatalf("%s rows after an abort", got.Rows[0][0].Text)
	}
	// The error of the target is given in its own words, and the connection goes on.
	reply, err = exchange(t, c, Exchange{Request: runs("SELECT 1/0"), Ends: "CIs", Kinds: "12D"})
	if code(err) != "22012" || !strings.Contains(string(reply.Messages), "division by zero") || !reply.Synced || c.Broken() {
		t.Fatalf("%q %v", reply.Messages, err)
	}
	// What is too large is not cut: it is an error, and what the statement did is undone.
	reply, err = exchange(t, c, Exchange{Request: runs("INSERT INTO kept SELECT generate_series(1, 200000) RETURNING repeat('x', 100)"), Ends: "CIs", Kinds: "12D", Sync: true, Room: 4096})
	if !errors.Is(err, ErrResultTooLarge) || len(reply.Messages) != 0 || c.Broken() {
		t.Fatalf("%d bytes, %v", len(reply.Messages), err)
	}
	if got := run(t, c, "SELECT count(*) FROM kept"); got.Rows[0][0].Text != "0" {
		t.Fatalf("%s rows after a result that is too large", got.Rows[0][0].Text)
	}
	for _, copying := range []string{"COPY kept TO STDOUT", "COPY kept FROM STDIN"} {
		if _, err := exchange(t, c, Exchange{Request: runs(copying), Ends: "CIs", Kinds: "12D", Sync: true}); !errors.Is(err, ErrCopyRefused) || c.Broken() {
			t.Fatalf("%s: %v", copying, err)
		}
	}
	if _, err := c.Exchange(context.Background(), Exchange{Ends: "C", Room: 0}); !errors.Is(err, ErrStatement) {
		t.Fatalf("no room: %v", err)
	}
}

func TestHostile_AnExchangeTakesNothingItDidNotAskFor(t *testing.T) {
	ready := frame('Z', []byte{'I'})
	for name, script := range map[string][]byte{
		"a row to a Parse":       join(dataRow("x"), frame('1', nil)),
		"a completion to Parse":  join(frame('C', []byte("SELECT 1\x00")), frame('1', nil)),
		"authentication":         join(auth(3, ""), ready),
		"a key":                  join(frame('K', make([]byte, 8)), ready),
		"ready before the end":   ready,
		"nothing":                nil,
		"a message without size": {'1', 0, 0, 0, 1},
	} {
		c := opened(script)
		if _, err := exchange(t, c, Exchange{Request: Frame('P', nil), Ends: "1"}); err == nil || !c.Broken() {
			t.Errorf("%s: %v, broken %v", name, err, c.Broken())
		}
	}
	// A target that takes the message that cannot be taken is not a PostgreSQL.
	c := opened(join(frame('1', nil), ready))
	if err := c.Abort(context.Background()); err == nil || !c.Broken() {
		t.Errorf("an abort that undid nothing: %v", err)
	}
}

func FuzzExchange(f *testing.F) {
	ready := frame('Z', []byte{'I'})
	f.Add(join(frame('1', nil), frame('2', nil), dataRow("x"), frame('C', []byte("SELECT 1\x00")), ready))
	f.Add(join(frame('E', []byte("SERROR\x00C22012\x00Mx\x00\x00")), ready))
	f.Add(join(frame('G', []byte{0, 0, 0}), frame('E', []byte("SERROR\x00C57014\x00Mx\x00\x00")), ready))
	f.Add(join(frame('H', []byte{0, 0, 0}), frame('d', []byte("x")), frame('c', nil), frame('S', []byte("a\x00b\x00")), ready))
	f.Fuzz(func(t *testing.T, script []byte) {
		for _, sync := range []bool{false, true} {
			c := opened(script)
			reply, err := c.Exchange(context.Background(), Exchange{Request: Frame('E', make([]byte, 5)), Ends: "CIs", Kinds: "12TnD", Quiet: "12", Sync: sync, Room: 4096})
			if len(reply.Messages) > 4096 {
				t.Fatalf("%d bytes were kept", len(reply.Messages))
			}
			if err == nil && !bytes.ContainsAny(reply.Messages, "CIs") {
				t.Fatalf("an end without one: %q", reply.Messages)
			}
		}
	})
}
