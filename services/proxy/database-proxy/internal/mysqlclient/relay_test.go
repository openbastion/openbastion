package mysqlclient

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

// played is a connection past its login, to a target that plays script. What the proxy says for itself
// after an error finds nothing to read: the connection is then lost, and the answer kept.
func played(script []byte) *Conn {
	return &Conn{link: scriptedLink(script), stopper: scriptedLink(nil), id: "1"}
}

func query(room int) Request { return Request{Kind: commandQuery, Body: []byte("SELECT"), Room: room} }

func TestRelay_GivesTheTargetsOwnPackets(t *testing.T) {
	inside := []byte{headEOF, 0, 0, 3, 0x20}
	for name, c := range map[string]struct {
		script   []byte
		affected int64
	}{
		"rows":            {answer([]byte{1}, column("a"), eof, text("x"), []byte{0xfb}, eof), 2},
		"rows in binary":  {answer([]byte{1}, column("a"), eof, []byte{0, 0, 1, 'x'}, eof), 1},
		"none":            {answer([]byte{headOK, 7, 0, 2, 0, 0, 0}), 7},
		"several results": {answer([]byte{1}, column("a"), eof, text("x"), []byte{headEOF, 0, 0, 8, 0}, []byte{headOK, 9, 0, 2, 0, 0, 0}), 1},
		"a transaction":   {answer([]byte{1}, column("a"), inside, inside), 0},
	} {
		conn := played(c.script)
		r, err := conn.Relay(context.Background(), query(len(c.script)))
		if err != nil || !bytes.Equal(r.Packets, c.script) || r.Affected != c.affected || conn.InTransaction() != (name == "a transaction") {
			t.Errorf("%s: %+v, %v", name, r, err)
		}
	}
	hidden := query(1 << 10)
	hidden.Hide = true
	r, err := played(answer([]byte{1}, column("a"), inside, inside)).Relay(context.Background(), hidden)
	if want := answer([]byte{1}, column("a"), []byte{headEOF, 0, 0, 2, 0}, []byte{headEOF, 0, 0, 2, 0}); err != nil || !bytes.Equal(r.Packets, want) {
		t.Errorf("the proxy's own transaction is told: %q, %v", r.Packets, err)
	}
	failed := answer([]byte("\xff\x25\x05#70100interrupted"))
	conn := played(append(bytes.Clone(failed), answer(fine)...))
	r, err = conn.Relay(context.Background(), query(1<<10))
	var server *ServerError
	if !errors.As(err, &server) || server.Code != Interrupted || !bytes.Equal(r.Packets, failed) || conn.Broken() {
		t.Errorf("an error: %+v, %v", r, err)
	}
	prepared := answer([]byte{headOK, 5, 0, 0, 0, 1, 0, 2, 0, 0, 0, 0}, column("?"), column("?"), eof, column("a"), eof)
	r, err = played(prepared).Relay(context.Background(), Request{Kind: commandPrepare, Body: []byte("SELECT"), Room: 1 << 10})
	if err != nil || r.Statement != 5 || r.Columns != 1 || !bytes.Equal(r.Packets, prepared) {
		t.Errorf("prepared: %+v, %v", r, err)
	}
}

func TestRelay_ABrokenAnswerGivesNothing(t *testing.T) {
	for name, script := range map[string][]byte{
		"nothing": nil, "an empty packet": answer(nil), "no end": answer([]byte{1}, column("a"), eof, text("x")), "no end of the columns": answer([]byte{1}, column("a"), text("x"), eof),
		"an empty row": answer([]byte{1}, column("a"), eof, nil, eof), "an end that is cut": answer([]byte{1}, column("a"), eof, []byte{headEOF, 0}), "more after the columns": answer([]byte{1, 1}),
		"columns that are not there": answer([]byte{0xfc, 0xff, 0xff}), "a packet out of turn": frame(7, fine), "a file of the client": answer([]byte("\xfb/etc/passwd")), "an OK cut": answer([]byte{headOK, 0, 0, 2}),
		"a count without bound": answer(append([]byte{headOK, 0xfe}, bytes.Repeat([]byte{0xff}, 16)...)), "an end with nothing before": answer(eof),
	} {
		c := played(script)
		if r, err := c.Relay(context.Background(), query(1<<10)); r != nil || !errors.Is(err, ErrConnectionLost) || !c.Broken() {
			t.Errorf("%s: %+v, %v, broken %t", name, r, err, c.Broken())
		}
	}
	for name, script := range map[string][]byte{"cut": answer([]byte{headOK, 1, 0, 0, 0}), "a result": answer([]byte{1}, column("a"), eof, eof), "without what it says": answer([]byte{headOK, 5, 0, 0, 0, 1, 0, 0, 0})} {
		if r, err := played(script).Relay(context.Background(), Request{Kind: commandPrepare, Room: 1 << 10}); r != nil || !errors.Is(err, ErrConnectionLost) {
			t.Errorf("prepared, %s: %+v, %v", name, r, err)
		}
	}
}

func TestRelay_WhatDoesNotFitIsReadAndLost(t *testing.T) {
	row := text(strings.Repeat("x", 100))
	large := answer([]byte{1}, column("a"), eof, row, row, row, eof)
	c := played(append(bytes.Clone(large), answer(fine)...))
	if r, err := c.Relay(context.Background(), query(len(large)-1)); r != nil || !errors.Is(err, ErrResultTooLarge) || c.Broken() {
		t.Fatalf("%+v, %v, broken %t", r, err, c.Broken())
	}
	if r, err := played(large).Relay(context.Background(), query(len(large))); err != nil || len(r.Packets) != len(large) {
		t.Fatalf("one that fits: %v", err)
	}
	c = played(append(answer([]byte{1}, column("a"), eof, row, row, []byte("\xff\x25\x05#70100interrupted")), answer(fine)...))
	_, err := c.Relay(context.Background(), query(200))
	var server *ServerError
	if !errors.Is(err, ErrResultTooLarge) || !errors.As(err, &server) {
		t.Fatalf("stopped: %v", err)
	}
}

// What the target would read otherwise than it is recorded waits for the character set.
func TestRelay_TheCharacterSetIsSetAgainForWhatNeedsIt(t *testing.T) {
	for sent, settled := range map[string]bool{"SELECT 1": false, "SELECT 'é'": true} {
		var got bytes.Buffer
		script := answer(fine)
		if settled {
			script = append(script, script...)
		}
		c := played(script)
		c.conn = heard{c.conn.(scripted), &got}
		r := query(1 << 10)
		r.Text = sent
		if _, err := c.Relay(context.Background(), r); err != nil || strings.Contains(got.String(), "character_set_client = utf8mb4") != settled {
			t.Errorf("%s: %q, %v", sent, got.String(), err)
		}
	}
	c := played(answer([]byte("\xff\x00\x00#HY000no")))
	r := query(1 << 10)
	r.Text = "SELECT 'é'"
	if _, err := c.Relay(context.Background(), r); !errors.Is(err, ErrStatement) {
		t.Errorf("a target that refuses it: %v", err)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := played(nil).Relay(ended, query(1)); !errors.Is(err, ErrStatement) {
		t.Errorf("a context already ended: %v", err)
	}
}

// An error may have ended the transaction, or have left one: the target is asked.
func TestRelay_AfterAnErrorTheTransactionIsWhatTheTargetSays(t *testing.T) {
	refused := answer([]byte("\xff\xbd\x04#40001deadlock"))
	inside := answer([]byte{headOK, 0, 0, 1, 0, 0, 0})
	for name, c := range map[string]struct {
		inTx, auto bool
		after      []byte
		want       bool
	}{"it ended": {true, true, answer(fine), false}, "it goes on": {true, true, inside, true}, "one that began by itself": {false, false, inside, true}} {
		conn := played(append(bytes.Clone(refused), c.after...))
		conn.inTx, conn.auto = c.inTx, c.auto
		if _, err := conn.Relay(context.Background(), query(1<<10)); err == nil || conn.Broken() || conn.InTransaction() != c.want {
			t.Errorf("%s: %v, broken %t, in a transaction %t", name, err, conn.Broken(), conn.InTransaction())
		}
	}
}

// What the target calls a character set is put in a statement of the proxy.
func TestSpeak_TakesAPlainNameOnly(t *testing.T) {
	for name, sent := range map[[2]string]bool{{"latin1", "latin1_swedish_ci"}: true, {"latin1; x", "latin1_swedish_ci"}: false, {"latin1", "a, @b = 1"}: false, {"", "a"}: false} {
		var got bytes.Buffer
		c := played(append(answer([]byte{2}, column("a"), column("b"), eof, append(text(name[0]), text(name[1])...), eof), answer(fine)...))
		c.conn = heard{c.conn.(scripted), &got}
		if err := c.Speak(8); err != nil || strings.Contains(got.String(), "SET NAMES") != sent {
			t.Errorf("%q: %q, %v", name, got.String(), err)
		}
	}
}

type heard struct {
	scripted
	got *bytes.Buffer
}

func (h heard) Write(p []byte) (int, error) { return h.got.Write(p) }

// FuzzRelay: whatever a target answers, the client gets whole packets, in their order, within the room.
func FuzzRelay(f *testing.F) {
	f.Add(answer([]byte{2}, column("a"), column("b"), eof, text("x", "é"), eof), false)
	f.Add(answer([]byte("\xff\x25\x05#70100interrupted")), false)
	f.Add(answer([]byte{1}, column("a"), eof, text(strings.Repeat("x", 300)), eof), false)
	f.Add(answer([]byte{headOK, 5, 0, 0, 0, 1, 0, 1, 0, 0, 0, 0}, column("?"), eof, column("a"), eof), true)
	f.Fuzz(func(t *testing.T, script []byte, prepare bool) {
		const room = 256
		r := query(room)
		if prepare {
			r.Kind = commandPrepare
		}
		r.Hide = true
		c := played(script)
		defer c.hangUp()
		reply, err := c.Relay(context.Background(), r)
		if reply == nil {
			if err == nil {
				t.Fatal("no answer, and no error")
			}
			return
		}
		if len(reply.Packets) == 0 || len(reply.Packets) > room {
			t.Fatalf("%d bytes", len(reply.Packets))
		}
		in := newReader(bytes.NewReader(reply.Packets), 1)
		for rest := len(reply.Packets); rest > 0; rest -= 4 + in.left {
			if err := in.next(); err != nil {
				t.Fatalf("%q: %v", reply.Packets, err)
			}
		}
	})
}
