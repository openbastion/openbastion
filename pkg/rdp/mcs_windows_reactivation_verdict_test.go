package rdp

import (
	"errors"
	"strings"
	"testing"
)

// The decision of TestRDPWindowsIsolation_Reactivation, without Windows: what each attempt saw, as
// the CI runs measured it, and whether the test passes, fails, or tries again.

// windowsBusyAttempt is what both connections saw in runs 49738279802 and 49755337712 (Windows
// Server 2019): the streams went quiet, no logon notification, no reactivation, no Set Error Info.
// Windows' own log: the two connections were put in a temporary session whose logon screen said
// "Remote Desktop Services is currently busy", while the user's session was still refused.
var windowsBusyAttempt = [2]reactivationConnection{{errorInfo: -1}, {errorInfo: -1}}

func TestReactivationVerdict(t *testing.T) {
	notified := reactivationConnection{logonNotified: true, errorInfo: -1}
	silent := reactivationConnection{errorInfo: -1}
	cases := []struct {
		name     string
		seen     [2]reactivationConnection
		retry    bool
		failures int
	}{
		{"both connections notified", [2]reactivationConnection{notified, notified}, false, 0},
		// Windows Server 2022 fr-FR, run 49228888827: the first logon not notified, the second one is.
		{"only the reconnection notified", [2]reactivationConnection{silent, notified}, false, 0},
		{"Windows handed no session: try again", windowsBusyAttempt, true, 1},
		// The session was handed back once, then not: the reactivated logon is lost, a failure.
		{"the first notified, the reconnection not", [2]reactivationConnection{notified, silent}, false, 1},
		{"no logon and a refused stream", [2]reactivationConnection{{stream: ErrMCSConnection, errorInfo: -1}, silent}, false, 2},
		{"no logon, the stream ended by Windows", [2]reactivationConnection{silent, {stream: ErrSessionEnded, errorInfo: -1}}, false, 1},
		{"no logon, Windows said why", [2]reactivationConnection{silent, {errorInfo: errInfoDriverNotReady}}, false, 1},
		{"no logon, but a reactivation", [2]reactivationConnection{{reactivations: 1, errorInfo: -1}, silent}, false, 1},
		{"a refused stream after the logon", [2]reactivationConnection{notified, {logonNotified: true, stream: errors.New("refused"), errorInfo: -1}}, false, 1},
		{"Windows' orderly end after the logon", [2]reactivationConnection{notified, {logonNotified: true, stream: ErrSessionEnded, errorInfo: -1}}, false, 0},
	}
	for _, c := range cases {
		retry, failures := reactivationVerdict(c.seen)
		if retry != c.retry || len(failures) != c.failures {
			t.Errorf("%s: retry %v, failures %q; want retry %v, %d failure(s)", c.name, retry, failures, c.retry, c.failures)
		}
	}
}

func TestReactivationAttempts(t *testing.T) {
	good := [2]reactivationConnection{{logonNotified: true, errorInfo: -1}, {logonNotified: true, errorInfo: -1}}
	lost := [2]reactivationConnection{{logonNotified: true, errorInfo: -1}, {errorInfo: -1}}
	run := func(seen ...[2]reactivationConnection) (failures []string, attempts, waits int) {
		failures = reactivationAttempts(reactivationMaxAttempts, func(n int) [2]reactivationConnection {
			attempts++
			return seen[min(n, len(seen))-1]
		}, func(int) { waits++ })
		return failures, attempts, waits
	}

	// The CI case: Windows busy for the first attempt, the session handed back to the second.
	if failures, attempts, waits := run(windowsBusyAttempt, good); len(failures) != 0 || attempts != 2 || waits != 1 {
		t.Fatalf("busy, then good: failures %q after %d attempt(s), %d wait(s)", failures, attempts, waits)
	}
	// Never handed back: a failure that says so, after every attempt.
	failures, attempts, waits := run(windowsBusyAttempt)
	if joined := strings.Join(failures, "; "); attempts != reactivationMaxAttempts || waits != reactivationMaxAttempts-1 ||
		!strings.Contains(joined, "did not notify the reactivated logon") || !strings.Contains(joined, "handed no session in 3 attempt(s)") {
		t.Fatalf("always busy: failures %q after %d attempt(s), %d wait(s)", failures, attempts, waits)
	}
	// A lost reactivated logon is never tried again.
	if failures, attempts, waits := run(lost, good); len(failures) != 1 || attempts != 1 || waits != 0 {
		t.Fatalf("lost logon: failures %q after %d attempt(s), %d wait(s)", failures, attempts, waits)
	}
	// Nor is a refused stream after a busy attempt.
	refused := [2]reactivationConnection{{stream: ErrMCSConnection, errorInfo: -1}, {errorInfo: -1}}
	if failures, attempts, _ := run(windowsBusyAttempt, refused, good); len(failures) != 2 || attempts != 2 {
		t.Fatalf("busy, then refused: failures %q after %d attempt(s)", failures, attempts)
	}
	if failures, attempts, waits := run(good); len(failures) != 0 || attempts != 1 || waits != 0 {
		t.Fatalf("good: failures %q after %d attempt(s), %d wait(s)", failures, attempts, waits)
	}
	// No bound is no pass: one attempt still runs, and its verdict stands.
	calls := 0
	if failures := reactivationAttempts(0, func(int) [2]reactivationConnection { calls++; return windowsBusyAttempt }, func(int) {}); len(failures) == 0 || calls != 1 {
		t.Fatalf("bound 0: failures %q after %d attempt(s)", failures, calls)
	}
}
