//go:build unix

package internal

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// What PassSystemLog starts here: this test, as the writer.
func TestWriter(t *testing.T) {
	if dir := os.Getenv("SPOOL_OF_A_TEST"); dir != "" {
		t.Fatal(WriteSpool(t.Context(), dir))
	}
}

// What root runs reads nothing of the log: log writes to somebody else, who owns the directory.
func TestPassSystemLog(t *testing.T) {
	work, err := os.MkdirTemp("", "spool-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(work) })
	dir, self, program := filepath.Join(work, "log"), filepath.Join(work, "self"), filepath.Join(work, "log.sh")
	text, err := os.ReadFile(os.Args[0])
	if err == nil {
		err = os.WriteFile(self, text, 0o755)
	}
	if err != nil || os.Chmod(work, 0o755) != nil || os.Mkdir(dir, 0o700) != nil {
		t.Fatal(err)
	}
	begin := time.Now().UTC().Truncate(time.Microsecond)
	write(t, work+"/follows", macFirst+macLine(begin, 0, "/usr/bin/sudo", "alice : followed", 1))
	write(t, work+"/held", macFirst+macLine(begin.Add(time.Second), 0, "/usr/bin/sudo", "alice : held", 2))
	script := func(show string) {
		t.Helper()
		write(t, program, "#!/bin/sh\necho \"$@\" >> "+work+"/asked\ncase $1 in stream) cat "+work+"/follows; exec sleep 60 ;; show) "+show+" ;; esac\n")
		if err := os.Chmod(program, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	said, err := os.Create(filepath.Join(work, "said"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = said.Close() })
	saying := func() string { text, _ := os.ReadFile(said.Name()); return string(text) }
	run := func(until func() bool) error {
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		done := make(chan error, 1)
		go func() {
			done <- PassSystemLog(ctx, program, dir, func(ctx context.Context) *exec.Cmd {
				cmd := exec.CommandContext(ctx, self, "-test.run=^TestWriter$")
				cmd.Env = []string{"SPOOL_OF_A_TEST=" + dir}
				return cmd
			}, said)
		}()
		for {
			select {
			case err := <-done:
				return err
			case <-time.After(50 * time.Millisecond):
				if until() {
					cancel()
				}
			}
		}
	}
	has := func(part string) func() bool {
		return func() bool {
			text, _ := os.ReadFile(segment(dir, 0))
			_, err := os.Stat(filepath.Join(dir, aliveFile))
			return err == nil && strings.Contains(string(text), part)
		}
	}
	root := os.Geteuid() == 0
	if root {
		if err := PassSystemLog(t.Context(), program, dir, func(ctx context.Context) *exec.Cmd { return exec.CommandContext(ctx, "true") }, said); err == nil || !strings.Contains(err.Error(), "belongs to root") {
			t.Errorf("root reads the log: %v", err)
		}
		if err := os.Chown(dir, 65534, 65534); err != nil {
			t.Fatal(err)
		}
	}
	script("cat " + work + "/held")
	if err := run(has("followed")); err != context.Canceled || has("held")() {
		t.Fatalf("%v\n%s", err, saying())
	}
	if info, err := os.Stat(segment(dir, 0)); err != nil || root && info.Sys().(*syscall.Stat_t).Uid != 65534 {
		t.Errorf("who reads the log is not who owns the directory: %v %+v", err, info)
	}

	// Again: what was written meanwhile is asked for, from when the writer last lived.
	old := time.Now().Add(-30 * time.Second)
	if err := os.Chtimes(filepath.Join(dir, aliveFile), old, old); err != nil {
		t.Fatal(err)
	}
	if err := run(has("held")); err != context.Canceled {
		t.Fatalf("%v\n%s", err, saying())
	}
	asked, _ := os.ReadFile(work + "/asked")
	if got, want := string(asked), fmt.Sprintf("show --start @%d --info", old.Add(-beat).Unix()); strings.Count(got, "show") != 1 || !strings.Contains(got, want) || strings.Count(got, "--predicate") != 3 {
		t.Errorf("%s, want %s", got, want)
	}

	// What cannot be read whole is not taken for whole: it is asked for again at the next start.
	if err := os.Chtimes(filepath.Join(dir, aliveFile), old, old); err != nil {
		t.Fatal(err)
	}
	script("echo refused >&2; exit 1")
	if err := run(func() bool { return false }); err == nil || !strings.Contains(err.Error(), "cannot be read") || !strings.Contains(saying(), "refused") {
		t.Errorf("%v\n%s", err, saying())
	}
	if info, err := os.Stat(filepath.Join(dir, aliveFile)); err != nil || time.Since(info.ModTime()) < 20*time.Second {
		t.Errorf("the writer went on: %v %v", err, info)
	}

	// The log ends, or the writer does: so does the helper, which the system starts again.
	write(t, program, "#!/bin/sh\n")
	if err := run(func() bool { return false }); err == nil || !strings.Contains(err.Error(), "ended") {
		t.Errorf("%v", err)
	}
}
