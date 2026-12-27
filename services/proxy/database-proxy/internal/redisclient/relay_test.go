package redisclient

import (
	"bytes"
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/workbench/redistest"
)

func TestRelay_GivesTheReplyAsItIs(t *testing.T) {
	for _, c := range []struct {
		raw   string
		kind  Kind
		text  string
		count int64
	}{
		{"+OK\r\n", Status, "OK", 0}, {":-5\r\n", Integer, "", 0}, {"$5\r\na\r\nbc\r\n", String, "", 5}, {"$-1\r\n", Nil, "", 0}, {"*-1\r\n", Nil, "", 0},
		{"*3\r\n$1\r\na\r\n*2\r\n:1\r\n$-1\r\n-ERR in a list\r\n", List, "", 3},
	} {
		got, err := opened(t, c.raw).Relay(context.Background(), command("GET", "a"), len(c.raw))
		if err != nil || string(got.Raw) != c.raw || got.Kind != c.kind || got.Text != c.text || got.Count != c.count {
			t.Errorf("%q: %+v %v", c.raw, got, err)
		}
	}
	var server *ServerError
	got, err := opened(t, "-WRONGTYPE no\r\n").Relay(context.Background(), command("GET", "a"), 100)
	if !errors.As(err, &server) || server.Code != "WRONGTYPE" || string(got.Raw) != "-WRONGTYPE no\r\n" {
		t.Errorf("%+v %v", got, err)
	}
}

func TestRelay_AReplyThatIsTooLargeIsReadToItsEnd(t *testing.T) {
	for _, raw := range []string{"$2000\r\n" + strings.Repeat("a", 2000) + "\r\n", "*300\r\n" + strings.Repeat("$1\r\na\r\n", 300), "+" + strings.Repeat("a", 1000) + "\r\n"} {
		c := opened(t, raw, "+next\r\n")
		if got, err := c.Relay(context.Background(), command("GET", "a"), 900); !errors.Is(err, ErrReplyTooLarge) || got != nil {
			t.Errorf("%.20q: %+v %v", raw, got, err)
		}
		if got, err := c.Relay(context.Background(), command("GET", "b"), 900); err != nil || got.Text != "next" {
			t.Errorf("after %.20q: %+v %v", raw, got, err)
		}
	}
}

func TestRelay_WhatIsNotAReplyEndsTheConnection(t *testing.T) {
	for _, raw := range []string{"$1\r\naXX", ":x\r\n", "%1\r\n", "*4294967297\r\n", "$-2\r\n", strings.Repeat("*1\r\n", maxDepth+2)} {
		c := opened(t, raw)
		if _, err := c.Relay(context.Background(), command("GET", "a"), 1<<20); !errors.Is(err, ErrConnectionLost) || !c.broken {
			t.Errorf("%.20q: %v", raw, err)
		}
	}
}

func TestRelay_OnRealServers(t *testing.T) {
	redistest.Each(t, servers, func(t *testing.T, s *redistest.Server) {
		c := open(t, s)
		value := strings.Repeat("\x00\r\n$5\r\né", 1000)
		run(t, c, "SET", "k", value)
		got, err := c.Relay(context.Background(), command("MGET", "k", "none"), 1<<20)
		if err != nil || !strings.Contains(string(got.Raw), value) || !bytes.HasSuffix(got.Raw, []byte("$-1\r\n")) || got.Count != 2 {
			t.Fatalf("%v", err)
		}
	})
}

// Both readers agree on what a reply is, and a relayed one is what came, byte for byte.
func FuzzRelay(f *testing.F) {
	for _, s := range []string{"+OK\r\n", "-ERR x\r\n", ":1\r\n", "$3\r\nabc\r\n+x\r\n", "$-1\r\n", "*2\r\n$1\r\na\r\n*1\r\n:1\r\n", "*-1\r\n", "%1\r\n", "$0\r\n\r\n"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		const room = 64
		relayed := &Relayed{room: room}
		in := newReader(bytes.NewReader(data))
		err := in.relay(relayed, 0)
		other := newReader(bytes.NewReader(data))
		reply, otherErr := other.reply(Limits{Values: 1 << 20, Bytes: 1 << 20, CellBytes: 1 << 20})
		if (err == nil) != (otherErr == nil) {
			t.Fatalf("%v, %v", err, otherErr)
		}
		if err != nil {
			return
		}
		if in.in.Buffered() != other.in.Buffered() || relayed.Kind != reply.Kind {
			t.Fatalf("they stopped at different places, or read a different reply")
		}
		if !relayed.over && !bytes.HasPrefix(data, relayed.Raw) || len(relayed.Raw) > room {
			t.Fatalf("%q is not what came: %q", relayed.Raw, data)
		}
	})
}

// A target may announce what it never sends: nothing is set aside for what will not be kept.
func TestRelay_AnAnnouncedLengthCostsNothing(t *testing.T) {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if err := newReader(strings.NewReader("$268435456\r\nabc")).relay(&Relayed{room: 100}, 0); !errors.Is(err, errRead) {
		t.Fatalf("%v", err)
	}
	runtime.ReadMemStats(&after)
	if spent := after.TotalAlloc - before.TotalAlloc; spent > 1<<20 {
		t.Errorf("%d bytes set aside", spent)
	}
}
