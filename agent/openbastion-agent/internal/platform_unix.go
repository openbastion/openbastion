//go:build unix

package internal

import (
	"context"
	"fmt"
	"os"
)

// DefaultDir is where an installed agent has its files.
func DefaultDir() string { return "/etc/openbastion-agent" }

// private refuses a key that others than its owner can read.
func private(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s can be read by others than its owner (%04o): it must be 0600", path, info.Mode().Perm())
	}
	return nil
}

// own has nothing to add: the file belongs to the account the agent runs as, which enrolled it.
func own(string) error { return nil }

// RunService runs work until ctx ends: systemd and launchd ask for nothing more.
func RunService(ctx context.Context, work func(context.Context) error) error { return work(ctx) }
