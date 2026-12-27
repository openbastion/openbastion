package mongoclient

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/openbastion/openbastion/pkg/tlspin"
	"github.com/openbastion/openbastion/pkg/workbench/pgtest"
)

const canary = "canary-secret-9f3a"

// hostile is a target that answers what the test wants, and keeps what it was sent.
type hostile struct {
	addr   string
	config *tls.Config
	server *tls.Config // to change before the first connection
	mu     sync.Mutex
	got    bytes.Buffer
	conns  atomic.Int32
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

func serve(t testing.TB, talk func(net.Conn)) *hostile {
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
	h := &hostile{addr: listener.Addr().String(), config: config, server: &tls.Config{Certificates: []tls.Certificate{pair}}}
	go func() {
		for {
			raw, err := listener.Accept()
			if err != nil {
				return
			}
			h.conns.Add(1)
			go func() {
				defer raw.Close()
				conn := tls.Server(raw, h.server)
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
	return Open(ctx, Config{Address: h.addr, User: "app", Database: "shop", TLS: config, Dial: (&net.Dialer{}).DialContext}, []byte(canary))
}

func listen(conn net.Conn) (int32, bson.Raw, error) {
	header := make([]byte, headerBytes)
	if _, err := io.ReadFull(conn, header); err != nil {
		return 0, nil, err
	}
	body := make([]byte, binary.LittleEndian.Uint32(header)-headerBytes)
	_, err := io.ReadFull(conn, body)
	return int32(binary.LittleEndian.Uint32(header[4:])), body[5:], err
}

// message is an answer to request, whose document is given in bytes.
func message(request int32, document []byte) []byte {
	var out []byte
	for _, n := range []int32{int32(headerBytes + 5 + len(document)), 7, request, opMsg, 0} {
		out = binary.LittleEndian.AppendUint32(out, uint32(n))
	}
	return append(append(out, 0), document...)
}

func document(t testing.TB, d any) []byte {
	t.Helper()
	b, err := bson.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func sum(key []byte, text string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(text))
	return mac.Sum(nil)
}

// steps are the answers of a target up to an open connection; a test changes one of them.
type steps struct {
	hello  bson.D
	nonce  string // added to the client's
	proof  func([]byte) []byte
	done   bool
	first  bool
	never  bool // its proof given, it does not end
	info   bson.D
	answer func(request int32, command bson.Raw) []byte
}

func honest() steps {
	return steps{hello: bson.D{{Key: "ok", Value: 1.0}}, nonce: "more", done: true, info: bson.D{{Key: "version", Value: "8.0.0"}, {Key: "ok", Value: 1}}}
}

func (s steps) talk(t testing.TB) func(net.Conn) {
	return func(conn net.Conn) {
		say := func(d bson.D) bool {
			request, _, err := listen(conn)
			if err != nil {
				return false
			}
			_, err = conn.Write(message(request, document(t, d)))
			return err == nil
		}
		if !say(s.hello) {
			return
		}
		request, start, err := listen(conn)
		if err != nil {
			return
		}
		_, payload := start.Lookup("payload").Binary()
		bare := strings.TrimPrefix(string(payload), "n,,")
		_, nonce, _ := strings.Cut(bare, "r=")
		salt := []byte("0123456789abcdef")
		first := "r=" + nonce + s.nonce + ",s=" + base64.StdEncoding.EncodeToString(salt) + ",i=4096"
		_, _ = conn.Write(message(request, document(t, bson.D{{Key: "conversationId", Value: 1}, {Key: "done", Value: s.first}, {Key: "payload", Value: []byte(first)}, {Key: "ok", Value: 1.0}})))
		request, _, err = listen(conn)
		if err != nil {
			return
		}
		salted, _ := pbkdf2.Key(sha256.New, canary, salt, 4096, 32)
		signature := sum(sum(salted, "Server Key"), bare+","+first+",c=biws,r="+nonce+s.nonce)
		if s.proof != nil {
			signature = s.proof(signature)
		}
		_, _ = conn.Write(message(request, document(t, bson.D{{Key: "conversationId", Value: 1}, {Key: "done", Value: s.done}, {Key: "payload", Value: []byte("v=" + base64.StdEncoding.EncodeToString(signature))}, {Key: "ok", Value: 1.0}})))
		if !s.done && !say(bson.D{{Key: "conversationId", Value: 1}, {Key: "done", Value: !s.never}, {Key: "payload", Value: []byte{}}, {Key: "ok", Value: 1.0}}) {
			return
		}
		if !say(s.info) {
			return
		}
		for s.answer != nil {
			request, command, err := listen(conn)
			if err != nil {
				return
			}
			answer := s.answer(request, command)
			if answer == nil {
				return
			}
			if _, err := conn.Write(answer); err != nil {
				return
			}
		}
		_, _ = io.Copy(io.Discard, conn)
	}
}

// opened is a target that lets in, then answers.
func opened(t testing.TB, answer func(request int32, command bson.Raw) []byte) *Conn {
	t.Helper()
	s := honest()
	s.answer = answer
	h := serve(t, s.talk(t))
	c, err := h.open(h.config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func TestHostile_AnotherCertificateIsSentNothing(t *testing.T) {
	h, other := serve(t, honest().talk(t)), serve(t, nil)
	if _, err := h.open(other.config); !errors.Is(err, ErrTLSVerification) {
		t.Fatalf("err = %v", err)
	}
	if got := h.received(); got != "" {
		t.Fatalf("it was sent %q", got)
	}
}

func TestHostile_TheLoginProvesTheServerAndHidesTheSecret(t *testing.T) {
	h := serve(t, honest().talk(t))
	c, err := h.open(h.config)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if strings.Contains(h.received(), canary) {
		t.Fatal("the secret left in clear")
	}
	for name, change := range map[string]func(*steps){
		"a wrong proof":           func(s *steps) { s.proof = func(p []byte) []byte { p[0] ^= 1; return p } },
		"no proof":                func(s *steps) { s.proof = func([]byte) []byte { return nil } },
		"over before a proof":     func(s *steps) { s.first = true },
		"a nonce of its own":      func(s *steps) { s.nonce = "" },
		"an exchange without end": func(s *steps) { s.done, s.never = false, true },
		"no version":              func(s *steps) { s.info = bson.D{{Key: "ok", Value: 1}} },
		"no word of how it is":    func(s *steps) { s.hello = bson.D{{Key: "setName", Value: "r"}} },
	} {
		s := honest()
		change(&s)
		h := serve(t, s.talk(t))
		if _, err := h.open(h.config); !errors.Is(err, ErrProtocol) {
			t.Errorf("%s: %v", name, err)
		}
	}
	s := honest()
	s.done = false // an older server adds an empty step
	h = serve(t, s.talk(t))
	if c, err = h.open(h.config); err != nil {
		t.Fatal(err)
	}
	c.Close()
	s = honest()
	s.hello = bson.D{{Key: "ok", Value: 0.0}, {Key: "code", Value: 59}, {Key: "errmsg", Value: "no such command"}}
	h = serve(t, s.talk(t))
	var server *ServerError
	if _, err := h.open(h.config); !errors.As(err, &server) || server.Code != "59" || server.Message != "no such command" {
		t.Fatal(err)
	}
}

// The client's own exchanges hold in little memory, and are looked at only once whole.
func TestHostile_AFirstAnswerThatIsNotOne(t *testing.T) {
	for name, answer := range map[string]func(request int32) []byte{
		"longer than any of them": func(request int32) []byte {
			b := message(request, nil)
			binary.LittleEndian.PutUint32(b, maxReplyBytes)
			return b
		},
		"a string longer than the document": func(request int32) []byte {
			return message(request, rawDocument(raw(tDouble, "ok", 0, 0, 0, 0, 0, 0, 0xf0, 0x3f), raw(tString, "a", 0xff, 0, 0, 0, 'x', 0)))
		},
	} {
		h := serve(t, func(conn net.Conn) {
			if request, _, err := listen(conn); err == nil {
				_, _ = conn.Write(answer(request))
				_, _ = io.Copy(io.Discard, conn)
			}
		})
		if _, err := h.open(h.config); !errors.Is(err, ErrProtocol) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// What the target says of the account is enough: no exchange it would refuse is begun.
func TestHostile_AnAccountOfAnOlderMechanismIsNotTried(t *testing.T) {
	s := honest()
	s.hello = bson.D{{Key: "saslSupportedMechs", Value: bson.A{"SCRAM-SHA-1"}}, {Key: "ok", Value: 1.0}}
	h := serve(t, s.talk(t))
	if _, err := h.open(h.config); !errors.Is(err, ErrAuthMethod) || strings.Contains(h.received(), "saslStart") {
		t.Fatal(err)
	}
}

// An older TLS says during the handshake that a certificate is wanted.
func TestHostile_ACertificateWantedInTheHandshake(t *testing.T) {
	h := serve(t, nil)
	h.server.MaxVersion, h.server.ClientAuth = tls.VersionTLS12, tls.RequireAnyClientCert
	config := h.config.Clone()
	config.MinVersion = tls.VersionTLS12
	if _, err := h.open(config); !errors.Is(err, ErrAuthMethod) {
		t.Fatal(err)
	}
}

// stopping is a connection whose reader is told to stop as an answer comes in.
type stopping struct {
	net.Conn
	stop atomic.Pointer[context.CancelFunc]
}

func (c *stopping) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if stop := c.stop.Load(); stop != nil {
		(*stop)()
	}
	return n, err
}

// Stopped as its answer comes, a command leaves a connection that still works, or none.
func TestHostile_StoppedAsTheAnswerComes(t *testing.T) {
	s := honest()
	s.answer = func(request int32, _ bson.Raw) []byte {
		return message(request, document(t, bson.D{{Key: "ok", Value: 1.0}}))
	}
	h := serve(t, s.talk(t))
	answered := 0
	for range 50 {
		between := &stopping{}
		c, err := Open(context.Background(), Config{Address: h.addr, User: "app", Database: "shop", TLS: h.config, Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			conn, err := (&net.Dialer{}).DialContext(ctx, network, address)
			between.Conn = conn
			return between, err
		}}, []byte(canary))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		between.stop.Store(&cancel)
		_, err = c.Do(ctx, bson.D{{Key: "ping", Value: 1}}, wide)
		between.stop.Store(nil)
		cancel()
		if err == nil {
			answered++
			if _, err := c.Do(context.Background(), bson.D{{Key: "ping", Value: 1}}, wide); err != nil {
				t.Fatal(err)
			}
		}
		c.Close()
	}
	if answered == 0 {
		t.Fatal("no answer came in time")
	}
}

// A target that says where the others are is still the only one spoken to.
func TestHostile_NoOtherMemberIsSpokenTo(t *testing.T) {
	other := serve(t, nil)
	s := honest()
	s.hello = bson.D{{Key: "setName", Value: "r"}, {Key: "hosts", Value: bson.A{other.addr}}, {Key: "primary", Value: other.addr}, {Key: "me", Value: other.addr}, {Key: "secondary", Value: true}, {Key: "isWritablePrimary", Value: false}, {Key: "ok", Value: 1.0}}
	var asked atomic.Value
	s.answer = func(request int32, command bson.Raw) []byte {
		asked.Store(command.String())
		return message(request, document(t, bson.D{{Key: "ok", Value: 0.0}, {Key: "code", Value: 10107}, {Key: "errmsg", Value: "not primary"}, {Key: "topologyVersion", Value: bson.D{}}}))
	}
	h := serve(t, s.talk(t))
	c, err := h.open(h.config)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var server *ServerError
	if _, err := c.Do(context.Background(), bson.D{{Key: "insert", Value: "o"}}, wide); !errors.As(err, &server) || server.Code != "10107" {
		t.Fatal(err)
	}
	if got := asked.Load().(string); !strings.Contains(got, "primaryPreferred") {
		t.Fatalf("a secondary would not read: %s", got)
	}
	time.Sleep(200 * time.Millisecond)
	if h.conns.Load() != 1 || other.conns.Load() != 0 {
		t.Fatalf("%d connections, %d to the other", h.conns.Load(), other.conns.Load())
	}
}

func raw(kind byte, name string, value ...byte) []byte {
	return append(append([]byte{kind}, append([]byte(name), 0)...), value...)
}

func rawDocument(elements ...[]byte) []byte {
	body := bytes.Join(elements, nil)
	return append(append(binary.LittleEndian.AppendUint32(nil, uint32(len(body)+5)), body...), 0)
}

func TestHostile_ABrokenAnswerEndsTheConnection(t *testing.T) {
	ok := raw(tDouble, "ok", 0, 0, 0, 0, 0, 0, 0xf0, 0x3f)
	nested := rawDocument()
	for range maxDepth + 2 {
		nested = rawDocument(raw(tDocument, "a", nested...))
	}
	long := rawDocument(raw(tDocument, "a", 0xff, 0, 0, 0, 0), ok)
	honestly := func(d []byte) func(int32) []byte { return func(r int32) []byte { return message(r, d) } }
	for name, answer := range map[string]func(int32) []byte{
		"another request": func(r int32) []byte { return message(r+1, rawDocument(ok)) },
		"no document":     func(r int32) []byte { return message(r, nil) },
		"more to come": func(r int32) []byte {
			m := message(r, rawDocument(ok))
			m[headerBytes] = 2
			return m
		},
		"another section": func(r int32) []byte {
			m := message(r, rawDocument(ok))
			m[headerBytes+4] = 1
			return m
		},
		"compressed": func(r int32) []byte {
			m := message(r, rawDocument(ok))
			binary.LittleEndian.PutUint32(m[12:], 2012)
			return m
		},
		"too long": func(r int32) []byte {
			m := message(r, rawDocument(ok))
			binary.LittleEndian.PutUint32(m, maxReplyBytes+1)
			return m
		},
		"a negative length": func(r int32) []byte {
			m := message(r, rawDocument(ok))
			binary.LittleEndian.PutUint32(m, 1<<31)
			return m
		},
		"something after":     func(r int32) []byte { return message(r, append(rawDocument(ok), 0)) },
		"no word of how":      honestly(rawDocument()),
		"too deep":            honestly(rawDocument(raw(tDocument, "a", nested...), ok)),
		"a document too long": honestly(long),
		"a child past it":     honestly(append(rawDocument(raw(tDocument, "a", 20, 0, 0, 0)), rawDocument(ok)...)),
		"an unknown type":     honestly(rawDocument(raw(0x20, "a"), ok)),
		"a boolean of two":    honestly(rawDocument(raw(tBoolean, "a", 2), ok)),
		"a text of nothing":   honestly(rawDocument(raw(tString, "a", 0, 0, 0, 0), ok)),
		"a text not ended":    honestly(rawDocument(raw(tString, "a", 2, 0, 0, 0, 'x', 'y'), ok)),
		"a text too long":     honestly(rawDocument(raw(tString, "a", 0xff, 0xff, 0xff, 0x7f, 'x', 0), ok)),
		"a negative binary":   honestly(rawDocument(raw(tBinary, "a", 0xff, 0xff, 0xff, 0xff, 0), ok)),
		"an old binary":       honestly(rawDocument(raw(tBinary, "a", 5, 0, 0, 0, 2, 9, 0, 0, 0, 1), ok)),
		"a scope of its own":  honestly(rawDocument(raw(tScopedCode, "a", append([]byte{99, 0, 0, 0, 2, 0, 0, 0, 'f', 0}, rawDocument()...)...), ok)),
		"two lists":           honestly(rawDocument(raw(tArray, "values", rawDocument()...), raw(tDocument, "cursor", rawDocument(raw(tArray, "firstBatch", rawDocument()...))...), ok)),
		"half of it":          func(r int32) []byte { return message(r, rawDocument(ok))[:20] },
	} {
		t.Run(name, func(t *testing.T) {
			c := opened(t, func(r int32, _ bson.Raw) []byte { return answer(r) })
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			defer cancel()
			r, err := c.Do(ctx, bson.D{{Key: "ping", Value: 1}}, wide)
			if !errors.Is(err, ErrConnectionLost) || !c.Broken() {
				t.Fatalf("%+v %v", r, err)
			}
			if _, err := c.Do(context.Background(), bson.D{{Key: "ping", Value: 1}}, wide); !errors.Is(err, ErrClosed) {
				t.Fatal(err)
			}
		})
	}
}

// Two answers to one command: the second is never taken for the answer to the next.
func TestHostile_AnAnswerNobodyAskedFor(t *testing.T) {
	c := opened(t, func(r int32, _ bson.Raw) []byte {
		ok := document(t, bson.D{{Key: "ok", Value: 1.0}})
		return append(message(r, ok), message(r+1, ok)...)
	})
	if _, err := c.Do(context.Background(), bson.D{{Key: "ping", Value: 1}}, wide); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Do(context.Background(), bson.D{{Key: "ping", Value: 1}}, wide); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}

func TestHostile_ALostAnswerIsAskedForOnce(t *testing.T) {
	var asked atomic.Int32
	s := honest()
	s.answer = func(int32, bson.Raw) []byte { asked.Add(1); return nil }
	h := serve(t, s.talk(t))
	c, err := h.open(h.config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Do(context.Background(), bson.D{{Key: "insert", Value: "o"}}, wide); !errors.Is(err, ErrConnectionLost) {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if asked.Load() != 1 || h.conns.Load() != 1 {
		t.Fatalf("asked %d times, on %d connections", asked.Load(), h.conns.Load())
	}
}

// A cursor that is not of the database of the account is not closed on the target's word: the
// connection is.
func TestHostile_TheNameOfACursorIsNotFollowed(t *testing.T) {
	var asked []string
	c := opened(t, func(r int32, command bson.Raw) []byte {
		asked = append(asked, command.String())
		return message(r, document(t, bson.D{{Key: "cursor", Value: bson.D{{Key: "firstBatch", Value: bson.A{}}, {Key: "id", Value: int64(5)}, {Key: "ns", Value: "other.o"}}}, {Key: "ok", Value: 1.0}}))
	})
	r, err := c.Do(context.Background(), bson.D{{Key: "find", Value: "o"}}, wide)
	if err != nil || !r.Truncated || !c.Broken() || len(asked) != 1 {
		t.Fatalf("%v %+v %v", err, r, asked)
	}
}

// Most of what a target sends is read and thrown away: it does not decide of the memory of the proxy.
func TestHostile_ALargeAnswerTakesLittleMemory(t *testing.T) {
	big := raw(tString, "a", append(binary.LittleEndian.AppendUint32(nil, 15<<20+1), append(bytes.Repeat([]byte("x"), 15<<20), 0)...)...)
	answer := rawDocument(raw(tDocument, "cursor", rawDocument(raw(tArray, "firstBatch", rawDocument(raw(tDocument, "0", rawDocument(big)...), raw(tDocument, "1", rawDocument(big)...), raw(tDocument, "2", rawDocument(big)...))...))...),
		raw(tDouble, "ok", 0, 0, 0, 0, 0, 0, 0xf0, 0x3f))
	c := opened(t, func(r int32, _ bson.Raw) []byte { return message(r, answer) })
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	r, err := c.Do(context.Background(), bson.D{{Key: "find", Value: "o"}}, wide)
	runtime.ReadMemStats(&after)
	if err != nil || len(r.Values) != 3 || !r.Values[0].Cut || len(r.Values[0].Text) != wide.CellBytes {
		t.Fatalf("%v", err)
	}
	// The server of the test holds one copy of the message.
	if took := int64(after.TotalAlloc-before.TotalAlloc) - int64(len(answer)); took > 4<<20 {
		t.Fatalf("%d bytes were taken for an answer of %d", took, len(answer))
	}
}

func TestParse_OneCommandOrNothing(t *testing.T) {
	for _, bad := range []string{``, ` `, `{}`, `[]`, `1`, `"find"`, `{"ping":1} {"dropDatabase":1}`, `{"ping":1};`, `{"ping":1}x`, `{ping:1}`, `db.o.find()`, `{"find":"a","find":"b"}`,
		`{"a":{"$oid":"zz"}}`, `{"ping":1,}`, `{"a":{"$numberInt":"99999999999"}}`, strings.Repeat(`{"a":`, 5000) + "1" + strings.Repeat("}", 5000), "{\"a\":\"\x01\"}"} {
		if command, err := Parse(bad); !errors.Is(err, ErrStatement) {
			t.Errorf("%.60s was read as %v", bad, command)
		}
	}
	command, err := Parse(" {\n \"find\" : \"o\", \"filter\": {\"_id\": {\"$numberLong\": \"5\"}, \"a\": 1.0, \"$or\": [{}]} }\n")
	if err != nil || len(command) != 2 || command[0].Key != "find" {
		t.Fatalf("%v %v", command, err)
	}
	if filter := command[1].Value.(bson.D); filter[0].Value != int64(5) || filter[1].Value != 1.0 {
		t.Fatalf("%#v", filter)
	}
}

// Whatever the target answers, the reader ends, within its bounds; and what it writes whole is read
// again as a document.
func FuzzReply(f *testing.F) {
	f.Add(rawDocument(raw(tDouble, "ok", 0, 0, 0, 0, 0, 0, 0xf0, 0x3f)))
	f.Add(document(f, bson.D{{Key: "cursor", Value: bson.D{{Key: "firstBatch", Value: bson.A{bson.D{{Key: "a", Value: int64(1)}, {Key: "b", Value: bson.A{"x", bson.Regex{Pattern: "a", Options: "i"}}}}}}, {Key: "id", Value: int64(0)}, {Key: "ns", Value: "shop.o"}}}, {Key: "ok", Value: 1.0}}))
	f.Add(document(f, bson.D{{Key: "writeErrors", Value: bson.A{bson.D{{Key: "code", Value: 1}, {Key: "errmsg", Value: "x"}}}}, {Key: "n", Value: 1}, {Key: "c", Value: bson.CodeWithScope{Code: "f", Scope: bson.D{}}}, {Key: "ok", Value: 1}}))
	f.Fuzz(func(t *testing.T, body []byte) {
		limits := Limits{Rows: 5, Bytes: 4096, CellBytes: 1024}
		r, err := newReader(bytes.NewReader(message(3, body))).reply(3, limits)
		if err != nil {
			return
		}
		total := 0
		for _, v := range append(r.Values, r.Whole) {
			if total += len(v.Text); len(v.Text) > limits.CellBytes {
				t.Fatalf("%d bytes", len(v.Text))
			}
		}
		if len(r.Values) > limits.Rows || total > limits.Bytes+limits.CellBytes {
			t.Fatalf("%d values, %d bytes", len(r.Values), total)
		}
		var d bson.D
		if !r.Whole.Cut && !strings.Contains(r.Whole.Text, `"$`) {
			if err := bson.UnmarshalExtJSON([]byte(r.Whole.Text), false, &d); err != nil && !strings.Contains(err.Error(), "deep") {
				t.Fatalf("%s: %v", r.Whole.Text, err)
			}
		}
	})
}
