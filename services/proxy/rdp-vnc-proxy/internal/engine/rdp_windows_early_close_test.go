package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/screenstream"
)

// The black screen of the Windows CI (NOTES_SANDBOX.md, 25 December 2026): after
// TestRDPWindows_Resize, which closes its connection at the first frame of the new size, the next
// connections to the same Windows session showed a black desktop until that session was logged off,
// in 9 jobs of 151 on Windows Server 2022.
//
// Two causes were possible, and this test tells them apart: the connection closed while Windows
// applies the new size, or closed before Windows says the session is open (Save Session Info),
// which comes some 300 ms after the first frame, resize or not. Each cycle opens the session,
// closes it as one arm says, opens it again and looks at the screen.
type earlyCloseArm struct {
	name string
	// resizeAt asks for another size: never, as the session opens, or once it is open and quiet.
	resizeAt string
	// closeAt is when the connection closes: "frame" at the first frame of the new size, or shortly
	// after the first one without a resize; "logon" once Windows also said the session is open.
	closeAt string
}

var earlyCloseArms = []earlyCloseArm{
	{"resize-cut", "open", "frame"}, // what TestRDPWindows_Resize does
	{"resize-logon", "open", "logon"},
	{"cut", "never", "frame"},
	{"late-resize-cut", "logon", "frame"},
}

// earlyCloseResult is one cycle, a line of early-close.jsonl.
type earlyCloseResult struct {
	Arm   string `json:"arm"`
	Cycle int    `json:"cycle"`
	// ClosedAfterMS is counted from the first frame; NotifiedAtClose is whether Windows had said
	// the session is open when the connection closed.
	ClosedAfterMS   int64 `json:"closed_after_ms"`
	NotifiedAtClose bool  `json:"notified_at_close"`
	// The connection opened next: whether Windows said the session is open within the limit, when,
	// and the share of the screen that is not black.
	ReopenNotified   bool    `json:"reopen_notified"`
	ReopenNotifiedMS int64   `json:"reopen_notified_ms"`
	Lit              float64 `json:"lit"`
	Black            bool    `json:"black"`
	Recovery         string  `json:"recovery,omitempty"`
	At               string  `json:"at"`
}

// litFraction is the share of a frame's pixels, one in 16, that are not black. A black desktop is 0;
// Windows' own desktop, its logon screen and "Please wait" are not.
func litFraction(m screenstream.Message) (float64, error) {
	img, err := png.Decode(bytes.NewReader(m.PNG))
	if err != nil {
		return 0, err
	}
	b := img.Bounds()
	lit, seen := 0, 0
	for y := b.Min.Y; y < b.Max.Y; y += 4 {
		for x := b.Min.X; x < b.Max.X; x += 4 {
			seen++
			if r, g, bl, _ := img.At(x, y).RGBA(); r>>8 > 8 || g>>8 > 8 || bl>>8 > 8 {
				lit++
			}
		}
	}
	if seen == 0 {
		return 0, fmt.Errorf("an empty frame")
	}
	return float64(lit) / float64(seen), nil
}

const (
	// earlyCloseReopenLimit is how long the reopened session has to show a desktop: Windows says a
	// healthy one is open within 1.6 s of the first frame (290 measures in CI).
	earlyCloseReopenLimit = 10 * time.Second
	// blackLit: below, the screen is black. The pointer, drawn or not, is far under it.
	blackLit = 0.005
)

func TestRDPWindows_EarlyCloseLeavesTheSessionUsable(t *testing.T) {
	cycles, _ := strconv.Atoi(os.Getenv("RDP_WINDOWS_EARLY_CLOSE_CYCLES"))
	if cycles <= 0 {
		t.Skip("RDP_WINDOWS_EARLY_CLOSE_CYCLES not set: hundreds of reconnections, asked for by hand (windows-rdp.yml, early_close_cycles)")
	}
	target := windowsTarget(t)
	budget := 60 * time.Minute
	if v, err := time.ParseDuration(os.Getenv("RDP_WINDOWS_EARLY_CLOSE_BUDGET")); err == nil && v > 0 {
		budget = v
	}
	end := time.Now().Add(budget)
	dir := os.Getenv("RDP_WINDOWS_DUMP")
	var out *os.File
	if dir != "" {
		var err error
		if out, err = os.Create(filepath.Join(dir, "early-close.jsonl")); err != nil {
			t.Fatal(err)
		}
		defer out.Close()
	}

	open := func() proxycore.ScreenSession {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		cred, err := proxycore.NewCredentialFetcher(testMetadataVault{fetched: proxycore.Fetched{
			Type: "password", Material: []byte(target.password), TargetHost: target.address,
			TargetUser: target.user, TLSCertificateSHA256: target.pin, TargetDomain: target.name,
		}}, "rdp-vnc-proxy").Fetch(ctx, "one-use")
		if err != nil {
			t.Fatal(err)
		}
		// As TestRDPWindows_Resize opens it.
		session, err := (&RDPCodec{Dial: plainDial, TLSRoots: target.roots, DialTimeout: 15 * time.Second, DrawPointer: true,
			FrameInterval: 50 * time.Millisecond, Resize: true}).Open(ctx, cred)
		if err != nil {
			t.Fatalf("opening the screen of Windows: %v", err)
		}
		return session
	}
	next := func(session proxycore.ScreenSession, limit time.Duration) (screenstream.Message, bool) {
		t.Helper()
		select {
		case m, ok := <-session.Frames():
			if !ok {
				t.Fatalf("the stream ended: %v", session.Err())
			}
			return m, true
		case <-time.After(limit):
			return screenstream.Message{}, false
		}
	}
	// quiet reads until nothing comes for d, at most limit, and returns the last frame.
	quiet := func(session proxycore.ScreenSession, last screenstream.Message, d, limit time.Duration) screenstream.Message {
		t.Helper()
		for deadline := time.Now().Add(limit); time.Now().Before(deadline); {
			m, ok := next(session, d)
			if !ok {
				break
			}
			last = m
		}
		return last
	}
	// look opens the session and says what it shows: whether Windows said it is open, and its frame.
	look := func(session proxycore.ScreenSession, limit time.Duration) (notified bool, after time.Duration, lit float64, frame screenstream.Message) {
		t.Helper()
		first, ok := next(session, 30*time.Second)
		if !ok {
			return false, 0, 0, frame
		}
		start := time.Now()
		last, err := waitForWindowsLogon(session.Frames(), windowsLogonNotified(t, session), limit)
		after = time.Since(start)
		if last.PNG == nil {
			last = first
		}
		frame = quiet(session, last, 500*time.Millisecond, 3*time.Second)
		lit, decodeErr := litFraction(frame)
		if decodeErr != nil {
			t.Fatal(decodeErr)
		}
		return err == nil, after, lit, frame
	}

	// healthy brings the session to a desktop, logging off the one a cycle left black.
	healthy := func() {
		t.Helper()
		for deadline := time.Now().Add(4 * time.Minute); ; {
			session := open()
			notified, _, lit, _ := look(session, 60*time.Second)
			session.Close()
			if notified && lit > blackLit {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("no desktop after a logoff: open %v, %.3f of the screen lit", notified, lit)
			}
			time.Sleep(5 * time.Second)
		}
	}
	logoff := func() {
		t.Helper()
		shared := os.Getenv("RDP_WINDOWS_SHARED")
		if shared == "" {
			t.Fatal("RDP_WINDOWS_SHARED not set: a black session can only be logged off through the share")
		}
		done := filepath.Join(shared, "logoff-done.txt")
		_ = os.Remove(done)
		id, asked := fmt.Sprintf("openbastion-early-close-%d", time.Now().UnixNano()), time.Now()
		if err := os.WriteFile(filepath.Join(shared, "logoff-request"), []byte(id+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(2 * time.Minute); ; time.Sleep(time.Second) {
			if data, err := os.ReadFile(done); err == nil && logoffMarkerAcknowledgesRequest(data, id, asked) {
				_ = os.Remove(filepath.Join(shared, "logoff-request"))
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("Windows did not acknowledge the logoff of a black session within 2 minutes")
			}
		}
	}
	// revive says what brings a black session back, short of a logoff: time, a connection left
	// open, a new size, Ctrl+Alt+Del. What an operator could do about it.
	revive := func(name string) string {
		t.Helper()
		var tried []string
		note := func(what string, notified bool, lit float64) bool {
			tried = append(tried, fmt.Sprintf("%s: open %v, lit %.3f", what, notified, lit))
			return lit > blackLit
		}
		session := open()
		defer func() { session.Close() }()
		notified, _, lit, frame := look(session, 20*time.Second)
		if dir != "" {
			_ = os.WriteFile(filepath.Join(dir, name+"-reconnected.png"), frame.PNG, 0o644)
		}
		if note("reconnected, 20 s", notified, lit) {
			return strings.Join(tried, "; ")
		}
		isOpen := windowsLogonNotified(t, session)
		judge := func(what string) bool {
			frame = quiet(session, frame, 3*time.Second, 10*time.Second)
			lit, err := litFraction(frame)
			if err != nil {
				t.Fatal(err)
			}
			return note(what, isOpen(), lit)
		}
		if err := session.Input(screenstream.InputEvent{Type: screenstream.InputResize, X: 1024, Y: 768}); err != nil {
			t.Fatal(err)
		}
		if judge("a new size") {
			return strings.Join(tried, "; ")
		}
		for _, flags := range []uint8{screenstream.KeyPressed, screenstream.KeyReleased} {
			for _, code := range []uint16{0x1d, 0x38, 0xe053} { // Ctrl, Alt, Del
				if err := session.Input(screenstream.InputEvent{Type: screenstream.InputKey, Scancode: code, Flags: flags}); err != nil {
					t.Fatal(err)
				}
			}
		}
		judge("Ctrl+Alt+Del")
		if dir != "" {
			_ = os.WriteFile(filepath.Join(dir, name+"-ctrl-alt-del.png"), frame.PNG, 0o644)
		}
		return strings.Join(tried, "; ")
	}

	seed := time.Now().UnixNano()
	random := rand.New(rand.NewSource(seed))
	t.Logf("%d cycle(s) of %d arm(s), %v at most, seed %d", cycles, len(earlyCloseArms), budget, seed)
	healthy()
	blacks, runs := map[string]int{}, map[string]int{}
	early, earlyBlack, late, lateBlack := 0, 0, 0, 0
	recovered := 0
cycle:
	for n := 1; n <= cycles; n++ {
		// Every arm once a cycle, in a random order: what drifts in the guest drifts for all.
		for _, i := range random.Perm(len(earlyCloseArms)) {
			if time.Now().After(end) {
				t.Logf("the budget of %v is spent at cycle %d", budget, n)
				break cycle
			}
			arm := earlyCloseArms[i]
			result := earlyCloseResult{Arm: arm.name, Cycle: n, At: time.Now().UTC().Format(time.RFC3339Nano)}
			session := open()
			notified := windowsLogonNotified(t, session)
			first, ok := next(session, 30*time.Second)
			if !ok {
				t.Fatalf("%s: no frame in 30 s: %v", arm.name, session.Err())
			}
			start := time.Now()
			if arm.resizeAt == "logon" {
				if _, err := waitForWindowsLogon(session.Frames(), notified, 30*time.Second); err != nil {
					t.Fatalf("%s: %v", arm.name, err)
				}
				quiet(session, first, time.Second, 5*time.Second)
			}
			if arm.resizeAt == "never" {
				// The delays the resize had in the jobs that failed: 63 to 201 ms.
				for deadline := time.Now().Add(time.Duration(60+random.Intn(141)) * time.Millisecond); time.Now().Before(deadline); {
					next(session, time.Until(deadline))
				}
			} else {
				for deadline := time.Now().Add(60 * time.Second); ; {
					if err := session.Input(screenstream.InputEvent{Type: screenstream.InputResize, X: 1023, Y: 768}); err != nil {
						t.Fatalf("resize refused: %v", err)
					}
					if m, ok := next(session, 2*time.Second); ok && m.Width == 1022 && m.Height == 768 {
						break
					}
					if time.Now().After(deadline) {
						t.Fatalf("%s: Windows did not follow the resize in 60 s", arm.name)
					}
				}
			}
			if arm.closeAt == "logon" {
				if _, err := waitForWindowsLogon(session.Frames(), notified, 30*time.Second); err != nil {
					t.Fatalf("%s: %v", arm.name, err)
				}
			}
			result.ClosedAfterMS, result.NotifiedAtClose = time.Since(start).Milliseconds(), notified()
			session.Close()

			// At once, as the test that follows does.
			session = open()
			reopened, after, lit, frame := look(session, earlyCloseReopenLimit)
			session.Close()
			result.ReopenNotified, result.ReopenNotifiedMS, result.Lit = reopened, after.Milliseconds(), lit
			result.Black = lit <= blackLit
			runs[arm.name]++
			if result.NotifiedAtClose {
				late++
			} else {
				early++
			}
			if result.Black || !reopened {
				blacks[arm.name]++
				if result.NotifiedAtClose {
					lateBlack++
				} else {
					earlyBlack++
				}
				name := fmt.Sprintf("early-close-%03d-%s", n, arm.name)
				if dir != "" {
					_ = os.WriteFile(filepath.Join(dir, name+".png"), frame.PNG, 0o644)
				}
				if recovered < 4 { // about a minute each
					recovered++
					result.Recovery = revive(name)
				}
				t.Logf("cycle %d, %s: closed %d ms after the first frame (session said open: %v), then black (%.3f lit), open said %v; %s",
					n, arm.name, result.ClosedAfterMS, result.NotifiedAtClose, lit, reopened, result.Recovery)
				logoff()
				healthy()
			}
			if out != nil {
				line, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				_, _ = out.Write(append(line, '\n'))
			}
		}
	}
	total := 0
	for _, arm := range earlyCloseArms {
		t.Logf("EARLY-CLOSE %-16s %d black of %d", arm.name, blacks[arm.name], runs[arm.name])
		total += blacks[arm.name]
	}
	t.Logf("EARLY-CLOSE closed before Windows said the session is open: %d black of %d; after: %d of %d", earlyBlack, early, lateBlack, late)
	if total > 0 {
		t.Fatalf("%d connection(s) closed early left the Windows session black for the next one", total)
	}
}

func TestLitFraction_TellsABlackScreenFromADesktop(t *testing.T) {
	message := func(img image.Image) screenstream.Message {
		var out bytes.Buffer
		if err := png.Encode(&out, img); err != nil {
			t.Fatal(err)
		}
		return screenstream.Message{PNG: out.Bytes()}
	}
	black := image.NewRGBA(image.Rect(0, 0, 1280, 800))
	draw.Draw(black, black.Bounds(), image.Black, image.Point{}, draw.Src)
	if lit, err := litFraction(message(black)); err != nil || lit != 0 {
		t.Fatalf("a black screen: %.3f lit, %v", lit, err)
	}
	// The pointer alone is not a desktop.
	if lit, err := litFraction(message(whiteMark(black, image.Rect(600, 400, 632, 432)))); err != nil || lit == 0 || lit > blackLit {
		t.Fatalf("a pointer on a black screen: %.4f lit, %v", lit, err)
	}
	if lit, err := litFraction(message(notepadScreen())); err != nil || lit <= blackLit {
		t.Fatalf("Notepad on the desktop: %.3f lit, %v", lit, err)
	}
	if _, err := litFraction(screenstream.Message{}); err == nil {
		t.Fatal("no PNG: no error")
	}
}
