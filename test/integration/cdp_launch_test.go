package integration_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// launchChrome against a fake Chrome, a shell script, so that the three ways a start can go are
// proved without a browser: Chrome that dies, Chrome that hangs, Chrome that opens its port.

// fakeChrome writes a script that finds --user-data-dir= in its arguments, then runs body.
func fakeChrome(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "chrome")
	script := "#!/bin/sh\nfor a in \"$@\"; do case \"$a\" in --user-data-dir=*) dir=\"${a#--user-data-dir=}\";; esac; done\n" + body + "\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func stopChrome(t *testing.T, proc *chromeProcess) {
	t.Helper()
	if proc == nil {
		t.Fatal("no process returned to stop")
	}
	if !proc.stop() {
		t.Errorf("profile %s left behind", proc.profile)
	}
	if _, err := os.Stat(proc.profile); !os.IsNotExist(err) {
		t.Errorf("profile %s still there after stop: %v", proc.profile, err)
	}
}

func TestLaunchChrome_ExitBeforeThePortSaysHowAndWhatItWrote(t *testing.T) {
	// A child keeps the output pipe open after Chrome itself died, as Chrome's own children can:
	// the death must still be seen.
	chrome := fakeChrome(t, "echo 'fake chrome: cannot open the sandbox' >&2\nsleep 30 &\nexit 3")
	started := time.Now()
	proc, port, err := launchChrome(chrome, 20*time.Second)
	defer stopChrome(t, proc)
	if err == nil {
		t.Fatalf("a Chrome that exits gave port %q", port)
	}
	if took := time.Since(started); took > 5*time.Second {
		t.Fatalf("the exit was seen after %s, not at once (the delay was 20 s)", took)
	}
	for _, want := range []string{"exited before opening its DevTools port", "exit status 3", "fake chrome: cannot open the sandbox"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not say %q: %v", want, err)
		}
	}
}

func TestLaunchChrome_NoPortInTimeSaysItIsStillRunningAndWhatItWrote(t *testing.T) {
	chrome := fakeChrome(t, "echo 'fake chrome: still loading' >&2\nexec sleep 30")
	proc, port, err := launchChrome(chrome, time.Second)
	defer stopChrome(t, proc)
	if err == nil {
		t.Fatalf("a Chrome that never opens its port gave port %q", port)
	}
	for _, want := range []string{"did not open its DevTools port within 1s", "still running", "fake chrome: still loading"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not say %q: %v", want, err)
		}
	}
}

func TestLaunchChrome_ThePortItWrites(t *testing.T) {
	chrome := fakeChrome(t, "printf '4242\\n/devtools/browser/fake\\n' > \"$dir/DevToolsActivePort\"\nexec sleep 30")
	proc, port, err := launchChrome(chrome, 10*time.Second)
	defer stopChrome(t, proc)
	if err != nil {
		t.Fatal(err)
	}
	if port != "4242" {
		t.Fatalf("port %q, want 4242", port)
	}
}

func TestOutputTail_KeepsTheEndAndSaysHowMuchWentBefore(t *testing.T) {
	tail := &outputTail{limit: 8}
	_, _ = tail.Write([]byte("0123456789"))
	_, _ = tail.Write([]byte("abc"))
	if got, want := tail.text(), "(5 bytes before)\n56789abc"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got := (&outputTail{limit: 8}).text(); got != "(nothing)" {
		t.Fatalf("empty: %q", got)
	}
}
