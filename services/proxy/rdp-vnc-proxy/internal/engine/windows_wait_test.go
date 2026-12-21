package engine

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// What the Windows tests watch while they wait for the target (CI, .github/workflows/windows-rdp.yml).
// RDP alone says nothing until the end: dockur forwards 3389 from the first second, so every probe
// fails the same way ("reading X.224 connection confirm failed") whether the ISO is still
// downloading, Windows Setup is copying files, or the virtual machine froze. On 6 December 2026 a
// session-host job took 51 minutes instead of 10 to 13, and it was cancelled as stuck when it was
// only slow. Three signals tell the phases apart and say when nothing moves any more:
//
//   - the container's state and the last line of its output: dockur's own steps (download,
//     extraction, boot), then the guest's pulse on COM1 (oem/rdp-setup.ps1, a line every 5 s);
//   - the space the storage directory takes on disk: the ISO while it downloads, the virtual disk
//     while Setup writes it — the phase where nothing is printed;
//   - the last copy the guest made to the share (export-status.txt, guest-pulse.txt).
//
// The container stopped: the wait ends at once. None of the three moved for windowsStall: it ends
// too, saying the phase it stopped in. Anything else waits, up to the run's whole budget.

// windowsStall is how long the installation may show no sign of progress (RDP_WINDOWS_STALL).
const windowsStall = 15 * time.Minute

// storageStep is the growth of the storage directory that counts as progress: the ISO and Setup
// write gigabytes; a few megabytes are a frozen guest's logs.
const storageStep = 16 << 20

type installSignals struct {
	// Container is docker's state of the container ("running", "exited"…), "" when unknown — no
	// docker here, or no such container: the wait then rests on RDP alone, as before.
	Container string
	// LastLine is the container's last line of output, without terminal escapes.
	LastLine string
	// Storage is the space the storage directory takes on disk, -1 when unknown.
	Storage int64
	// Shared is when the guest last wrote to the share, zero when it has not yet.
	Shared time.Time
}

// phase says the signals in one line, for the wait's log and its failure.
func (s installSignals) phase(now time.Time) string {
	parts := []string{}
	if s.Container != "" {
		parts = append(parts, "container "+s.Container)
	}
	if s.LastLine != "" {
		parts = append(parts, fmt.Sprintf("last output %q", s.LastLine))
	}
	if s.Storage >= 0 {
		parts = append(parts, fmt.Sprintf("storage %.1f GB", float64(s.Storage)/(1<<30)))
	}
	if !s.Shared.IsZero() {
		parts = append(parts, fmt.Sprintf("guest's last copy %v ago", now.Sub(s.Shared).Round(time.Second)))
	}
	if len(parts) == 0 {
		return "no sign of the installation (no docker here)"
	}
	return strings.Join(parts, "; ")
}

// installWatch decides, from successive signals, whether the installation still moves.
type installWatch struct {
	stall      time.Duration
	last       installSignals
	progressAt time.Time
}

// observe takes the signals of now: an error when the container stopped, or when nothing moved
// for w.stall.
func (w *installWatch) observe(now time.Time, s installSignals) error {
	if s.Container == "" {
		// No docker, or no such container: nothing to judge by, the budget alone ends the wait.
		return nil
	}
	if s.Container != "running" {
		return fmt.Errorf("the Windows container is %s (%s)", s.Container, s.phase(now))
	}
	if w.progressAt.IsZero() || moved(w.last, s) {
		w.last, w.progressAt = s, now
		return nil
	}
	if idle := now.Sub(w.progressAt); idle >= w.stall {
		return fmt.Errorf("the installation shows no progress for %v (%s)", idle.Round(time.Minute), s.phase(now))
	}
	return nil
}

// moved is true when one signal shows progress since last.
func moved(last, s installSignals) bool {
	return s.LastLine != last.LastLine ||
		s.Storage >= 0 && last.Storage >= 0 && s.Storage-last.Storage >= storageStep ||
		s.Shared.After(last.Shared)
}

var terminalEscape = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

// lastLine is the last line of out with something in it, without terminal escapes: progress bars
// rewrite their line with \r, so a \r ends a line too.
func lastLine(out string) string {
	lines := strings.FieldsFunc(terminalEscape.ReplaceAllString(out, ""), func(r rune) bool { return r == '\n' || r == '\r' })
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[i]), "❯")); l != "" {
			if len(l) > 160 {
				l = l[:160] + "…"
			}
			return l
		}
	}
	return ""
}

// readInstallSignals reads the signals of the container, the storage and the share; each one it
// cannot read is left unknown.
func readInstallSignals(container, storage, shared string) installSignals {
	s := installSignals{Storage: -1}
	if container != "" {
		if out, err := exec.Command("docker", "inspect", "-f", "{{.State.Status}}", container).Output(); err == nil {
			s.Container = strings.TrimSpace(string(out))
			if logs, err := exec.Command("docker", "logs", "--tail", "5", container).CombinedOutput(); err == nil {
				s.LastLine = lastLine(string(logs))
			}
		}
	}
	if storage != "" {
		s.Storage = allocatedBytes(storage)
	}
	if shared != "" {
		for _, name := range []string{"export-status.txt", "guest-pulse.txt"} {
			if info, err := os.Stat(filepath.Join(shared, name)); err == nil && info.ModTime().After(s.Shared) {
				s.Shared = info.ModTime()
			}
		}
	}
	return s
}

// windowsWatchConfig is the watch the environment asks for: prepare.sh names the container and
// the storage; RDP_WINDOWS_STALL changes the stall's length.
func windowsWatchConfig() (container, storage, shared string, stall time.Duration) {
	container = os.Getenv("RDP_WINDOWS_CONTAINER")
	storage = os.Getenv("RDP_WINDOWS_STORAGE")
	shared = os.Getenv("RDP_WINDOWS_SHARED")
	stall = windowsStall
	if v, err := time.ParseDuration(os.Getenv("RDP_WINDOWS_STALL")); err == nil && v > 0 {
		stall = v
	}
	return container, storage, shared, stall
}

// A clone (ADR-0173) has nothing left to install: once it presents this run's pinned certificate,
// run-setup.ps1 is a minute from rdp-ready.txt (restart of Remote Desktop Services, then the export
// loop's 30 s). On Windows Server 2019 (#414, run 47701428927) the certificate came at 21:36 and
// rdp-ready.txt never did: the guest's pulse kept moving, so installWatch never ended the wait, and
// the job ran 67 minutes before it was cancelled. A fresh installation is not bounded so: there the
// certificate can come long before the readiness task (a domain controller's promotion restarts it).

// windowsCloneReadyGrace is how long a clone may present the certificate without being ready
// (RDP_WINDOWS_READY_GRACE).
const windowsCloneReadyGrace = 10 * time.Minute

// windowsCloneSessionSettle is the time to let Winlogon finish tearing down the
// startup console session after a no-session clone's readiness marker. The marker
// is written just after TermService restarts; it does not prove that the old session
// is gone. A console-profile clone writes readiness only after its new operator
// desktop is active, so it must not wait for that session to disappear.
// In run 48268515465, the 16-bpp clone was first used about 20 s after the marker
// and every logon ended with ERRINFO_LOGOFF_BY_USER. The same image at 32 bpp was
// first used about 178 s after the marker and logged on successfully.
const windowsCloneSessionSettle = 3 * time.Minute

func windowsCloneSessionSettleDelay() time.Duration {
	if os.Getenv("RDP_WINDOWS_CLONE") == "" || os.Getenv("RDP_WINDOWS_SESSION") == "console" {
		return 0
	}
	if v, err := time.ParseDuration(os.Getenv("RDP_WINDOWS_CLONE_SETTLE")); err == nil && v > 0 {
		return v
	}
	return windowsCloneSessionSettle
}

// readyWatch ends the wait for a target that presents the pinned certificate and stays unready for
// grace, counted from the first time it presented it: the certificate can vanish for a moment while
// Remote Desktop Services restarts, and that must not start the count again. A zero grace never ends
// the wait.
type readyWatch struct {
	grace       time.Duration
	presentedAt time.Time
}

func (w *readyWatch) observe(now time.Time, presented, ready bool) error {
	if w.grace <= 0 || ready {
		return nil
	}
	if presented && w.presentedAt.IsZero() {
		w.presentedAt = now
	}
	if !w.presentedAt.IsZero() {
		if unready := now.Sub(w.presentedAt); unready >= w.grace {
			return fmt.Errorf("the clone presents the pinned certificate for %v and is not ready: run-setup.ps1 stopped before rdp-ready.txt (its log, run-setup.log, is on the share)", unready.Round(time.Second))
		}
	}
	return nil
}

// windowsReadyGrace is the grace of this run: windowsCloneReadyGrace for a clone, none otherwise.
func windowsReadyGrace() time.Duration {
	if os.Getenv("RDP_WINDOWS_CLONE") == "" {
		return 0
	}
	if v, err := time.ParseDuration(os.Getenv("RDP_WINDOWS_READY_GRACE")); err == nil && v > 0 {
		return v
	}
	return windowsCloneReadyGrace
}
