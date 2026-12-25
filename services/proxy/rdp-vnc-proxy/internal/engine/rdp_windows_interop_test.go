package engine

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/rdp"
	"github.com/openbastion/openbastion/pkg/screenstream"
)

// A real Windows (ADR-0071, "reste à valider"): Windows Server 2022 run by dockur/windows in CI
// (test/integration/testdata/rdp/windows, .github/workflows/windows-rdp.yml), or any Windows the
// variables name. The certificate the target presents is the one the test issued: the pin and the
// roots are known before the target starts, nothing is learnt from it.
//
//	set -a; . "$DIR/test.env"; set +a; make test-rdp-windows
//
// What this cannot see on its own — pixel fidelity — it leaves in RDP_WINDOWS_DUMP for a person.
type rdpWindowsTarget struct {
	address, user, password, pin, name string
	roots                              *x509.CertPool
}

var (
	rdpWindowsOnce  sync.Once
	rdpWindowsReady error
)

// notepadPoint is where a click gives Notepad the keyboard: in its window, right of the Start
// menu. At the screen's centre, a Start menu left open (Ctrl+Esc opens it, Esc did not always close
// it) took the click, and the keys after it went to its search (CI of PR #157, 32 bpp, captures
// extended-1b and extended-3). A click outside the menu closes it.
func notepadPoint(width, height uint32) (uint16, uint16) {
	return notepadX(int(width)), uint16(height / 2)
}

func notepadX(width int) uint16 { return uint16(width * 3 / 4) }

func windowsTarget(t *testing.T) rdpWindowsTarget {
	t.Helper()
	if os.Getenv("RDP_WINDOWS") == "" {
		t.Skip("RDP_WINDOWS not set: this test needs a Windows target (test/integration/testdata/rdp/windows)")
	}
	// If this test fails, the virtual machine's state at that moment (guest_state_test.go).
	captureGuestStateOnFailure(t)
	target := rdpWindowsTarget{address: os.Getenv("RDP_WINDOWS_ADDRESS"), user: os.Getenv("RDP_WINDOWS_USER"),
		password: windowsCredentialForTest(t), pin: os.Getenv("RDP_WINDOWS_PIN"), name: os.Getenv("RDP_WINDOWS_SERVER_NAME")}
	raw, err := os.ReadFile(os.Getenv("RDP_WINDOWS_CA_FILE"))
	if err != nil {
		t.Fatalf("RDP_WINDOWS_CA_FILE: %v", err)
	}
	target.roots = x509.NewCertPool()
	if !target.roots.AppendCertsFromPEM(raw) || target.address == "" || target.user == "" || target.password == "" || target.pin == "" || target.name == "" {
		t.Fatal("RDP_WINDOWS_ADDRESS, _USER, _PASSWORD, _PIN, _SERVER_NAME and _CA_FILE are all needed")
	}
	// The installation is over when the target presents the pinned certificate: install.bat puts it
	// there at its very end. Waited for once, for every test of the run.
	rdpWindowsOnce.Do(func() {
		wait := 90 * time.Minute
		if v, err := time.ParseDuration(os.Getenv("RDP_WINDOWS_WAIT")); err == nil {
			wait = v
		}
		deadline, last := time.Now().Add(wait), time.Time{}
		// Between two probes, what the installation does: the phase in the log every minute, and the
		// end of the wait as soon as the container stopped or nothing moved for the stall's length
		// (windows_wait_test.go) — instead of waiting out the whole budget for a dead machine.
		container, storage, shared, stall := windowsWatchConfig()
		watch := installWatch{stall: stall}
		readiness := readyWatch{grace: windowsReadyGrace()}
		for {
			transport, err := rdp.DialHybrid(context.Background(), rdp.TransportConfig{Dial: plainDial, Address: target.address, TLSFingerprint: target.pin,
				TLSRoots: target.roots, TLSServerName: target.name, DialTimeout: 10 * time.Second})
			// Ready once it presents the pinned certificate and, where the share is known, once
			// rdp-setup.ps1 has said its restart of Remote Desktop Services is over: the certificate
			// takes effect before that restart, which then cut the first tests (CI of #144, #155, #157).
			readyFile := ""
			if shared := os.Getenv("RDP_WINDOWS_SHARED"); shared != "" {
				readyFile = filepath.Join(shared, "rdp-ready.txt")
			}
			_, readyErr := os.Stat(readyFile)
			presented := err == nil
			if presented {
				_ = transport.Close()
			}
			if err == nil && (readyFile == "" || readyErr == nil) {
				t.Logf("the target presents the pinned certificate, its restart over")
				if delay := windowsCloneSessionSettleDelay(); delay > 0 {
					t.Logf("the clone is ready; waiting %v for the startup logoff to settle before the first RDP session", delay)
					time.Sleep(delay)
				}
				return
			}
			if err == nil {
				err = fmt.Errorf("the pinned certificate is presented, but %s is not there yet", readyFile)
			}
			if time.Now().After(deadline) {
				rdpWindowsReady = err
				return
			}
			now, signals := time.Now(), readInstallSignals(container, storage, shared)
			if unready := readiness.observe(now, presented, false); unready != nil {
				rdpWindowsReady = fmt.Errorf("%w; %s", unready, signals.phase(now))
				return
			}
			if stopped := watch.observe(now, signals); stopped != nil {
				rdpWindowsReady = fmt.Errorf("%w; RDP: %v", stopped, err)
				return
			}
			if time.Since(last) > time.Minute {
				t.Logf("waiting for the target (%v): %v; %s", time.Until(deadline).Round(time.Minute), err, signals.phase(now))
				last = time.Now()
			}
			time.Sleep(10 * time.Second)
		}
	})
	if rdpWindowsReady != nil {
		t.Fatalf("the target was never ready: %v", rdpWindowsReady)
	}
	return target
}

func (w rdpWindowsTarget) authenticate(ctx context.Context, pin, password string) (*rdp.CredSSPClientSession, error) {
	transport, err := rdp.DialHybrid(ctx, rdp.TransportConfig{Dial: plainDial,
		Address: w.address, TLSFingerprint: pin, TLSRoots: w.roots, TLSServerName: w.name, DialTimeout: 10 * time.Second,
	})
	if err != nil {
		return nil, err
	}
	session, err := transport.EstablishCredSSP(ctx, rdp.CredSSPClientConfig{
		Version: 6, Username: w.user, Password: []byte(password), Timeout: 15 * time.Second,
	})
	if err != nil {
		_ = transport.Close()
		return nil, err
	}
	return session, nil
}

func TestRDPWindows_CredSSP(t *testing.T) {
	target := windowsTarget(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	t.Run("Windows accepts the proof, NLA on, and this client the server's", func(t *testing.T) {
		session, err := target.authenticate(ctx, target.pin, target.password)
		if err != nil {
			// What ADR-0071 asks: does Windows want request-mic, or count the sequences otherwise?
			t.Fatalf("CredSSP with Windows: %v", err)
		}
		session.Close()
	})
	t.Run("a wrong password is refused by Windows authentication", func(t *testing.T) {
		session, err := target.authenticate(ctx, target.pin, target.password+"-not")
		if err == nil {
			session.Close()
			t.Fatal("Windows accepted a wrong password")
		}
		// A protocol/binding failure is not evidence that Windows rejected the credentials.
		// Windows reports STATUS_LOGON_FAILURE or STATUS_WRONG_PASSWORD in TSRequest.errorCode.
		if !strings.Contains(err.Error(), "NTSTATUS 0xC000006D") &&
			!strings.Contains(err.Error(), "NTSTATUS 0xC000006A") {
			t.Fatalf("Windows did not return an authentication refusal status: %v", err)
		}
		// Told apart from every other failure: the operator reads target_auth_failed (ADR-0071 §12).
		if !errors.Is(err, rdp.ErrTargetCredentialsRefused) {
			t.Fatalf("a refusal of the credentials not taken for one: %v", err)
		}
		t.Logf("Windows refused the credentials: %v", err)
	})
	t.Run("an impostor's pin stops before any CredSSP byte", func(t *testing.T) {
		if _, err := target.authenticate(ctx, strings.Repeat("0", 64), target.password); !errors.Is(err, rdp.ErrTLSVerification) {
			t.Fatalf("%v, want ErrTLSVerification", err)
		}
	})
}

func TestRDPWindows_Screen(t *testing.T) {
	target := windowsTarget(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cred, err := proxycore.NewCredentialFetcher(testMetadataVault{fetched: proxycore.Fetched{
		Type: "password", Material: []byte(target.password), TargetHost: target.address,
		TargetUser: target.user, TLSCertificateSHA256: target.pin, TargetDomain: target.name,
	}}, "rdp-vnc-proxy").Fetch(ctx, "one-use")
	if err != nil {
		t.Fatal(err)
	}
	codec := &RDPCodec{Dial: plainDial, TLSRoots: target.roots, DialTimeout: 15 * time.Second}
	session, err := codec.Open(ctx, cred)
	if err != nil {
		var failure *proxycore.ScreenFailure
		if errors.As(err, &failure) {
			t.Fatalf("opening the screen of Windows: %v: %v", err, failure.Err)
		}
		t.Fatalf("opening the screen of Windows: %v", err)
	}
	defer session.Close()
	frames := 0
	next := func(limit time.Duration) (screenstream.Message, bool) {
		select {
		case message, ok := <-session.Frames():
			if !ok {
				// A Fast-Path fragment, a reactivation or an update outside the closed list of
				// increment 71 ends the stream: what ADR-0071 asks to find out.
				t.Fatalf("the stream ended after %d frame(s): %v", frames, session.Err())
			}
			frames++
			return message, true
		case <-time.After(limit):
			return screenstream.Message{}, false
		}
	}
	settle := func(frame screenstream.Message, quiet time.Duration) screenstream.Message {
		for {
			following, ok := next(quiet)
			if !ok {
				return frame
			}
			frame = following
		}
	}
	dump := func(name string, frame screenstream.Message) {
		if dir := os.Getenv("RDP_WINDOWS_DUMP"); dir != "" {
			if err := os.WriteFile(filepath.Join(dir, name), frame.PNG, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	// The logon runs Notepad (rdp-setup.ps1): the desktop takes its time to settle.
	first, ok := next(90 * time.Second)
	if !ok {
		t.Fatalf("no frame from Windows in 90 s: %v", session.Err())
	}
	// The session opens, then Notepad starts, sometimes more than 10 s later (CI runs #43 and #44:
	// the click came before Notepad, and the change the test saw was Notepad appearing, not the
	// keys). So: quiet, then one more change within 60 s (Notepad), then quiet again. When Notepad
	// is already there, the minute is all that is lost.
	before := settle(first, 10*time.Second)
	if appeared, ok := next(60 * time.Second); ok {
		before = settle(appeared, 10*time.Second)
	}
	dump("windows-before.png", before)
	t.Logf("Windows' desktop: %dx%d, %d frame(s) to settle", before.Width, before.Height, frames)
	// A screen is not a session: Windows' logon screen streams as well as a desktop, and keys reach
	// it (CI runs #39 and #42). Windows says when the user's session opened; without that, the
	// target did not open it with the delegated credentials.
	logonNotified, depth := false, uint16(0)
	if adapter, ok := session.(*rdpScreenSessionAdapter); ok {
		if target, ok := adapter.target.(*rdpTargetSession); ok {
			logonNotified, depth = target.session.LogonNotified(), target.session.BitsPerPixel()
		}
	}
	// The depth the target allows (prepare.sh DIR DEPTH): 16 as installed, 32 by policy.
	if want := os.Getenv("RDP_WINDOWS_BPP"); want != "" && want != strconv.Itoa(int(depth)) {
		t.Fatalf("the session is at %d bpp, the target allows %s", depth, want)
	}
	t.Logf("session at %d bpp", depth)
	if !logonNotified {
		t.Fatal("Windows did not say the session opened: this is its logon screen, not the session the delegated credentials should open (windows-before.png)")
	}
	if len(before.PNG) == 0 || before.Width == 0 || before.Height == 0 {
		t.Fatalf("frame: %d bytes, %dx%d", len(before.PNG), before.Width, before.Height)
	}
	// Into Notepad, in the middle of the desktop, then a word and Enter.
	if err := session.Input(screenstream.InputEvent{Type: screenstream.InputPointer, X: uint16(before.Width / 2), Y: uint16(before.Height / 2), Buttons: 1}); err != nil {
		t.Fatalf("pointer: %v", err)
	}
	if err := session.Input(screenstream.InputEvent{Type: screenstream.InputPointer, X: uint16(before.Width / 2), Y: uint16(before.Height / 2)}); err != nil {
		t.Fatalf("pointer: %v", err)
	}
	// At a person's pace: a second after the click, 50 ms between events. Sent microseconds after
	// the click, Windows routed keys before Notepad had the focus, and lost some (CI runs #48 and
	// #49, with and without KBDFLAGS_DOWN); the keyboard isolation, a second after its click, lost
	// none at 16 and 32 bpp.
	time.Sleep(time.Second)
	for _, scancode := range []uint16{0x18, 0x30, 0x1c} { // o, b, Enter
		for _, flags := range []uint8{screenstream.KeyPressed, screenstream.KeyReleased} {
			if err := session.Input(screenstream.InputEvent{Type: screenstream.InputKey, Scancode: scancode, Flags: flags}); err != nil {
				t.Fatalf("input: %v", err)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	changed, ok := next(20 * time.Second)
	if !ok {
		t.Fatalf("the screen of Windows did not change after the keys: %v", session.Err())
	}
	after := settle(changed, 5*time.Second)
	dump("windows-after.png", after)
	if bytes.Equal(after.PNG, before.PNG) {
		t.Fatal("the screen came back identical: the input changed nothing")
	}
	t.Logf("%d frame(s) in all; the dumps show what a person must judge (pixel fidelity, text)", frames)
}

// The pointer drawn into the frames (ADR-0091), against Windows: its shapes stay within the profile,
// and the operator's pointer is in the frame. Before the logoff test, which closes the session.
func TestRDPWindows_Pointer(t *testing.T) {
	target := windowsTarget(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cred, err := proxycore.NewCredentialFetcher(testMetadataVault{fetched: proxycore.Fetched{
		Type: "password", Material: []byte(target.password), TargetHost: target.address,
		TargetUser: target.user, TLSCertificateSHA256: target.pin, TargetDomain: target.name,
	}}, "rdp-vnc-proxy").Fetch(ctx, "one-use")
	if err != nil {
		t.Fatal(err)
	}
	session, err := (&RDPCodec{Dial: plainDial, TLSRoots: target.roots, DialTimeout: 15 * time.Second, DrawPointer: true}).Open(ctx, cred)
	if err != nil {
		t.Fatalf("opening the screen of Windows, the pointer drawn: %v", err)
	}
	defer session.Close()
	provePointerIsDrawn(t, session, true, func(name string, frame screenstream.Message) {
		if dir := os.Getenv("RDP_WINDOWS_DUMP"); dir != "" {
			_ = os.WriteFile(filepath.Join(dir, name), frame.PNG, 0o644)
		}
	})
}

// windowsLogonNotified is what Windows said of the user's session on this screen session: true once
// its Save Session Info logon notification is read (MS-RDPBCGR 2.2.10.1.1). Not an RDP session of
// this codec: the test stops, it does not go on as if the logon were known.
func windowsLogonNotified(t *testing.T, session proxycore.ScreenSession) func() bool {
	t.Helper()
	adapter, ok := session.(*rdpScreenSessionAdapter)
	if !ok {
		t.Fatalf("not an RDP screen session: %T", session)
	}
	target, ok := adapter.target.(*rdpTargetSession)
	if !ok {
		t.Fatalf("not a session with a Windows target: %T", adapter.target)
	}
	return target.session.LogonNotified
}

// waitForWindowsLogon reads the stream until Windows says the user's session opened, and returns
// the last frame read. The frames are read meanwhile: the reader hands each one over before it reads
// the next PDU, the logon notification among them. An error if the stream ends or the limit passes
// first.
//
// Why a test waits (CI of 16 December 2026, LocalSessionManager on Windows Server 2019): a connection
// closed while the logon it started is still running leaves that logon half-done. The next short
// connections then land on it ("transitioning from Connected in response to EvLogon", event 36),
// Windows holds the session for about 31 s, and every connection in that window gets a temporary
// session that says "Remote Desktop Services is currently busy".
func waitForWindowsLogon(frames <-chan screenstream.Message, notified func() bool, limit time.Duration) (screenstream.Message, error) {
	var last screenstream.Message
	deadline := time.NewTimer(limit)
	defer deadline.Stop()
	poll := time.NewTicker(100 * time.Millisecond)
	defer poll.Stop()
	for !notified() {
		select {
		case message, ok := <-frames:
			if !ok {
				return last, errors.New("the stream ended before Windows said the session opened")
			}
			last = message
		case <-poll.C:
		case <-deadline.C:
			return last, fmt.Errorf("Windows did not say the session opened within %v", limit)
		}
	}
	return last, nil
}

// The extended pointer buttons (ADR-0150): Windows must negotiate MOUSEX independently
// from Fast-Path and accept both side-button press/release pairs through the session adapter.
// In CI this test runs right after the logoff, on a fresh logon: it waits for that logon to complete
// before its clicks and its close (waitForWindowsLogon says why), and its clicks reach the user's
// desktop, not the logon screen.
func TestRDPWindows_ExtendedMouseButtons(t *testing.T) {
	target := windowsTarget(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cred, err := proxycore.NewCredentialFetcher(testMetadataVault{fetched: proxycore.Fetched{
		Type: "password", Material: []byte(target.password), TargetHost: target.address,
		TargetUser: target.user, TLSCertificateSHA256: target.pin, TargetDomain: target.name,
	}}, "rdp-vnc-proxy").Fetch(ctx, "one-use")
	if err != nil {
		t.Fatal(err)
	}
	session, err := (&RDPCodec{Dial: plainDial, TLSRoots: target.roots, DialTimeout: 15 * time.Second}).Open(ctx, cred)
	if err != nil {
		t.Fatalf("opening the screen of Windows for extended mouse input: %v", err)
	}
	defer session.Close()
	frames := session.Frames()
	var frame screenstream.Message
	select {
	case frame = <-frames:
	case <-ctx.Done():
		t.Fatal("Windows did not produce an initial frame")
	}
	if frame.Width == 0 || frame.Height == 0 {
		t.Fatalf("invalid initial Windows frame: %dx%d", frame.Width, frame.Height)
	}
	// 90 s, as the screen and Kerberos tests give the logon.
	start := time.Now()
	if last, err := waitForWindowsLogon(frames, windowsLogonNotified(t, session), 90*time.Second); err != nil {
		t.Fatalf("%v: %v", err, session.Err())
	} else if last.Width != 0 && last.Height != 0 {
		frame = last
	}
	t.Logf("Windows said the session opened %v after the first frame", time.Since(start).Round(10*time.Millisecond))
	x, y := notepadPoint(frame.Width, frame.Height)
	for _, buttons := range []byte{0x08, 0x00, 0x10, 0x00} {
		if err := session.Input(screenstream.InputEvent{Type: screenstream.InputPointer, X: x, Y: y, Buttons: buttons}); err != nil {
			t.Fatalf("extended mouse buttons state %#02x: %v", buttons, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// The keyboard layouts (ADR-0071's exit criterion, ADR-0088): the operator sends physical keys
// (scancodes) and the target reads them with its own layout. Keys whose character differs between
// QWERTY and AZERTY are typed into Notepad, which saves them (Ctrl+S, "kbd"); rdp-setup.ps1 copies
// the file to the share the runner reads, and the text is compared to what the target's layout
// gives — the text, not a picture of it.
func TestRDPWindows_KeyboardLayout(t *testing.T) {
	target := windowsTarget(t)
	shared := os.Getenv("RDP_WINDOWS_SHARED")
	if shared == "" {
		t.Skip("RDP_WINDOWS_SHARED not set: the share rdp-setup.ps1 copies Notepad's file to (prepare.sh)")
	}
	// Q, W, A, Z, the key right of L, M, the key right of M, 1, then Shift+1.
	keys := []uint16{0x10, 0x11, 0x1e, 0x2c, 0x27, 0x32, 0x33, 0x02}
	want := map[string]string{"en-US": "qwaz;m,1!", "fr-FR": "azqwm,;&1"}[os.Getenv("RDP_WINDOWS_KEYBOARD")]
	if want == "" {
		want = "qwaz;m,1!" // prepare.sh's default, en-US
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cred, err := proxycore.NewCredentialFetcher(testMetadataVault{fetched: proxycore.Fetched{
		Type: "password", Material: []byte(target.password), TargetHost: target.address,
		TargetUser: target.user, TLSCertificateSHA256: target.pin, TargetDomain: target.name,
	}}, "rdp-vnc-proxy").Fetch(ctx, "one-use")
	if err != nil {
		t.Fatal(err)
	}
	session, err := (&RDPCodec{Dial: plainDial, TLSRoots: target.roots, DialTimeout: 15 * time.Second}).Open(ctx, cred)
	if err != nil {
		t.Fatalf("opening the screen of Windows: %v", err)
	}
	defer session.Close()
	var last screenstream.Message
	settle := func(quiet, limit time.Duration) {
		end := time.After(limit)
		for {
			select {
			case m, ok := <-session.Frames():
				if !ok {
					t.Fatalf("the stream ended: %v", session.Err())
				}
				last = m
			case <-time.After(quiet):
				return
			case <-end:
				return
			}
		}
	}
	settle(10*time.Second, 90*time.Second)
	if last.Width == 0 {
		t.Fatal("no frame from Windows")
	}
	press := func(code uint16, pressed bool) {
		flags := screenstream.KeyReleased
		if pressed {
			flags = screenstream.KeyPressed
		}
		if err := session.Input(screenstream.InputEvent{Type: screenstream.InputKey, Scancode: code, Flags: flags}); err != nil {
			t.Fatalf("key 0x%x: %v", code, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	key := func(code uint16) { press(code, true); press(code, false) }
	chord := func(modifier, code uint16) { press(modifier, true); key(code); press(modifier, false) }
	// Into Notepad, at the end of what the other tests typed, on a line of its own.
	x, y := notepadPoint(last.Width, last.Height)
	for _, buttons := range []byte{1, 0} {
		if err := session.Input(screenstream.InputEvent{Type: screenstream.InputPointer, X: x, Y: y, Buttons: buttons}); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(time.Second)
	chord(0x1d, 0xe04f) // Ctrl+End
	key(0x1c)
	for _, code := range keys {
		key(code)
	}
	chord(0x2a, 0x02) // Shift+1
	settle(2*time.Second, 10*time.Second)
	if dir := os.Getenv("RDP_WINDOWS_DUMP"); dir != "" {
		_ = os.WriteFile(filepath.Join(dir, "keyboard-typed.png"), last.PNG, 0o644)
	}
	// Ctrl+S, then the name "kbd" in Save As: S, K, B and D are where QWERTY and AZERTY agree.
	chord(0x1d, 0x1f)
	settle(2*time.Second, 10*time.Second)
	for _, code := range []uint16{0x25, 0x30, 0x20} {
		key(code)
	}
	key(0x1c)
	settle(2*time.Second, 10*time.Second)
	path := filepath.Join(shared, "kbd.txt")
	var raw []byte
	for deadline := time.Now().Add(2 * time.Minute); ; {
		if raw, err = os.ReadFile(path); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("Notepad's file never reached the share (%s): %v%s", path, err, guestCopiesStalled(shared, deadline.Add(-2*time.Minute)))
		}
		time.Sleep(5 * time.Second)
	}
	text := strings.TrimPrefix(string(raw), "\xef\xbb\xbf") // a UTF-8 BOM, if Notepad wrote one
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	got := ""
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.TrimSpace(lines[i]) != "" {
			got = lines[i]
			break
		}
	}
	t.Logf("layout %s: typed %q", os.Getenv("RDP_WINDOWS_KEYBOARD"), got)
	if got != want {
		t.Fatalf("the target read %q, want %q for layout %q", got, want, os.Getenv("RDP_WINDOWS_KEYBOARD"))
	}
}

// SecretTyper's Unicode path is exercised against the real Windows desktop in CI. The test
// reads Notepad's saved file back through the test share; it never uses the RDP clipboard.
func TestRDPWindows_SecretTyperUnicode(t *testing.T) {
	target := windowsTarget(t)
	shared := os.Getenv("RDP_WINDOWS_SHARED")
	if shared == "" {
		t.Skip("RDP_WINDOWS_SHARED not set: Notepad's file must be readable through the CI share")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cred, err := proxycore.NewCredentialFetcher(testMetadataVault{fetched: proxycore.Fetched{
		Type: "password", Material: []byte(target.password), TargetHost: target.address,
		TargetUser: target.user, TLSCertificateSHA256: target.pin, TargetDomain: target.name,
	}}, "rdp-vnc-proxy").Fetch(ctx, "one-use")
	if err != nil {
		t.Fatal(err)
	}
	session, err := (&RDPCodec{Dial: plainDial, TLSRoots: target.roots, DialTimeout: 15 * time.Second}).Open(ctx, cred)
	if err != nil {
		t.Fatalf("opening the screen of Windows: %v", err)
	}
	defer session.Close()
	var last screenstream.Message
	settle := func(quiet, limit time.Duration) {
		end := time.After(limit)
		for {
			select {
			case frame, ok := <-session.Frames():
				if !ok {
					t.Fatalf("the stream ended: %v", session.Err())
				}
				last = frame
			case <-time.After(quiet):
				return
			case <-end:
				return
			}
		}
	}
	settle(10*time.Second, 90*time.Second)
	if last.Width == 0 || last.Height == 0 {
		t.Fatal("no frame from Windows")
	}
	press := func(code uint16, down bool) {
		flags := screenstream.KeyReleased
		if down {
			flags = screenstream.KeyPressed
		}
		if err := session.Input(screenstream.InputEvent{Type: screenstream.InputKey, Scancode: code, Flags: flags}); err != nil {
			t.Fatalf("key 0x%x: %v", code, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	key := func(code uint16) { press(code, true); press(code, false) }
	chord := func(modifier, code uint16) { press(modifier, true); key(code); press(modifier, false) }
	x, y := notepadPoint(last.Width, last.Height)
	for _, buttons := range []byte{1, 0} {
		if err := session.Input(screenstream.InputEvent{Type: screenstream.InputPointer, X: x, Y: y, Buttons: buttons}); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(time.Second)
	chord(0x1d, 0xe04f) // Ctrl+End, then a fresh line in Notepad.
	key(0x1c)
	secret := []byte("OpenBastion café")
	typer, ok := session.(proxycore.SecretTyper)
	if !ok {
		t.Fatal("RDP screen session does not implement SecretTyper")
	}
	transaction, ok := session.(proxycore.SecretInputTransaction)
	if !ok {
		t.Fatal("RDP screen session does not serialize secret input")
	}
	if err := transaction.WithExclusiveInput(ctx, func() error { return typer.TypeSecret(ctx, secret) }); err != nil {
		t.Fatalf("Unicode SecretTyper: %v", err)
	}
	clear(secret)
	chord(0x1d, 0x1f) // Ctrl+S; the keyboard-layout test created kbd.txt already.
	settle(2*time.Second, 10*time.Second)
	path := filepath.Join(shared, "kbd.txt")
	for deadline := time.Now().Add(2 * time.Minute); ; {
		raw, readErr := os.ReadFile(path)
		if readErr == nil {
			text := strings.TrimPrefix(string(raw), "\xef\xbb\xbf")
			lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
			for i := len(lines) - 1; i >= 0; i-- {
				line := strings.TrimSpace(lines[i])
				// Notepad versions may save the existing file as UTF-8 or the active Windows
				// ANSI code page. Accept the UTF-8 spelling or CP-1252's single 0xe9 byte.
				if line == "OpenBastion café" || bytes.Contains(raw, []byte{'O', 'p', 'e', 'n', 'B', 'a', 's', 't', 'i', 'o', 'n', ' ', 'c', 'a', 'f', 0xe9}) {
					return
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("Notepad did not save the Unicode SecretTyper text to %s%s", path, guestCopiesStalled(shared, deadline.Add(-2*time.Minute)))
		}
		time.Sleep(5 * time.Second)
	}
}

// The extended keys (E0-prefixed scancodes, KBDFLAGS_EXTENDED), against Windows (ADR-0071, ADR-0088).
// PR #101 saw the Windows key not reach Windows' shell: Win+R typed "r" into Notepad. Measured here,
// key by key, by what the operator's path sends (the codec's Input):
//   - the Windows key alone opens the Start menu, as Ctrl+Esc does: measured by the share of the
//     screen it changes;
//   - Ctrl+Alt+Del, as the Admin UI's button sends it, which should show the security screen: a PNG;
//   - keys whose character proves the flag, read back from Notepad's file: the keypad's "/" (E0 35;
//     without the flag, the key right of the full stop, "!" in AZERTY), and in AZERTY AltGr (E0 38)
//     with 0 and E, "@" and "€" (without the flag, AltGr is Alt).
//
// Before the logoff test, which closes the session.
func TestRDPWindows_ExtendedKeys(t *testing.T) {
	target := windowsTarget(t)
	shared := os.Getenv("RDP_WINDOWS_SHARED")
	if shared == "" {
		t.Skip("RDP_WINDOWS_SHARED not set: the share Notepad's file comes back through (prepare.sh)")
	}
	azerty := os.Getenv("RDP_WINDOWS_KEYBOARD") == "fr-FR"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cred, err := proxycore.NewCredentialFetcher(testMetadataVault{fetched: proxycore.Fetched{
		Type: "password", Material: []byte(target.password), TargetHost: target.address,
		TargetUser: target.user, TLSCertificateSHA256: target.pin, TargetDomain: target.name,
	}}, "rdp-vnc-proxy").Fetch(ctx, "one-use")
	if err != nil {
		t.Fatal(err)
	}
	session, err := (&RDPCodec{Dial: plainDial, TLSRoots: target.roots, DialTimeout: 15 * time.Second}).Open(ctx, cred)
	if err != nil {
		t.Fatalf("opening the screen of Windows: %v", err)
	}
	defer session.Close()
	var last screenstream.Message
	settle := func(quiet, limit time.Duration) {
		end := time.After(limit)
		for {
			select {
			case m, ok := <-session.Frames():
				if !ok {
					t.Fatalf("the stream ended: %v", session.Err())
				}
				last = m
				continue
			case <-time.After(quiet):
			case <-end:
			}
			return
		}
	}
	dump := func(name string) {
		if dir := os.Getenv("RDP_WINDOWS_DUMP"); dir != "" && last.PNG != nil {
			_ = os.WriteFile(filepath.Join(dir, name), last.PNG, 0o644)
		}
	}
	press := func(code uint16, pressed bool) {
		flags := screenstream.KeyReleased
		if pressed {
			flags = screenstream.KeyPressed
		}
		if err := session.Input(screenstream.InputEvent{Type: screenstream.InputKey, Scancode: code, Flags: flags}); err != nil {
			t.Fatalf("key 0x%x: %v", code, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	key := func(code uint16) { press(code, true); press(code, false) }
	chord := func(modifier, code uint16) { press(modifier, true); key(code); press(modifier, false) }
	settle(10*time.Second, 90*time.Second)
	dump("extended-0-desktop.png")

	// The Start menu covers a good part of the screen: a key that opens it changes at least 2 % of
	// the pixels, which the cursor's blink never does.
	opens := func(what string, keys func(), name string) float64 {
		t.Helper()
		before := last
		keys()
		settle(2*time.Second, 6*time.Second)
		dump(name)
		changed := changedFraction(t, before, last)
		key(0x01) // Esc
		settle(2*time.Second, 6*time.Second)
		t.Logf("%s: %.1f %% of the screen changed (%s)", what, 100*changed, name)
		return changed
	}
	// Ctrl+Esc opens the Start menu with no extended key: the check that the menu opens on this
	// machine, and that the measure sees it.
	if changed := opens("Ctrl+Esc", func() { chord(0x1d, 0x01) }, "extended-1b-ctrl-esc.png"); changed >= 0.02 {
		// The Windows key alone opens it too (PR #101, #119: it did not; INFO_ENABLEWINDOWSKEY).
		if changed := opens("the Windows key", func() { key(0xe05b) }, "extended-1-windows-key.png"); changed < 0.02 {
			t.Fatalf("the Windows key changed %.1f %% of the screen: it did not open the Start menu (extended-1-windows-key.png)", 100*changed)
		}
	} else {
		// Some Server 2019 images have a non-responsive/disabled Start menu. This is an
		// environment prerequisite, not evidence that the extended Windows scancode failed;
		// keep testing the other extended keys instead of failing before they are exercised.
		t.Logf("Start menu unavailable through Ctrl+Esc (%.1f %% changed); skipping only the Windows-key UI assertion", 100*changed)
	}

	for _, code := range []uint16{0x1d, 0x38, 0xe053} { // Ctrl+Alt+Del, as the Admin UI's button
		press(code, true)
	}
	for _, code := range []uint16{0xe053, 0x38, 0x1d} {
		press(code, false)
	}
	settle(2*time.Second, 8*time.Second)
	dump("extended-2-ctrl-alt-del.png")
	key(0x01) // Esc: back to the desktop
	settle(2*time.Second, 8*time.Second)

	// Into Notepad, a line of its own, then the keys the flag decides; Ctrl+S saves kbd.txt again.
	x, y := notepadPoint(last.Width, last.Height)
	for _, buttons := range []byte{1, 0} {
		if err := session.Input(screenstream.InputEvent{Type: screenstream.InputPointer, X: x, Y: y, Buttons: buttons}); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(time.Second)
	chord(0x1d, 0xe04f) // Ctrl+End
	key(0x1c)
	key(0xe035) // keypad "/"
	want := "/"
	if azerty {
		chord(0xe038, 0x0b) // AltGr+0: "@"
		chord(0xe038, 0x12) // AltGr+E: "€"
		want = "/@€"
	}
	settle(2*time.Second, 6*time.Second)
	dump("extended-3-typed.png")
	chord(0x1d, 0x1f) // Ctrl+S: kbd.txt, saved before by the keyboard test
	settle(2*time.Second, 6*time.Second)

	path := filepath.Join(shared, "kbd.txt")
	got := ""
	for deadline := time.Now().Add(2 * time.Minute); ; {
		if raw, err := os.ReadFile(path); err == nil {
			lines := strings.Split(strings.ReplaceAll(strings.TrimPrefix(string(raw), "\xef\xbb\xbf"), "\r\n", "\n"), "\n")
			for i := len(lines) - 1; i >= 0; i-- {
				if strings.TrimSpace(lines[i]) != "" {
					got = lines[i]
					break
				}
			}
			if got == want {
				break
			}
		}
		if time.Now().After(deadline) {
			if stalled := guestCopiesStalled(shared, deadline.Add(-2*time.Minute)); stalled != "" {
				t.Fatalf("Notepad's last line on the share is %q, want %q%s", got, want, stalled)
			}
			t.Fatalf("Notepad's last line is %q, want %q: an extended key did not reach Windows as one (extended-3-typed.png)", got, want)
		}
		time.Sleep(5 * time.Second)
	}
	t.Logf("extended keys read back as %q; the Windows key and Ctrl+Alt+Del are in extended-1 and extended-2 PNGs", got)
}

// The measurements of ADR-0090 (lot A) against Windows: in Notepad, an idle desktop, a key's way
// to the screen, typing, a window of dense text, scrolling, and the drawn pointer. The figures go to
// the log (MEASURE) and to measure.json beside the screens. Before the logoff test, which closes the
// session; Notepad is emptied and saved at the end, so that nothing asks to be saved at logoff.
// The scenes run twice: whole frames, then partial frames (ADR-0092), for the figures of both.
func TestRDPWindows_Measure(t *testing.T) {
	for _, partial := range []bool{false, true} {
		name := "whole-frames"
		if partial {
			name = "partial-frames"
		}
		t.Run(name, func(t *testing.T) { measureWindows(t, partial) })
	}
}

func measureWindows(t *testing.T, partial bool) {
	target := windowsTarget(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	cred, err := proxycore.NewCredentialFetcher(testMetadataVault{fetched: proxycore.Fetched{
		Type: "password", Material: []byte(target.password), TargetHost: target.address,
		TargetUser: target.user, TLSCertificateSHA256: target.pin, TargetDomain: target.name,
	}}, "rdp-vnc-proxy").Fetch(ctx, "one-use")
	if err != nil {
		t.Fatal(err)
	}
	// As the proxy runs by default: the pointer drawn, at most one frame each 50 ms.
	session, err := (&RDPCodec{Dial: plainDial, TLSRoots: target.roots, DialTimeout: 15 * time.Second, DrawPointer: true,
		FrameInterval: 50 * time.Millisecond, PartialFrames: partial}).Open(ctx, cred)
	if err != nil {
		t.Fatalf("opening the screen of Windows: %v", err)
	}
	defer session.Close()
	label := fmt.Sprintf("windows-%s-%sbpp-%s-%s", os.Getenv("RDP_WINDOWS_VERSION"), os.Getenv("RDP_WINDOWS_BPP"),
		os.Getenv("RDP_WINDOWS_SESSION"), os.Getenv("RDP_WINDOWS_KEYBOARD"))
	dump := os.Getenv("RDP_WINDOWS_DUMP")
	if partial {
		label += "-partial"
		if dump != "" {
			dump = filepath.Join(dump, "partial")
			_ = os.MkdirAll(dump, 0o755)
		}
	}
	m := newSessionMeter(t, label, session, rdpServerBytes(t, session))
	m.settle(10*time.Second, 90*time.Second)
	m.mu.Lock()
	width, height := int(m.last.Width), int(m.last.Height)
	m.mu.Unlock()
	if width == 0 {
		t.Fatal("no frame from Windows")
	}
	ctrl, ctrlA := uint16(0x1d), uint16(0x1e)
	if os.Getenv("RDP_WINDOWS_KEYBOARD") == "fr-FR" {
		ctrlA = 0x10 // A sits where Q does in AZERTY
	}
	// Into Notepad, at the end of its text, on a line of its own.
	for _, buttons := range []byte{1, 0} {
		if err := session.Input(screenstream.InputEvent{Type: screenstream.InputPointer, X: notepadX(width), Y: uint16(height / 2), Buttons: buttons}); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(time.Second)
	rdpChord(t, session, ctrl, 0xe04f) // Ctrl+End
	rdpKeys(t, session, 50*time.Millisecond, 0x1c)
	m.settle(2*time.Second, 20*time.Second)

	m.scene("idle", func() { time.Sleep(10 * time.Second) })
	m.latency("key-to-frame", 10, func() { rdpKeys(t, session, 0, 0x2d) }, func() { rdpKeys(t, session, 0, 0x0e) })
	m.scene("typing", func() { rdpKeys(t, session, 30*time.Millisecond, append(rdpSentence, 0x1c)...) })
	// Seven doublings of Notepad's text: a window full of lines, out of any scene.
	for i := 0; i < 7; i++ {
		rdpChord(t, session, ctrl, ctrlA)
		rdpChord(t, session, ctrl, 0x2e) // Ctrl+C
		rdpChord(t, session, ctrl, 0xe04f)
		rdpChord(t, session, ctrl, 0x2f) // Ctrl+V
		m.settle(time.Second, 20*time.Second)
	}
	m.scene("dense-text", func() { rdpChord(t, session, ctrl, 0xe047) }) // Ctrl+Home: the window repainted, full of text
	m.mu.Lock()
	dense := m.last
	m.mu.Unlock()
	m.scene("scrolling", func() {
		for i := 0; i < 20; i++ {
			rdpKeys(t, session, 150*time.Millisecond, 0xe051) // Page Down
		}
	})
	m.scene("pointer", func() { m.pointerCircle(width/2, height/2, 200, 50, 20*time.Millisecond) })
	// A video (ADR-0090, lot A): the whole screen changing 25 times a second, for 10 s, played by
	// rdp-video.ps1 when asked through the share: started without a window, which a program run from
	// the keyboard would not be. Random 8-pixel blocks: the worst case for PNG.
	if shared := os.Getenv("RDP_WINDOWS_SHARED"); shared != "" {
		video := m.scene("video", func() {
			// The service-share synchronizer compares content hashes. Give each request a distinct
			// identity and wait for Windows to append its playback result. A fixed sleep is not
			// sufficient: cold PowerShell/WinForms startup can take longer than the old 12 s window,
			// making the measurement end before the video window is shown.
			request := fmt.Sprintf("10 %d\n", time.Now().UnixNano())
			if err := os.WriteFile(filepath.Join(shared, "video-request"), []byte(request), 0o644); err != nil {
				t.Fatalf("asking for the video: %v", err)
			}
			frames, err := waitForWindowsVideoPlayback(shared, 60*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			if frames < 50 {
				t.Errorf("Windows played only %d video frame(s), want at least 50", frames)
			}
		})
		if video.Frames < 50 {
			t.Errorf("the video scene made %d frame(s): rdp-video.ps1 did not play (video-status-*.txt on the share)", video.Frames)
		}
		// Notepad again, the window closed: the clean-up below types into it.
		for _, buttons := range []byte{1, 0} {
			if err := session.Input(screenstream.InputEvent{Type: screenstream.InputPointer, X: notepadX(width), Y: uint16(height / 2), Buttons: buttons}); err != nil {
				t.Fatal(err)
			}
		}
		m.settle(2*time.Second, 20*time.Second)
	}
	if dump != "" && dense.Type == screenstream.TypeFrame {
		_ = os.WriteFile(filepath.Join(dump, "measure-dense-text.png"), dense.PNG, 0o644)
	}
	// Nothing left to save at logoff: the text emptied, the file saved.
	rdpChord(t, session, ctrl, ctrlA)
	rdpKeys(t, session, 50*time.Millisecond, 0xe053) // Delete
	rdpChord(t, session, ctrl, 0x1f)                 // Ctrl+S
	m.settle(2*time.Second, 20*time.Second)
	m.publish(dump)
}

// waitForWindowsVideoPlayback waits for a new guest status append, not an old acknowledgement
// already present in the share. The guest writes "played: N frame(s)" after its WinForms window
// closes; the measurement must remain active until that acknowledgement arrives.
func waitForWindowsVideoPlayback(shared string, timeout time.Duration) (int, error) {
	statusSizes := make(map[string]int64)
	statusPaths, _ := filepath.Glob(filepath.Join(shared, "video-status-*.txt"))
	for _, path := range statusPaths {
		if info, err := os.Stat(path); err == nil {
			statusSizes[path] = info.Size()
		}
	}
	deadline := time.Now().Add(timeout)
	var lastStatus string
	for {
		paths, _ := filepath.Glob(filepath.Join(shared, "video-status-*.txt"))
		for _, path := range paths {
			status, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			lastStatus = string(status)
			offset := statusSizes[path]
			if int64(len(status)) < offset {
				offset = 0
			}
			appended := string(status[offset:])
			if at := strings.LastIndex(appended, "played: "); at >= 0 {
				fields := strings.Fields(appended[at+len("played: "):])
				if len(fields) == 0 {
					return 0, fmt.Errorf("Windows acknowledged video playback without a frame count")
				}
				frames, err := strconv.Atoi(fields[0])
				if err != nil {
					return 0, fmt.Errorf("Windows acknowledged video playback with invalid frame count %q", fields[0])
				}
				return frames, nil
			}
		}
		if time.Now().After(deadline) {
			return 0, fmt.Errorf("Windows did not acknowledge completed video playback within %s; last status: %s", timeout, lastStatus)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func TestWaitForWindowsVideoPlaybackRequiresANewAcknowledgement(t *testing.T) {
	shared := t.TempDir()
	statusPath := filepath.Join(shared, "video-status-operator.txt")
	if err := os.WriteFile(statusPath, []byte("played: 204 frame(s)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	result := make(chan int, 1)
	errResult := make(chan error, 1)
	go func() {
		frames, err := waitForWindowsVideoPlayback(shared, time.Second)
		result <- frames
		errResult <- err
	}()
	time.Sleep(100 * time.Millisecond)
	f, err := os.OpenFile(statusPath, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("played: 137 frame(s)\n"); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-errResult; err != nil {
		t.Fatal(err)
	}
	if frames := <-result; frames != 137 {
		t.Fatalf("got %d frames from the new acknowledgement, want 137", frames)
	}
}

// The static channel of ADR-0095 (increment 1) against Windows: drdynvc announced, given an ID,
// joined, and what Windows sends on it read off the screen's stream (rdp_channel_interop_test.go).
// The first message should be the capabilities request (Cmd 5); what follows says which dynamic
// channels Windows proposes, for increment 2. Before the logoff test, which closes the session.
func TestRDPWindows_StaticChannel(t *testing.T) {
	target := windowsTarget(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	client, err := target.authenticate(ctx, target.pin, target.password)
	if err != nil {
		t.Fatal(err)
	}
	messages := openWithStaticChannel(t, client, target.user, target.password, 20*time.Second)
	if len(messages) == 0 {
		t.Fatal("nothing from Windows on drdynvc in 20 s")
	}
	if messages[0][0]>>4 != 0x05 {
		t.Fatalf("Windows' first drdynvc message has Cmd %d, not the capabilities request (5)", messages[0][0]>>4)
	}
}

// The dynamic channels of ADR-0095 (increment 2) against Windows: the display control opened, the
// other names Windows proposes refused (logged), and the display control's capabilities received.
func TestRDPWindows_DynamicChannels(t *testing.T) {
	target := windowsTarget(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	client, err := target.authenticate(ctx, target.pin, target.password)
	if err != nil {
		t.Fatal(err)
	}
	dynamic := readDynamicChannels(t, client, target.user, target.password, 20*time.Second)
	dynamic.mu.Lock()
	defer dynamic.mu.Unlock()
	if len(dynamic.opened) != 1 || dynamic.opened[0] != rdp.RDPDisplayControlChannel {
		t.Fatalf("opened %q, want the display control alone", dynamic.opened)
	}
	caps := dynamic.messages[rdp.RDPDisplayControlChannel]
	if len(caps) == 0 || len(caps[0]) < 8 || binary.LittleEndian.Uint32(caps[0][:4]) != 5 {
		t.Fatalf("no DISPLAYCONTROL_CAPS_PDU from Windows: %d message(s)", len(caps))
	}
}

// The resize of ADR-0095 (increment 3) against Windows, through the codec as the proxy runs it with
// SCREEN_RESIZE on: the display control opened, its capabilities read, then InputResize asks for
// 1024 x 768 and Windows reactivates at that size; the frames follow. The size asked is odd on
// purpose: it is brought to the bounds first (1023 -> 1022).
func TestRDPWindows_Resize(t *testing.T) {
	target := windowsTarget(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cred, err := proxycore.NewCredentialFetcher(testMetadataVault{fetched: proxycore.Fetched{
		Type: "password", Material: []byte(target.password), TargetHost: target.address,
		TargetUser: target.user, TLSCertificateSHA256: target.pin, TargetDomain: target.name,
	}}, "rdp-vnc-proxy").Fetch(ctx, "one-use")
	if err != nil {
		t.Fatal(err)
	}
	session, err := (&RDPCodec{Dial: plainDial, TLSRoots: target.roots, DialTimeout: 15 * time.Second, DrawPointer: true,
		FrameInterval: 50 * time.Millisecond, Resize: true}).Open(ctx, cred)
	if err != nil {
		t.Fatalf("opening the screen of Windows: %v", err)
	}
	defer session.Close()
	// Left as the relay leaves it when the operator goes (ADR-0232): this test ends at the first
	// frame of the new size, often before Windows says the session is open, and a connection cut
	// there left the session black for the tests that follow (9 CI jobs of 151 on 2022).
	defer session.(proxycore.ScreenLeaver).Leave(ctx)
	if resizer, ok := session.(proxycore.Resizer); !ok || !resizer.Resizable() {
		t.Fatal("the session does not say it resizes: the HELLO would not tell the browser")
	}
	sizeOf := func(m screenstream.Message) [2]uint32 { return [2]uint32{m.Width, m.Height} }
	var first screenstream.Message
	select {
	case first = <-session.Frames():
	case <-time.After(90 * time.Second):
		t.Fatalf("no frame from Windows: %v", session.Err())
	}
	t.Logf("first frame %dx%d", first.Width, first.Height)
	want := [2]uint32{1022, 768}
	for deadline := time.After(60 * time.Second); ; {
		// The capabilities come over the display control once it opens: asked every 2 s until a frame
		// of the size comes, the codec ignoring what comes before them.
		if err := session.Input(screenstream.InputEvent{Type: screenstream.InputResize, X: 1023, Y: 768}); err != nil {
			t.Fatalf("resize refused: %v", err)
		}
		select {
		case m, ok := <-session.Frames():
			if !ok {
				t.Fatalf("the stream ended: %v", session.Err())
			}
			if sizeOf(m) == want {
				t.Logf("a %dx%d frame (sequence %d, type %d): Windows followed the resize", m.Width, m.Height, m.Sequence, m.Type)
				if m.Type != screenstream.TypeFrame {
					t.Fatalf("the first frame at the new size is not a key frame (type %d)", m.Type)
				}
				return
			}
		case <-time.After(2 * time.Second):
		case <-deadline:
			diagnosis := "not an RDP target session"
			if adapter, ok := session.(*rdpScreenSessionAdapter); ok {
				if target, ok := adapter.target.(*rdpTargetSession); ok {
					diagnosis, _ = target.displaySummary()
				}
			}
			t.Fatalf("no %dx%d frame within 60 s of the resize: %v; %s", want[0], want[1], session.Err(), diagnosis)
		}
	}
}

// The clipboard of ADR-0096 (increment 1) against Windows: Notepad's text copied, then a text
// pasted in it and copied back (rdp_clipboard_interop_test.go).
func TestRDPWindows_Clipboard(t *testing.T) {
	target := windowsTarget(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	client, err := target.authenticate(ctx, target.pin, target.password)
	if err != nil {
		t.Fatal(err)
	}
	clipboardAgainstWindows(t, client, target.user, target.password)
}

// The graphics pipeline of ADR-0101 (increments 1 and 2) against Windows (rdp_graphics_interop_test.go):
// the channel opened, one of the sets advertised confirmed, and what Windows then sends read,
// decompressed and bounded for 20 s, its commands without a codec drawn and its frames acknowledged. The log names the version, the commands and the codecs Windows
// chose with H.264 turned off: what increments 2 to 4 must draw.
func TestRDPWindows_GraphicsPipeline(t *testing.T) {
	target := windowsTarget(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	client, err := target.authenticate(ctx, target.pin, target.password)
	if err != nil {
		t.Fatal(err)
	}
	log := readGraphicsPipeline(t, client, target.user, target.password, 20*time.Second)
	log.mu.Lock()
	defer log.mu.Unlock()
	if !log.opened || log.err != nil {
		t.Fatalf("the graphics channel: opened %v, error %v", log.opened, log.err)
	}
	if log.confirmed.Version == 0 {
		t.Fatal("Windows confirmed none of the capability sets in 20 s")
	}
	// Increment 2: the frames drawn and acknowledged; what the commands without a codec made of the
	// screen is in the artifact.
	dumpGraphicsOutput(t, log, "graphics-pipeline.png")
	if log.frames == 0 {
		t.Fatal("no frame drawn and acknowledged in 20 s")
	}
}

// The graphics pipeline in the proxy (ADR-0101, increment 5) against Windows: the codec as the proxy
// runs it with SCREEN_RDPGFX on, the screen through the pipeline, the keys into Notepad; then the
// same without it, for the bytes each way takes from the target. The frames are in the dump
// (graphics-on-*.png, graphics-off-*.png).
func TestRDPWindows_ScreenThroughTheGraphicsPipeline(t *testing.T) {
	target := windowsTarget(t)
	credential := func() *proxycore.Credential {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		cred, err := proxycore.NewCredentialFetcher(testMetadataVault{fetched: proxycore.Fetched{
			Type: "password", Material: []byte(target.password), TargetHost: target.address,
			TargetUser: target.user, TLSCertificateSHA256: target.pin, TargetDomain: target.name,
		}}, "rdp-vnc-proxy").Fetch(ctx, "one-use")
		if err != nil {
			t.Fatal(err)
		}
		return cred
	}
	handed, withPipeline := screenThroughGraphics(t, &RDPCodec{Dial: plainDial, TLSRoots: target.roots, DialTimeout: 15 * time.Second}, credential(), true, "graphics-on")
	if handed == 0 {
		t.Fatal("no frame came through the graphics pipeline")
	}
	_, without := screenThroughGraphics(t, &RDPCodec{Dial: plainDial, TLSRoots: target.roots, DialTimeout: 15 * time.Second}, credential(), false, "graphics-off")
	t.Logf("bytes from Windows for the same steps: %d with the pipeline, %d without", withPipeline, without)
}

// The target ending the session (ADR-0071 §3, "Fin"): Windows logs the user's session off, asked by
// a file the runner puts on the share (rdp-setup.ps1's SYSTEM loop, every 30 s): the same for every
// target, whatever its shell does with keys. The stream ends with no
// error, which the relay says as session_ended. Last in this file: it closes the user's session,
// and the next connection opens a new one.
// logoffMarkerAcknowledgesRequest accepts both the current guest marker (which echoes the
// request ID) and the legacy marker emitted by the immutable preinstalled Windows image. The
// legacy marker is correlated by its guest timestamp: the runner removes the old marker before
// creating the one-shot request, so only a marker written after this request can acknowledge it.
func logoffMarkerAcknowledgesRequest(data []byte, requestID string, requestedAt time.Time) bool {
	marker := strings.TrimSpace(strings.TrimPrefix(string(data), "\uFEFF"))
	if !strings.Contains(marker, "logged off:") {
		return false
	}
	if strings.Contains(marker, "request: "+requestID) {
		return true
	}
	fields := strings.Fields(marker)
	if len(fields) < 2 {
		return false
	}
	writtenAt, err := time.Parse(time.RFC3339Nano, fields[0])
	if err != nil {
		return false
	}
	// Allow a small clock skew between the Linux runner and the Windows guest.
	return !writtenAt.Before(requestedAt.Add(-5 * time.Second))
}

func TestLogoffMarkerAcknowledgesRequest(t *testing.T) {
	requestedAt := time.Date(2026, 12, 18, 8, 34, 40, 0, time.UTC)
	tests := []struct {
		name string
		data string
		want bool
	}{
		{name: "current marker echoes request ID", data: "2026-12-18T08:34:41Z logged off: 1; request: req-123", want: true},
		{name: "legacy immutable image marker is fresh", data: "\ufeff2026-12-18T00:34:58.8022556-08:00 logged off: 1", want: true},
		{name: "stale marker cannot acknowledge request", data: "2026-12-18T08:34:20Z logged off: 1", want: false},
		{name: "marker without logoff result is rejected", data: "2026-12-18T08:34:41Z setup complete", want: false},
		{name: "invalid timestamp is rejected", data: "not-a-time logged off: 1", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := logoffMarkerAcknowledgesRequest([]byte(tt.data), "req-123", requestedAt); got != tt.want {
				t.Fatalf("logoffMarkerAcknowledgesRequest() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRDPWindows_LogoffEndsTheSession(t *testing.T) {
	// This test deliberately logs off the active Windows user. Go orders tests by name,
	// so it must run as a separate final CI step after every other session journey.
	if os.Getenv("RDP_WINDOWS_RUN_DESTRUCTIVE_LOGOFF") != "1" {
		t.Skip("destructive logoff is run after all other Windows RDP journeys")
	}
	target := windowsTarget(t)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	cred, err := proxycore.NewCredentialFetcher(testMetadataVault{fetched: proxycore.Fetched{
		Type: "password", Material: []byte(target.password), TargetHost: target.address,
		TargetUser: target.user, TLSCertificateSHA256: target.pin, TargetDomain: target.name,
	}}, "rdp-vnc-proxy").Fetch(ctx, "one-use")
	if err != nil {
		t.Fatal(err)
	}
	session, err := (&RDPCodec{Dial: plainDial, TLSRoots: target.roots, DialTimeout: 15 * time.Second}).Open(ctx, cred)
	if err != nil {
		t.Fatalf("opening the screen of Windows: %v", err)
	}
	defer session.Close()
	// What was on the screen at each step, to judge by eye when the logoff does not end the stream.
	var last screenstream.Message
	dump := func(name string) {
		if dir := os.Getenv("RDP_WINDOWS_DUMP"); dir != "" && last.PNG != nil {
			_ = os.WriteFile(filepath.Join(dir, name), last.PNG, 0o644)
		}
	}
	settle := func(quiet, limit time.Duration) int {
		frames := 0
		end := time.After(limit)
		for {
			select {
			case m, ok := <-session.Frames():
				if !ok {
					t.Fatalf("the stream ended before the logoff: %v", session.Err())
				}
				last, frames = m, frames+1
				continue
			case <-time.After(quiet):
			case <-end:
			}
			return frames
		}
	}
	// The desktop, settled.
	settle(10*time.Second, 90*time.Second)
	dump("logoff-0-desktop.png")
	shared := os.Getenv("RDP_WINDOWS_SHARED")
	if shared == "" {
		t.Skip("RDP_WINDOWS_SHARED not set: the share the logoff is asked through (prepare.sh)")
	}
	requestID := fmt.Sprintf("openbastion-logoff-%d", time.Now().UnixNano())
	requestPath := filepath.Join(shared, "logoff-request")
	donePath := filepath.Join(shared, "logoff-done.txt")
	_ = os.Remove(requestPath)
	_ = os.Remove(donePath)
	requestedAt := time.Now()
	if err := os.WriteFile(requestPath, []byte(requestID+"\n"), 0o644); err != nil {
		t.Fatalf("asking for the logoff: %v", err)
	}
	frames := 0
	defer func() {
		t.Logf("%d frame(s) after the logoff was asked", frames)
		dump("logoff-3-last.png")
	}()
	for deadline := time.After(3 * time.Minute); ; {
		select {
		case m, ok := <-session.Frames():
			if ok {
				last, frames = m, frames+1
				continue
			}
			if err := session.Err(); err != nil {
				t.Fatalf("Windows' logoff was taken for a failure: %v", err)
			}
			// The stream can end as soon as Windows starts logging off. Do not let the next
			// test connect until the guest's SYSTEM loop confirms it consumed this exact request.
			deadline := time.Now().Add(45 * time.Second)
			for {
				data, readErr := os.ReadFile(donePath)
				if readErr == nil && logoffMarkerAcknowledgesRequest(data, requestID, requestedAt) {
					t.Logf("Windows acknowledged logoff: %s", strings.TrimSpace(string(data)))
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("Windows ended the RDP stream but did not publish a fresh logoff acknowledgement for request %q; marker=%q, read error=%v",
						requestID, strings.TrimSpace(string(data)), readErr)
				}
				time.Sleep(250 * time.Millisecond)
			}
			// The guest has removed its copy. Remove the runner's copy too, so a later
			// synchronizer process cannot replay this one-shot request.
			_ = os.Remove(requestPath)
			t.Log("the logoff ended the stream and Windows acknowledged the request: session_ended")
			return
		case <-deadline:
			t.Fatal("the stream did not end within 3 minutes of the logoff request")
		}
	}
}

// changedFraction is the share of the pixels that differ between two whole frames of one size.
func changedFraction(t *testing.T, a, b screenstream.Message) float64 {
	t.Helper()
	if a.Type != screenstream.TypeFrame || b.Type != screenstream.TypeFrame {
		t.Fatalf("frames of type %d and %d: whole frames needed", a.Type, b.Type)
	}
	ia, err := png.Decode(bytes.NewReader(a.PNG))
	if err != nil {
		t.Fatal(err)
	}
	ib, err := png.Decode(bytes.NewReader(b.PNG))
	if err != nil {
		t.Fatal(err)
	}
	r := ia.Bounds()
	if r != ib.Bounds() || r.Empty() {
		return 1 // another size: the screen changed whole
	}
	changed := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if ia.At(x, y) != ib.At(x, y) {
				changed++
			}
		}
	}
	return float64(changed) / float64(r.Dx()*r.Dy())
}
