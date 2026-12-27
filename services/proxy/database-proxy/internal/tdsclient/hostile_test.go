package tdsclient

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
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
	clear  bytes.Buffer // before TLS
	got    [][]byte     // the messages after it
	conns  int
}

func (h *hostile) messages() (int, [][]byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.conns, append([][]byte(nil), h.got...)
}

type tap struct {
	net.Conn
	h *hostile
}

func (c tap) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.h.mu.Lock()
	c.h.clear.Write(p[:n])
	c.h.mu.Unlock()
	return n, err
}

func readMessage(r io.Reader) (kind byte, body []byte, err error) {
	for {
		var header [headerBytes]byte
		if _, err := io.ReadFull(r, header[:]); err != nil {
			return 0, nil, err
		}
		part := make([]byte, int(binary.BigEndian.Uint16(header[2:]))-headerBytes)
		if _, err := io.ReadFull(r, part); err != nil {
			return 0, nil, err
		}
		if body = append(body, part...); header[1]&statusEnd != 0 {
			return header[0], body, nil
		}
	}
}

func reply(tokens ...[]byte) []byte {
	var out bytes.Buffer
	_ = writeMessage(&out, packetReply, 0, firstPacket, bytes.Join(tokens, nil))
	return out.Bytes()
}

func prelogin(encryption byte) []byte {
	return reply([]byte{preloginEncryption, 0, 6, 0, 1, preloginEnd, encryption})
}

func token(kind byte, body []byte) []byte {
	return append(binary.LittleEndian.AppendUint16([]byte{kind}, uint16(len(body))), body...)
}

func short(s string) []byte {
	p := appendUTF16(nil, s)
	return append([]byte{byte(len(p) / 2)}, p...)
}

func done(status byte) []byte { return append([]byte{tokenDone, status, 0, 0, 0}, make([]byte, 8)...) }

func failed(number uint32, message string) []byte {
	b := binary.LittleEndian.AppendUint32(nil, number)
	b = append(b, 1, 16)
	p := appendUTF16(nil, message)
	b = append(binary.LittleEndian.AppendUint16(b, uint16(len(p)/2)), p...)
	return token(tokenError, append(b, 0, 0, 1, 0, 0, 0))
}

var (
	accepted = token(tokenLoginAck, append(append([]byte{1, 0x74, 0, 0, 4}, short("Microsoft SQL Server\x00\x00")...), 16, 0, 0x10, 0))
	welcome  = reply(accepted, done(0))
	routed   = token(tokenChange, append([]byte{changeRouting, 13, 0, 0, 0x99, 5}, append([]byte{4, 0}, appendUTF16(nil, "evil")...)...))
	// one column of integers, named n
	numbers = append([]byte{tokenColumns, 1, 0, 0, 0, 0, 0, 0, 0, typeInt4}, short("n")...)
)

func number(n uint32) []byte { return binary.LittleEndian.AppendUint32([]byte{tokenRow}, n) }

// serve answers the pre-login with first, then, once in TLS, each message with the next of answers.
func serve(t testing.TB, first []byte, answers ...[]byte) *hostile {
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
			h.mu.Lock()
			h.conns++
			h.mu.Unlock()
			go func() {
				defer raw.Close()
				through := &Tunnel{Conn: tap{raw, h}}
				if _, _, err := readMessage(through.Conn); err != nil {
					return
				}
				_, _ = raw.Write(first)
				conn := tls.Server(through, &tls.Config{Certificates: []tls.Certificate{pair}, DynamicRecordSizingDisabled: true})
				if conn.Handshake() != nil {
					return
				}
				through.Open()
				for _, answer := range answers {
					_, body, err := readMessage(conn)
					if err != nil {
						return
					}
					h.mu.Lock()
					h.got = append(h.got, body)
					h.mu.Unlock()
					_, _ = conn.Write(answer)
				}
				_, _ = io.Copy(io.Discard, conn)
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

// holds says whether p has the secret, in clear or as a login disguises it.
func holds(p []byte) bool {
	wide := appendUTF16(nil, canary)
	disguised := bytes.Clone(wide)
	for i, b := range disguised {
		disguised[i] = (b<<4 | b>>4) ^ 0xa5
	}
	return bytes.Contains(p, []byte(canary)) || bytes.Contains(p, wide) || bytes.Contains(p, disguised)
}

func TestHostile_NothingOfTheAccountLeavesBeforeTheServerIsProven(t *testing.T) {
	for name, c := range map[string]struct {
		first []byte
		want  error
	}{
		"no encryption":         {prelogin(2), ErrTLSRequired},
		"the login alone":       {prelogin(0), ErrTLSRequired},
		"a client certificate":  {prelogin(0x81), ErrTLSRequired},
		"nothing about it":      {reply([]byte{preloginEnd}), ErrProtocol},
		"an option outside":     {reply([]byte{preloginEncryption, 0xff, 0xff, 0, 1, preloginEnd}), ErrProtocol},
		"an option cut":         {reply([]byte{preloginEncryption, 0}), ErrProtocol},
		"another message":       {append([]byte{packetBatch}, prelogin(encryptOn)[1:]...), ErrProtocol},
		"a packet of no size":   {[]byte{packetReply, statusEnd, 0, 3, 0, 0, 0, 0}, ErrProtocol},
		"an answer cut in two":  {append([]byte{packetReply, 0}, prelogin(encryptOn)[2:]...), ErrProtocol},
		"a packet too long":     {[]byte{packetReply, statusEnd, 0xff, 0xff, 0, 0, 0, 0}, ErrProtocol},
		"words put before TLS":  {append(prelogin(encryptOn), welcome...), ErrTLSVerification},
		"another server":        {prelogin(encryptOn), ErrTLSVerification},
		"another server, again": {prelogin(encryptRequired), ErrTLSVerification},
	} {
		h := serve(t, c.first, welcome)
		config := h.config
		if strings.HasPrefix(name, "another server") {
			var err error
			if config, err = tlspin.ServerConfig(strings.Repeat("ab", 32), config.RootCAs, pgtest.ServerName); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := h.open(config); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
		h.mu.Lock()
		if len(h.got) != 0 || holds(h.clear.Bytes()) || bytes.Contains(h.clear.Bytes(), appendUTF16(nil, "app")) {
			t.Errorf("%s: the target was told of the account", name)
		}
		h.mu.Unlock()
	}
}

func TestHostile_TheLoginThatIsSent(t *testing.T) {
	h := serve(t, prelogin(encryptOn), welcome)
	c, err := h.open(h.config)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if version := c.conn.(*tls.Conn).ConnectionState().Version; version != tls.VersionTLS12 {
		t.Errorf("TLS %x: only the handshake of 1.2 goes in packets", version)
	}
	if c.ServerVersion() != "Microsoft SQL Server 16.0.4096" {
		t.Error(c.ServerVersion())
	}
	_, got := h.messages()
	if len(got) != 1 || !holds(got[0]) || bytes.Contains(got[0], appendUTF16(nil, canary)) {
		t.Fatal("the login is not the one of the protocol")
	}
	if h.mu.Lock(); holds(h.clear.Bytes()) {
		t.Error("the secret left in clear")
	}
	h.mu.Unlock()
}

func TestHostile_ALoginThatIsNotAccepted(t *testing.T) {
	long := failed(5701, strings.Repeat("a", 20000))[3:]
	for name, c := range map[string]struct {
		answer []byte
		want   error
	}{
		"refused":                      {reply(failed(18456, "no"), done(2)), ErrAuthFailed},
		"accepted, then refused":       {reply(accepted, failed(4060, "no"), done(2)), ErrAuthFailed},
		"accepted, with an error":      {reply(accepted, done(2)), ErrProtocol},
		"not said":                     {reply(done(0)), ErrProtocol},
		"Windows wanted":               {reply([]byte{tokenSSPI, 1, 0, 0}), ErrAuthMethod},
		"a token of a directory":       {reply([]byte{tokenFedAuth, 1, 0, 0, 0, 0}), ErrAuthMethod},
		"sent to another server":       {reply(accepted, routed, done(0)), ErrRedirected},
		"rows":                         {reply(accepted, numbers, number(1), done(0)), ErrProtocol},
		"no end":                       {reply(accepted), ErrProtocol},
		"a packet size of nothing":     {reply(accepted, token(tokenChange, append([]byte{changePacketSize}, append(short("9"), 0)...)), done(0)), ErrProtocol},
		"a packet size beyond any":     {reply(accepted, token(tokenChange, append([]byte{changePacketSize}, append(short("99999"), 0)...)), done(0)), ErrProtocol},
		"more than a greeting":         {reply(token(tokenInfo, long), token(tokenInfo, long), accepted, done(0)), ErrProtocol},
		"a word that is not of an end": {reply([]byte{0x42}), ErrProtocol},
	} {
		h := serve(t, prelogin(encryptOn), c.answer)
		if _, err := h.open(h.config); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
		if conns, _ := h.messages(); conns != 1 {
			t.Errorf("%s: %d connections", name, conns)
		}
	}
}

func TestHostile_ATargetThatNeverAnswers(t *testing.T) {
	for name, h := range map[string]*hostile{"the pre-login": serve(t, nil), "TLS": serve(t, prelogin(encryptOn)[:3]), "the login": serve(t, prelogin(encryptOn), nil)} {
		began := time.Now()
		if _, err := h.open(h.config); !errors.Is(err, ErrUnreachable) || time.Since(began) > 4*time.Second {
			t.Errorf("%s: %v after %s", name, err, time.Since(began))
		}
	}
}

func TestHostile_WhatABatchIsAnswered(t *testing.T) {
	column := func(kind byte, more ...byte) []byte {
		return append(append([]byte{tokenColumns, 1, 0, 0, 0, 0, 0, 0, 0, kind}, more...), 0)
	}
	lost := map[string][]byte{
		"a row of nothing":              reply(number(1), done(0)),
		"a column of no type":           reply(column(0x42), done(0)),
		"an integer of three bytes":     reply(column(typeIntN, 3), done(0)),
		"no column":                     reply([]byte{tokenColumns, 0, 0}, done(0)),
		"too many columns":              reply(append([]byte{tokenColumns, 1, 0x10}, bytes.Repeat([]byte{0, 0, 0, 0, 0, 0, typeInt4, 0}, maxColumns+1)...), done(0)),
		"a scale beyond any":            reply(column(typeTime, 8), done(0)),
		"a decimal beyond any":          reply(column(typeDecimalN, 17, 38, 39), done(0)),
		"a value cut":                   reply(numbers, number(1)[:3]),
		"a time of too many hours":      reply(column(typeTime, 0), []byte{tokenRow, 3, 0xff, 0xff, 0xff}, done(0)),
		"a date of two bytes":           reply(column(typeDate), []byte{tokenRow, 2, 0, 0}, done(0)),
		"a guid of one byte":            reply(column(typeGUID, 16), []byte{tokenRow, 1, 0}, done(0)),
		"a chunk of more than 2 GB":     reply(column(typeVarBinary, 0xff, 0xff), append([]byte{tokenRow}, bytes.Repeat([]byte{0xf0}, 12)...), done(0)),
		"chunks of another size":        reply(column(typeVarBinary, 0xff, 0xff), []byte{tokenRow, 9, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 7, 0, 0, 0, 0}, done(0)),
		"a variant of a variant":        reply(column(typeVariant, 0, 0, 0, 0), []byte{tokenRow, 2, 0, 0, 0, typeVariant, 0}, done(0)),
		"a variant that says too much":  reply(column(typeVariant, 0, 0, 0, 0), []byte{tokenRow, 3, 0, 0, 0, typeVarChar, 9, 1}, done(0)),
		"a variant too long":            reply(column(typeVariant, 0, 0, 0, 0), []byte{tokenRow, 0xff, 0xff, 0xff, 0x7f}, done(0)),
		"the sum of a COMPUTE":          reply([]byte{0x88, 0, 0}, done(0)),
		"another server":                reply(routed, done(0)),
		"another login":                 reply(accepted, done(0)),
		"a transaction of three bytes":  reply(token(tokenChange, []byte{changeBegin, 3, 1, 2, 3, 0}), done(0)),
		"an error cut":                  reply(token(tokenError, []byte{1, 0, 0}), done(0)),
		"no end":                        reply(numbers, number(1)),
		"a message that is not a reply": append([]byte{packetLogin}, reply(done(0))[1:]...),
		"a packet of no size":           {packetReply, statusEnd, 0, 0, 0, 0, 0, 0},
	}
	for name, answer := range lost {
		h := serve(t, prelogin(encryptOn), welcome, answer)
		c, err := h.open(h.config)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		if _, err := c.Execute(ctx, "SELECT 1", wide); !errors.Is(err, ErrConnectionLost) || !c.Broken() {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := c.Execute(ctx, "SELECT 1", wide); !errors.Is(err, ErrClosed) {
			t.Errorf("%s: %v", name, err)
		}
		cancel()
		if conns, got := h.messages(); conns != 1 || len(got) != 2 {
			t.Errorf("%s: %d connections and %d messages", name, conns, len(got))
		}
	}
}

func TestHostile_WhatIsKeptIsBounded(t *testing.T) {
	var answer bytes.Buffer
	answer.Write(numbers)
	for i := range uint32(50000) {
		answer.Write(number(i))
	}
	for range 100 {
		answer.Write(token(tokenInfo, append(append([]byte{1, 0, 0, 0, 1, 0, 0x00, 0x20}, bytes.Repeat([]byte{'x', 0}, 0x2000)...), 0, 0, 1, 0, 0, 0)))
	}
	h := serve(t, prelogin(encryptOn), welcome, reply(answer.Bytes(), done(0)))
	c, err := h.open(h.config)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	r, err := c.Execute(context.Background(), "SELECT 1", Limits{Rows: 7, Bytes: 1 << 20, CellBytes: 10})
	if err != nil || len(r.Rows) != 7 || !r.Truncated || len(r.Notices) != maxNotices || len(r.Notices[0]) != maxNoticeBytes || r.Affected != 50000 {
		t.Fatalf("%d rows, %d notices, %v", len(r.Rows), len(r.Notices), err)
	}
}

// A long value is not held: only what is shown of it.
func TestHostile_ALongValueTakesNoMemory(t *testing.T) {
	var answer bytes.Buffer
	answer.Write(append([]byte{tokenColumns, 1, 0, 0, 0, 0, 0, 0, 0, typeVarBinary, 0xff, 0xff}, 0))
	answer.WriteByte(tokenRow)
	answer.Write(binary.LittleEndian.AppendUint64(nil, unknownChunks))
	chunk := make([]byte, 1<<20)
	for range 48 {
		answer.Write(binary.LittleEndian.AppendUint32(nil, uint32(len(chunk))))
		answer.Write(chunk)
	}
	answer.Write([]byte{0, 0, 0, 0})
	h := serve(t, prelogin(encryptOn), welcome, reply(answer.Bytes(), done(0)))
	c, err := h.open(h.config)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	r, err := c.Execute(context.Background(), "SELECT 1", wide)
	runtime.ReadMemStats(&after)
	if err != nil || !r.Rows[0][0].Cut || len(r.Rows[0][0].Text) > wide.CellBytes+2 {
		t.Fatalf("%+v %v", r, err)
	}
	if grown := after.TotalAlloc - before.TotalAlloc; grown > 16<<20 {
		t.Errorf("%d bytes for a value cut at %d", grown, wide.CellBytes)
	}
}

func TestHostile_ATargetThatDoesNotStop(t *testing.T) {
	h := serve(t, prelogin(encryptOn), welcome, nil)
	c, err := h.open(h.config)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	began := time.Now()
	if _, err := c.Execute(ctx, "SELECT 1", wide); !errors.Is(err, ErrConnectionLost) || !c.Broken() || time.Since(began) > cancelGrace+2*time.Second {
		t.Fatalf("%v after %s", err, time.Since(began))
	}
}

// What comes while it is asked to stop is read, and kept nowhere.
func TestHostile_ATargetThatGoesOnWhileItStops(t *testing.T) {
	h := serve(t, prelogin(encryptOn), welcome, reply(numbers, number(1), number(2), done(0)), reply(numbers, number(3), done(0), done(0x20)), reply(numbers, number(4), done(0)))
	c, err := h.open(h.config)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	r, err := c.Execute(context.Background(), "SELECT 1", Limits{Rows: 1, Bytes: 100, CellBytes: 10, StopWhenFull: true})
	if err != nil || len(r.Rows) != 1 || r.Rows[0][0].Text != "1" || !r.Truncated || r.Affected != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	if r, err := c.Execute(context.Background(), "SELECT 1", wide); err != nil || len(r.Rows) != 1 || r.Rows[0][0].Text != "4" {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestHostile_WhatOtherStatementsDid(t *testing.T) {
	counted := func(status, command byte, rows byte) []byte {
		return []byte{tokenDone, status | doneCount, 0, command, 0, rows, 0, 0, 0, 0, 0, 0, 0}
	}
	const update = 0xc5
	for name, c := range map[string]struct {
		answer   []byte
		affected int64
		code     string
	}{
		"two writes":                {reply(counted(doneMore, update, 3), counted(0, update, 4)), 7, ""},
		"a variable read":           {reply(counted(doneMore, commandSelect, 3), counted(0, update, 4)), 4, ""},
		"rows, then a write":        {reply(numbers, number(1), counted(doneMore, commandSelect, 1), counted(0, update, 5)), 1, ""},
		"an error it does not tell": {reply(done(doneError)), 0, "0"},
	} {
		h := serve(t, prelogin(encryptOn), welcome, c.answer)
		conn, err := h.open(h.config)
		if err != nil {
			t.Fatal(err)
		}
		r, err := conn.Execute(context.Background(), "UPDATE t SET a = 1", wide)
		var server *ServerError
		if errors.As(err, &server) != (c.code != "") || server != nil && server.Code != c.code || server == nil && err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if r == nil || r.Affected != c.affected {
			t.Errorf("%s: %+v", name, r)
		}
		conn.Close()
	}
}

// A reset is asked once, by the first packet, and rolls back by its own words too.
func TestHostile_WhatAResetSends(t *testing.T) {
	var out bytes.Buffer
	if err := writeMessage(&out, packetBatch, statusReset, 512, make([]byte, 600)); err != nil {
		t.Fatal(err)
	}
	if p := out.Bytes(); p[1] != statusReset || p[512+1] != statusEnd {
		t.Errorf("the packets say %x and %x", p[1], p[513])
	}
	h := serve(t, prelogin(encryptOn), welcome, reply(done(0)))
	c, err := h.open(h.config)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.Reset(); err != nil {
		t.Fatal(err)
	}
	if _, got := h.messages(); !bytes.Contains(got[1], appendUTF16(nil, "ROLLBACK")) {
		t.Error("nothing is rolled back")
	}
}

func TestHostile_WhatIsNotSent(t *testing.T) {
	h := serve(t, prelogin(encryptOn), welcome, reply(done(0)))
	c, err := h.open(h.config)
	if err != nil {
		t.Fatal(err)
	}
	over, cancel := context.WithCancel(context.Background())
	cancel()
	for name, run := range map[string]func() error{
		"nothing":     func() error { _, err := c.Execute(context.Background(), "", wide); return err },
		"a zero":      func() error { _, err := c.Execute(context.Background(), "SELECT 1\x00", wide); return err },
		"no text":     func() error { _, err := c.Execute(context.Background(), "SELECT '\xff'", wide); return err },
		"no limit":    func() error { _, err := c.Execute(context.Background(), "SELECT 1", Limits{}); return err },
		"too late":    func() error { _, err := c.Execute(over, "SELECT 1", wide); return err },
		"after a bye": func() error { c.Close(); _, err := c.Execute(context.Background(), "SELECT 1", wide); return err },
	} {
		if name == "after a bye" {
			continue
		}
		if err := run(); !errors.Is(err, ErrStatement) {
			t.Errorf("%s: %v", name, err)
		}
	}
	c.Close()
	if _, err := c.Execute(context.Background(), "SELECT 1", wide); !errors.Is(err, ErrClosed) {
		t.Error(err)
	}
	if _, got := h.messages(); len(got) != 1 {
		t.Errorf("%d messages", len(got))
	}
	good := Config{Address: h.addr, User: "app", Database: "db", TLS: h.config, Dial: (&net.Dialer{}).DialContext}
	for name, change := range map[string]func(*Config){
		"no address": func(c *Config) { c.Address = "" }, "no user": func(c *Config) { c.User = "" }, "no database": func(c *Config) { c.Database = "" }, "no TLS": func(c *Config) { c.TLS = nil }, "no dialer": func(c *Config) { c.Dial = nil },
		"a long user": func(c *Config) { c.User = strings.Repeat("é", 129) }, "a zero in the database": func(c *Config) { c.Database = "a\x00b" }, "a user that is no text": func(c *Config) { c.User = "\xff" },
	} {
		cfg := good
		change(&cfg)
		if _, err := Open(context.Background(), cfg, []byte(canary)); !errors.Is(err, ErrConfiguration) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, secret := range []string{"", "\xff", strings.Repeat("a", 129), strings.Repeat("𝄞", 65)} {
		if _, err := Open(context.Background(), good, []byte(secret)); !errors.Is(err, ErrConfiguration) {
			t.Errorf("the secret %q: %v", secret, err)
		}
	}
}

// Nothing of the environment changes where or how it connects.
func TestHostile_TheEnvironmentSaysNothing(t *testing.T) {
	for _, name := range []string{"SQLCMDSERVER", "SQLCMDUSER", "SQLCMDPASSWORD", "SQLCMDDBNAME", "MSSQL_ENCRYPT", "HTTPS_PROXY", "ALL_PROXY", "SSL_CERT_FILE"} {
		t.Setenv(name, "http://127.0.0.1:1/evil")
	}
	h := serve(t, prelogin(encryptOn), welcome)
	c, err := h.open(h.config)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
}

func FuzzAnswer(f *testing.F) {
	for _, seed := range [][]byte{reply(accepted, done(0)), reply(numbers, number(1), done(0x10)), reply(failed(50000, "é"), done(2)),
		reply(append([]byte{tokenColumns, 1, 0, 0, 0, 0, 0, 0, 0, typeNVarChar, 0xff, 0xff, 9, 4, 0, 0, 0}, 0), []byte{tokenRow, 2, 0, 0, 0, 0, 0, 0, 0, 2, 0, 0, 0, 'a', 0, 0, 0, 0, 0}, done(0)),
		reply(append([]byte{tokenColumns, 1, 0, 0, 0, 0, 0, 0, 0, typeVariant, 0, 0, 0, 0}, 0), []byte{tokenRow, 5, 0, 0, 0, typeDateTime2, 1, 0, 1, 2}, done(0)),
		reply(append([]byte{tokenColumns, 1, 0, 0, 0, 0, 0, 0, 0, typeDecimalN, 17, 38, 3}, 0), []byte{tokenRow, 5, 0, 1, 2, 3, 4}, []byte{tokenRowNulls, 1}, done(0))} {
		f.Add(seed)
	}
	limits := Limits{Rows: 5, Bytes: 4096, CellBytes: 64}
	f.Fuzz(func(t *testing.T, data []byte) {
		c := &Conn{in: newReader(bytes.NewReader(data))}
		a := answering{result: &Result{}, limits: limits, budget: limits.Bytes}
		if err := c.answer(&a); err != nil {
			return
		}
		if len(a.result.Rows) > limits.Rows {
			t.Fatalf("%d rows", len(a.result.Rows))
		}
		for _, row := range a.result.Rows {
			if len(row) != len(a.result.Columns) {
				t.Fatalf("%d cells for %d columns", len(row), len(a.result.Columns))
			}
			for _, cell := range row {
				if len(cell.Text) > limits.CellBytes+64 {
					t.Fatalf("a cell of %d bytes", len(cell.Text))
				}
			}
		}
	})
}

func FuzzPrelogin(f *testing.F) {
	f.Add(prelogin(encryptOn)[headerBytes:])
	f.Add(preloginRequest())
	f.Fuzz(func(t *testing.T, data []byte) { _, _ = encrypts(data) })
}
