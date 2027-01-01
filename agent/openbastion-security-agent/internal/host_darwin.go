package internal

import (
	"context"
	"fmt"
	"os/exec"
	"syscall"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink/agenthost"
)

// Where an installed agent has its key, and what it writes; then what its two privileged helpers write.
const (
	DefaultDir   = "/etc/openbastion-security-agent"
	DefaultState = "/var/db/openbastion-security-agent/state"
	DefaultKeys  = "/var/db/openbastion-security-agent/keys/keys.json"
	DefaultLog   = "/var/db/openbastion-security-agent/log"

	hostSettle    = 3 * time.Second
	hostNoJournal = "its helper reads nothing"
)

// Harden keeps the key of this process out of a core dump, and refuses a debugger.
func Harden() error { return agenthost.Harden() }

func hostJournal(string) journal { return merged(time.Now, hostSettle, spoolLog(DefaultLog)) }

// hostAccounts asks the directory of this host, which any account may read.
func hostAccounts(string) ([]account, []accountGroup, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ask := func(records string, attributes ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "/usr/bin/dscl", append([]string{".", "-readall", records}, attributes...)...)
		cmd.Env = []string{"LC_ALL=C"}
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("dscl: %w", err)
		}
		return out, nil
	}
	users, err := ask("/Users", "UniqueID", "PrimaryGroupID", "NFSHomeDirectory")
	if err != nil {
		return nil, nil, err
	}
	groups, err := ask("/Groups", "PrimaryGroupID", "GroupMembership")
	if err != nil {
		return nil, nil, err
	}
	accounts, list := readDirectory(users, groups)
	return accounts, list, nil
}

func changedAt(s *syscall.Stat_t) time.Time { return time.Unix(s.Ctimespec.Unix()) }
