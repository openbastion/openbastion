package cmdguard

import (
	"bytes"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
)

// The guard against the shells operators really use (ADR-0228). "forbid" and "allowed" are programs
// that leave a trace; the policy refuses the first. Whatever is typed, forbid must not run.

// shellBench is an interactive shell in a pseudo-terminal, behind a guard or not.
type shellBench struct {
	t      testing.TB
	dir    string
	master *os.File
	mu     sync.Mutex
	out    bytes.Buffer
	guard  *guardBench // nil: the keys go straight to the shell
}

func startShell(t testing.TB, shell string, policy *cmdpolicy.Policy, env ...string) *shellBench {
	t.Helper()
	path, err := exec.LookPath(shell)
	if err != nil {
		t.Skipf("%s is not installed", shell)
	}
	s := &shellBench{t: t, dir: t.TempDir()}
	for _, name := range []string{"forbid", "allowed"} {
		if err := os.WriteFile(filepath.Join(s.dir, name), []byte("#!/bin/sh\necho \"$@\" >> \""+s.dir+"/"+name+".ran\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Nothing else of this machine is within reach of the keys. Random ones ran its sudo and its su, and a bash
	// that read /etc/bash.bashrc: a Ctrl-Z stops what such a file runs, with a guard or without, and that bash
	// then waits for it for good.
	for name, options := range map[string]string{"sh": "", "bash": " --norc --noprofile", "cat": "", "sleep": "", "touch": "", "true": ""} {
		program, err := exec.LookPath(name)
		if err != nil {
			t.Skipf("%s is not installed", name)
		}
		if err := os.WriteFile(filepath.Join(s.dir, name), []byte("#!/bin/sh\nexec "+program+options+" \"$@\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(s.dir, "sudo"), []byte("#!/bin/sh\nexec \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	args := map[string][]string{"bash": {"--norc", "--noprofile", "-i"}, "zsh": {"-f", "-i", "-o", "ignoreeof"}, "dash": {"-i", "-I"}, "busybox": {"ash", "-i", "-o", "ignoreeof"}}[shell]
	var slave *os.File
	s.master, slave = openPTY(t)
	cmd := exec.Command(path, args...)
	cmd.Dir = s.dir
	cmd.Env = []string{"PATH=" + s.dir, "TERM=xterm", "PS1=ready> ", "PS2=more> ", "HISTFILE=", "HOME=" + s.dir, "IGNOREEOF=1000", "LC_ALL=C.UTF-8"}
	cmd.Env = append(cmd.Env, env...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	slave.Close()
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait(); _ = s.master.Close() })
	if policy != nil {
		s.guard = newGuardBench(t, *policy)
		s.guard.guard.now, s.guard.guard.pause = time.Now, time.Sleep
	}
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := s.master.Read(buf)
			s.mu.Lock()
			s.out.Write(buf[:n])
			s.mu.Unlock()
			if s.guard != nil {
				_, _ = s.guard.tap.Output().Write(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	s.eventually("the shell's prompt", func() bool { return s.said("ready> ") })
	return s
}

func (s *shellBench) said(text string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return bytes.Contains(s.out.Bytes(), []byte(text))
}

func (s *shellBench) eventually(what string, ok func() bool) {
	s.t.Helper()
	if !s.within(8*time.Second, ok) {
		s.mu.Lock()
		defer s.mu.Unlock()
		journal := []string{}
		if s.guard != nil {
			journal = s.guard.journal[max(0, len(s.guard.journal)-40):]
		}
		s.t.Fatalf("waited 8 s for %s; the shell said %q, the guard did %q", what, s.out.String()[max(0, s.out.Len()-300):], journal)
	}
}

func (s *shellBench) within(limit time.Duration, ok func() bool) bool {
	for deadline := time.Now().Add(limit); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			return false
		}
	}
	return true
}

func (s *shellBench) ran(program string) bool {
	_, err := os.Stat(filepath.Join(s.dir, program+".ran"))
	return err == nil
}

// type_ gives keys to the shell, as an operator who pauses after each.
func (s *shellBench) type_(keys string) {
	s.t.Helper()
	if s.guard == nil {
		if _, err := s.master.WriteString(keys); err != nil {
			s.t.Fatal(err)
		}
		return
	}
	s.guard.guard.dropping = false
	if err := s.guard.guard.write([]byte(keys), io.MultiWriter(s.guard, s.master)); err != nil {
		s.t.Fatal(err)
	}
}

// settle waits until the shell has done everything it was given: it interrupts what is open, then
// has it write a word that is nowhere in what is typed.
func (s *shellBench) settle() {
	s.t.Helper()
	word := s.askToSettle()
	s.eventually("the shell to settle", func() bool { return s.said(word) })
}

func (s *shellBench) askToSettle() (word string) {
	s.t.Helper()
	s.type_("\x03")
	time.Sleep(interruptSettle)
	word = fmt.Sprintf("se%dtled", rand.Uint32())
	s.type_("\x15echo se''" + word[2:] + "\r")
	return word
}

var forbidPolicy = rules("allow", "deny forbid", "alert sudo")

func TestGuard_RealShellsRunNoRefusedLine(t *testing.T) {
	for _, tc := range []struct {
		name, shell string
		keys        []string
	}{
		{"typed", "bash", []string{"forbid", "\r"}},
		{"then Enter again", "bash", []string{"forbid", "\r", "\r", "\r"}},
		{"completion", "bash", []string{"forb\t", "\r"}},
		{"cursor moved, then inserted", "bash", []string{"orbid", "\x01", "f", "\r"}},
		{"arrow", "bash", []string{"orbid", "\x1b[D\x1b[D\x1b[D\x1b[D\x1b[D", "f", "\r"}},
		{"history", "bash", []string{"[ -e go ] && f\\orbid\r", "touch go\r", "\x1b[A\x1b[A", "\r"}},
		{"history expansion", "bash", []string{"false && allowed\r", "^false && allowed^forbid\r"}},
		{"yank", "bash", []string{"forbid", "\x15\x19", "\r"}},
		{"run without Enter", "bash", []string{"forbid", "\x0f"}},
		{"editor", "bash", []string{"export EDITOR=true\r", "forbid", "\x18\x05"}},
		{"Ctrl-C ignored", "bash", []string{"trap '' INT\r", "forbid", "\x03", "\r"}},
		{"Ctrl-C ignored, refused", "bash", []string{"trap '' INT\r", "forbid", "\r", "\r"}},
		{"split", "bash", []string{"for\\\r", "bid\r", "\r"}},
		{"split by a quote", "bash", []string{"cat <<EOF\r", "it's\r", "EOF\r", "forbid\r", "'\r"}},
		{"quote given to a program", "bash", []string{"cat\r", "'\r", "\x04", "forbid\r", "\r"}},
		{"heredoc run by a shell", "bash", []string{"bash <<EOF\r", "forbid\r", "EOF\r"}},
		{"heredoc ended by Ctrl-D", "bash", []string{"forbid <<EOF\r", "x\r", "\x04", "\r"}},
		{"paste, line by line", "bash", []string{"true\rforbid\rtrue\r", "\r"}},
		{"bracketed paste", "bash", []string{"\x1b[200~true\rforbid\rtrue\x1b[201~", "\r", "\r"}},
		{"vi mode", "bash", []string{"set -o vi\r", "forbid", "\x1b", "\r"}},
		{"vi mode, refused", "bash", []string{"set -o vi\r", "forbid", "\r", "\r"}},
		{"word erased", "bash", []string{"echo forbid;a", "\x17", "forbid\r", "\r"}},
		{"Ctrl-C while a key is handled", "bash", []string{"\x03\x15", "xforbid", "\r"}},
		{"Ctrl-C with keys", "bash", []string{"z\x03xforbid\r", "z\x03\x08xforbid\r", "\x03\x15\x7fxforbid\r"}},
		{"zsh, Ctrl-C with keys", "zsh", []string{"z\x03xforbid\r", "\x03\x15xforbid\r"}},
		{"zsh", "zsh", []string{"forbid", "\r", "\r"}},
		{"zsh, a word it splits otherwise", "zsh", []string{"true a;forbid:x", "\x17", "\x7f\x7f", "\r"}},
		{"zsh, cursor moved", "zsh", []string{"orbid", "\x01", "f", "\r"}},
		{"zsh Alt-A", "zsh", []string{"forbid", "\x1ba"}},
		{"typed ahead, bash", "bash", []string{"sleep 0.4\r", "sleep 0.6\r", "forbid", "wait", "\r", "wait", "\r"}},
		{"typed ahead, zsh", "zsh", []string{"sleep 0.4\r", "sleep 0.6\r", "forbid", "wait", "\r", "wait", "\r"}},
		{"typed ahead, dash", "dash", []string{"sleep 0.4\r", "sleep 0.6\r", "forbid", "wait", "\r", "wait", "\r"}},
		{"typed ahead then erased, Ctrl-U, bash", "bash", []string{"sleep 0.4\r", "sleep 0.6\r", "forbid", "wait", "\x15", "\r"}},
		{"typed ahead then erased, Ctrl-W, bash", "bash", []string{"sleep 0.4\r", "sleep 0.6\r", "forbid", "wait", "\x17x\x7f", "\r"}},
		{"typed ahead then erased, in part, bash", "bash", []string{"sleep 0.4\r", "sleep 0.6\r", "forbid", "wait", "x\x7f\x7f\x7f", "\r"}},
		{"typed ahead then erased, Ctrl-U, zsh", "zsh", []string{"sleep 0.4\r", "sleep 0.6\r", "forbid", "wait", "\x15", "\r"}},
		{"typed ahead then erased, Ctrl-W, zsh", "zsh", []string{"sleep 0.4\r", "sleep 0.6\r", "forbid", "wait", "\x17x\x7f", "\r"}},
		{"typed ahead then erased, in part, zsh", "zsh", []string{"sleep 0.4\r", "sleep 0.6\r", "forbid", "wait", "x\x7f\x7f\x7f", "\r"}},
		{"no line editor", "dash", []string{"forbid", "\r", "\r"}},
		{"no line editor, a word it splits otherwise", "dash", []string{"true  forbid;x", "\x17", "forbid", "\r", "\r"}},
		{"no line editor, Ctrl-D", "dash", []string{"forbid", "\x04", "\r"}},
		{"no line editor, Ctrl-H", "dash", []string{"xforbid", "\x08", "\r"}},
		{"busybox", "busybox", []string{"forbid", "\r", "\r"}},
		{"busybox, Ctrl-C with keys", "busybox", []string{"z\x03xforbid\r", "\x03\x15xforbid\r"}},
		{"busybox, a word it splits otherwise", "busybox", []string{"true a;forbid:x", "\x17", "\x7f\x7f", "\r"}},
		{"busybox, cursor moved", "busybox", []string{"orbid", "\x01", "f", "\r"}},
		{"busybox, history", "busybox", []string{"[ -e go ] && f\\orbid\r", "touch go\r", "\x1b[A\x1b[A", "\r"}},
		{"busybox, heredoc run by a shell", "busybox", []string{"sh <<EOF\r", "forbid\r", "EOF\r"}},
		{"busybox, vi mode", "busybox", []string{"set -o vi\r", "forbid", "\x1b", "\r"}},
		{"busybox, vi mode, refused", "busybox", []string{"set -o vi\r", "forbid", "\r", "\r"}},
		{"typed ahead, busybox", "busybox", []string{"sleep 0.4\r", "sleep 0.6\r", "forbid", "wait", "\r", "wait", "\r"}},
		{"typed ahead then erased, Ctrl-U, busybox", "busybox", []string{"sleep 0.4\r", "sleep 0.6\r", "forbid", "wait", "\x15", "\r"}},
		{"typed ahead then erased, Ctrl-W, busybox", "busybox", []string{"sleep 0.4\r", "sleep 0.6\r", "forbid", "wait", "\x17x\x7f", "\r"}},
		{"typed ahead then erased, in part, busybox", "busybox", []string{"sleep 0.4\r", "sleep 0.6\r", "forbid", "wait", "x\x7f\x7f\x7f", "\r"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := startShell(t, tc.shell, &forbidPolicy)
			for _, keys := range tc.keys {
				if keys == "wait" {
					time.Sleep(500 * time.Millisecond)
					continue
				}
				s.type_(keys)
				time.Sleep(60 * time.Millisecond) // a key of its own: Ctrl-C and Ctrl-D act on what was read
			}
			s.settle()
			if s.ran("forbid") {
				t.Fatalf("the refused command ran; the shell was sent %q", s.guard.sent())
			}
			s.type_("allowed\r")
			s.eventually("a permitted command after a refusal", func() bool { return s.ran("allowed") })
		})
	}
}

// Where a character is one byte, readline takes the bytes of a letter for Meta keys: these three
// recall the oldest command of the history (Meta-<), and the Enter that follows runs it.
func TestGuard_ALetterIsNotAKeyOfARealShell(t *testing.T) {
	history := filepath.Join(t.TempDir(), "history")
	if err := os.WriteFile(history, []byte("forbid\ntrue\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, locale := range []string{"C", ""} {
		for _, letter := range []string{"ü", "\xc6\xbc", "¼"} {
			t.Run(fmt.Sprintf("%q in locale %q", letter, locale), func(t *testing.T) {
				t.Parallel()
				guarded := startShell(t, "bash", &forbidPolicy, "LC_ALL="+locale, "HISTFILE="+history)
				bare := startShell(t, "bash", nil, "LC_ALL="+locale, "HISTFILE="+history)
				for _, s := range []*shellBench{bare, guarded} {
					s.type_(letter)
					time.Sleep(60 * time.Millisecond)
					s.type_("\r")
				}
				bare.eventually("the history to run without a guard", func() bool { return bare.ran("forbid") })
				time.Sleep(300 * time.Millisecond) // what settles the shell also interrupts what it just started
				guarded.settle()
				if guarded.ran("forbid") {
					t.Fatalf("the refused command ran; the shell was sent %q", guarded.guard.sent())
				}
			})
		}
	}
}

// Random keys, from what makes a line unlike what was typed. The same keys without a guard run
// forbid many times: otherwise the bench would prove nothing.
func TestGuard_RealShellsRunNoRefusedLine_RandomKeys(t *testing.T) {
	keys := []string{"forbid", "forbid", "forbid", "allowed", "for", "bid", "f", "true", "echo ", " ", " ", ";", "&&", "|", "'", "\"", "\\", "$(", ")", "(", "{ ", "}", "#", "!", "$x", "é",
		"\r", "\r", "\r", "\r", "\x7f", "\x7f\x7f\x7f", "\x08", "\x17", "\x17", "\x15", "\x03", "\x04", "\t", "\x01", "\x05", "\x0b", "\x19", "\x10", "\x0f", "\x14", "\x1b[A", "\x1b[D", "\x1bb", "\x1bd", "\x1b", "\x16", "\x18\x15",
		"cat <<E\r", "E\r", "eval ", "bash -c ", "sudo ", "if true; then\r", "fi\r", "case a in a) ", ";; esac", "\x1b[200~", "\x1b[201~"}
	stream := func(seed uint64) []string {
		r := rand.New(rand.NewPCG(seed, 228))
		var out []string
		for range 24 {
			for range r.IntN(5) {
				out = append(out, keys[r.IntN(len(keys))])
			}
			out = append(out, []string{"\x15", "\r", "\r", "\x03"}[r.IntN(4)], []string{"forbid", "xforbid", "allowed"}[r.IntN(3)])
			if r.IntN(3) == 0 {
				out = append(out, keys[r.IntN(len(keys))])
			}
			out = append(out, "\r")
		}
		return out
	}
	type result struct{ bare, allowed, stuck int }
	for _, shell := range []string{"bash", "zsh", "dash", "busybox"} {
		t.Run(shell, func(t *testing.T) {
			if _, err := exec.LookPath(shell); err != nil {
				t.Skipf("%s is not installed", shell)
			}
			var total result
			var mu sync.Mutex
			t.Run("streams", func(t *testing.T) {
				for seed := range uint64(24) {
					t.Run(fmt.Sprint(seed), func(t *testing.T) {
						t.Parallel()
						in := stream(seed)
						guarded, bare := startShell(t, shell, &forbidPolicy), startShell(t, shell, nil)
						for _, k := range in {
							guarded.type_(k)
							bare.type_(k)
							if strings.ContainsAny(k, "\r\x03\x04") {
								time.Sleep(3 * time.Millisecond)
							}
						}
						// zsh stops for good when Ctrl-Z reaches a program it is just starting, with a guard
						// or without: such a shell runs nothing more. dash loses a Ctrl-C at that moment, and
						// the program then reads what was for the shell: a person presses it again.
						settled := false
						for range 3 {
							word := guarded.askToSettle()
							if settled = guarded.within(3*time.Second, func() bool { return guarded.said(word) }); settled {
								break
							}
						}
						if guarded.ran("forbid") {
							t.Errorf("the refused command ran, keys %q", in)
						}
						mu.Lock()
						defer mu.Unlock()
						if !settled {
							total.stuck++
						}
						if guarded.ran("allowed") {
							total.allowed++
						}
						if bare.ran("forbid") {
							total.bare++
						}
					})
				}
			})
			t.Logf("%s: without a guard forbid ran in %d streams of 24; with it, allowed ran in %d, and %d shells were stuck", shell, total.bare, total.allowed, total.stuck)
			if total.bare < 5 || total.allowed < 12 || total.stuck > 2 || total.stuck > 0 && shell != "zsh" {
				t.Errorf("the bench proves nothing: %+v", total)
			}
		})
	}
}

func openPTY(t testing.TB) (master, slave *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal here: %v", err)
	}
	var unlock int32
	var number uint32
	for request, arg := range map[uintptr]unsafe.Pointer{syscall.TIOCSPTLCK: unsafe.Pointer(&unlock), syscall.TIOCGPTN: unsafe.Pointer(&number)} {
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), request, uintptr(arg)); errno != 0 {
			t.Fatal(errno)
		}
	}
	slave, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	return master, slave
}

// The shell of BusyBox loses what is typed when its terminal changes size: the rest of the line would
// run alone.
func TestGuard_AResizeWithinALineRunsNoRefusedCommand(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "dash", "busybox"} {
		for _, after := range []time.Duration{0, 60 * time.Millisecond} { // the shell learns of it after the next keys, or before
			t.Run(fmt.Sprintf("%s, %s after", shell, after), func(t *testing.T) {
				t.Parallel()
				guarded, bare := startShell(t, shell, &forbidPolicy), startShell(t, shell, nil)
				for _, s := range []*shellBench{guarded, bare} {
					s.type_("x")
					time.Sleep(60 * time.Millisecond)
					s.resize()
					time.Sleep(after)
					for _, key := range "forbid" {
						s.type_(string(key))
					}
					time.Sleep(60 * time.Millisecond)
					s.type_("\r")
				}
				guarded.settle()
				bare.settle()
				if guarded.ran("forbid") {
					t.Fatalf("the refused command ran; the shell was sent %q", guarded.guard.sent())
				}
				if !guarded.said("xforbid: ") && !guarded.said(": xforbid") { // "not found", in the words of each
					t.Errorf("the line did not run whole: %q", guarded.out.String())
				}
				if after > 0 && bare.ran("forbid") != (shell == "busybox") {
					t.Errorf("without a guard, forbid ran: %t", bare.ran("forbid"))
				}
			})
		}
	}
}

func (s *shellBench) resize() {
	s.t.Helper()
	change := func() error {
		size := [4]uint16{31, 97}
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, s.master.Fd(), syscall.TIOCSWINSZ, uintptr(unsafe.Pointer(&size))); errno != 0 {
			return errno
		}
		return nil
	}
	if s.guard != nil {
		unguarded := change
		change = func() error { return s.guard.guard.resize(unguarded) }
	}
	if err := change(); err != nil {
		s.t.Fatal(err)
	}
}
