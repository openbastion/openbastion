package integration_test

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// readUntilQuiet runs a command that follows a log, and returns what it printed once it has printed
// something and then nothing for quiet. How long the command takes to start does not matter: a fixed
// time from its start read an empty log on a busy runner. One that ends before it printed anything is
// run again. After limit, what was read is returned as it is, with what the last run said on stderr.
func readUntilQuiet(quiet, limit time.Duration, name string, args ...string) (out []byte, said string) {
	deadline := time.After(limit)
	for {
		cmd := exec.Command(name, args...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		cmd.WaitDelay = time.Second // a child that keeps the pipe open does not hold the test
		printed := make(chan []byte)
		cmd.Stdout = chunks(printed)
		if err := cmd.Start(); err != nil {
			return nil, err.Error()
		}
		ended := make(chan struct{})
		go func() { _ = cmd.Wait(); close(ended) }()
		stop := func() string {
			_ = cmd.Process.Kill()
			for {
				select {
				case <-printed: // let the copy finish
				case <-ended:
					return strings.TrimSpace(stderr.String())
				}
			}
		}
		var silence <-chan time.Time // nil until something is printed
	read:
		for {
			select {
			case b := <-printed:
				out = append(out, b...)
				silence = time.After(quiet)
			case <-silence:
				stop()
				return out, ""
			case <-deadline:
				return out, stop()
			case <-ended:
				if len(out) > 0 {
					return out, ""
				}
				break read
			}
		}
		select {
		case <-deadline:
			return nil, strings.TrimSpace(stderr.String())
		case <-time.After(quiet / 3):
		}
	}
}

// chunks hands each write over, copied: the writer reuses its buffer.
type chunks chan<- []byte

func (c chunks) Write(b []byte) (int, error) {
	c <- bytes.Clone(b)
	return len(b), nil
}

func TestReadUntilQuiet(t *testing.T) {
	const quiet = 300 * time.Millisecond
	flag := t.TempDir() + "/second"
	for _, c := range []struct {
		name, script, out, said string
		limit                   time.Duration
	}{
		{"a slow start is waited for, longer than the quiet", "sleep 1; echo a; echo b; exec sleep 30", "a\nb\n", "", 10 * time.Second},
		{"each line starts the quiet again", "for i in 1 2 3 4 5; do echo $i; sleep 0.15; done; exec sleep 30", "1\n2\n3\n4\n5\n", "", 10 * time.Second},
		{"a command that failed before it printed is run again", "if [ -e " + flag + " ]; then echo ok; exec sleep 30; fi; touch " + flag + "; echo refused >&2", "ok\n", "", 10 * time.Second},
		{"a log that stays empty ends at the limit, with what was said", "echo refused >&2; exec sleep 30", "", "refused", time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			start := time.Now()
			out, said := readUntilQuiet(quiet, c.limit, "sh", "-c", c.script)
			if string(out) != c.out || said != c.said {
				t.Errorf("read %q, said %q; want %q and %q", out, said, c.out, c.said)
			}
			if d := time.Since(start); d > 5*time.Second {
				t.Errorf("read for %v", d)
			}
		})
	}
}
