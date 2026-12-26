package engine

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/rdp"
)

// The clipboard of ADR-0096 (increment 1) against real servers: cliprdr announced and joined, the
// exchange that opens it, then a text copied from the target and a text pasted on it.

type clipboardLog struct {
	mu     sync.Mutex
	offers int
	texts  []string
	// screen is the target's screen as the updates drew it, for a failure's capture.
	screen *rdp.RDPFramebuffer
}

// capture writes the screen as the updates drew it to RDP_WINDOWS_DUMP, when set.
func (l *clipboardLog) capture(t *testing.T, name string) {
	t.Helper()
	dir := os.Getenv("RDP_WINDOWS_DUMP")
	l.mu.Lock()
	defer l.mu.Unlock()
	if dir == "" || l.screen == nil {
		return
	}
	frame, err := l.screen.Frame(time.Now())
	if err != nil {
		t.Logf("capture: %v", err)
		return
	}
	_ = os.WriteFile(filepath.Join(dir, name), frame.PNG, 0o644)
}

// editPoint is a point in Notepad's text: the centre of the first all-white square of the screen,
// whatever size and place earlier tests left its window at. ok is false when there is none.
func (l *clipboardLog) editPoint() (x, y uint16, ok bool) {
	img := l.picture()
	if img == nil {
		return 0, 0, false
	}
	return whiteSquareCentre(img, 120)
}

// picture is the screen as the updates drew it, nil when there is none.
func (l *clipboardLog) picture() image.Image {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.screen == nil {
		return nil
	}
	frame, err := l.screen.Frame(time.Now())
	if err != nil {
		return nil
	}
	img, err := png.Decode(bytes.NewReader(frame.PNG))
	if err != nil {
		return nil
	}
	return img
}

// whiteSquareCentre finds, scanning from the top left on an 8-pixel grid, the first side×side
// square whose every fourth pixel is white, and returns its centre. A window's text area is white;
// the desktop, the taskbar and the Start menu are not.
func whiteSquareCentre(img image.Image, side int) (uint16, uint16, bool) {
	b := img.Bounds()
	for y := b.Min.Y; y+side <= b.Max.Y; y += 8 {
	next:
		for x := b.Min.X; x+side <= b.Max.X; x += 8 {
			for dy := 0; dy < side; dy += 4 {
				for dx := 0; dx < side; dx += 4 {
					if !whitePixel(img, x+dx, y+dy) {
						continue next
					}
				}
			}
			return uint16(x + side/2), uint16(y + side/2), true
		}
	}
	return 0, 0, false
}

func whitePixel(img image.Image, x, y int) bool {
	r, g, b, _ := img.At(x, y).RGBA()
	return r>>8 >= 0xf8 && g>>8 >= 0xf8 && b>>8 >= 0xf8
}

// textAreaAround is Notepad's text area around a white point of it: the white run of the point's
// row, to the left as far as the rows just below it go (a text or the caret can stop the point's
// own), then the white run down its first column, the margin Notepad keeps clear of text. The
// title, the status bar, the taskbar and its clock, which change without a key, are outside.
func textAreaAround(img image.Image, x, y int) image.Rectangle {
	b := img.Bounds()
	if !(image.Point{X: x, Y: y}).In(b) || !whitePixel(img, x, y) {
		return image.Rectangle{}
	}
	area := image.Rect(x, y, x+1, y+1)
	for row := y; row < min(y+60, b.Max.Y) && whitePixel(img, x, row); row += 4 {
		left := x
		for left > b.Min.X && whitePixel(img, left-1, row) {
			left--
		}
		if whitePixel(img, left, y) {
			area.Min.X = min(area.Min.X, left)
		}
	}
	for area.Max.X < b.Max.X && whitePixel(img, area.Max.X, y) {
		area.Max.X++
	}
	for area.Min.Y > b.Min.Y && whitePixel(img, area.Min.X, area.Min.Y-1) {
		area.Min.Y--
	}
	for area.Max.Y < b.Max.Y && whitePixel(img, area.Min.X, area.Max.Y) {
		area.Max.Y++
	}
	return area
}

const (
	// A caret is one or two pixels wide and blinks whether or not a key arrived; the letter typed
	// is at least this many adjacent columns.
	letterMinColumns = 4
	// The letters of every attempt, side by side, stay within this square. A window opening over
	// Notepad changes more, and is not typing.
	letterMaxExtent = 64
)

// letterTyped says whether a letter appeared in area between two screens: a change too wide for the
// caret and too small for a window.
func letterTyped(before, after image.Image, area image.Rectangle) bool {
	if before == nil || after == nil || before.Bounds() != after.Bounds() {
		return false
	}
	var changed image.Rectangle
	run, widest := 0, 0
	for x := area.Min.X; x < area.Max.X; x++ {
		columnChanged := false
		for y := area.Min.Y; y < area.Max.Y; y++ {
			if whitePixel(before, x, y) != whitePixel(after, x, y) {
				columnChanged = true
				changed = changed.Union(image.Rect(x, y, x+1, y+1))
			}
		}
		if !columnChanged {
			run = 0
			continue
		}
		run++
		widest = max(widest, run)
	}
	return widest >= letterMinColumns && changed.Dx() <= letterMaxExtent && changed.Dy() <= letterMaxExtent
}

// notepadTypingAttempts bounds the clicks on Notepad before the clipboard is tested.
const notepadTypingAttempts = 5

// typeUntilSeen calls try, which clicks, types and says whether the screen shows it, until it does:
// at most limit times. It returns the number of attempts made. An error of try ends it at once.
func typeUntilSeen(limit int, try func(attempt int) (bool, error)) (int, error) {
	for attempt := 1; attempt <= limit; attempt++ {
		seen, err := try(attempt)
		if err != nil {
			return attempt, fmt.Errorf("attempt %d of %d to type in Notepad: %w", attempt, limit, err)
		}
		if seen {
			return attempt, nil
		}
	}
	return limit, fmt.Errorf("no letter showed in Notepad's text area after %d attempt(s), each a click then a key: the input did not reach it, and the clipboard was not tested", limit)
}

func (l *clipboardLog) offer() { l.mu.Lock(); l.offers++; l.mu.Unlock() }
func (l *clipboardLog) text(text string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.texts = append(l.texts, text)
	return nil
}
func (l *clipboardLog) snapshot() (int, []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.offers, append([]string(nil), l.texts...)
}

// openWithClipboard runs the connection sequence with cliprdr announced and the clipboard enabled
// both ways, and returns the session, its reader running in the background.
func openWithClipboard(t *testing.T, client *rdp.CredSSPClientSession, user, password string) (*clipboardLog, <-chan error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	t.Cleanup(client.Close)
	settings := rdp.MCSClientSettings{DesktopWidth: 1280, DesktopHeight: 800, ClientName: rdpClientName,
		Timeout: 15 * time.Second, ClipboardChannel: true}
	log := &clipboardLog{}
	var width, height uint16
	steps := []rdpConnectionStep{
		{"MCS connect", func() error { _, e := client.ConnectMCS(ctx, settings); return e }},
		{"MCS channels", func() error {
			if e := client.EnableClipboard(true, true, log.offer, log.text); e != nil {
				return e
			}
			_, e := client.ConnectMCSChannels(ctx, 15*time.Second)
			return e
		}},
		{"client info", func() error {
			return client.SendClientInfo(ctx, rdp.RDPClientInfo{Username: user, Password: []byte(password)}, 15*time.Second)
		}},
		{"licensing", func() error { return client.CompleteLicensing(ctx, 15*time.Second) }},
		{"capabilities", func() error {
			capabilities, e := client.ExchangeCapabilities(ctx, 15*time.Second)
			width, height = capabilities.DesktopWidth, capabilities.DesktopHeight
			return e
		}},
		{"finalization", func() error { _, e := client.FinalizeConnection(ctx, 15*time.Second); return e }},
	}
	if err := runRDPConnectionSteps(ctx, steps); err != nil {
		t.Fatalf("the connection with cliprdr announced: %v", err)
	}
	if names := client.StaticChannels(); len(names) != 1 || names[0] != rdp.RDPChannelClipboard {
		t.Fatalf("channels joined: %q, want cliprdr", names)
	}
	stopped := make(chan error, 1)
	screen, err := rdp.NewRDPFramebuffer(width, height)
	if err != nil {
		t.Fatal(err)
	}
	log.screen = screen
	go func() {
		for {
			update, err := client.ReadBitmapUpdate(ctx, 2*time.Minute)
			if err != nil {
				stopped <- err
				return
			}
			if len(update.Rectangles) > 0 {
				log.mu.Lock()
				_ = log.screen.Draw(update)
				log.mu.Unlock()
			}
		}
	}()
	return log, stopped
}

func TestRDPInterop_Clipboard(t *testing.T) {
	target := startRDPInteropTarget(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	client, err := target.authenticate(ctx, rdpInteropPassword)
	if err != nil {
		t.Fatalf("%v\n%s", err, target.logs(t))
	}
	_, stopped := openWithClipboard(t, client, rdpInteropUser, rdpInteropPassword)
	// FreeRDP's shadow server opens the clipboard, or does not: either way the session goes on, and
	// a text offered is not refused.
	time.Sleep(3 * time.Second)
	t.Logf("FreeRDP opened its clipboard: %v", client.ClipboardReady())
	if err := client.OfferClipboardText(ctx, "offered by OpenBastion"); err != nil {
		t.Fatalf("offering a text: %v", err)
	}
	select {
	case err := <-stopped:
		t.Fatalf("the session ended: %v\n%s", err, target.logs(t))
	case <-time.After(3 * time.Second):
	}
}

// sendKeys types a chord of Set-1 scancodes, pressed then released (E0-prefixed codes extended).
func sendKeys(t *testing.T, client *rdp.CredSSPClientSession, chord []uint16) {
	t.Helper()
	var events []rdp.RDPInputEvent
	key := func(code uint16, released bool) rdp.RDPInputEvent {
		return rdp.RDPInputEvent{Type: rdp.RDPInputScancode, Scancode: byte(code), Extended: code>>8 == 0xe0, Released: released}
	}
	for _, code := range chord {
		events = append(events, key(code, false))
	}
	for i := len(chord) - 1; i >= 0; i-- {
		events = append(events, key(chord[i], true))
	}
	if err := client.SendInput(context.Background(), events, 5*time.Second); err != nil {
		t.Fatalf("keys % x: %v", chord, err)
	}
	time.Sleep(300 * time.Millisecond)
}

// sameOnBothLayouts are letters at the same place in QWERTY and AZERTY, by their Set-1 scancode:
// a marker typed with them reads the same on the en-US and the fr-FR targets.
var sameOnBothLayouts = map[rune]uint16{'e': 0x12, 'r': 0x13, 't': 0x14, 'y': 0x15, 'u': 0x16, 'i': 0x17, 'o': 0x18,
	'p': 0x19, 's': 0x1f, 'd': 0x20, 'f': 0x21, 'g': 0x22, 'h': 0x23, 'j': 0x24, 'k': 0x25, 'l': 0x26,
	'x': 0x2d, 'c': 0x2e, 'v': 0x2f, 'b': 0x30, 'n': 0x31}

// The clipboard against Windows: Notepad's text copied (Ctrl+A, Ctrl+C), then a text pasted
// (Ctrl+End, Ctrl+V) and copied back. Before the logoff test, which closes the session.
func clipboardAgainstWindows(t *testing.T, client *rdp.CredSSPClientSession, user, password string) {
	t.Helper()
	log, stopped := openWithClipboard(t, client, user, password)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	waitFor := func(what string, done func() bool) {
		t.Helper()
		for deadline := time.Now().Add(30 * time.Second); !done(); {
			select {
			case err := <-stopped:
				t.Fatalf("the session ended waiting for %s: %v", what, err)
			default:
			}
			if time.Now().After(deadline) {
				offers, texts := log.snapshot()
				log.capture(t, "clipboard-failed.png")
				t.Fatalf("waited 30 s for %s: %d offer(s), %d text(s); %s (screen in clipboard-failed.png)",
					what, offers, len(texts), client.ClipboardDiagnostics())
			}
			time.Sleep(250 * time.Millisecond)
		}
	}
	for deadline := time.Now().Add(10 * time.Second); !client.ClipboardReady(); {
		select {
		case err := <-stopped:
			t.Fatalf("the session ended waiting for Windows' clipboard: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("Windows did not open its clipboard (no Monitor Ready) in 10 s")
		}
		time.Sleep(250 * time.Millisecond)
	}
	// A session can report the clipboard channel ready before the interactive shell and Notepad
	// have painted the desktop. Do not send input to a guessed coordinate on a black/empty frame:
	// wait for the text area that proves the window is actually ready.
	var x, y uint16
	for deadline := time.Now().Add(60 * time.Second); ; {
		var found bool
		x, y, found = log.editPoint()
		if found {
			break
		}
		select {
		case err := <-stopped:
			t.Fatalf("the session ended waiting for Notepad's text area: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			log.capture(t, "clipboard-failed.png")
			t.Fatalf("Notepad's text area did not appear within 60 s; refusing to send clipboard input to an unready desktop: %s (screen in clipboard-failed.png)",
				withoutNotepad(log.picture(), client.LogonNotified()))
		}
		time.Sleep(250 * time.Millisecond)
	}
	// Windows can lose the click and every key, or give Notepad the focus only while the marker is
	// typed and lose its first letters (both in CI, 23 December 2026). So one letter is typed first
	// and looked for on the screen, clicking again without it; the marker follows once it shows.
	// Only this is retried: once the letter shows, a copy without an offer is the clipboard's failure.
	attempts, err := typeUntilSeen(notepadTypingAttempts, func(attempt int) (bool, error) {
		if nowX, nowY, found := log.editPoint(); found {
			x, y = nowX, nowY
		}
		for _, buttons := range []rdp.RDPInputEvent{
			{Type: rdp.RDPInputMouse, PointerFlags: 0x9000, X: x, Y: y}, // PTRFLAGS_DOWN | PTRFLAGS_BUTTON1
			{Type: rdp.RDPInputMouse, PointerFlags: 0x1000, X: x, Y: y}, // PTRFLAGS_BUTTON1
		} {
			if err := client.SendInput(ctx, []rdp.RDPInputEvent{buttons}, 5*time.Second); err != nil {
				return false, err
			}
		}
		time.Sleep(time.Second)
		// After the click's own effects, so that what changes next is the key's.
		before := log.picture()
		if before == nil {
			return false, nil
		}
		area := textAreaAround(before, int(x), int(y))
		sendKeys(t, client, []uint16{sameOnBothLayouts['x']})
		for deadline := time.Now().Add(3 * time.Second); ; {
			if letterTyped(before, log.picture(), area) {
				return true, nil
			}
			select {
			case err := <-stopped:
				return false, fmt.Errorf("the session ended: %w", err)
			default:
			}
			if time.Now().After(deadline) {
				t.Logf("attempt %d of %d: the letter typed does not show in Notepad", attempt, notepadTypingAttempts)
				log.capture(t, fmt.Sprintf("clipboard-0-attempt-%d.png", attempt))
				return false, nil
			}
			time.Sleep(250 * time.Millisecond)
		}
	})
	if err != nil {
		log.capture(t, "clipboard-failed.png")
		t.Fatalf("%v (screen in clipboard-failed.png)", err)
	}
	t.Logf("typing seen in Notepad on attempt %d of %d", attempts, notepadTypingAttempts)
	letters := "ertyuiopsdfghjklxcvbn"
	marker := "obclip"
	for n := time.Now().UnixNano(); len(marker) < 14; n /= int64(len(letters)) {
		marker += string(letters[n%int64(len(letters))])
	}
	sendKeys(t, client, []uint16{0x1c}) // a line of its own
	for _, r := range marker {
		sendKeys(t, client, []uint16{sameOnBothLayouts[r]})
	}
	selectAll := []uint16{0x1d, 0x1e} // Ctrl+A
	if os.Getenv("RDP_WINDOWS_KEYBOARD") == "fr-FR" {
		selectAll = []uint16{0x1d, 0x10} // A sits where Q does in AZERTY
	}
	sendKeys(t, client, selectAll)
	sendKeys(t, client, []uint16{0x1d, 0x2e}) // Ctrl+C
	log.capture(t, "clipboard-1-copied.png")
	waitFor(fmt.Sprintf("Windows to offer the text it copied (typing seen in Notepad on attempt %d of %d)", attempts, notepadTypingAttempts), func() bool { offers, _ := log.snapshot(); return offers > 0 })
	if err := client.RequestClipboardText(ctx); err != nil {
		t.Fatalf("asking for the text: %v", err)
	}
	waitFor("the text copied", func() bool { _, texts := log.snapshot(); return len(texts) > 0 })
	_, texts := log.snapshot()
	t.Logf("copied from Windows: %d characters, the marker %v", len([]rune(texts[0])), strings.Contains(texts[0], marker))
	if !strings.Contains(texts[0], marker) {
		t.Fatalf("the copied text does not hold %q", marker)
	}
	// Paste: a text offered, Notepad's text replaced by it (Ctrl+A, Ctrl+V), then copied back.
	pasted := "Pasted by OpenBastion: " + marker + " é €"
	if err := client.OfferClipboardText(ctx, pasted); err != nil {
		t.Fatalf("offering a text: %v", err)
	}
	time.Sleep(time.Second)
	sendKeys(t, client, selectAll)
	sendKeys(t, client, []uint16{0x1d, 0x2f}) // Ctrl+V
	time.Sleep(time.Second)
	sendKeys(t, client, selectAll)
	sendKeys(t, client, []uint16{0x1d, 0x2e}) // Ctrl+C
	waitFor("Windows to offer the text pasted", func() bool { offers, _ := log.snapshot(); return offers > 1 })
	if err := client.RequestClipboardText(ctx); err != nil {
		t.Fatalf("asking for the text again: %v", err)
	}
	waitFor("the pasted text, copied back", func() bool { _, texts := log.snapshot(); return len(texts) > 1 })
	_, texts = log.snapshot()
	if !strings.Contains(texts[len(texts)-1], pasted) {
		t.Fatalf("Notepad holds %q after the paste, want %q", texts[len(texts)-1], pasted)
	}
	t.Logf("pasted on Windows and copied back: %q", pasted)
}
