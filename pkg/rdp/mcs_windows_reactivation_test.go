package rdp

// ADR-0071, the Windows validation, the reactivation (MS-RDPBCGR 1.3.1.3), through the codec.
// Windows never sent the isolations a Deactivate All they could see. They read the stream
// themselves and passed over every slow-path PDU they did not know, the codec does not: CI run of
// PR #93 had the codec's second connection, which took back a disconnected session, end on a
// packet it refused. A target that always prompts for the password (fPromptForPassword) did not
// prompt under NLA: measured, the session opened with the delegated credentials.
//
// Two connections, each read by the codec's own ReadBitmapUpdate, which follows reactivations: the
// first opens the session, waits for its screen, and leaves it disconnected; the second takes it
// back. Each writes what it saw (reactivations, logon notification, size, how the stream ended, and
// the Set Error Info by which Windows said why, read by the codec: ErrorInfo) and
// its last screen, as a PNG to judge by eye. Nothing is typed: no secret reaches a screen.
//
// One case is tried again, and only it: Windows handed the user's session to neither connection
// (windowsHandedNoSession), because a connection of an earlier test came during the user's first
// logon and Windows still held the session (CI of 16 December 2026, Windows Server 2019, read in
// Windows' own log). Up to reactivationMaxAttempts attempts, reactivationRetryWait apart; an attempt
// that reached the session is judged once, by the same checks as before. That window is closed at
// its source since: ExtendedMouseButtons waits for the logon, and the job runs the isolations right
// after readiness and the logoff last (test/integration/windows_rdp_session_order_test.go). The
// retry stays as a safety net.
//
//	RDP_WINDOWS=1 … go test ./pkg/rdp -run TestRDPWindowsIsolation_Reactivation -v

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type reactivationRun struct {
	session     *CredSSPClientSession
	done        func()
	updates     chan RDPBitmapUpdate
	readErr     chan error
	framebuffer *RDPFramebuffer
	last        []byte
}

func openReactivationRun(address, pin, name string, roots *x509.CertPool, user, password string) (*reactivationRun, error) {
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
	r := &reactivationRun{session: session, done: done, updates: make(chan RDPBitmapUpdate, 16), readErr: make(chan error, 1), framebuffer: framebuffer}
	// The codec's reader, as the proxy runs it: a reactivation is followed inside ReadBitmapUpdate.
	go func() {
		for {
			update, err := session.ReadBitmapUpdate(context.Background(), 10*time.Minute)
			if err != nil {
				r.readErr <- err
				close(r.updates)
				return
			}
			r.updates <- update
		}
	}()
	return r, nil
}

// watch applies updates until none comes for quiet, or until limit; an error ends the stream.
func (r *reactivationRun) watch(quiet, limit time.Duration) error {
	end := time.After(limit)
	for {
		select {
		case update, ok := <-r.updates:
			if !ok {
				return <-r.readErr
			}
			if w, h := r.framebuffer.Dimensions(); update.DesktopWidth != 0 && (uint32(update.DesktopWidth) != w || uint32(update.DesktopHeight) != h) {
				if err := r.framebuffer.Resize(update.DesktopWidth, update.DesktopHeight); err != nil {
					return err
				}
			}
			if message, err := r.framebuffer.Apply(update, time.Now()); err == nil {
				r.last = message.PNG
			}
		case <-time.After(quiet):
			return nil
		case <-end:
			return nil
		}
	}
}

// errorInfoOf is the session's last Set Error Info, as errorInfoText reads it: -1 when none came.
func errorInfoOf(s *CredSSPClientSession) int64 {
	if code, ok := s.ErrorInfo(); ok {
		return int64(code)
	}
	return -1
}

func (r *reactivationRun) send(events ...RDPInputEvent) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return r.session.SendInput(ctx, events, 10*time.Second)
}

func (r *reactivationRun) state() string {
	r.session.mu.Lock()
	defer r.session.mu.Unlock()
	return fmt.Sprintf("%d reactivation(s), logon notified %v, desktop %dx%d at %d bpp", r.session.reactivations, r.session.logonNotified,
		r.session.serverCapabilities.DesktopWidth, r.session.serverCapabilities.DesktopHeight, r.session.serverCapabilities.PreferredBitsPerPixel)
}

func TestRDPWindowsIsolation_Reactivation(t *testing.T) {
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
	dir := os.Getenv("RDP_WINDOWS_DUMP")
	var report []string
	logf := func(format string, args ...any) {
		line := fmt.Sprintf(format, args...)
		t.Log(line)
		report = append(report, line)
	}
	defer func() {
		if dir != "" {
			_ = os.WriteFile(filepath.Join(dir, "reactivation.txt"), []byte(strings.Join(report, "\n")+"\n"), 0o644)
		}
	}()

	failures := reactivationAttempts(reactivationMaxAttempts, func(attempt int) [2]reactivationConnection {
		var seen [2]reactivationConnection
		for i := 1; i <= 2; i++ {
			run, err := openReactivationRun(address, pin, name, roots, user, password)
			if err != nil {
				t.Fatalf("connection %d: %v", i, err)
			}
			werr := run.watch(10*time.Second, 120*time.Second)
			// Let Windows Server 2019 finish bringing up the interactive shell before
			// disconnecting. A mouse click is sufficient to wake the desktop without
			// injecting keystrokes into a possible logon or system dialog: in particular,
			// Enter can be interpreted as a logoff action by the desktop being initialized.
			if i == 1 && werr == nil {
				caps := run.session.serverCapabilities
				x, y := caps.DesktopWidth/2, caps.DesktopHeight/2
				for _, event := range []RDPInputEvent{
					{Type: RDPInputMouse, PointerFlags: rdpPtrFlagsButton1 | rdpPtrFlagsDown, X: x, Y: y},
					{Type: RDPInputMouse, PointerFlags: rdpPtrFlagsButton1, X: x, Y: y},
				} {
					if err := run.send(event); err != nil {
						werr = fmt.Errorf("desktop click: %w", err)
						break
					}
				}
				if werr == nil {
					if err := run.watch(15*time.Second, 30*time.Second); err != nil {
						werr = fmt.Errorf("while the interactive shell initializes: %w", err)
					}
				}
			}
			// Why Windows ended the stream, when it said so (CI of PR #472, 2019: connection 1 closed
			// 5 s in, the cause unread; for Reconnect, the same closing was 0xF, the display driver).
			why := errorInfoText(errorInfoOf(run.session))
			logf("attempt %d, connection %d: %s; stream: %v; %s", attempt, i, run.state(), werr, why)
			if dir != "" && run.last != nil {
				// reactivation-1.png and reactivation-2.png, then reactivation-2-1.png… for a second attempt.
				png := fmt.Sprintf("reactivation-%d.png", i)
				if attempt > 1 {
					png = fmt.Sprintf("reactivation-%d-%d.png", attempt, i)
				}
				_ = os.WriteFile(filepath.Join(dir, png), run.last, 0o644)
			}
			run.done() // the session stays on the target, disconnected
			seen[i-1] = reactivationConnectionOf(run.session, werr)
			time.Sleep(5 * time.Second)
		}
		return seen
	}, func(attempt int) {
		logf("attempt %d: Windows handed no session to either connection (no logon notification, no reactivation, no Set Error Info: its \"Remote Desktop Services is currently busy\" screen); trying again in %s", attempt, reactivationRetryWait)
		time.Sleep(reactivationRetryWait)
	})
	if len(failures) > 0 {
		t.Fatalf("the reactivated session: %s", strings.Join(failures, "; "))
	}
}

// reactivationConnection is what one connection of TestRDPWindowsIsolation_Reactivation saw.
type reactivationConnection struct {
	logonNotified bool
	reactivations int
	stream        error // how the stream ended: nil when it went quiet
	errorInfo     int64 // the last Set Error Info, -1: none
}

// reactivationConnectionOf reads what a connection saw, from its session and how its stream ended.
// ErrorInfo takes the session's lock itself: read before it is held, never under it.
func reactivationConnectionOf(s *CredSSPClientSession, stream error) reactivationConnection {
	seen := reactivationConnection{stream: stream, errorInfo: errorInfoOf(s)}
	s.mu.Lock()
	seen.logonNotified, seen.reactivations = s.logonNotified, s.reactivations
	s.mu.Unlock()
	return seen
}

// reactivationVerdict judges one attempt: two connections to the same session.
func reactivationVerdict(seen [2]reactivationConnection) (retry bool, failures []string) {
	// The initial logon is already proven by the desktop becoming readable.
	// Windows Server 2022 does not consistently emit Save Session Info on that
	// first connection; the reconnect must emit it when restoring the session.
	if !seen[1].logonNotified {
		failures = append(failures, "connection 2: Windows did not notify the reactivated logon")
	}
	for i, c := range seen {
		// Windows Server 2019 can close an MCS transport with a Disconnect Provider
		// Ultimatum while leaving the user's session disconnected and resumable. The
		// subsequent connection proves that this is not a logoff; treat this protocol
		// end as orderly, while retaining failures for EOF, truncation and malformed PDUs.
		if c.stream != nil && !errors.Is(c.stream, ErrSessionEnded) {
			failures = append(failures, fmt.Sprintf("connection %d: %v (%s)", i+1, c.stream, errorInfoText(c.errorInfo)))
		}
	}
	return windowsHandedNoSession(seen) && len(failures) > 0, failures
}

// windowsHandedNoSession says whether neither connection of an attempt reached the user's session:
// both streams went quiet, with no logon notification, no reactivation and no Set Error Info. It is
// what Windows Server 2019 did in runs 49738279802 and 49755337712: a connection made while the
// user's first logon was still under way (here, those of the tests before) had its logon refused
// ("transitioning from Connected in response to EvLogon", LocalSessionManager 36), Windows then
// held the session for 31 s, and put every connection in that time in a temporary session whose
// logon screen said "Remote Desktop Services is currently busy. Please try again in a few minutes"
// (reactivation-1.png, reactivation-2.png). Nothing in the stream says so: no PDU, no error. Any
// other outcome is the codec's, and never tried again.
func windowsHandedNoSession(seen [2]reactivationConnection) bool {
	for _, c := range seen {
		if c.logonNotified || c.reactivations != 0 || c.stream != nil || c.errorInfo >= 0 {
			return false
		}
	}
	return true
}

// reactivationAttempts runs attempts until one passes, one fails for good, or limit is reached: then
// the last attempt's failures, and that Windows handed no session in any. At least one attempt runs.
func reactivationAttempts(limit int, attempt func(int) [2]reactivationConnection, wait func(int)) []string {
	for n := 1; ; n++ {
		retry, failures := reactivationVerdict(attempt(n))
		if len(failures) == 0 || !retry {
			return failures
		}
		if n >= limit {
			return append(failures, fmt.Sprintf("Windows handed no session in %d attempt(s)", n))
		}
		wait(n)
	}
}

// reactivationMaxAttempts bounds the attempts when Windows hands no session (windowsHandedNoSession),
// each after reactivationRetryWait: Windows' busy time measured at 31 s, twice, and its screen asks
// for "a few minutes". An attempt that reached the session is judged once.
const (
	reactivationMaxAttempts = 3
	reactivationRetryWait   = 60 * time.Second
)
