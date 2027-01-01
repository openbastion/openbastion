package agenthost

import (
	"fmt"
	"syscall"
)

const ptDenyAttach = 31

// Harden keeps the key of this process out of a core dump, and refuses a debugger. Root can still read its
// memory, as on every system.
func Harden() error {
	if err := syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{}); err != nil {
		return fmt.Errorf("set RLIMIT_CORE=0: %w", err)
	}
	var actual syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_CORE, &actual); err != nil || actual.Cur != 0 || actual.Max != 0 {
		return fmt.Errorf("RLIMIT_CORE remains enabled (soft=%d hard=%d): %v", actual.Cur, actual.Max, err)
	}
	if _, _, errno := syscall.Syscall6(syscall.SYS_PTRACE, ptDenyAttach, 0, 0, 0, 0, 0); errno != 0 {
		return fmt.Errorf("refuse a debugger: %w", errno)
	}
	return nil
}
