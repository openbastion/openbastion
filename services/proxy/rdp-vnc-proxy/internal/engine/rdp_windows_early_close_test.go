package engine

import (
	"context"
	"encoding/json"
	"fmt"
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
// closes it as one arm says, opens it again and looks at the screen. The answer (ADR-0232): before
// Windows says so, and far more often with a resize under way; never after, resize or not.
//
// The raw cuts are the controls: what a black session costs when nothing is done, and still does
// after a revocation (ADR-0018). The arms the product relies on must leave none.
type earlyCloseArm struct {
	name string
	// resizeAt asks for another size: never, as the session opens, or once it is open and quiet.
	resizeAt string
	// closeAt is when the connection closes: "frame" at the first frame of the new size, or shortly
	// after the first one without a resize; "logon" once Windows also said the session is open;
	// "leave" at the first frame of the new size, as the relay does when the operator goes (Leave);
	// "overtaken" the same, the next connection opened meanwhile: a tab reloaded. Left alone, 52 of
	// 217 were black: the codec makes the next one wait (rdpOpenings).
	closeAt string
	// control: a raw cut before the notification, which may leave the session black.
	control bool
}

var earlyCloseArms = []earlyCloseArm{
	{"resize-cut", "open", "frame", true}, // what TestRDPWindows_Resize did
	{"resize-logon", "open", "logon", false},
	{"cut", "never", "frame", true},
	{"late-resize-cut", "logon", "frame", false},
	{"leave", "open", "leave", false},
	{"leave-overtaken", "open", "overtaken", false},
}

// earlyCloseResult is one cycle, a line of early-close.jsonl.
type earlyCloseResult struct {
	Arm   string `json:"arm"`
	Cycle int    `json:"cycle"`
	// ClosedAfterMS is counted from the first frame; NotifiedAtClose is whether Windows had said
	// the session is open when the connection closed.
	ClosedAfterMS   int64 `json:"closed_after_ms"`
	NotifiedAtClose bool  `json:"notified_at_close"`
	// LeftAfterMS is how long Leave waited.
	LeftAfterMS int64 `json:"left_after_ms,omitempty"`
	// The connection opened next: whether Windows said the session is open within the limit, when,
	// and the share of the screen that is not black.
	ReopenNotified   bool  `json:"reopen_notified"`
	ReopenNotifiedMS int64 `json:"reopen_notified_ms"`
	// NotifiedSinceOpenMS counts from the opening, as rdpLogonGrace does.
	NotifiedSinceOpenMS int64   `json:"notified_since_open_ms"`
	Lit                 float64 `json:"lit"`
	Black               bool    `json:"black"`
	Recovery            string  `json:"recovery,omitempty"`
	Ended               string  `json:"ended,omitempty"`
	At                  string  `json:"at"`
}

const (
	// earlyCloseReopenLimit is how long the reopened session has to show a desktop: Windows says a
	// healthy one is open within 1.6 s of the first frame (290 measures in CI).
	earlyCloseReopenLimit = 10 * time.Second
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

	// The connection lives as long as the context it was opened with (pkg/rdp, DialHybrid): this one
	// ends with the test, never with open.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// A connection Windows ends is an outcome of the measure, counted and said with the reason
	// Windows gave, not the end of an hour's run: attempt hands it back.
	type cutShort struct{ error }
	give := func(format string, args ...any) { panic(cutShort{fmt.Errorf(format, args...)}) }
	var opened proxycore.ScreenSession
	attempt := func(step func()) (err error) {
		defer func() {
			if r := recover(); r != nil {
				short, ok := r.(cutShort)
				if !ok {
					panic(r)
				}
				err = short.error
			}
			if opened != nil {
				_ = opened.Close() // closing twice is closing once
				opened = nil
			}
		}()
		step()
		return nil
	}
	reason := func(session proxycore.ScreenSession) string {
		if target, ok := session.(*rdpScreenSessionAdapter).target.(*rdpTargetSession); ok {
			if code, said := target.session.ErrorInfo(); said {
				return fmt.Sprintf("Set Error Info 0x%08X", code)
			}
		}
		return "no Set Error Info"
	}
	open := func() proxycore.ScreenSession {
		t.Helper()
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
			give("opening the screen of Windows: %w", err)
		}
		opened = session
		return session
	}
	next := func(session proxycore.ScreenSession, limit time.Duration) (screenstream.Message, bool) {
		t.Helper()
		select {
		case m, ok := <-session.Frames():
			if !ok {
				give("the stream ended: %v; %s", session.Err(), reason(session))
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
	var firstFrameWait time.Duration
	look := func(session proxycore.ScreenSession, limit time.Duration) (notified bool, after time.Duration, lit float64, frame screenstream.Message) {
		t.Helper()
		asked := time.Now()
		first, ok := next(session, 30*time.Second)
		if !ok {
			return false, 0, 0, frame
		}
		start := time.Now()
		firstFrameWait = start.Sub(asked)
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
	// healthy brings the session to a desktop, at the start and after a logoff. A new logon closed
	// before its shell is up is ended by Windows (NOTES_SANDBOX, 24 December 2026): it is left alone
	// until the screen is quiet.
	healthy := func() {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Minute); ; {
			var notified bool
			var lit float64
			err := attempt(func() {
				session := open()
				var frame screenstream.Message
				notified, _, _, frame = look(session, 60*time.Second)
				// Judged once quiet: a new logon draws its desktop after the notification.
				frame = quiet(session, frame, 5*time.Second, 30*time.Second)
				var decodeErr error
				if lit, decodeErr = litFraction(frame); decodeErr != nil {
					t.Fatal(decodeErr)
				}
			})
			if err == nil && notified && lit > blackLit {
				return
			}
			t.Logf("no desktop yet: %v; open said %v, %.3f of the screen lit", err, notified, lit)
			if time.Now().After(deadline) {
				t.Fatal("no desktop within 5 minutes")
			}
			if err == nil {
				logoff() // connected, and nothing to see: it does not come back by itself
			}
			time.Sleep(5 * time.Second)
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
	write := func(result earlyCloseResult) {
		if out == nil {
			return
		}
		line, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = out.Write(append(line, '\n'))
	}
	blacks, runs, ends := map[string]int{}, map[string]int{}, map[string]int{}
	early, earlyBlack, late, lateBlack := 0, 0, 0, 0
	var slowest, longestLeave int64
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
			var reopened, second bool
			var after time.Duration
			var lit float64
			var frame screenstream.Message
			if err := attempt(func() {
				session := open()
				notified := windowsLogonNotified(t, session)
				first, ok := next(session, 30*time.Second)
				if !ok {
					give("no frame in 30 s")
				}
				start := time.Now()
				if arm.resizeAt == "logon" {
					if _, err := waitForWindowsLogon(session.Frames(), notified, 30*time.Second); err != nil {
						give("%w", err)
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
							give("resize refused: %w", err)
						}
						if m, ok := next(session, 2*time.Second); ok && m.Width == 1022 && m.Height == 768 {
							break
						}
						if time.Now().After(deadline) {
							give("Windows did not follow the resize in 60 s")
						}
					}
				}
				if arm.closeAt == "logon" {
					if _, err := waitForWindowsLogon(session.Frames(), notified, 30*time.Second); err != nil {
						give("%w", err)
					}
				}
				gone := make(chan struct{})
				switch arm.closeAt {
				case "leave", "overtaken":
					left, first := time.Now(), session
					go func() {
						defer close(gone)
						first.(proxycore.ScreenLeaver).Leave(ctx)
						result.LeftAfterMS = time.Since(left).Milliseconds()
						result.ClosedAfterMS, result.NotifiedAtClose = time.Since(start).Milliseconds(), notified()
						first.Close()
					}()
					if arm.closeAt == "leave" {
						<-gone
					} else {
						defer func() { <-gone }() // the arm's result is read once it is over
					}
				default:
					result.ClosedAfterMS, result.NotifiedAtClose = time.Since(start).Milliseconds(), notified()
					session.Close()
					close(gone)
				}

				// At once, as the test that follows does.
				second = true
				session = open()
				openedAt := session.(*rdpScreenSessionAdapter).openedAt
				waited := time.Now()
				reopened, after, lit, frame = look(session, earlyCloseReopenLimit)
				if reopened {
					// look counts from the first frame; the wait for that frame is what is missing.
					result.NotifiedSinceOpenMS = (waited.Sub(openedAt) + firstFrameWait + after).Milliseconds()
				}
				session.Close()
				result.ReopenNotified, result.ReopenNotifiedMS, result.Lit = reopened, after.Milliseconds(), lit
			}); err != nil {
				ends[arm.name]++
				which := "the first connection"
				if second {
					which = "the one opened again"
				}
				result.Ended = which + ": " + err.Error()
				t.Logf("cycle %d, %s: %s", n, arm.name, result.Ended)
				write(result)
				healthy()
				continue
			}
			result.Black = lit <= blackLit
			slowest, longestLeave = max(slowest, result.NotifiedSinceOpenMS), max(longestLeave, result.LeftAfterMS)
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
					if err := attempt(func() { result.Recovery = revive(name) }); err != nil {
						result.Recovery = err.Error()
					}
				}
				t.Logf("cycle %d, %s: closed %d ms after the first frame (session said open: %v), then black (%.3f lit), open said %v; %s",
					n, arm.name, result.ClosedAfterMS, result.NotifiedAtClose, lit, reopened, result.Recovery)
				logoff()
				healthy()
			}
			write(result)
		}
	}
	broken := 0
	for _, arm := range earlyCloseArms {
		role := "promised"
		if arm.control {
			role = "control"
		} else {
			broken += blacks[arm.name]
		}
		t.Logf("EARLY-CLOSE %-16s %-8s %d black of %d; %d more cut short", arm.name, role, blacks[arm.name], runs[arm.name], ends[arm.name])
		if runs[arm.name] == 0 {
			t.Errorf("%s was never measured", arm.name)
		}
	}
	t.Logf("EARLY-CLOSE closed before Windows said the session is open: %d black of %d; after: %d of %d", earlyBlack, early, lateBlack, late)
	t.Logf("EARLY-CLOSE Windows said the session is open %d ms after the opening at most; Leave waited %d ms at most", slowest, longestLeave)
	if broken > 0 {
		t.Fatalf("%d time(s), a connection left as the product leaves it made the Windows session black for the next one", broken)
	}
}
