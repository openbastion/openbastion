package redisclient

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/tlspin"
	"github.com/openbastion/openbastion/pkg/workbench/pgtest"
)

const canary = "canary-secret-9f3a"

// hostile is a target that answers what the test wants, and keeps what it was sent.
type hostile struct {
	addr   string
	config *tls.Config
	mu     sync.Mutex
	got    bytes.Buffer
}

func (h *hostile) received() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.got.String()
}

type tap struct {
	net.Conn
	h *hostile
}

func (c tap) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.h.mu.Lock()
	c.h.got.Write(p[:n])
	c.h.mu.Unlock()
	return n, err
}

func serve(t *testing.T, server func(*tls.Config), talk func(net.Conn)) *hostile {
	t.Helper()
	certPEM, keyPEM, roots, fingerprint, err := pgtest.Certificate()
	if err != nil {
		t.Fatal(err)
	}
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	config, err := tlspin.ServerConfig(fingerprint, roots, pgtest.ServerName)
	if err != nil {
		t.Fatal(err)
	}
	h := &hostile{addr: listener.Addr().String(), config: config}
	speaks := &tls.Config{Certificates: []tls.Certificate{pair}}
	if server != nil {
		server(speaks)
	}
	go func() {
		for {
			raw, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer raw.Close()
				conn := tls.Server(raw, speaks)
				if conn.Handshake() == nil && talk != nil {
					talk(tap{conn, h})
				}
			}()
		}
	}()
	return h
}

func (h *hostile) open(config *tls.Config) (*Conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return Open(ctx, Config{Address: h.addr, User: "app", Database: 3, TLS: config, Dial: (&net.Dialer{}).DialContext}, []byte(canary))
}

// say reads what comes before each of its answers, then stays.
func say(answers ...string) func(net.Conn) {
	return func(conn net.Conn) {
		buf := make([]byte, 4096)
		for _, answer := range answers {
			if _, err := conn.Read(buf); err != nil {
				return
			}
			_, _ = io.WriteString(conn, answer)
		}
		_, _ = io.Copy(io.Discard, conn)
	}
}

const introduced = "*4\r\n$7\r\nversion\r\n$5\r\n7.0.0\r\n$5\r\nproto\r\n:2\r\n"

// opened is a target that lets in, then gives these answers.
func opened(t *testing.T, answers ...string) *Conn {
	t.Helper()
	h := serve(t, nil, say(append([]string{"+OK\r\n", "+OK\r\n", introduced}, answers...)...))
	c, err := h.open(h.config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func command(words ...string) [][]byte {
	args := make([][]byte, len(words))
	for i, word := range words {
		args[i] = []byte(word)
	}
	return args
}

func TestHostile_AnotherCertificateIsSentNothing(t *testing.T) {
	h, other := serve(t, nil, say("+OK\r\n")), serve(t, nil, nil)
	if _, err := h.open(other.config); !errors.Is(err, ErrTLSVerification) {
		t.Fatalf("err = %v", err)
	}
	if got := h.received(); got != "" {
		t.Fatalf("it was sent %q", got)
	}
}

func TestHostile_NoClearText(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	got := make(chan string, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		buf := make([]byte, 4096)
		n, _ := conn.Read(buf)
		_, _ = io.WriteString(conn, "-ERR unknown command\r\n+OK\r\n+OK\r\n"+introduced)
		_ = conn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		m, _ := conn.Read(buf[n:])
		got <- string(buf[:n+m])
		_ = conn.Close()
	}()
	h := serve(t, nil, nil)
	h.addr = listener.Addr().String()
	if _, err := h.open(h.config); !errors.Is(err, ErrTLSRequired) {
		t.Fatalf("err = %v", err)
	}
	if sent := <-got; strings.Contains(sent, canary) || strings.Contains(sent, "AUTH") {
		t.Fatalf("it was sent %q", sent)
	}
}

func TestHostile_AClientCertificateIsNotAPinMismatch(t *testing.T) {
	for _, version := range []uint16{tls.VersionTLS12, tls.VersionTLS13} {
		h := serve(t, func(c *tls.Config) { c.ClientAuth, c.MaxVersion = tls.RequireAnyClientCert, version }, say("+OK\r\n"))
		if _, err := h.open(h.config); !errors.Is(err, ErrAuthMethod) {
			t.Errorf("%x: %v", version, err)
		}
	}
}

func TestHostile_NothingOpens(t *testing.T) {
	for name, c := range map[string]struct {
		answers []string
		want    error
	}{
		"refuses the account":        {[]string{"-WRONGPASS invalid " + canary + "\r\n"}, ErrAuthFailed},
		"another answer to AUTH":     {[]string{":1\r\n"}, ErrProtocol},
		"not RESP":                   {[]string{"HTTP/1.1 400 Bad Request\r\n"}, ErrProtocol},
		"RESP3":                      {[]string{"%1\r\n+a\r\n+b\r\n"}, ErrProtocol},
		"no end of line":             {[]string{"+OK\n"}, ErrProtocol},
		"an endless line":            {[]string{"+" + strings.Repeat("a", 2*maxLineBytes)}, ErrProtocol},
		"no version":                 {[]string{"+OK\r\n", "+OK\r\n", "*0\r\n"}, ErrProtocol},
		"another protocol":           {[]string{"+OK\r\n", "+OK\r\n", strings.Replace(introduced, ":2", ":3", 1)}, ErrProtocol},
		"a negative length":          {[]string{"+OK\r\n", "+OK\r\n", "$-2\r\n"}, ErrProtocol},
		"a length that is not one":   {[]string{"+OK\r\n", "+OK\r\n", "$1x\r\na\r\n"}, ErrProtocol},
		"a string longer than it is": {[]string{"+OK\r\n", "+OK\r\n", "$1\r\nabc\r\n"}, ErrProtocol},
		"silence":                    {nil, ErrUnreachable},
	} {
		t.Run(name, func(t *testing.T) {
			h := serve(t, nil, say(c.answers...))
			if _, err := h.open(h.config); !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			} else if strings.Contains(err.Error(), canary) {
				t.Fatalf("the error says what the target said: %v", err)
			}
		})
	}
	h := serve(t, nil, say("+OK\r\n", "-NOPERM no\r\n"))
	var server *ServerError
	if _, err := h.open(h.config); !errors.As(err, &server) || server.Code != "NOPERM" {
		t.Fatalf("a database it may not choose: %v", err)
	}
}

func TestHostile_ACommandIsSentOnce(t *testing.T) {
	h := serve(t, nil, func(conn net.Conn) {
		buf := make([]byte, 4096)
		for _, answer := range []string{"+OK\r\n", "+OK\r\n", introduced} {
			_, _ = conn.Read(buf)
			_, _ = io.WriteString(conn, answer)
		}
		_, _ = conn.Read(buf) // and leaves without a word
	})
	c, err := h.open(h.config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Do(context.Background(), command("INCR", "once"), wide); !errors.Is(err, ErrConnectionLost) || !c.Broken() {
		t.Fatalf("err = %v, broken %t", err, c.Broken())
	}
	if _, err := c.Do(context.Background(), command("INCR", "once"), wide); !errors.Is(err, ErrClosed) {
		t.Fatalf("err = %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	if n := strings.Count(h.received(), "once"); n != 1 {
		t.Fatalf("sent %d times", n)
	}
}

// An answer nobody asked for is not taken for the next command's.
func TestHostile_AnAnswerTooMany(t *testing.T) {
	c := opened(t, "$1\r\na\r\n$6\r\nforged\r\n", "$1\r\nb\r\n")
	if r, err := c.Do(context.Background(), command("GET", "a"), wide); err != nil || r.Text != "a" {
		t.Fatalf("%+v, %v", r, err)
	}
	if r, err := c.Do(context.Background(), command("GET", "b"), wide); !errors.Is(err, ErrClosed) || !c.Broken() {
		t.Fatalf("%+v, %v", r, err)
	}
}

// stopping is a connection whose first answer comes as the caller gives up.
type stopping struct {
	net.Conn
	arrived func()
}

func (c stopping) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.arrived()
	return n, err
}

func TestHostile_AStopThatComesWithTheAnswerChangesNothingAfter(t *testing.T) {
	c := opened(t, "$1\r\na\r\n", "$1\r\nb\r\n")
	inner, reading := c.conn, c.in
	ctx, cancel := context.WithCancel(context.Background())
	c.in = newReader(stopping{inner, func() { cancel(); time.Sleep(20 * time.Millisecond) }})
	if r, err := c.Do(ctx, command("GET", "a"), wide); err != nil || r.Text != "a" {
		t.Fatalf("%+v, %v", r, err)
	}
	c.in = reading
	if r, err := c.Do(context.Background(), command("GET", "b"), wide); err != nil || r.Text != "b" {
		t.Fatalf("%+v, %v", r, err)
	}
}

func TestHostile_MemoryStaysBounded(t *testing.T) {
	limits := Limits{Values: 100, Bytes: 1 << 20, CellBytes: 1 << 10}
	for name, talk := range map[string]func(net.Conn){
		"a string": func(conn net.Conn) {
			_, _ = io.WriteString(conn, "$268435456\r\n")
			block := bytes.Repeat([]byte("x"), 1<<20)
			for range 256 {
				_, _ = conn.Write(block)
			}
			_, _ = io.WriteString(conn, "\r\n")
		},
		"a list": func(conn net.Conn) {
			_, _ = io.WriteString(conn, "*4000000\r\n")
			block := bytes.Repeat([]byte("$8\r\nabcdefgh\r\n"), 4000)
			for range 1000 {
				_, _ = conn.Write(block)
			}
		},
		"lists announced and not held": func(conn net.Conn) { // skipped, then the connection ends
			_, _ = conn.Write(bytes.Repeat([]byte("*4294967296\r\n"), 200))
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := serve(t, nil, func(conn net.Conn) {
				buf := make([]byte, 4096)
				for _, answer := range []string{"+OK\r\n", "+OK\r\n", introduced} {
					_, _ = conn.Read(buf)
					_, _ = io.WriteString(conn, answer)
				}
				_, _ = conn.Read(buf)
				talk(conn)
			})
			c, err := h.open(h.config)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			r, err := c.Do(context.Background(), command("GET", "a"), limits)
			runtime.GC()
			runtime.ReadMemStats(&after)
			if grown := int64(after.HeapAlloc) - int64(before.HeapAlloc); grown > 8<<20 {
				t.Fatalf("%d bytes are held", grown)
			}
			if name == "lists announced and not held" {
				if !errors.Is(err, ErrConnectionLost) {
					t.Fatalf("%v", err)
				}
				return
			}
			if err != nil || !r.Truncated && !r.Cut {
				t.Fatalf("%+v, %v", r, err)
			}
		})
	}
}

func TestReader_KeepsWhatFits(t *testing.T) {
	limits := Limits{Values: 5, Bytes: 1000, CellBytes: 4}
	read := func(in string) *Reply {
		t.Helper()
		r := newReader(strings.NewReader(in + "+next\r\n"))
		got, err := r.reply(limits)
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if after, err := r.reply(limits); err != nil || after.Text != "next" {
			t.Fatalf("%q was not read to its end: %+v, %v", in, after, err)
		}
		return got
	}
	if r := read("$6\r\nabécd\r\n"); r.Text != "abé" || !r.Cut || r.Quoted {
		t.Errorf("%+v", r)
	}
	if r := read("$3\r\na\x00b\r\n"); r.Text != `"a"` || !r.Cut || !r.Quoted {
		t.Errorf("bytes that do not fit once written: %+v", r)
	}
	if r := read("*3\r\n$-1\r\n*-1\r\n:-5\r\n"); r.Count != 3 || r.Items[0].Kind != Nil || r.Items[1].Kind != Nil || r.Items[2].Text != "-5" || r.Truncated {
		t.Errorf("%+v", r)
	}
	if r := read("*9\r\n" + strings.Repeat(":1\r\n", 9)); len(r.Items) != 4 || !r.Truncated || r.Count != 9 {
		t.Errorf("%+v", r)
	}
	if r := read("*3\r\n*2\r\n:1\r\n:2\r\n*3\r\n:3\r\n:4\r\n$2\r\nab\r\n*1\r\n*1\r\n+x\r\n"); !r.Truncated || len(r.Items) != 1 || r.Count != 3 {
		t.Errorf("%+v", r)
	}
	limits = Limits{Values: 100, Bytes: 30, CellBytes: 10}
	if r := read("*5\r\n" + strings.Repeat("$5\r\nabcde\r\n", 5)); len(r.Items) != 3 || !r.Truncated {
		t.Errorf("more bytes than are kept: %+v", r)
	}
	if r, err := newReader(strings.NewReader("$1\r\naXX+OK\r\n")).reply(limits); !errors.Is(err, ErrProtocol) {
		t.Errorf("a string without its end: %+v, %v", r, err)
	}
	if _, err := newReader(strings.NewReader(strings.Repeat("*1\r\n", maxDepth+2))).reply(Limits{Values: 1 << 20, Bytes: 1 << 20, CellBytes: 1}); !errors.Is(err, ErrProtocol) {
		t.Errorf("lists without an end: %v", err)
	}
}

func FuzzReader(f *testing.F) {
	for _, s := range []string{"+OK\r\n", "-ERR x\r\n", ":1\r\n", "$3\r\nabc\r\n", "$-1\r\n", "*2\r\n$1\r\na\r\n*1\r\n:1\r\n", "*-1\r\n", introduced, "*4294967296\r\n:1\r\n", "%1\r\n", "$8589934592\r\nx"} {
		f.Add([]byte(s))
	}
	limits := Limits{Values: 20, Bytes: 400, CellBytes: 16}
	f.Fuzz(func(t *testing.T, data []byte) {
		r := newReader(bytes.NewReader(data))
		for range 8 {
			reply, err := r.reply(limits)
			if err != nil {
				if !errors.Is(err, ErrProtocol) && !errors.Is(err, errRead) {
					t.Fatalf("%v", err)
				}
				return
			}
			values := 0
			var count func(Value)
			count = func(v Value) {
				values++
				if v.Kind == String && len(v.Text) > limits.CellBytes+1 {
					t.Fatalf("a value of %d bytes", len(v.Text))
				}
				for _, item := range v.Items {
					count(item)
				}
			}
			count(reply.Value)
			if values > limits.Values+1 {
				t.Fatalf("%d values", values)
			}
		}
	})
}
