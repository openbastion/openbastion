package agentlink

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/mtls/pki"
)

func TestMessages(t *testing.T) {
	var buf bytes.Buffer
	sent := Message{Type: TypeOpen, Tunnel: "t", Host: "db.site.example", Port: 22}
	if err := Write(&buf, sent); err != nil {
		t.Fatal(err)
	}
	buf.WriteString("SSH-2.0-") // the target speaks right behind the message
	got, err := Read(&buf)
	if err != nil || got != sent || buf.String() != "SSH-2.0-" {
		t.Fatalf("read %+v, %v, left %q", got, err, buf.String())
	}
	for name, raw := range map[string]string{"empty": "\x00\x00", "too long": "\x10\x01" + strings.Repeat("a", 5000), "not JSON": "\x00\x02{]", "no type": "\x00\x02{}"} {
		if _, err := Read(strings.NewReader(raw)); !errors.Is(err, ErrMessage) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := Read(strings.NewReader("\x00\x10{")); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("cut short: %v", err)
	}
	if err := Write(&buf, Message{Type: TypeHello, Run: strings.Repeat("a", MaxMessage)}); !errors.Is(err, ErrMessage) {
		t.Errorf("a message too long was sent: %v", err)
	}
}

func FuzzRead(f *testing.F) {
	f.Add([]byte("\x00\x0f{\"type\":\"ping\"}"))
	f.Add([]byte("\xff\xff"))
	f.Fuzz(func(t *testing.T, raw []byte) {
		if m, err := Read(bytes.NewReader(raw)); err == nil && m.Type == "" {
			t.Fatal("a message without a type")
		}
	})
}

func TestNames(t *testing.T) {
	for name, want := range map[string]bool{"paris": true, "dc-2": true, "a": true, strings.Repeat("a", 63): true,
		"": false, "Paris": false, "-a": false, "a-": false, "a.b": false, "a/b": false, "a\n": false, strings.Repeat("a", 64): false} {
		if ValidName(name) != want {
			t.Errorf("%q: %t", name, !want)
		}
	}
	if got := Printable("1.0\x1b[31m\nérouge", 6); got != "1.0[31" {
		t.Errorf("printable: %q", got)
	}
}

// installation is an authority, and the identity of a service of it.
func installation(t *testing.T, service string) (*mtls.Credentials, *x509.CertPool) {
	t.Helper()
	dir := t.TempDir()
	ca, err := pki.InitDir(dir, "openbastion.test", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pki.IssueToDir(ca, dir, service, pki.IssueOptions{TTL: time.Hour}); err != nil {
		t.Fatal(err)
	}
	c, err := mtls.NewCredentials(mtls.Settings{CertFile: pki.CertFile(dir, service), KeyFile: pki.KeyFile(dir, service), CAFile: pki.CAFile(dir), TrustDomain: "openbastion.test"})
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(ca.CertPEM())
	return c, pool
}

func agentKey(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := SelfSigned(key)
	if err != nil {
		t.Fatal(err)
	}
	cert.Leaf, _ = x509.ParseCertificate(cert.Certificate[0])
	return cert
}

// handshake connects client to server, and gives what each side came to.
func handshake(t *testing.T, server, client *tls.Config) (serverErr, clientErr error, resumed bool) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	done := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			done <- err
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		s := tls.Server(conn, server)
		if err = s.Handshake(); err == nil {
			resumed = s.ConnectionState().DidResume
			_, err = s.Write([]byte("k"))
		}
		done <- err
	}()
	conn, clientErr := tls.Dial("tcp", ln.Addr().String(), client)
	if clientErr == nil {
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		_, clientErr = io.ReadFull(conn, make([]byte, 1)) // a server refuses a key after its own part
		_ = conn.Close()
	}
	return <-done, clientErr, resumed
}

func TestPublicPort_OnlyARegisteredKeyOpensALink(t *testing.T) {
	own, authority := installation(t, mtls.AgentControl)
	known, stranger := agentKey(t), agentKey(t)
	var revoked atomic.Bool
	server := ServerTLS(own, func(key string) bool { return key == KeyOf(known.Leaf) && !revoked.Load() })
	cache := tls.NewLRUClientSessionCache(4)
	link := func(cert tls.Certificate) *tls.Config {
		c := ClientTLS(LinkProtocol, cert, authority, "openbastion.test")
		c.SessionTicketsDisabled, c.ClientSessionCache = false, cache // an agent that would resume if it could
		return c
	}
	for i := 0; i < 2; i++ {
		if s, c, resumed := handshake(t, server, link(known)); s != nil || c != nil || resumed {
			t.Fatalf("a registered agent, connection %d: server %v, client %v, resumed %t", i, s, c, resumed)
		}
	}
	if s, c, _ := handshake(t, server, link(stranger)); s == nil || c == nil {
		t.Error("a key nobody registered opened a link")
	}
	if s, c, _ := handshake(t, server, ClientTLS(EnrollProtocol, stranger, authority, "openbastion.test")); s != nil || c != nil {
		t.Errorf("an enrolment: server %v, client %v", s, c)
	}
	for name, change := range map[string]func(*tls.Config){
		"no key":         func(c *tls.Config) { c.Certificates = nil },
		"no protocol":    func(c *tls.Config) { c.NextProtos, c.VerifyConnection = nil, nil },
		"HTTP":           func(c *tls.Config) { c.NextProtos, c.VerifyConnection = []string{"http/1.1"}, nil },
		"an earlier TLS": func(c *tls.Config) { c.MinVersion, c.MaxVersion = tls.VersionTLS12, tls.VersionTLS12 },
	} {
		c := link(known)
		change(c)
		if s, _, _ := handshake(t, server, c); s == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	revoked.Store(true)
	if s, c, _ := handshake(t, server, link(known)); s == nil || c == nil {
		t.Error("a revoked key opened a link, after two that it had opened")
	}
}

func TestAgent_AcceptsAgentControlOfItsInstallationOnly(t *testing.T) {
	own, authority := installation(t, mtls.AgentControl)
	_, otherAuthority := installation(t, mtls.AgentControl)
	key := agentKey(t)
	all := func(string) bool { return true }
	if s, c, _ := handshake(t, ServerTLS(own, all), ClientTLS(LinkProtocol, key, otherAuthority, "openbastion.test")); s == nil || c == nil {
		t.Error("the Agent Control of another installation was accepted")
	}
	if _, c, _ := handshake(t, ServerTLS(own, all), ClientTLS(LinkProtocol, key, authority, "elsewhere.test")); c == nil {
		t.Error("another trust domain was accepted")
	}
	internal := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{*own.ClientCertificate()}}
	if _, c, _ := handshake(t, internal, ClientTLS(LinkProtocol, key, authority, "openbastion.test")); !errors.Is(c, errNotControl) {
		t.Errorf("a port of Agent Control that is not the agents': %v", c)
	}
	proxy, proxyAuthority := installation(t, mtls.SSHProxy) // a compromised service of the same installation
	if _, c, _ := handshake(t, ServerTLS(proxy, all), ClientTLS(LinkProtocol, key, proxyAuthority, "openbastion.test")); !errors.Is(c, errNotControl) {
		t.Errorf("another service of the installation: %v", c)
	}
}

// The two kinds of agent share this code and nothing else (ADR-0251): one's port takes the other for a
// stranger, and the other way round.
func TestPorts_AnAgentOfOneKindOpensNothingAtTheOther(t *testing.T) {
	control, controlAuthority := installation(t, mtls.AgentControl)
	telemetry, telemetryAuthority := installation(t, mtls.HostTelemetry)
	key := agentKey(t)
	all := func(string) bool { return true }
	for _, protocol := range []string{Telemetry.Link, Telemetry.Enroll} {
		if s, c, _ := handshake(t, Telemetry.ServerTLS(telemetry, all), Telemetry.ClientTLS(protocol, key, telemetryAuthority, "openbastion.test")); s != nil || c != nil {
			t.Fatalf("%s: server %v, client %v", protocol, s, c)
		}
	}
	if s, _, _ := handshake(t, Telemetry.ServerTLS(telemetry, all), Control.ClientTLS(LinkProtocol, key, telemetryAuthority, "openbastion.test")); s == nil {
		t.Error("the agent of a site opened the port of the Security Agents")
	}
	// Agent Control, compromised, answers with the protocol of the other: its identity remains its own.
	masked := Port{mtls.AgentControl, Telemetry.Link, Telemetry.Enroll}
	if _, c, _ := handshake(t, masked.ServerTLS(control, all), Telemetry.ClientTLS(Telemetry.Link, key, controlAuthority, "openbastion.test")); !errors.Is(c, errNotControl) {
		t.Errorf("a Security Agent took Agent Control for Host Telemetry: %v", c)
	}
}

// pair is a TCP connection: its ends can be closed one way.
func pair(t *testing.T) (net.Conn, net.Conn) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	a, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	b, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close(); b.Close() })
	return a, b
}

func TestRelay(t *testing.T) {
	proxy, a := pair(t)
	b, target := pair(t)
	type moved struct{ to, from int64 }
	done := make(chan moved, 1)
	go func() {
		to, from := relay(a, b, 200*time.Millisecond)
		done <- moved{to, from}
	}()
	// The proxy finishes sending; the target answers after that, whole.
	big := bytes.Repeat([]byte("x"), 1<<20)
	go func() {
		_, _ = proxy.Write([]byte("question"))
		_ = proxy.(*net.TCPConn).CloseWrite()
	}()
	question, err := io.ReadAll(target)
	if err != nil || string(question) != "question" {
		t.Fatalf("the target read %q, %v", question, err)
	}
	go func() { _, _ = target.Write(big); _ = target.Close() }()
	answer, err := io.ReadAll(proxy)
	if err != nil || !bytes.Equal(answer, big) {
		t.Fatalf("the proxy read %d bytes, %v", len(answer), err)
	}
	if got := <-done; got != (moved{8, 1 << 20}) {
		t.Errorf("counted %+v", got)
	}

	// One end finished, the other still sending, a little at a time: the silence is what is counted.
	slow, c := pair(t)
	d, talker := pair(t)
	go func() { to, from := relay(c, d, 200*time.Millisecond); done <- moved{to, from} }()
	_ = slow.(*net.TCPConn).CloseWrite()
	go func() {
		for range 10 {
			_, _ = talker.Write([]byte("."))
			time.Sleep(60 * time.Millisecond)
		}
		_ = talker.Close()
	}()
	if answer, _ := io.ReadAll(slow); len(answer) != 10 {
		t.Errorf("a slow answer was cut after %d bytes of 10", len(answer))
	}
	<-done

	// One end gone for good, the other silent: the tunnel does not stay.
	proxy, a = pair(t)
	b, _ = pair(t)
	go func() { relay(a, b, 200*time.Millisecond); done <- moved{} }()
	_ = proxy.(*net.TCPConn).CloseWrite()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a tunnel with one end finished and the other silent never ends")
	}
}

func TestDialer(t *testing.T) {
	var answer func(w http.ResponseWriter, r *http.Request)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { answer(w, r) }))
	defer srv.Close()
	t.Setenv("INTERNAL_TLS", "disabled")
	rt, err := mtls.Setup(mtls.SSHProxy)
	if err != nil {
		t.Fatal(err)
	}
	d := &Dialer{Runtime: rt, Address: srv.URL, Timeout: 500 * time.Millisecond}
	asked := TunnelRequest{Site: "paris", Address: "10.0.0.1:22", SessionID: "s"}

	answer = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != TunnelPath || r.Header.Get("Upgrade") != UpgradeProtocol {
			t.Errorf("asked %s %v", r.URL.Path, r.Header)
		}
		_, _ = io.ReadAll(r.Body)
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		// The banner of the target in the same packet as the answer: none of it is lost.
		_, _ = conn.Write([]byte("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: " + UpgradeProtocol + "\r\n\r\nSSH-2.0-x"))
		_, _ = io.Copy(conn, conn)
	}
	conn, err := d.Dial(context.Background(), asked)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(700 * time.Millisecond) // past the timeout of the opening, which is not the tunnel's
	_, _ = conn.Write([]byte("echo"))
	_ = conn.(interface{ CloseWrite() error }).CloseWrite()
	if got, err := io.ReadAll(conn); err != nil || string(got) != "SSH-2.0-xecho" {
		t.Errorf("read %q, %v", got, err)
	}
	_ = conn.Close()

	for name, tc := range map[string]struct {
		status int
		body   string
		want   *TunnelError
	}{
		"refused":           {403, `{"code":"target_refused","category":"loopback"}`, &TunnelError{Code: CodeTargetRefused, Category: "loopback"}},
		"not Agent Control": {404, "404 page not found", nil},
		"another protocol":  {200, `{}`, nil},
	} {
		answer = func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = io.WriteString(w, tc.body)
		}
		_, err := d.Dial(context.Background(), asked)
		var said *TunnelError
		if err == nil || errors.As(err, &said) != (tc.want != nil) || tc.want != nil && *said != *tc.want {
			t.Errorf("%s: %v", name, err)
		}
	}
	release := make(chan struct{})
	answer = func(http.ResponseWriter, *http.Request) { <-release }
	start := time.Now()
	if _, err := d.Dial(context.Background(), asked); err == nil || time.Since(start) > 3*time.Second {
		t.Errorf("Agent Control that says nothing: %v after %s", err, time.Since(start))
	}
	close(release)
}
