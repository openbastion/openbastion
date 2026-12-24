package rdp

// ADR-0071, the Windows validation: no connection of the isolation suite closes in the middle of the
// user's logon. A first logon on a fresh Windows Server 2019 clone starts 0.9 to 2.4 s after the
// connection (CI of 24 December 2026, read in Windows' own LocalSessionManager log), and a connection
// that leaves while it runs lets Windows hold the session for about 31 s: every connection in that
// window lands in a temporary session that shows "Remote Desktop Services is currently busy" (CI of
// 16 December 2026). The short isolations therefore wait, as a person would, for Windows to notify
// the logon (Save Session Info, LogonNotified) before they send their input and close.

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

// windowsLogonLimit bounds the wait for a logon: measured, the first logon of a clone completes in
// about 1 s after Windows begins it, and a reconnection is notified at once.
const windowsLogonLimit = 2 * time.Minute

// awaitLogon reads the stream with the codec's own reader until Windows notifies the user's logon.
// A stream that ends, a read that fails, or no notification within limit is an error. The limit is
// the context's deadline, which ReadBitmapUpdate keeps when it is the nearer one: its own timeout
// reads zero as its default, so a spent limit must never reach it as a timeout.
func awaitLogon(s *CredSSPClientSession, limit time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	for !s.LogonNotified() {
		if _, err := s.ReadBitmapUpdate(ctx, limit); err != nil && !s.LogonNotified() {
			if ctx.Err() != nil {
				return fmt.Errorf("Windows did not notify the logon within %s", limit)
			}
			return fmt.Errorf("the stream ended before Windows notified the logon: %w", err)
		}
	}
	return nil
}

// logonWaitSession is a finalized session whose server writes stream, then holds the connection
// open (hold) or closes it.
func logonWaitSession(t *testing.T, stream []byte, hold bool) *CredSSPClientSession {
	t.Helper()
	certificate, roots, _ := rdpTestCertificate(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer conn.Close()
		tlsConn := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12})
		defer tlsConn.Close()
		if tlsConn.Handshake() != nil || writeFull(tlsConn, stream) != nil || !hold {
			return
		}
		var one [1]byte
		_, _ = tlsConn.Read(one[:])
	}()
	conn, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	tlsConn := tls.Client(conn, &tls.Config{RootCAs: roots, ServerName: "rdp.test", MinVersion: tls.VersionTLS12})
	if err := tlsConn.Handshake(); err != nil {
		t.Fatal(err)
	}
	session := &CredSSPClientSession{
		transport: &Transport{Conn: tlsConn}, connectionFinalized: true, capabilitiesExchanged: true,
		mcsResponse:        MCSConnectResponse{IOChannelID: mcsGlobalChannelID},
		serverCapabilities: RDPServerCapabilities{ShareID: 0x000103ea, DesktopWidth: 8, DesktopHeight: 8, PreferredBitsPerPixel: 32},
	}
	t.Cleanup(session.Close)
	return session
}

func TestAwaitLogon(t *testing.T) {
	screen := mcsTestBitmapUpdatePacket(0x000103ea, mcsTestBitmapRectangle(1, 2, 1, 1, 32, 0, []byte{0, 0, 0xff, 0}))
	logon := mcsTestSaveSessionInfoPacket(0)
	stream := func(packets ...[]byte) []byte { return bytes.Join(packets, nil) }
	for _, c := range []struct {
		name   string
		stream []byte
		hold   bool
		limit  time.Duration
		fails  bool
	}{
		// The logon screen is drawn first, then Windows notifies the logon, then the desktop.
		{"notified after two screens", stream(screen, screen, logon, screen), true, 5 * time.Second, false},
		{"extended logon information is no logon", stream(screen, mcsTestSaveSessionInfoPacket(3), screen), true, 300 * time.Millisecond, true},
		{"the logon screen only, never notified", stream(screen, screen), true, 300 * time.Millisecond, true},
		{"the stream ends before the notification", stream(screen), false, 5 * time.Second, true},
		// ReadBitmapUpdate takes a zero timeout for its default one: a spent limit must not reach it.
		{"no time left, a silent server", nil, true, 0, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			session := logonWaitSession(t, c.stream, c.hold)
			result := make(chan error, 1)
			go func() { result <- awaitLogon(session, c.limit) }()
			var err error
			select {
			case err = <-result:
			case <-time.After(c.limit + 3*time.Second):
				t.Fatalf("awaitLogon did not return within its limit (%s)", c.limit)
			}
			switch {
			case !c.fails && err != nil:
				t.Fatalf("awaitLogon: %v", err)
			case !c.fails && !session.LogonNotified():
				t.Fatal("awaitLogon returned before Windows notified the logon")
			case c.fails && err == nil:
				t.Fatal("awaitLogon returned no error, and Windows never notified the logon")
			case c.fails && !strings.Contains(err.Error(), "logon"):
				t.Fatalf("awaitLogon: %v, want an error that names the logon", err)
			}
		})
	}
}

// A session Windows already said was logged on is not read again.
func TestAwaitLogonReturnsAtOnceWhenAlreadyNotified(t *testing.T) {
	session := logonWaitSession(t, nil, true)
	session.mu.Lock()
	session.logonNotified = true
	session.mu.Unlock()
	start := time.Now()
	if err := awaitLogon(session, time.Minute); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("awaitLogon read a stream already notified for %s", elapsed)
	}
}
