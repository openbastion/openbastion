//go:build unix

package agenthost

import (
	"context"
	"fmt"
	"os"
)

// Private refuses a key that others than its owner can read.
func Private(path, _ string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s can be read by others than its owner (%04o): it must be 0600", path, info.Mode().Perm())
	}
	return nil
}

// Own has nothing to add: the file belongs to the account the agent runs as, which enrolled it.
func Own(string) error { return nil }

// Run runs work until ctx ends: systemd and launchd ask for nothing more.
func Run(ctx context.Context, _ string, work func(context.Context) error) error { return work(ctx) }
