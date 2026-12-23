package interfaces

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/infrastructure"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/sshcodec"
	"golang.org/x/crypto/ssh"
)

type refusal struct {
	actorID, sessionID string
	details            map[string]string
}

type refusalAudit struct {
	mu   sync.Mutex
	got  []refusal
	down bool
}

func (a *refusalAudit) AuditTargetRefused(_ context.Context, actorID, sessionID string, details map[string]string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.got = append(a.got, refusal{actorID, sessionID, details})
	if a.down {
		return errors.New("audit unreachable")
	}
	return nil
}

type silentSFTPAudit struct {
	sshcodec.BrowserSFTPTransferAuditor
}

// witnessTarget counts the connections a target on the loopback receives.
func witnessTarget(t *testing.T) (port string, got *atomic.Int32) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	got = &atomic.Int32{}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			got.Add(1)
			_ = c.Close()
		}
	}()
	_, port, _ = net.SplitHostPort(ln.Addr().String())
	return port, got
}

// Each way into a target refuses a refused address: nothing reaches it, the operator is told no
// address, the refusal is audited — and stands when the audit is down (ADR-0222).
func TestEveryWayToATargetRefusesARefusedAddress(t *testing.T) {
	for _, way := range []string{"shell", "terminal", "sftp"} {
		for _, host := range []string{"127.0.0.1", "localhost", "::ffff:127.0.0.1"} {
			for _, down := range []bool{false, true} {
				t.Run(way+" "+host+map[bool]string{true: " audit down"}[down], func(t *testing.T) {
					port, reached := witnessTarget(t)
					audit := &refusalAudit{down: down}
					server, open := targetTestServer(t, audit)
					told := open(t, way, &infrastructure.PendingSession{SessionID: "s-1", ActorID: "alice", AccountID: "acc-1",
						TargetHost: net.JoinHostPort(host, port), TargetUser: "root", ExpiresAt: time.Now().Add(time.Minute),
						BrowserSFTPDownloadEnabled: true})
					_ = server
					want := "target unavailable"
					if way == "shell" {
						want = "target_unreachable"
					}
					if !strings.Contains(told, want) || strings.Contains(told, "127.0.0.1") || strings.Contains(told, port) || strings.Contains(told, "refused") {
						t.Errorf("the operator is told %q", told)
					}
					audit.mu.Lock()
					defer audit.mu.Unlock()
					if len(audit.got) != 1 {
						t.Fatalf("%d refusals audited, want 1", len(audit.got))
					}
					got := audit.got[0]
					if got.actorID != "alice" || got.sessionID != "s-1" || got.details["account_id"] != "acc-1" || got.details["category"] != "loopback" ||
						(got.details["address"] != "127.0.0.1" && got.details["address"] != "::1") || got.details["protocol"] != "ssh" {
						t.Errorf("audited %+v", got)
					}
					time.Sleep(20 * time.Millisecond)
					if n := reached.Load(); n != 0 {
						t.Errorf("the refused target received %d connection(s)", n)
					}
				})
			}
		}
	}
}

// A closed port and a refused address read the same to the operator; a closed port is no refusal.
func TestAClosedPortIsToldAsARefusedAddressIs_AndIsNotAuditedAsOne(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := ln.Addr().String()
	_ = ln.Close()
	pending := func() *infrastructure.PendingSession {
		return &infrastructure.PendingSession{SessionID: "s-1", ActorID: "alice", TargetHost: address, ExpiresAt: time.Now().Add(time.Minute)}
	}
	strict := &refusalAudit{}
	_, open := targetTestServer(t, strict)
	refused := open(t, "shell", pending())

	audit := &refusalAudit{}
	server, open := targetTestServer(t, audit)
	policy, err := targetdial.ParsePolicy("127.0.0.0/8", "")
	if err != nil {
		t.Fatal(err)
	}
	server.Targets = &targetdial.Dialer{Policy: policy}
	if closed := open(t, "shell", pending()); closed != refused || closed == "" {
		t.Errorf("closed port %q, refused address %q", closed, refused)
	}
	if len(audit.got) != 0 || len(strict.got) != 1 {
		t.Errorf("audited: closed port %v, refused address %v", audit.got, strict.got)
	}
}

// targetTestServer is a proxy and a way to open a session on it, which returns what the operator
// is told.
func targetTestServer(t *testing.T, audit *refusalAudit) (*SSHServer, func(t *testing.T, way string, pending *infrastructure.PendingSession) string) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	store := infrastructure.NewPendingSessions()
	listener := proxycore.NewListener(nil, proxycore.NewTerminator(terminalTestAudit{}))
	listener.Recording = proxycore.RecordingConfig{Policy: proxycore.RecordingBestEffort}
	server := &SSHServer{HostSigner: signer, Pending: store, Listener: listener, TargetAudit: audit,
		WebTerminalMaxBytesPerSecond: 1 << 20, WebSFTPEnabled: true, WebSFTPMaxBytesPerSecond: 1 << 20, SFTPTransferAudit: silentSFTPAudit{}}
	return server, func(t *testing.T, way string, pending *infrastructure.PendingSession) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if way == "shell" {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			go func() { _ = server.Serve(ctx, ln) }()
			client, err := ssh.Dial("tcp", ln.Addr().String(), &ssh.ClientConfig{User: "operator", Auth: []ssh.AuthMethod{ssh.Password(store.Register(pending))},
				HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 5 * time.Second})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			session, err := client.NewSession()
			if err != nil {
				t.Fatal(err)
			}
			out, err := session.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := session.Shell(); err != nil {
				t.Fatal(err)
			}
			text, _ := io.ReadAll(out)
			return string(text)
		}
		web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ws, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			if way == "sftp" {
				server.serveWebSFTP(ctx, ws, pending)
			} else {
				server.serveWebTerminal(ctx, ws, pending)
			}
		}))
		defer web.Close()
		ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(web.URL, "http"), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer ws.CloseNow()
		_, _, err = ws.Read(ctx)
		var closed websocket.CloseError
		if !errors.As(err, &closed) {
			t.Fatalf("read: %v, want a close", err)
		}
		return closed.Reason
	}
}

// Without a dialer of its own a tunnel goes through the guard too: the resolver answers an allowed
// address and the connection is still judged.
func TestTheTunnelsOwnDialerIsTheGuard(t *testing.T) {
	policy, err := targetdial.ParsePolicy("127.0.0.0/8", "10.9.0.0/16")
	if err != nil {
		t.Fatal(err)
	}
	server := &SSHServer{Targets: &targetdial.Dialer{Policy: policy}}
	for ip, allowed := range map[string]bool{"127.0.0.1": false, "10.9.0.1": false, "10.8.0.1": true} {
		if got := server.allowsTunnelIP(net.ParseIP(ip)); got != allowed {
			t.Errorf("%s allowed=%v", ip, got)
		}
	}
	if server.allowsTunnelIP(nil) {
		t.Error("no address is allowed")
	}
}
