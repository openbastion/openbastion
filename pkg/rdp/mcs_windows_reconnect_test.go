package rdp

// ADR-0071, the Windows validation, reconnecting. A session this client opened, then left by
// closing its connection, stays on the target, disconnected; a new connection with the same
// credentials should take it back: Windows says the user's session opened (Save Session Info), with
// the same session ID, and the screen shows what was typed before.
//
// The first connection opens the session, waits for its screen to settle, clicks into Notepad and
// types "rr", Enter, at a person's pace, then closes. The second connection reads the logon
// notification and the screen, kept as a PNG (reconnect-after.png).
//
//	RDP_WINDOWS=1 … go test ./pkg/rdp -run TestRDPWindowsIsolation_Reconnect -v

import (
	"context"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// logonSessionID reads the session ID of a Save Session Info logon notification: TS_LOGON_INFO
// (infoType 0, after the domain and user name fields) or TS_LOGON_INFO_VERSION_2 (infoType 1).
// -1 for any other packet, or a notification without one.
func logonSessionID(packet []byte) int64 {
	if len(packet) < 14 || packet[0] != 3 || packet[7] != mcsSendDataIndication {
		return -1
	}
	_, share, err := readPERLength(packet[13:])
	if err != nil || len(share) < 22 || binary.LittleEndian.Uint16(share[2:4])&0x0f != 7 || share[14] != 0x26 {
		return -1
	}
	switch binary.LittleEndian.Uint32(share[18:22]) {
	case 0: // cbDomain (4), Domain (52), cbUserName (4), UserName (512), SessionId
		if len(share) >= 22+572+4 {
			return int64(binary.LittleEndian.Uint32(share[22+572:]))
		}
	case 1: // Version (2), Size (4), SessionId
		if len(share) >= 22+6+4 {
			return int64(binary.LittleEndian.Uint32(share[22+6:]))
		}
	}
	return -1
}

// errInfoDriverNotReady is ERRINFO_CLOSE_STACK_ON_DRIVER_NOT_READY: "the display driver in the
// remote session did not report any status within the time allotted for startup". Windows itself
// gave up on its display driver, not on the client.
const errInfoDriverNotReady = 0x0f

// errorInfoText names a Set Error Info code for a failure message: the code, and the meaning of
// the codes this test has met on Windows.
func errorInfoText(code int64) string {
	switch {
	case code < 0:
		return "no Set Error Info"
	case code == errInfoDriverNotReady:
		return "Set Error Info 0x0000000F (ERRINFO_CLOSE_STACK_ON_DRIVER_NOT_READY: the session's display driver was not ready in time)"
	}
	return fmt.Sprintf("Set Error Info 0x%08X", code)
}

// reattachMayRetry decides, after a reconnection attempt whose stream ended, whether another one may
// follow. Before the session is handed back (no logon notification, no screen), Windows may still
// be taking the previous connection down: retry. After, only the cause Windows declares for its
// own display driver, ERRINFO_CLOSE_STACK_ON_DRIVER_NOT_READY, allows another attempt: seen on
// 11 December 2026 (run 48741263209, Windows Server 2022 32 bpp), session 8 handed back at
// 08:33:24.918 and closed at 08:33:26.994 with SetErrorInfo(0xf), the client having sent nothing.
// Any other end of the stream after a handover is a failure, never hidden by another logon.
func reattachMayRetry(handedBack bool, errorInfo int64) bool {
	return !handedBack || errorInfo == errInfoDriverNotReady
}

// initialSessionMayRetry permits another initial desktop attempt only when Windows explicitly
// reports ERRINFO_CLOSE_STACK_ON_DRIVER_NOT_READY. That diagnosis remains authoritative even if
// the server sent a logon notification or a few initial frames before its display driver failed;
// no user input has been sent yet, so retrying cannot replay an operator action. Every other
// disconnect remains a hard failure.
func initialSessionMayRetry(_ bool, errorInfo int64) bool {
	return errorInfo == errInfoDriverNotReady
}

type reconnectSession struct {
	session     *CredSSPClientSession
	done        func()
	framebuffer *RDPFramebuffer
	last        []byte
	sessionIDs  []int64
	assembler   rdpFastPathAssembler
	// others counts the slow-path PDUs read here that are not a logon notification: passed over,
	// where the codec may refuse them (PR #93), so said.
	others map[string]int
	// errorInfo is the last Set Error Info code Windows sent (-1: none), the reason it gives
	// before it closes the connection.
	errorInfo int64
}

func openReconnectSession(address, pin, name string, roots *x509.CertPool, user, password string) (*reconnectSession, error) {
	session, done, err := sequenceSession(address, pin, name, roots, user, password)
	if err != nil {
		return nil, err
	}
	settings := MCSClientSettings{DesktopWidth: 1280, DesktopHeight: 800, ClientName: "OpenBastion", Timeout: 15 * time.Second}
	for _, step := range sequenceSteps(settings, user, password, "") {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err := step.run(ctx, session)
		cancel()
		if err != nil {
			done()
			return nil, fmt.Errorf("%s: %w", step.name, err)
		}
	}
	caps := session.serverCapabilities
	framebuffer, err := NewRDPFramebuffer(caps.DesktopWidth, caps.DesktopHeight)
	if err != nil {
		done()
		return nil, err
	}
	return &reconnectSession{session: session, done: done, framebuffer: framebuffer, errorInfo: -1}, nil
}

// watch reads the stream until it is quiet for quiet, or until limit, keeping the last screen and
// the logon notifications' session IDs. Read here: a read that times out in ReadBitmapUpdate ends
// the session by design.
func (r *reconnectSession) watch(quiet, limit time.Duration) error {
	conn, caps := r.session.transport.Conn, r.session.serverCapabilities
	end := time.Now().Add(limit)
	for time.Now().Before(end) {
		_ = conn.SetReadDeadline(time.Now().Add(quiet))
		packet, err := readSlowOrFastPathPacket(conn)
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%w (%s)", err, errorInfoText(r.errorInfo))
		}
		if packet[0] == 3 {
			if id := logonSessionID(packet); id >= 0 {
				r.sessionIDs = append(r.sessionIDs, id)
			} else if code, ok := setErrorInfo(packet); ok {
				r.errorInfo = int64(code)
			} else if saveSessionInfo(packet) != "" {
				r.sessionIDs = append(r.sessionIDs, -1) // a logon notification without an ID
			} else {
				if r.others == nil {
					r.others = map[string]int{}
				}
				r.others[describeRDPServerPacket(packet)]++
			}
			continue
		}
		update, err := reassembleFastPath(&r.assembler, packet, caps)
		if errors.Is(err, errNotABitmapUpdate) {
			// Drawing orders and the like: what this reader does not draw, said like the slow-path
			// PDUs it does not know. Windows Server 2022 at 32 bpp, cloned (ADR-0173), sent
			// orders here in two runs of #414; the codec draws them (ReadBitmapUpdate).
			if r.others == nil {
				r.others = map[string]int{}
			}
			r.others[describeRDPServerPacket(packet)]++
			continue
		}
		if err != nil {
			return errors.New("refused: " + describeRDPServerPacket(packet))
		}
		if update == nil {
			continue
		}
		if message, err := r.framebuffer.Apply(*update, time.Now()); err == nil {
			r.last = message.PNG
		}
	}
	return nil
}

func (r *reconnectSession) send(events ...RDPInputEvent) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return r.session.SendInput(ctx, events, 10*time.Second)
}

func TestRDPWindowsIsolation_Reconnect(t *testing.T) {
	if os.Getenv("RDP_WINDOWS") == "" {
		t.Skip("RDP_WINDOWS not set: this test needs a Windows target (test/integration/testdata/rdp/windows)")
	}
	address, user, password := os.Getenv("RDP_WINDOWS_ADDRESS"), os.Getenv("RDP_WINDOWS_USER"), windowsCredentialForTest(t)
	pin, name := os.Getenv("RDP_WINDOWS_PIN"), os.Getenv("RDP_WINDOWS_SERVER_NAME")
	raw, err := os.ReadFile(os.Getenv("RDP_WINDOWS_CA_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(raw) {
		t.Fatal("RDP_WINDOWS_CA_FILE holds no certificate")
	}
	var report []string
	logf := func(format string, args ...any) {
		line := fmt.Sprintf(format, args...)
		t.Log(line)
		report = append(report, line)
	}
	defer func() {
		if dir := os.Getenv("RDP_WINDOWS_DUMP"); dir != "" {
			_ = os.WriteFile(filepath.Join(dir, "reconnect.txt"), []byte(strings.Join(report, "\n")+"\n"), 0o644)
		}
	}()

	var first *reconnectSession
	var firstErr error
	for attempt := 1; attempt <= 3; attempt++ {
		first, firstErr = openReconnectSession(address, pin, name, roots, user, password)
		if firstErr != nil {
			t.Fatalf("first connection: %v", firstErr)
		}
		firstErr = first.watch(8*time.Second, 90*time.Second)
		if firstErr == nil {
			break
		}
		handedBack := len(first.sessionIDs) > 0 || first.last != nil
		if !initialSessionMayRetry(handedBack, first.errorInfo) {
			first.done()
			t.Fatalf("first connection, screen: %v; session IDs %v; screen %t", firstErr, first.sessionIDs, first.last != nil)
		}
		logf("initial session attempt %d/3 rejected by Windows display startup: %v", attempt, firstErr)
		first.done()
		first = nil
		if attempt < 3 {
			time.Sleep(5 * time.Second)
		}
	}
	if first == nil {
		t.Fatalf("Windows did not initialize the initial display after 3 attempts: %v", firstErr)
	}
	caps := first.session.serverCapabilities
	x, y := caps.DesktopWidth/2, caps.DesktopHeight/2
	events := []RDPInputEvent{
		{Type: RDPInputMouse, PointerFlags: rdpPtrFlagsButton1 | rdpPtrFlagsDown, X: x, Y: y},
		{Type: RDPInputMouse, PointerFlags: rdpPtrFlagsButton1, X: x, Y: y},
	}
	for _, event := range events {
		if err := first.send(event); err != nil {
			first.done()
			t.Fatalf("click: %v", err)
		}
	}
	time.Sleep(time.Second)
	for _, code := range []byte{0x13, 0x13, 0x1c} { // r, r, Enter
		for _, released := range []bool{false, true} {
			if err := first.send(RDPInputEvent{Type: RDPInputScancode, Scancode: code, Released: released}); err != nil {
				first.done()
				t.Fatalf("keys: %v", err)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	if err := first.watch(5*time.Second, 20*time.Second); err != nil {
		logf("first connection, after the keys: %v", err)
	}
	logf("first connection: logon notifications, session IDs %v; other slow-path PDUs %v", first.sessionIDs, first.others)
	if dir := os.Getenv("RDP_WINDOWS_DUMP"); dir != "" && first.last != nil {
		_ = os.WriteFile(filepath.Join(dir, "reconnect-before.png"), first.last, 0o644)
	}
	first.done() // the session stays on the target, disconnected
	time.Sleep(5 * time.Second)

	// Windows may briefly close a reconnect that arrives while TermService is still
	// transitioning the previous transport to the disconnected state. Retry when the attempt
	// produced neither a logon notification nor a screen; once either is observed, a stream
	// error is a real failure and must not be hidden by another login, unless Windows says it
	// closed for its own display driver (reattachMayRetry).
	var second *reconnectSession
	var reconnectErr error
	for attempt := 1; attempt <= 3; attempt++ {
		second, reconnectErr = openReconnectSession(address, pin, name, roots, user, password)
		if reconnectErr == nil {
			reconnectErr = second.watch(8*time.Second, 90*time.Second)
			if reconnectErr == nil && len(second.sessionIDs) > 0 && second.last != nil {
				break
			}
			if reconnectErr == nil {
				reconnectErr = errors.New("no logon notification or screen")
			}
			handedBack := len(second.sessionIDs) > 0 || second.last != nil
			if !reattachMayRetry(handedBack, second.errorInfo) {
				second.done()
				t.Fatalf("second connection after partial reactivation: %v; session IDs %v; screen %t", reconnectErr, second.sessionIDs, second.last != nil)
			}
			second.done()
			second = nil
		}
		logf("reconnect attempt %d/3 did not reattach the session: %v", attempt, reconnectErr)
		if attempt < 3 {
			time.Sleep(5 * time.Second)
		}
	}
	if second == nil {
		t.Fatalf("the disconnected Windows session did not reattach after 3 attempts: %v", reconnectErr)
	}
	defer second.done()
	logf("second connection: logon notifications, session IDs %v; other slow-path PDUs %v; %s", second.sessionIDs, second.others, errorInfoText(second.errorInfo))
	if dir := os.Getenv("RDP_WINDOWS_DUMP"); dir != "" && second.last != nil {
		_ = os.WriteFile(filepath.Join(dir, "reconnect-after.png"), second.last, 0o644)
	}
	if len(second.sessionIDs) == 0 {
		t.Fatal("the second connection got no logon notification: Windows did not hand the session back")
	}
	if len(first.sessionIDs) > 0 && first.sessionIDs[0] >= 0 && second.sessionIDs[0] >= 0 && first.sessionIDs[0] != second.sessionIDs[0] {
		t.Errorf("session %d, then %d: a new session, not the disconnected one", first.sessionIDs[0], second.sessionIDs[0])
	}
}

func TestRDPWindowsIsolation_LogonSessionID(t *testing.T) {
	packet := func(infoType uint32, data []byte) []byte {
		share := make([]byte, 22, 22+len(data))
		binary.LittleEndian.PutUint16(share[2:4], rdpShareDataPDU)
		share[14] = 0x26
		binary.LittleEndian.PutUint32(share[18:22], infoType)
		share = append(share, data...)
		binary.LittleEndian.PutUint16(share[0:2], uint16(len(share)))
		mcs := appendPERLength([]byte{mcsSendDataIndication, 0, 1, 0x03, 0xeb, 0x70}, len(share))
		mcs = append(mcs, share...)
		out := append([]byte{3, 0, 0, 0, 2, 0xf0, 0x80}, mcs...)
		binary.BigEndian.PutUint16(out[2:4], uint16(len(out)))
		return out
	}
	v1 := make([]byte, 576)
	binary.LittleEndian.PutUint32(v1[572:], 3)
	v2 := make([]byte, 10)
	binary.LittleEndian.PutUint32(v2[6:], 7)
	for _, c := range []struct {
		packet []byte
		want   int64
	}{{packet(0, v1), 3}, {packet(1, v2), 7}, {packet(2, nil), -1}, {packet(0, v1[:100]), -1}, {[]byte{0, 5, 1, 0, 0}, -1}} {
		if got := logonSessionID(c.packet); got != c.want {
			t.Errorf("session ID %d, want %d", got, c.want)
		}
	}
}

func TestRDPWindowsIsolation_SetErrorInfo(t *testing.T) {
	packet := func(pduType2 byte, code uint32) []byte {
		share := make([]byte, 22)
		binary.LittleEndian.PutUint16(share[0:2], 22)
		binary.LittleEndian.PutUint16(share[2:4], rdpShareDataPDU)
		share[14] = pduType2
		binary.LittleEndian.PutUint32(share[18:22], code)
		mcs := appendPERLength([]byte{mcsSendDataIndication, 0, 1, 0x03, 0xeb, 0x70}, len(share))
		mcs = append(mcs, share...)
		out := append([]byte{3, 0, 0, 0, 2, 0xf0, 0x80}, mcs...)
		binary.BigEndian.PutUint16(out[2:4], uint16(len(out)))
		return out
	}
	// The reader records what setErrorInfo (mcs_windows_confirm_test.go) reads; it reads the
	// driver's code, and nothing from another PDU.
	if code, ok := setErrorInfo(packet(0x2f, errInfoDriverNotReady)); !ok || code != errInfoDriverNotReady {
		t.Errorf("Set Error Info: %d, %t", code, ok)
	}
	if _, ok := setErrorInfo(packet(0x26, errInfoDriverNotReady)); ok {
		t.Error("a Save Session Info read as an error")
	}
	if !strings.Contains(errorInfoText(errInfoDriverNotReady), "DRIVER_NOT_READY") || errorInfoText(-1) != "no Set Error Info" {
		t.Error("the failure message must name the cause")
	}
}

// Only Windows' explicit display-driver startup diagnosis allows another initial attempt, whether
// it arrives before or just after the first logon/screen notification. Other stream failures remain
// fatal so retries cannot conceal protocol or transport regressions.
func TestRDPWindowsIsolation_InitialSessionRetriesOnlyForDriverStartup(t *testing.T) {
	for _, c := range []struct {
		handedBack bool
		errorInfo  int64
		want       bool
	}{
		{false, errInfoDriverNotReady, true}, // Windows explicitly rejected the new desktop during driver startup
		{false, -1, false},                   // no server diagnosis: do not hide a failure
		{false, 5, false},                    // another server error: do not retry
		{true, errInfoDriverNotReady, true},  // Windows can report the startup failure after initial frames
		{true, -1, false},
	} {
		if got := initialSessionMayRetry(c.handedBack, c.errorInfo); got != c.want {
			t.Errorf("handed back %t, error info %d: retry %t, want %t", c.handedBack, c.errorInfo, got, c.want)
		}
	}
}

func TestRDPWindowsIsolation_ReattachRetriesOnlyForTheDisplayDriver(t *testing.T) {
	for _, c := range []struct {
		handedBack bool
		errorInfo  int64
		want       bool
	}{
		{false, -1, true},                   // not handed back yet: Windows still takes the previous down
		{false, 5, true},                    // the same, with a reason
		{true, errInfoDriverNotReady, true}, // run 48741263209
		{true, -1, false},                   // closed without a reason
		{true, 5, false},                    // replaced by another connection
		{true, 0x12, false},                 // another driver failure: not met, not allowed
	} {
		if got := reattachMayRetry(c.handedBack, c.errorInfo); got != c.want {
			t.Errorf("handed back %t, error info %d: retry %t, want %t", c.handedBack, c.errorInfo, got, c.want)
		}
	}
}

// reassembleFastPath decodes Fast-Path updates as the codec does (CI run #53: with
// TS_MULTIFRAGMENTUPDATE announced, Windows fragments them): nil while a sequence is incomplete,
// or for an update the screen stream ignores.
// errNotABitmapUpdate is a whole Fast-Path update this test's reader does not draw.
var errNotABitmapUpdate = errors.New("not a bitmap update")

func reassembleFastPath(a *rdpFastPathAssembler, packet []byte, caps RDPServerCapabilities) (*RDPBitmapUpdate, error) {
	code, fragmentation, piece, err := splitRDPFastPathUpdate(packet)
	if err != nil {
		return nil, err
	}
	whole, complete, err := a.add(code, fragmentation, piece)
	if err != nil || !complete || rdpFastPathCodeIsIgnored(code) {
		return nil, err
	}
	if code != rdpFastPathUpdateBitmap {
		return nil, errNotABitmapUpdate
	}
	if len(whole) < 2 || binary.LittleEndian.Uint16(whole[:2]) != rdpUpdateBitmap {
		return nil, ErrMCSConnection
	}
	update, err := parseRDPBitmapUpdateDataAt(whole[2:], caps.DesktopWidth, caps.DesktopHeight, caps.PreferredBitsPerPixel)
	return &update, err
}

// The reader of the reconnection draws bitmaps and passes over what it does not draw (drawing
// orders, sent by a cloned 2022 at 32 bpp in #414); a malformed packet stays refused.
func TestRDPWindowsIsolation_TheReconnectReaderPassesOverOrders(t *testing.T) {
	caps := RDPServerCapabilities{DesktopWidth: 1280, DesktopHeight: 800, PreferredBitsPerPixel: 32}
	// Fast-Path, one orders update (code 0), whole, of two bytes.
	orders := []byte{0x00, 0x07, 0x00, 0x02, 0x00, 0x01, 0x00}
	var a rdpFastPathAssembler
	if update, err := reassembleFastPath(&a, orders, caps); update != nil || !errors.Is(err, errNotABitmapUpdate) {
		t.Fatalf("orders: %v, %v", update, err)
	}
	malformed := []byte{0x00, 0x09, 0x00, 0x02, 0x00, 0x01, 0x00, 0x00}
	if _, err := reassembleFastPath(&a, malformed, caps); err == nil || errors.Is(err, errNotABitmapUpdate) {
		t.Fatalf("a length that is not the packet's: %v", err)
	}
}
