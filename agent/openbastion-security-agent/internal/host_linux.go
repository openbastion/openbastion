package internal

import (
	"syscall"
	"time"

	"github.com/openbastion/openbastion/pkg/processsecurity"
)

// Where an installed agent has its key, and what it writes.
const (
	DefaultDir   = "/etc/openbastion-security-agent"
	DefaultState = "/var/lib/openbastion-security-agent"
	// DefaultKeys is where the privileged helper leaves what it read, for this agent's group only.
	DefaultKeys = "/run/openbastion-security-agent-keys/keys.json"
	DefaultLog  = "" // its journal is read without help

	hostSettle    = 0
	hostNoJournal = "this account must be a member of systemd-journal"
)

// Harden keeps the key of this process out of a dump, and out of another process's reach.
func Harden() error { return processsecurity.HardenSecretProcess() }

func hostJournal(string) journal { return systemJournal }

var hostAccounts = fileAccounts

func changedAt(s *syscall.Stat_t) time.Time { return time.Unix(s.Ctim.Unix()) }
