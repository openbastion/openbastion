package internal

import (
	"syscall"
	"time"
)

// changedAt is when the system last changed a file or what it says of it.
func changedAt(s *syscall.Stat_t) time.Time { return time.Unix(s.Ctim.Unix()) }
