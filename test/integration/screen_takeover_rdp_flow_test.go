package integration_test

// ADR-0206, increment (e): a takeover of an RDP session, on the stack of screen_takeover_flow_test.go,
// against a real FreeRDP server (RDP_INTEROP, make test-rdp-recording). Its terminal shows what is
// typed: a key that arrived changes the picture, a key held back leaves it as it was. Then against a
// real Windows (windows-rdp.yml), whose Notepad says exactly what it received, and in which order.

import (
	"image/color"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func newRDPTakeoverTarget(t *testing.T) takeoverTarget {
	t.Helper()
	target := startFreeRDPTarget(t, repoRoot(t))
	return takeoverTarget{protocol: "rdp", address: target.address, user: freeRDPUser, password: freeRDPPassword, certPEM: target.certPEM,
		pin: &pinnedTarget{fingerprint: target.pin, domain: freeRDPName}}
}

// quiet waits for the picture to stay as it is, and returns how many changed it so far.
func (s *takeoverScreen) quiet(t *testing.T) int {
	t.Helper()
	for before, limit := s.count(1, 4), time.Now().Add(20*time.Second); ; before = s.count(1, 4) {
		time.Sleep(2 * time.Second)
		if s.count(1, 4) == before {
			return before
		}
		if time.Now().After(limit) {
			t.Fatal("the picture does not settle")
		}
	}
}

func (s *takeoverScreen) scancode(t *testing.T, code uint16) {
	t.Helper()
	writeScreen(t, s.conn, inputScancode(code, true))
	writeScreen(t, s.conn, inputScancode(code, false))
}

func TestTakeoverFlow_RDP(t *testing.T) {
	if os.Getenv("RDP_INTEROP") == "" {
		t.Skip("RDP_INTEROP not set: requires the real FreeRDP target")
	}
	b := startTakeoverBenchFor(t, newRDPTakeoverTarget)
	const keyA, keyB = 0x1e, 0x30

	// types says that a key of who changes the picture that both see.
	types := func(t *testing.T, who string, from *takeoverScreen, code uint16, seen ...*takeoverScreen) {
		t.Helper()
		before := make([]int, len(seen))
		for i, screen := range seen {
			before[i] = screen.quiet(t)
		}
		from.scancode(t, code)
		for i, screen := range seen {
			waitUntil(t, 10*time.Second, who+"'s key on the screen", func() bool { return screen.count(1, 4) > before[i] })
		}
	}

	// The terminal has the keyboard while the pointer is on it: no window manager gives it the focus.
	focused := func(t *testing.T) (string, *takeoverScreen) {
		t.Helper()
		session, owner := b.session(t)
		owner.quiet(t)
		writeScreen(t, owner.conn, inputPointer(100, 100, 0))
		return session, owner
	}

	t.Run("shared, then given back by the administrator", func(t *testing.T) {
		session, owner := focused(t)
		admin, request, screen := b.take(t, session, "shared", 5)
		screen.mu.Lock()
		hello := screen.seen[0]
		screen.mu.Unlock()
		if hello.helloProtocol != 1 || hello.helloSession != session || hello.helloPasteKey != nil || hello.helloFlags&helloPaste != 0 {
			t.Fatalf("HELLO of the administrator: %+v", hello)
		}
		types(t, "the requester", owner, keyA, owner, screen)
		types(t, "the administrator", screen, keyB, owner, screen)
		if status, raw := b.haAPI.in(t).call(admin.token, http.MethodPost, "/sessions/"+session+"/takeover-requests/"+request+"/restore", nil); status != http.StatusOK {
			t.Fatalf("restore: %d %s", status, raw)
		}
		screen.waitClosed(t, 5*time.Second, "after the restitution")
		types(t, "the requester, alone again,", owner, keyA, owner)
		if got := strings.Join(b.authors(t, session, request), " "); got != "requester:0:false requester:2:true administrator:2:true system:0:true requester:2:false" {
			t.Errorf("the recording says %q", got)
		}
	})

	t.Run("exclusive: the requester's keys change nothing, until the administrator leaves", func(t *testing.T) {
		session, owner := focused(t)
		_, request, screen := b.take(t, session, "exclusive", 5)
		before := screen.quiet(t)
		owner.scancode(t, keyA)
		waitUntil(t, 10*time.Second, "the refusal in the audit", func() bool { return b.audited(t, "session.takeover_input_refused", session) == 1 })
		if after := screen.quiet(t); after != before {
			t.Fatalf("a suspended requester typed: %d picture(s), then %d", before, after)
		}
		types(t, "the administrator", screen, keyB, owner, screen)
		_ = screen.conn.CloseNow()
		waitUntil(t, 5*time.Second, "the control to come back", func() bool { return b.status(t, b.api, b.stepUpToken, session) == "revoked" })
		if got := b.reason(t, request); got != "admin_disconnected" {
			t.Errorf("reason %q", got)
		}
		types(t, "the requester, alone again,", owner, keyA, owner)
	})
}

// notepad is the middle of Notepad's text: the first white square of 120 pixels below the top 30% of
// the screen, as the browser tests of screen_rdp_clipboard_browser_test.go find it.
func (s *takeoverScreen) notepad(t *testing.T) (x, y uint16) {
	t.Helper()
	var view screenView
	read := 0
	for deadline := time.Now().Add(2 * time.Minute); time.Now().Before(deadline); time.Sleep(time.Second) {
		s.mu.Lock()
		fresh := append([]screenMessage(nil), s.seen[read:]...)
		s.mu.Unlock()
		read += len(fresh)
		for _, m := range fresh {
			m.png = m.raw[32:]
			view.apply(t, m)
		}
		if view.screen == nil {
			continue
		}
		width, height := view.screen.Bounds().Dx(), view.screen.Bounds().Dy()
		white := func(x0, y0 int) bool {
			for y := y0; y < y0+120; y += 4 {
				for x := x0; x < x0+120; x += 4 {
					if c := view.screen.At(x, y).(color.RGBA); c.R < 248 || c.G < 248 || c.B < 248 {
						return false
					}
				}
			}
			return true
		}
		for y := height * 3 / 10; y+120 <= height; y += 8 {
			for x := 0; x+120 <= width; x += 8 {
				if white(x, y) {
					return uint16(x + 60), uint16(y + 60)
				}
			}
		}
	}
	t.Fatal("no Notepad on the screen")
	return 0, 0
}

func TestTakeoverFlow_RDPWindows(t *testing.T) {
	if os.Getenv("RDP_WINDOWS") == "" {
		t.Skip("RDP_WINDOWS not set: this test needs a Windows target (test/integration/testdata/rdp/windows)")
	}
	freshWindowsSession(t)
	b := startTakeoverBenchFor(t, func(t *testing.T) takeoverTarget {
		certPEM, err := os.ReadFile(os.Getenv("RDP_WINDOWS_CA_FILE"))
		if err != nil {
			t.Fatalf("RDP_WINDOWS_CA_FILE: %v", err)
		}
		return takeoverTarget{protocol: "rdp", address: os.Getenv("RDP_WINDOWS_ADDRESS"), user: os.Getenv("RDP_WINDOWS_USER"), password: windowsCredentialForTest(t), certPEM: certPEM,
			pin: &pinnedTarget{fingerprint: os.Getenv("RDP_WINDOWS_PIN"), domain: os.Getenv("RDP_WINDOWS_SERVER_NAME")}, proxyEnv: []string{"SCREEN_CLIPBOARD=true"}}
	})
	// The copy back is Notepad's witness (ADR-0096).
	if status := gatewayCreatePolicy(t, b.gatewayURL, b.adminToken, "takeover-clipboard-from", "rdp-ops", "clipboard:from-target:*", "allow", "test"); status != http.StatusCreated {
		t.Fatalf("clipboard policy: %d", status)
	}
	const keyA, keyB, keyC, keyD, keyE, keyControl = 0x1e, 0x30, 0x2e, 0x20, 0x12, 0x1d // US layout
	session, owner := b.session(t)
	control := func(code uint16) {
		writeScreen(t, owner.conn, inputScancode(keyControl, true))
		owner.scancode(t, code)
		writeScreen(t, owner.conn, inputScancode(keyControl, false))
		time.Sleep(500 * time.Millisecond)
	}
	x, y := owner.notepad(t)
	for _, buttons := range []byte{0, 1, 0} {
		writeScreen(t, owner.conn, inputPointer(x, y, buttons))
	}
	time.Sleep(time.Second)
	control(keyA) // what is typed next replaces what Notepad holds

	// typed waits for the record of a key of the current takeover: two channels keep no order between them.
	typed := func(from *takeoverScreen, code uint16, kind, request string) {
		t.Helper()
		from.scancode(t, code)
		waitUntil(t, 10*time.Second, "the "+kind+"'s key on the record", func() bool {
			return strings.Contains(strings.Join(b.authors(t, session, request), " "), kind+":2:true")
		})
	}
	restore := func(admin *takeoverAdmin, request string, screen *takeoverScreen) {
		t.Helper()
		if status, raw := b.haAPI.in(t).call(admin.token, http.MethodPost, "/sessions/"+session+"/takeover-requests/"+request+"/restore", nil); status != http.StatusOK {
			t.Fatalf("restore: %d %s", status, raw)
		}
		screen.waitClosed(t, 5*time.Second, "after the restitution")
	}
	admin, request, screen := b.take(t, session, "shared", 5)
	typed(owner, keyA, "requester", request)
	typed(screen, keyB, "administrator", request)
	restore(admin, request, screen)

	admin, request, screen = b.take(t, session, "exclusive", 5)
	owner.scancode(t, keyC)
	waitUntil(t, 10*time.Second, "the refusal in the audit", func() bool { return b.audited(t, "session.takeover_input_refused", session) == 1 })
	typed(screen, keyD, "administrator", request)
	restore(admin, request, screen)

	owner.scancode(t, keyE)
	time.Sleep(time.Second)
	control(keyA)
	control(keyC)
	var copied string
	waitUntil(t, 60*time.Second, "Notepad's text", func() bool {
		owner.mu.Lock()
		defer owner.mu.Unlock()
		for _, m := range owner.seen {
			if m.kind == 5 && len(m.raw) > 36 && m.raw[32] == 2 {
				copied = strings.TrimSpace(string(m.raw[36:]))
			}
		}
		return copied != ""
	})
	if copied != "abde" {
		t.Fatalf("Windows received %q, want \"abde\": the requester, the administrator, nothing of a suspended requester, the administrator, the requester", copied)
	}
}
