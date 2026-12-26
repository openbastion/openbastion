package mysqlclient

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"net"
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

func (h *hostile) received() []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	return bytes.Clone(h.got.Bytes())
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

const everything = 0xffffffff

func hello(capabilities uint32, method string) []byte {
	body := append([]byte{10}, "8.0.0-hostile\x00"...)
	body = append(body, 1, 0, 0, 0)
	body = append(append(body, "saltsalt"...), 0)
	body = binary.LittleEndian.AppendUint16(body, uint16(capabilities))
	body = append(body, charsetUTF8MB4, 2, 0)
	body = binary.LittleEndian.AppendUint16(body, uint16(capabilities>>16))
	body = append(append(body, 21), make([]byte, 10)...)
	body = append(append(body, "saltsaltsalt"...), 0)
	return append(append(body, method...), 0)
}

// serve greets, and hands the connection to talk once it is in TLS.
func serve(t *testing.T, greeting []byte, talk func(net.Conn)) *hostile {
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
	go func() {
		for {
			raw, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer raw.Close()
				_, _ = raw.Write(greeting)
				var request [36]byte
				n, err := io.ReadFull(raw, request[:])
				h.mu.Lock()
				h.got.Write(request[:n])
				h.mu.Unlock()
				if err != nil {
					return
				}
				conn := tls.Server(raw, &tls.Config{Certificates: []tls.Certificate{pair}})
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
	return Open(ctx, Config{Address: h.addr, User: "app", Database: "db", TLS: config, Dial: (&net.Dialer{}).DialContext}, []byte(canary))
}

// say reads what comes before each of its answers.
func say(first byte, bodies ...[]byte) func(net.Conn) {
	return func(conn net.Conn) {
		buf := make([]byte, 4096)
		for i, body := range bodies {
			_, _ = conn.Read(buf)
			_, _ = conn.Write(frame(first+byte(2*i), body))
		}
		_, _ = io.Copy(io.Discard, conn)
	}
}

var fine = []byte{headOK, 0, 0, 2, 0, 0, 0}

func switchTo(method, salt string) []byte {
	return append([]byte{headEOF}, method+"\x00"+salt+"\x00"...)
}

func TestHostile_NothingOpensAndTheSecretStays(t *testing.T) {
	greeting := frame(0, hello(everything, cachingSHA2))
	const salt = "saltsaltsaltsaltsalt"
	for name, c := range map[string]struct {
		greeting []byte
		talk     func(net.Conn)
		want     error
	}{
		"no TLS":                    {frame(0, hello(everything&^capTLS, cachingSHA2)), nil, ErrTLSRequired},
		"an old server":             {frame(0, hello(everything&^capPluginAuth, "")), nil, ErrProtocol},
		"another protocol":          {[]byte("SSH-2.0-OpenSSH_9.6\r\n"), nil, ErrProtocol},
		"a greeting cut":            {frame(0, hello(everything, cachingSHA2)[:20]), nil, ErrProtocol},
		"a huge greeting":           {[]byte{0xff, 0xff, 0xff, 0}, nil, ErrProtocol},
		"answers before TLS":        {append(bytes.Clone(greeting), frame(2, fine)...), nil, ErrTLSVerification},
		"clear text password":       {greeting, say(3, switchTo("mysql_clear_password", "")), ErrAuthMethod},
		"clear text from the start": {frame(0, hello(everything, "mysql_clear_password")), say(3, switchTo("mysql_clear_password", "")), ErrAuthMethod},
		"the method before 4.1":     {greeting, say(3, []byte{headEOF}), ErrAuthMethod},
		"sha256_password":           {greeting, say(3, switchTo("sha256_password", salt)), ErrAuthMethod},
		"a dialog":                  {greeting, say(3, switchTo("dialog", "\x04Password: ")), ErrAuthMethod},
		"a short salt":              {greeting, say(3, switchTo(nativePassword, "x")), ErrProtocol},
		"methods for ever":          {greeting, say(3, switchTo(nativePassword, salt), switchTo(cachingSHA2, salt)), ErrProtocol},
		"more, for a native login":  {greeting, say(3, switchTo(nativePassword, salt), []byte{headMore, 4}), ErrProtocol},
		"another request":           {greeting, say(3, []byte{headMore, 2}), ErrProtocol},
		"a file asked at login":     {greeting, say(3, []byte("\xfb/etc/passwd")), ErrProtocol},
		"an answer out of turn":     {greeting, say(9, fine), ErrProtocol},
		"a huge answer":             {greeting, func(conn net.Conn) { _, _ = conn.Write([]byte{0xff, 0xff, 0xff, 3}); _, _ = io.Copy(io.Discard, conn) }, ErrProtocol},
		"silence":                   {greeting, func(conn net.Conn) { _, _ = io.Copy(io.Discard, conn) }, ErrUnreachable},
		"a file asked once in":      {greeting, say(3, fine), ErrProtocol},
	} {
		t.Run(name, func(t *testing.T) {
			if name == "a file asked once in" {
				c.talk = func(conn net.Conn) {
					buf := make([]byte, 4096)
					_, _ = conn.Read(buf)
					_, _ = conn.Write(frame(3, fine))
					_, _ = conn.Read(buf)
					_, _ = conn.Write(frame(1, []byte("\xfb/etc/passwd")))
					_, _ = io.Copy(io.Discard, conn)
				}
			}
			h := serve(t, c.greeting, c.talk)
			conn, err := h.open(h.config)
			if conn != nil || !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			if got := h.received(); bytes.Contains(got, []byte(canary)) || bytes.Contains(got, []byte("root:")) {
				t.Fatal("the secret or a file reached the target")
			}
		})
	}
}

// caching_sha2_password may ask for the password: the proven server gets it inside TLS, once.
func TestHostile_ThePasswordIsGivenOnceToTheProvenServer(t *testing.T) {
	h := serve(t, frame(0, hello(everything, cachingSHA2)), say(3, []byte{headMore, 4}, []byte{headMore, 4}))
	if _, err := h.open(h.config); !errors.Is(err, ErrProtocol) {
		t.Fatalf("err = %v, want ErrProtocol", err)
	}
	if n := bytes.Count(h.received(), []byte(canary)); n != 1 {
		t.Fatalf("given %d times", n)
	}
}

// A server with another certificate, or the right one for another name, learns nothing: not even who
// was to log in.
func TestHostile_AnotherCertificateLearnsNothing(t *testing.T) {
	h := serve(t, frame(0, hello(everything, cachingSHA2)), say(3, fine))
	other := serve(t, nil, nil)
	wrongName := h.config.Clone()
	wrongName.ServerName = "other.example.test"
	pinned := h.config.Clone() // the right authority and name, another certificate pinned
	pinned.VerifyConnection = other.config.VerifyConnection
	for name, config := range map[string]*tls.Config{"another authority": other.config, "another name": wrongName, "another fingerprint": pinned} {
		if _, err := h.open(config); !errors.Is(err, ErrTLSVerification) {
			t.Errorf("%s: %v, want ErrTLSVerification", name, err)
		}
	}
	if got := h.received(); len(got) != 3*36 || bytes.Contains(got, []byte("app")) {
		t.Fatalf("the target received %q", got)
	}
}

// scripted is a target that has already said all it will, and takes whatever it is sent.
type scripted struct {
	net.Conn
	io.Reader
}

func (s scripted) Read(p []byte) (int, error) { return s.Reader.Read(p) }
func (scripted) Write(p []byte) (int, error)  { return len(p), nil }
func (scripted) SetDeadline(time.Time) error  { return nil }
func (scripted) Close() error                 { return nil }

func scriptedLink(script []byte) *link {
	conn := scripted{Reader: bytes.NewReader(script)}
	return &link{conn: conn, in: newReader(conn, 0)}
}

// opened is a connection past its login, to a target that plays script after it took the settings.
func opened(script []byte) *Conn {
	return &Conn{link: scriptedLink(append(frame(1, fine), script...)), stopper: scriptedLink(nil), id: "1"}
}

// answer numbers the packets of one answer.
func answer(bodies ...[]byte) []byte {
	var out []byte
	for i, body := range bodies {
		out = append(out, frame(byte(i+1), body)...)
	}
	return out
}

func text(values ...string) []byte {
	var out []byte
	for _, v := range values {
		out = append(append(out, byte(len(v))), v...)
	}
	return out
}

func column(name string) []byte {
	return append(text("def", "", "", "", name, ""), 12, charsetUTF8MB4, 0, 0, 0, 0, 0, 253, 0, 0, 0, 0, 0)
}

var eof = []byte{headEOF, 0, 0, 2, 0}

func TestHostile_ABrokenAnswerIsAnUnknownOutcome(t *testing.T) {
	if r, err := opened(answer([]byte{1}, column("a"), eof, text("x"), eof)).Execute(context.Background(), "SELECT", wide); err != nil || r.Rows[0][0].Text != "x" {
		t.Fatalf("the reference: %v", err)
	}
	for name, script := range map[string][]byte{
		"nothing":                       nil,
		"an empty packet":               answer(nil),
		"no end":                        answer([]byte{1}, column("a"), eof, text("x")),
		"a row with too many values":    answer([]byte{1}, column("a"), eof, text("x", "y"), eof),
		"a row with too few":            answer([]byte{2}, column("a"), column("b"), eof, text("x"), eof),
		"a value longer than its row":   answer([]byte{1}, column("a"), eof, []byte{200, 'x'}, eof),
		"a value of 2^64 bytes":         answer([]byte{1}, column("a"), eof, append([]byte{0xfe}, bytes.Repeat([]byte{0xff}, 9)...), eof),
		"no end of the columns":         answer([]byte{1}, column("a"), text("x"), eof),
		"a column cut":                  answer([]byte{1}, column("a")[:9], eof, eof),
		"columns that are not there":    answer([]byte{0xfc, 0xff, 0xff}),
		"a packet out of turn":          frame(7, fine),
		"a file of the proxy":           answer([]byte("\xfb/etc/passwd")),
		"an OK cut":                     answer([]byte{headOK, 0}),
		"a chunk that never ends":       {0xff, 0xff, 0xff, 1, 0},
		"a message larger than any row": {0xff, 0xff, 0x7f, 1, 1},
	} {
		c := opened(script)
		if _, err := c.Execute(context.Background(), "SELECT", wide); !errors.Is(err, ErrConnectionLost) || !c.Broken() {
			t.Errorf("%s: %v, broken %t", name, err, c.Broken())
		}
	}
}

func TestStatement_WhatCannotBeSentIsNot(t *testing.T) {
	for name, statement := range map[string]string{"empty": "", "NUL": "SELECT 1\x00; SELECT 2", "not UTF-8": "SELECT '\xff'"} {
		c := opened(nil)
		if _, err := c.Execute(context.Background(), statement, wide); !errors.Is(err, ErrStatement) || c.Broken() {
			t.Errorf("%s: %v", name, err)
		}
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := opened(nil).Execute(ended, "SELECT 1", wide); !errors.Is(err, ErrStatement) {
		t.Errorf("a context already ended: %v", err)
	}
	// The settings that make the text run as it is recorded are not optional.
	c := opened(nil)
	c.link = scriptedLink(answer([]byte("\xff\x00\x00#HY000no")))
	if _, err := c.Execute(context.Background(), "SELECT 1", wide); !errors.Is(err, ErrStatement) {
		t.Errorf("settings refused: %v", err)
	}
}

// FuzzAnswer: whatever a target answers, the result stays within its limits.
func FuzzAnswer(f *testing.F) {
	f.Add(answer([]byte{2}, column("a"), column("b"), eof, text("x", "é"), []byte{0xfb, 1, 'y'}, eof))
	f.Add(answer([]byte("\xff\x25\x05#70100interrupted")))
	f.Add(answer([]byte{1}, column("a"), eof, text(strings.Repeat("x", 100)), []byte{headEOF, 1, 0, 8, 0}, fine))
	f.Add(answer(append(bytes.Clone(fine), text("Records: 2")...)))
	f.Add(answer([]byte("\xfb/etc/passwd")))
	limits := Limits{Rows: 5, Bytes: 200, CellBytes: 16}
	f.Fuzz(func(t *testing.T, script []byte) {
		c := opened(script)
		defer c.hangUp()
		r, err := c.Execute(context.Background(), "SELECT", limits)
		if err != nil {
			return
		}
		size := 0
		for _, row := range r.Rows {
			for _, cell := range row {
				size += len(cell.Text)
				if len(cell.Text) > 3*limits.CellBytes {
					t.Fatalf("a cell of %d bytes", len(cell.Text))
				}
			}
		}
		if len(r.Rows) > limits.Rows || size > limits.Bytes || len(r.Notices) > maxNotices {
			t.Fatalf("%d rows, %d bytes, %d notices", len(r.Rows), size, len(r.Notices))
		}
	})
}

// FuzzLogin: whatever a target says before and during the login, it ends.
func FuzzLogin(f *testing.F) {
	f.Add(hello(everything, cachingSHA2), frame(2, fine))
	f.Add(hello(everything, nativePassword), frame(2, switchTo(nativePassword, "saltsaltsaltsaltsalt")))
	f.Add(hello(everything, cachingSHA2), frame(2, []byte{headMore, 4}))
	f.Fuzz(func(t *testing.T, greeting, script []byte) {
		g, err := parseGreeting(greeting)
		if err != nil {
			return
		}
		l := scriptedLink(script)
		l.in.sequence = 2
		_ = l.authenticate(Config{User: "app", Database: "db", capabilities: g.capabilities}, g, []byte(canary))
	})
}
