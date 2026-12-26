package proxycore

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// The tap against the shells operators really use: when the last key of a scenario makes the
// shell run a command, that key's Write must have recorded an entry — before the key was
// passed on (ADR-0008). A shell that is not installed is skipped; CI has bash.
func TestRequiredTap_RealShellsRunNothingWithoutAnEntry(t *testing.T) {
	const up3 = "\x1b[A\x1b[A\x1b[A"
	for _, tc := range []struct {
		name, shell string
		keys        []string // the last one runs `touch ran`
	}{
		{"Enter", "bash", []string{"touch ran", "\r"}},
		{"Ctrl-O", "bash", []string{"touch ran", "\x0f"}},
		{"completion", "bash", []string{"tou\t ran", "\r"}},
		{"history", "bash", []string{"[ -e go ] && touch ran\r", "touch go\r", "\x1b[A\x1b[A", "\r"}},
		{"the line Ctrl-O brings up", "bash", []string{"true\r", "[ -e go ] && touch ran\r", "touch go\r", up3, "\x0f", "\r"}},
		{"yank", "bash", []string{"touch ran", "\x15\x19", "\r"}},
		{"vi mode", "bash", []string{"set -o vi\r", "touch ran", "\x1b", "\r"}},
		{"Ctrl-C ignored", "bash", []string{"trap '' INT\r", "touch ran", "\x03", "\r"}},
		{"editor", "bash", []string{"export EDITOR=true\r", "touch ran", "\x18\x05"}},
		{"zsh Ctrl-O", "zsh", []string{"touch ran", "\x0f"}},
		{"zsh Alt-A", "zsh", []string{"touch ran", "\x1ba"}},
		{"zsh vi mode", "zsh", []string{"bindkey -v\r", "touch ran", "\x1b", "\r"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			args := map[string][]string{"bash": {"--norc", "--noprofile", "-i"}, "zsh": {"-f", "-i"}}[tc.shell]
			if _, err := exec.LookPath(tc.shell); err != nil {
				t.Skipf("%s is not installed", tc.shell)
			}
			dir := t.TempDir()
			master, slave := openPTY(t)
			cmd := exec.Command(tc.shell, args...)
			cmd.Dir = dir
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "TERM=xterm", "PS1=ready> ", "HISTFILE=", "HOME=" + dir}
			cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			slave.Close()
			t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait(); _ = master.Close() })

			rec := &countingRecorder{}
			tap := NewRequiredRecordingTap(rec, "s")
			out := &shellOutput{}
			go func() {
				buf := make([]byte, 4096)
				for {
					n, err := master.Read(buf)
					out.add(buf[:n])
					_, _ = tap.Output().Write(buf[:n])
					if err != nil {
						return
					}
				}
			}()
			eventually(t, "the shell's prompt", func() bool { return out.contains("ready> ") })

			ran := func() bool { _, err := os.Stat(filepath.Join(dir, "ran")); return err == nil }
			for i, keys := range tc.keys {
				if ran() {
					t.Fatalf("the command ran before its last key: the scenario proves nothing")
				}
				before := rec.count()
				if _, err := tap.Write([]byte(keys)); err != nil {
					t.Fatal(err)
				}
				recorded := rec.count() > before
				if _, err := master.Write([]byte(keys)); err != nil {
					t.Fatal(err)
				}
				if i < len(tc.keys)-1 {
					time.Sleep(400 * time.Millisecond) // a key of its own: the shell waits after ESC, and Ctrl-C flushes what is queued
					continue
				}
				eventually(t, "the command to run on its last key", ran)
				if !recorded {
					t.Fatal("the shell ran a command the recorder was never given")
				}
			}
		})
	}
}

type countingRecorder struct {
	mu sync.Mutex
	n  int
}

func (r *countingRecorder) RecordBatch(_ context.Context, entries []CommandEntry) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.n += len(entries)
	return nil
}

func (r *countingRecorder) count() int { r.mu.Lock(); defer r.mu.Unlock(); return r.n }

type shellOutput struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (o *shellOutput) add(p []byte) { o.mu.Lock(); defer o.mu.Unlock(); o.buf.Write(p) }
func (o *shellOutput) contains(s string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return bytes.Contains(o.buf.Bytes(), []byte(s))
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited 15 s for %s", what)
		}
	}
}

func openPTY(t *testing.T) (master, slave *os.File) {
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
