package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The wait's watch (windows_wait_test.go) runs only in the Windows CI: its decisions are proven here,
// on signals made up for them.

func TestInstallWatch_AStoppedContainerEndsTheWaitAtOnce(t *testing.T) {
	w := installWatch{stall: 15 * time.Minute}
	now := time.Now()
	if err := w.observe(now, installSignals{Container: "running", Storage: -1}); err != nil {
		t.Fatal(err)
	}
	err := w.observe(now.Add(10*time.Second), installSignals{Container: "exited", LastLine: "ERROR: Failed to download", Storage: -1})
	if err == nil || !strings.Contains(err.Error(), "exited") || !strings.Contains(err.Error(), "Failed to download") {
		t.Fatalf("a stopped container: %v, want the end of the wait with its last output", err)
	}
}

func TestInstallWatch_NothingMovingForTheStallEndsTheWait_SayingThePhase(t *testing.T) {
	w := installWatch{stall: 15 * time.Minute}
	start := time.Now()
	same := installSignals{Container: "running", LastLine: "Booting Windows using QEMU", Storage: 10 << 30}
	for m := 0; m < 15; m++ {
		if err := w.observe(start.Add(time.Duration(m)*time.Minute), same); err != nil {
			t.Fatalf("minute %d: %v, too early", m, err)
		}
	}
	// A few megabytes are not progress: a frozen guest still writes its logs.
	same.Storage += 4 << 20
	err := w.observe(start.Add(15*time.Minute), same)
	if err == nil || !strings.Contains(err.Error(), "no progress for 15m") || !strings.Contains(err.Error(), "Booting Windows") {
		t.Fatalf("15 minutes without progress: %v", err)
	}
}

// Counter-proof: each signal alone keeps the wait going — the slow job of 6 December 2026 was one of
// these, and must not end.
func TestInstallWatch_AnySignalThatMovesKeepsTheWaitGoing(t *testing.T) {
	for name, step := range map[string]func(*installSignals, time.Time){
		"its output":    func(s *installSignals, now time.Time) { s.LastLine = "line at " + now.String() },
		"its storage":   func(s *installSignals, _ time.Time) { s.Storage += storageStep },
		"guest's share": func(s *installSignals, now time.Time) { s.Shared = now },
	} {
		w := installWatch{stall: 15 * time.Minute}
		start := time.Now()
		s := installSignals{Container: "running", LastLine: "Windows started", Storage: 1 << 30}
		for m := 0; m <= 90; m++ {
			now := start.Add(time.Duration(m) * time.Minute)
			if m%10 == 0 {
				step(&s, now)
			}
			if err := w.observe(now, s); err != nil {
				t.Fatalf("%s moving every 10 minutes, minute %d: %v", name, m, err)
			}
		}
	}
}

// Without the container's state — no docker, a run outside the CI — the watch never ends the wait:
// the budget alone does, as before.
func TestInstallWatch_WithoutTheContainerTheWatchNeverEndsTheWait(t *testing.T) {
	w := installWatch{stall: time.Minute}
	start := time.Now()
	for m := 0; m < 120; m++ {
		if err := w.observe(start.Add(time.Duration(m)*time.Minute), installSignals{Storage: 1 << 30}); err != nil {
			t.Fatalf("minute %d: %v", m, err)
		}
	}
	if s := readInstallSignals("", "", ""); s.Container != "" || s.Storage != -1 || !s.Shared.IsZero() {
		t.Fatalf("nothing configured, signals %+v", s)
	}
}

func TestLastLine_StripsEscapesAndProgressBars(t *testing.T) {
	out := "\x1b[1;34m❯ \x1b[1;36mDownloading Windows Server 2022...\x1b[0m\n" +
		"  10% [=>        ]\r  55% [=====>    ]\r\n\n"
	if got := lastLine(out); got != "55% [=====>    ]" {
		t.Fatalf("got %q", got)
	}
	if got := lastLine(strings.Repeat("x", 300)); len(got) > 170 {
		t.Fatalf("a long line is kept whole: %d bytes", len(got))
	}
	if got := lastLine("\n\r\n"); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestReadInstallSignals_TheShareAndTheStorage(t *testing.T) {
	dir := t.TempDir()
	shared, storage := filepath.Join(dir, "shared"), filepath.Join(dir, "storage")
	for _, d := range []string{shared, storage} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if s := readInstallSignals("", storage, shared); !s.Shared.IsZero() {
		t.Fatalf("an empty share has a copy at %v", s.Shared)
	}
	pulse := filepath.Join(shared, "guest-pulse.txt")
	if err := os.WriteFile(pulse, []byte("pulse"), 0o644); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-time.Minute).Truncate(time.Second)
	if err := os.Chtimes(pulse, at, at); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(storage, "data.img"), make([]byte, 1<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	s := readInstallSignals("", storage, shared)
	if !s.Shared.Equal(at) {
		t.Fatalf("the share's last copy %v, want %v", s.Shared, at)
	}
	if want := allocatedBytes(storage); s.Storage != want || want == 0 {
		t.Fatalf("storage %d, want %d (non-zero where it is known)", s.Storage, want)
	}
}

func TestReadyWatch_AClonePresentingTheCertificateWithoutBeingReadyEndsTheWait(t *testing.T) {
	w := readyWatch{grace: 10 * time.Minute}
	start := time.Now()
	// Not presented yet: no count, however long.
	if err := w.observe(start, false, false); err != nil {
		t.Fatal(err)
	}
	presented := start.Add(time.Hour)
	for s := 0; s < 600; s += 10 {
		at := presented.Add(time.Duration(s) * time.Second)
		// The certificate vanishes while Remote Desktop Services restarts: the count goes on.
		if err := w.observe(at, s != 300, false); err != nil {
			t.Fatalf("%ds after the certificate: %v, too early", s, err)
		}
	}
	err := w.observe(presented.Add(10*time.Minute), true, false)
	if err == nil || !strings.Contains(err.Error(), "10m0s") || !strings.Contains(err.Error(), "run-setup.log") {
		t.Fatalf("10 minutes presented and unready: %v", err)
	}
	// Ready ends nothing, at any time.
	if err := w.observe(presented.Add(time.Hour), true, true); err != nil {
		t.Fatal(err)
	}
}

func TestWindowsCloneSessionSettleDelay(t *testing.T) {
	t.Setenv("RDP_WINDOWS_SESSION", "")
	t.Setenv("RDP_WINDOWS_CLONE", "")
	if got := windowsCloneSessionSettleDelay(); got != 0 {
		t.Fatalf("a non-clone target: settle delay %v, want none", got)
	}
	t.Setenv("RDP_WINDOWS_CLONE", "1")
	t.Setenv("RDP_WINDOWS_CLONE_SETTLE", "")
	if got := windowsCloneSessionSettleDelay(); got != windowsCloneSessionSettle {
		t.Fatalf("a clone: settle delay %v, want %v", got, windowsCloneSessionSettle)
	}
	t.Setenv("RDP_WINDOWS_CLONE_SETTLE", "45s")
	if got := windowsCloneSessionSettleDelay(); got != 45*time.Second {
		t.Fatalf("a clone, 45s asked: settle delay %v", got)
	}
	t.Setenv("RDP_WINDOWS_SESSION", "console")
	if got := windowsCloneSessionSettleDelay(); got != 0 {
		t.Fatalf("a console-profile clone already proved its desktop ready: settle delay %v, want none", got)
	}
}

func TestReadyWatch_OnlyAClonesWaitIsBounded(t *testing.T) {
	w := readyWatch{} // a fresh installation: no grace
	start := time.Now()
	if err := w.observe(start, true, false); err != nil {
		t.Fatal(err)
	}
	if err := w.observe(start.Add(80*time.Minute), true, false); err != nil {
		t.Fatalf("a fresh installation's wait ended: %v", err)
	}
	t.Setenv("RDP_WINDOWS_CLONE", "")
	if g := windowsReadyGrace(); g != 0 {
		t.Fatalf("no clone: grace %v", g)
	}
	t.Setenv("RDP_WINDOWS_CLONE", "1")
	t.Setenv("RDP_WINDOWS_READY_GRACE", "")
	if g := windowsReadyGrace(); g != windowsCloneReadyGrace {
		t.Fatalf("a clone: grace %v", g)
	}
	t.Setenv("RDP_WINDOWS_READY_GRACE", "3m")
	if g := windowsReadyGrace(); g != 3*time.Minute {
		t.Fatalf("a clone, 3m asked: grace %v", g)
	}
}
