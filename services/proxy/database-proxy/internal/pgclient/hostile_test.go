package pgclient

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/tlspin"
	"github.com/openbastion/openbastion/pkg/workbench/pgtest"
)

const canary = "canary-secret-9f3a"

// hostile is a target that answers what the test wants, and keeps what it was sent in clear.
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

// serve answers the request for TLS with answer, then hands the connection to talk.
func serve(t *testing.T, answer byte, talk func(net.Conn)) *hostile {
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
				var request [8]byte
				if _, err := io.ReadFull(raw, request[:]); err != nil {
					return
				}
				_, _ = raw.Write([]byte{answer})
				if answer != 'S' {
					_, _ = io.Copy(io.Discard, tap{raw, h})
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

func (h *hostile) open() (*Conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return Open(ctx, Config{Address: h.addr, User: "app", Database: "db", TLS: h.config, Dial: (&net.Dialer{}).DialContext}, []byte(canary))
}

func auth(code uint32, data string) []byte {
	return frame('R', append(binary.BigEndian.AppendUint32(nil, code), data...))
}

func say(messages ...[]byte) func(net.Conn) {
	return func(conn net.Conn) {
		buf := make([]byte, 4096)
		_, _ = conn.Read(buf)
		for _, m := range messages {
			_, _ = conn.Write(m)
		}
		_, _ = io.Copy(io.Discard, conn)
	}
}

func TestHostile_NothingOpensAndTheSecretStays(t *testing.T) {
	ready := frame('Z', []byte{'I'})
	for name, c := range map[string]struct {
		answer byte
		talk   func(net.Conn)
		want   error
	}{
		"no TLS":              {'N', nil, ErrTLSRequired},
		"an error for TLS":    {'E', nil, ErrTLSRequired},
		"clear text password": {'S', say(auth(3, "")), ErrAuthMethod},
		"md5":                 {'S', say(auth(5, "salt")), ErrAuthMethod},
		"no authentication":   {'S', say(auth(0, ""), ready), ErrAuthMethod},
		"GSS":                 {'S', say(auth(7, "")), ErrAuthMethod},
		"another mechanism":   {'S', say(auth(10, "PLAIN\x00\x00")), ErrAuthMethod},
		"OK before the proof": {'S', say(auth(10, "SCRAM-SHA-256\x00\x00"), auth(0, ""), ready), ErrProtocol},
		"a proof out of turn": {'S', say(auth(10, "SCRAM-SHA-256\x00\x00"), auth(12, "v=AAAA")), ErrProtocol},
		"password asked late": {'S', say(auth(10, "SCRAM-SHA-256\x00\x00"), auth(3, "")), ErrProtocol},
		"another nonce":       {'S', say(auth(10, "SCRAM-SHA-256\x00\x00"), auth(11, "r=abc,s=c2FsdA==,i=4096")), ErrProtocol},
		"mechanisms for ever": {'S', func(conn net.Conn) {
			for {
				if _, err := conn.Write(frame('N', nil)); err != nil {
					return
				}
			}
		}, ErrProtocol},
		"a huge message":  {'S', say([]byte{'R', 0x7f, 0xff, 0xff, 0xff}), ErrProtocol},
		"a negative size": {'S', say([]byte{'R', 0x80, 0, 0, 0}), ErrProtocol},
		"silence":         {'S', func(conn net.Conn) { _, _ = io.Copy(io.Discard, conn) }, ErrUnreachable},
	} {
		t.Run(name, func(t *testing.T) {
			h := serve(t, c.answer, c.talk)
			conn, err := h.open()
			if conn != nil || !errors.Is(err, c.want) && !(c.want == ErrProtocol && errors.Is(err, ErrUnreachable) && name == "a huge message") {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			if bytes.Contains(h.received(), []byte(canary)) {
				t.Fatal("the secret reached the target")
			}
		})
	}
}

// A server with another certificate, or the right one for another name, learns nothing: not even who
// was to log in.
func TestHostile_AnotherCertificateLearnsNothing(t *testing.T) {
	h := serve(t, 'S', func(conn net.Conn) { _, _ = io.Copy(io.Discard, conn) })
	other := serve(t, 'S', nil)
	wrongName := h.config.Clone()
	wrongName.ServerName = "other.example.test"
	pinned := h.config.Clone() // the right authority and name, another certificate pinned
	pinned.VerifyConnection = other.config.VerifyConnection
	for name, config := range map[string]*tls.Config{"another authority": other.config, "another name": wrongName, "another fingerprint": pinned} {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_, err := Open(ctx, Config{Address: h.addr, User: "app", Database: "db", TLS: config, Dial: (&net.Dialer{}).DialContext}, []byte(canary))
		cancel()
		if !errors.Is(err, ErrTLSVerification) {
			t.Errorf("%s: %v, want ErrTLSVerification", name, err)
		}
	}
	if got := h.received(); len(got) != 0 {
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

// opened is a connection past its authentication, to a target that plays script.
func opened(script []byte) *Conn {
	conn := scripted{Reader: bytes.NewReader(script)}
	return &Conn{conn: conn, in: newReader(conn), tx: TxIdle}
}

func description(names ...string) []byte {
	body := binary.BigEndian.AppendUint16(nil, uint16(len(names)))
	for _, n := range names {
		body = append(append(body, n...), 0)
		body = append(body, make([]byte, 6)...)
		body = binary.BigEndian.AppendUint32(body, 25)
		body = append(body, make([]byte, 8)...)
	}
	return frame('T', body)
}

func dataRow(values ...string) []byte {
	body := binary.BigEndian.AppendUint16(nil, uint16(len(values)))
	for _, v := range values {
		body = append(binary.BigEndian.AppendUint32(body, uint32(len(v))), v...)
	}
	return frame('D', body)
}

func join(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

func TestHostile_ABrokenAnswerIsAnUnknownOutcome(t *testing.T) {
	end := join(frame('C', []byte("SELECT 1\x00")), frame('Z', []byte{'I'}))
	if r, err := opened(join(description("a"), dataRow("x"), end)).Execute(context.Background(), "SELECT", wide); err != nil || r.Rows[0][0].Text != "x" {
		t.Fatalf("the reference: %v", err)
	}
	for name, script := range map[string][]byte{
		"nothing":                        nil,
		"no end":                         join(description("a"), dataRow("x")),
		"a row before its columns":       join(dataRow("x"), end),
		"a row with too many values":     join(description("a"), dataRow("x", "y"), end),
		"a value longer than its row":    join(description("a"), frame('D', []byte{0, 1, 0, 0, 1, 0, 'x'}), end),
		"a value of a negative size":     join(description("a"), frame('D', []byte{0, 1, 0xff, 0xff, 0xff, 0xfe}), end),
		"bytes after the values":         join(description("a"), frame('D', []byte{0, 1, 0, 0, 0, 1, 'x', 'y'}), end),
		"ready before the end":           join(description("a"), frame('Z', []byte{'I'})),
		"an end after the end":           join(frame('C', []byte("SELECT 1\x00")), end),
		"an unknown transaction state":   join(frame('C', []byte("SELECT 1\x00")), frame('Z', []byte{'X'})),
		"a binary column":                join(frame('T', append(append([]byte{0, 1, 'a', 0}, make([]byte, 16)...), 0, 1)), end),
		"columns that are not there":     join(frame('T', []byte{0xff, 0xff}), end),
		"another encoding":               join(frame('S', []byte("client_encoding\x00SJIS\x00")), end),
		"a replication stream":           join(frame('W', []byte{0, 0, 0}), end),
		"an authentication, afterwards":  join(auth(3, ""), end),
		"a message larger than any that": {'T', 0x7f, 0, 0, 0},
	} {
		c := opened(script)
		if _, err := c.Execute(context.Background(), "SELECT", wide); !errors.Is(err, ErrConnectionLost) || !c.Broken() {
			t.Errorf("%s: %v, broken %t", name, err, c.Broken())
		}
	}
}

func TestStatement_WhatCannotBeSentIsNot(t *testing.T) {
	for name, statement := range map[string]string{"empty": "", "NUL": "SELECT 1\x00; DROP TABLE x", "not UTF-8": "SELECT '\xff'"} {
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
}

// FuzzAnswer: whatever a target answers, the result stays within its limits.
func FuzzAnswer(f *testing.F) {
	end := join(frame('C', []byte("SELECT 1\x00")), frame('Z', []byte{'I'}))
	f.Add(join(description("a", "b"), dataRow("x", "é"), end))
	f.Add(join(frame('G', []byte{0, 0, 0}), frame('E', []byte("SERROR\x00C57014\x00\x00")), frame('Z', []byte{'I'})))
	f.Add(join(frame('H', []byte{0, 0, 0}), frame('d', []byte("x")), frame('c', nil), end))
	f.Add(join(frame('N', []byte("VNOTICE\x00Mhello\x00\x00")), frame('S', []byte("a\x00b\x00")), end))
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
